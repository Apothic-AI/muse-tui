package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/session"
)

const usageText = `usage: muse monitor <command> [flags]

  add     --when CMD --message TEXT [--name N] [--chat dedicated|main|UUID]
          [--stream [--match RE]] [--repeat] [--every 60s] [--ttl 7d]
                      run CMD and post TEXT to the chat when it matches
  list                show every monitor
  show    NAME|ID     print one monitor as JSON
  pause   NAME|ID     stop a monitor without removing it
  resume  NAME|ID     start a paused, interrupted or stopped monitor again
  rm      NAME|ID     remove a monitor
  chat                print the dedicated side chat id, minting it if needed
  run                 run the monitor daemon in the foreground
  install [--yes]     print the systemd user unit; --yes writes the file

Flags go before the name. Each command takes --state-dir DIR to use another state root.
`

// Main runs `muse monitor` and returns the process exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	var err error
	switch args[0] {
	case "add":
		err = cmdAdd(args[1:], stdout)
	case "list":
		err = cmdList(args[1:], stdout)
	case "show":
		err = cmdShow(args[1:], stdout)
	case "pause", "resume", "rm":
		err = cmdChange(args[0], args[1:], stdout)
	case "chat":
		err = cmdChat(args[1:], stdout)
	case "run":
		err = cmdRun(args[1:], stderr)
	case "install":
		err = cmdInstall(args[1:], stdout)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	default:
		fmt.Fprintf(stderr, "muse monitor: unknown command %q\n\n%s", args[0], usageText)
		return 2
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "muse monitor: %v\n", err)
		return 1
	}
	return 0
}

func openStore(stateDir string) (*Store, error) {
	roots, err := session.ResolveRoots(stateDir)
	if err != nil {
		return nil, err
	}
	return NewStore(filepath.Join(roots.State, "monitors")), nil
}

func oneArg(fs *flag.FlagSet, command string) (string, error) {
	if fs.NArg() != 1 {
		return "", fmt.Errorf("%s takes one monitor name or id", command)
	}
	return fs.Arg(0), nil
}

func cmdAdd(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("muse monitor add", flag.ContinueOnError)
	name := fs.String("name", "", "a short name for the monitor (default: its id)")
	chat := fs.String("chat", ChatDedicated, "where alerts go: dedicated, main, or a side chat UUID")
	when := fs.String("when", "", "the shell command to run")
	message := fs.String("message", "", "the text posted with each alert")
	stream := fs.Bool("stream", false, "run the command long-lived and alert on each matching stdout line")
	repeat := fs.Bool("repeat", false, "alert when the command starts exiting 0 again after not doing so")
	match := fs.String("match", "", "with --stream: a regular expression stdout lines must match")
	every := fs.String("every", "", "with one-shot or repeat: how often to run the command (default 60s)")
	ttl := fs.String("ttl", "", "how long the monitor lives (default 7d)")
	stateDir := fs.String("state-dir", "", "state root to use (default: the app's state root)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q; quote --when and --message", fs.Arg(0))
	}
	if *stream && *repeat {
		return errors.New("--stream and --repeat cannot be used together")
	}
	mode := ModePoll
	switch {
	case *stream:
		mode = ModeStream
	case *repeat:
		mode = ModeRepeat
	}
	o := AddOptions{Name: *name, Chat: *chat, When: *when, Message: *message, Mode: mode, Match: *match}
	var err error
	if *every != "" {
		if o.Every, err = ParseDuration(*every); err != nil {
			return fmt.Errorf("--every: %v", err)
		}
	}
	if *ttl != "" {
		if o.TTL, err = ParseDuration(*ttl); err != nil {
			return fmt.Errorf("--ttl: %v", err)
		}
	}
	if o.Cwd, err = os.Getwd(); err != nil {
		return err
	}
	spec, err := NewSpec(o, time.Now(), NewID)
	if err != nil {
		return err
	}
	store, err := openStore(*stateDir)
	if err != nil {
		return err
	}
	if err := store.Update(func(st *State) error {
		for _, m := range st.Monitors {
			if m.Name == spec.Name {
				return fmt.Errorf("a monitor is already named %q", spec.Name)
			}
		}
		st.Monitors = append(st.Monitors, spec)
		return nil
	}); err != nil {
		return err
	}
	fmt.Fprintf(out, "added %s (%s): %s, chat %s, runs until %s\n",
		spec.Name, spec.ID, mode, spec.Chat, spec.ExpiresAt.Format(time.RFC3339))
	running, err := DaemonRunning(store.Dir())
	if err != nil {
		return err
	}
	if !running {
		fmt.Fprintln(out, "no monitor daemon is running: start one with muse monitor run, or muse monitor install")
	}
	return nil
}

func cmdList(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("muse monitor list", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "state root to use")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := openStore(*stateDir)
	if err != nil {
		return err
	}
	st, err := store.Read()
	if err != nil {
		return err
	}
	if len(st.Monitors) == 0 {
		fmt.Fprintln(out, "no monitors")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tID\tMODE\tCHAT\tSTATUS\tNEXT RUN\tEXPIRES")
	for _, m := range st.Monitors {
		next := "-"
		if m.Mode != ModeStream && m.Status == StatusActive {
			next = m.NextRunAt.Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			m.Name, m.ID, m.Mode, m.Chat, m.Status, next, m.ExpiresAt.Format(time.RFC3339))
	}
	return tw.Flush()
}

func cmdShow(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("muse monitor show", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "state root to use")
	if err := fs.Parse(args); err != nil {
		return err
	}
	key, err := oneArg(fs, "muse monitor show")
	if err != nil {
		return err
	}
	store, err := openStore(*stateDir)
	if err != nil {
		return err
	}
	st, err := store.Read()
	if err != nil {
		return err
	}
	m, err := st.Find(key)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(out, string(raw))
	return nil
}

func cmdChange(action string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("muse monitor "+action, flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "state root to use")
	if err := fs.Parse(args); err != nil {
		return err
	}
	key, err := oneArg(fs, "muse monitor "+action)
	if err != nil {
		return err
	}
	store, err := openStore(*stateDir)
	if err != nil {
		return err
	}
	var msg string
	if err := store.Update(func(st *State) error {
		m, err := st.Find(key)
		if err != nil {
			return err
		}
		switch action {
		case "pause":
			if m.Status != StatusActive {
				return fmt.Errorf("%s is %s, not active", m.Name, m.Status)
			}
			m.Status = StatusPaused
			msg = "paused " + m.Name
		case "resume":
			switch m.Status {
			case StatusPaused, StatusInterrupted, StatusStopped:
			default:
				return fmt.Errorf("%s is %s; only paused, interrupted or stopped monitors resume", m.Name, m.Status)
			}
			m.Status = StatusActive
			m.Note = ""
			m.NextRunAt = time.Now()
			msg = "resumed " + m.Name
		case "rm":
			st.Remove(m.ID)
			msg = "removed " + m.Name
		}
		return nil
	}); err != nil {
		return err
	}
	fmt.Fprintln(out, msg)
	return nil
}

func cmdChat(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("muse monitor chat", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "state root to use")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := openStore(*stateDir)
	if err != nil {
		return err
	}
	id, err := EnsureDedicatedChat(store)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, id)
	return nil
}

func cmdRun(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("muse monitor run", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "state root to use")
	socket := fs.String("socket", "", "musegadget service socket (default: $MUSEGADGET_SOCKET or the standard path)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := openStore(*stateDir)
	if err != nil {
		return err
	}
	lock, err := LockDaemon(store.Dir())
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return errors.New("another monitor daemon is already running")
		}
		return err
	}
	defer lock.Close()
	logger, err := OpenLog(store.Dir(), stderr)
	if err != nil {
		return err
	}
	defer logger.Close()
	sock := *socket
	if sock == "" {
		sock = SocketPath()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Printf("daemon starting")
	return NewDaemon(store, GadgetClient{Socket: sock}, logger).Run(ctx)
}
