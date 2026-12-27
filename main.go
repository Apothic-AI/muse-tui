// Command muse-tui: a Bubble Tea ACP client made for Muse.
//
// It spawns muse-core over stdio and speaks ACP JSON-RPC. By default it
// opens the full TUI; --headless runs one prompt and prints the transcript,
// which is how the end-to-end check works without a TTY.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
	"github.com/Apothic-AI/muse-tui/internal/diagnostics"
	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"github.com/Apothic-AI/muse-tui/internal/monitor"
	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/session"
	"github.com/Apothic-AI/muse-tui/internal/supervisor"
	"github.com/Apothic-AI/muse-tui/internal/ui"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// Version, Commit and coreProtocol are this app's half of the version contract:
// --version prints "muse-tui <version> protocol <int>" on one line, the same
// shape muse-core prints, so a bug report can carry both. Version and Commit are
// VARIABLES so a release build stamps them (-ldflags -X main.Version=..., -X
// main.Commit=...); `make install` at the repository root is that build. A plain
// `go build` keeps the defaults below, and an empty Commit is simply not printed.
var (
	Version      = "0.1.0"
	Commit       = ""
	coreProtocol = 1
)

// The two files this app keeps beside its state, docs/design/lifecycle.md 4.
//
// They live in the state root rather than the runtime root because the state
// root is what an instance owns: the stored session id, the chat list and the
// mock store are all in it, so the lock that excludes a second instance belongs
// beside the things it protects, and the pid record must survive a reboot along
// with the core it describes.
const (
	instanceLockFile = "tui.lock"
	corePIDFile      = "core.pid"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "monitor" {
		os.Exit(monitor.Main(os.Args[2:], os.Stdout, os.Stderr))
	}
	core := flag.String("core", "", "explicit muse-core to spawn (default: the app's own copy; may be a command with arguments)")
	headless := flag.Bool("headless", false, "run one prompt and print the transcript, no TUI")
	prompt := flag.String("prompt", "hello Muse", "prompt for --headless")
	mock := flag.Bool("mock", false, "use the mock Link transport (no gadget, no pairing, no Muse)")
	real := flag.Bool("real", false, "use the real Link transport (needs a paired gadget)")
	stateDir := flag.String("state-dir", "", "app state root (default: the resolved muse-for-linux XDG state root)")
	cleanLegacy := flag.Bool("clean-legacy-state", false,
		"delete the retired ~/.musegadget-state pairing copy and exit (it holds credentials, so this is never automatic)")
	tier := flag.String("tier", "", "colour tier: mono, 16, 256 or truecolor (default: detect)")
	sdkSrc := flag.String("sdk-src", "", "developer override: the musegadget source tree the core should use")
	endpoint := flag.String("endpoint", "", "developer override: the musegadget service socket")
	showVersion := flag.Bool("version", false, "print name, version and protocol, then exit")
	newInstance := flag.Bool("new-instance", false, "start a second, separate instance with its own state (mock transport only)")
	flag.Parse()

	if *showVersion {
		line := fmt.Sprintf("muse-tui %s protocol %d", Version, coreProtocol)
		if Commit != "" {
			line += " commit " + Commit
		}
		fmt.Println(line)
		return
	}
	if *mock && *real {
		fatal(errors.New("--mock and --real contradict each other; pass one"))
	}
	// Flagless means the SERVICE socket: that is the recorded decision
	// (docs/planning.md 27-28, 143, 287-288) and muse-core's own default since
	// swarm-erj.45 (config.DEFAULT_TRANSPORT = "service"). This line used to default
	// to "real", the developer fallback, on the stale premise that the core defaulted
	// to real - so every flagless run spawned --transport real and failed with a
	// vendored-SDK traceback while the musegadget service was active (swarm-q9h5).
	wantTransport := transportFor(*mock, *real)

	// The app resolves its own roots and creates them 0700 before anything else,
	// so no part of the launch guesses where state lives and the core is told
	// instead of being left to re-derive XDG from a different environment. This
	// is what makes an `env -i` run possible: HOME may be unset.
	roots, err := session.ResolveRoots(*stateDir)
	if err != nil {
		fatal(err)
	}
	// The retired pairing copy is deleted only on an explicit request: it holds
	// credentials, and deleting someone's file without asking is not a repair
	// (docs/design/provisioning.md section 5). Offered once, never automatic.
	if *cleanLegacy {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			home = os.Getenv("HOME")
		}
		if err := provision.RemoveLegacyState(home); err != nil {
			fmt.Fprintln(os.Stderr, "muse-tui: could not delete the old pairing copy:", err)
			os.Exit(1)
		}
		fmt.Println("muse-tui: deleted the retired pairing copy at ~/.musegadget-state.")
		return
	}

	if *newInstance {
		// A second instance is only honest in mock mode: a real Link is one
		// gadget, and two processes on one chat steal each other's replies
		// (replies do not name the message they answer). It gets its own state
		// so the two never share the session id, the chat list or the mock store.
		if wantTransport == "real" {
			fatal(errors.New(
				"--new-instance cannot run against a real Link: one paired gadget serves one instance. " +
					"Drop the flag, or add --mock."))
		}
		// Resolve again rather than patching State: the runtime root follows the
		// state root when the OS does not provide one, and a half-copied Roots
		// would leave the two disagreeing about which instance this is.
		roots, err = session.ResolveRoots(filepath.Join(roots.State, "instances", strconv.Itoa(os.Getpid())))
		if err != nil {
			fatal(err)
		}
	}
	if err := roots.Ensure(); err != nil {
		fatal(err)
	}

	// One instance per state root, and the lock is taken before a core exists so
	// a refused instance never spawns one. The lock lives beside what it protects:
	// the stored session id, the chat index and the mock store all sit in this
	// directory, which is what two instances would corrupt.
	lock, err := lifecycle.AcquireLock(roots.StateFile(instanceLockFile))
	if err != nil {
		var held *lifecycle.ErrAlreadyRunning
		if errors.As(err, &held) {
			fmt.Fprintln(os.Stderr, "muse-tui:", held.Error()+".")
			fmt.Fprintln(os.Stderr, "         ", held.Detail())
			os.Exit(2)
		}
		fatal(err)
	}
	defer func() { _ = lock.Release() }()

	// The live core, for the interrupt handler. It cannot read a local variable:
	// a restart replaces the client, and an interrupt must stop whichever core is
	// running now.
	var live coreHandle

	// An interrupt must take the core with it. The child is in its own process
	// group, so nothing else would stop it, and a handler is the only code that
	// runs on the way out of a read blocked in the handshake.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		if c := live.get(); c != nil {
			c.Interrupt()
		}
		_ = lifecycle.RemoveCoreRecord(roots.StateFile(corePIDFile))
		os.Exit(130)
	}()

	// A core left behind by an earlier run is reaped by identity, never by name:
	// the record has to match the pid's start time and its cmdline before
	// anything is signalled, because a reused pid belongs to someone else now.
	if decision, err := lifecycle.ReapStale(roots.StateFile(corePIDFile)); err != nil {
		// A record that cannot be read or acted on is a sentence, not a launch
		// failure: this run is perfectly able to start its own core.
		fmt.Fprintln(os.Stderr, "muse-tui: stale core record:", err)
	} else if decision.Outcome == lifecycle.ReapSignalled {
		fmt.Fprintln(os.Stderr, "muse-tui: stopped a muse-core left behind by an earlier run")
	} else if decision.Outcome == lifecycle.ReapUnknown {
		// Not a fault and not a verdict: /proc could not answer this time, so the
		// record is kept and the next launch looks again.
		fmt.Fprintln(os.Stderr, "muse-tui: could not verify an earlier core record -", decision.Why)
	}

	// The core is resolved, validated and told how to run by argument. The
	// child gets an allowlisted environment, never this process's own: the
	// variables that used to select the transport and the state root are gone,
	// and nothing here can inherit one by accident.
	override := *core
	if override == "" {
		if fromConfig, err := lifecycle.ConfigCorePath(filepath.Join(roots.Config, "config.toml")); err == nil {
			override = fromConfig
		} else {
			fatal(err)
		}
	}
	resolveCore := func() error {
		_, resolveErr := lifecycle.Resolve(lifecycle.Options{
			Override:         override,
			ExeDir:           exeDir(),
			DataRoot:         roots.Data,
			Home:             roots.Home,
			RequiredProtocol: coreProtocol,
		})
		return resolveErr
	}

	// Provisioning runs before the core is spawned (swarm-erj.47). It repairs a
	// half-extracted artifact, journals the seven steps, and turns a failure
	// into one sentence rather than a Go error: the journal is written here, at
	// launch, so a run that dies mid-install resumes instead of starting over.
	launch := provision.Provision(context.Background(), provision.Environment{
		DataRoot:     roots.Data,
		StateRoot:    roots.State,
		CacheRoot:    roots.Cache,
		Home:         roots.Home,
		ExeDir:       exeDir(),
		Mock:         wantTransport == "mock",
		ExplicitCore: override != "",
		// The token is not accepted on the command line and is not read from a
		// file: P4's paste is the wizard's (swarm-erj.58/.60). Until it exists a
		// live run simply has no token, which P3 handles (it does not need one).
		Token: provision.Secret{},
	}, provision.NewInstaller(roots.Data), resolveCore, os.Stderr)
	if launch.Fatal {
		// Provision already printed the sentence and its actions, so there is
		// nothing to add and no error value to print.
		os.Exit(1)
	}

	resolved, err := lifecycle.Resolve(lifecycle.Options{
		Override:         override,
		ExeDir:           exeDir(),
		DataRoot:         roots.Data,
		Home:             roots.Home,
		RequiredProtocol: coreProtocol,
	})
	if err != nil {
		// A sentence naming what was tried and what to do about it — never a
		// dead child behind an empty screen.
		fatal(err)
	}

	// The core's stderr is kept on disk as well as in memory: the failure that
	// matters most is the one where the core is gone before anyone can look. A log
	// that cannot be written is reported, never fatal — diagnostics must not be
	// the reason a session fails.
	diagLog, diagInfo, diagErr := diagnostics.OpenApp(roots, time.Now(), os.Getpid())
	diagWhere := ""
	if diagErr != nil {
		diagWhere = "diagnostics unavailable: " + diagErr.Error()
	} else {
		defer diagLog.Close()
		diagWhere = fmt.Sprintf("on disk: %s · keeping the last %d runs · %s retained",
			diagInfo.Path, diagInfo.Keep, diagnostics.HumanBytes(diagInfo.Retained))
	}
	var spawnOpts []acp.SpawnOption
	if diagLog != nil {
		spawnOpts = append(spawnOpts, acp.WithDiagnostics(diagLog))
	}
	spawn := lifecycle.Spawn{
		Transport: wantTransport,
		StateDir:  roots.MockState(),
		SDKSource: *sdkSrc,
		Endpoint:  *endpoint,
	}
	// argv and environment come from the lifecycle reader: flags, never inherited
	// variables. The on-disk diagnostics log is the one thing .41/.72 added.
	client, err := acp.Spawn(resolved.Argv(spawn), lifecycle.ChildEnv(roots.Home, os.Environ()), spawnOpts...)
	if err != nil {
		fatal(fmt.Errorf("could not start %s (%s): %w", resolved.Path, resolved.Source, err))
	}
	defer client.Close()
	// The record goes down before the handshake, not after: a core that hangs in
	// initialize is exactly the one the next launch has to be able to reap.
	recordCore(roots, client, resolved.Path, &live)
	defer func() { _ = lifecycle.RemoveCoreRecord(roots.StateFile(corePIDFile)) }()

	init, err := client.Initialize()
	if err != nil {
		fatal(fmt.Errorf("ACP initialize failed: %w", err))
	}
	// The handshake is the authoritative claim about what this core speaks. The
	// --version line already agreed at resolve time, so a disagreement here means
	// the artifact and the running process are not the same build: refuse before
	// session/new, because a turn on an unknown protocol fails later, in the
	// middle of something, as a "method not found".
	if err := acp.NegotiateProtocol(init, coreProtocol); err != nil {
		fatal(mismatchMessage(resolved, roots, err))
	}
	transport := parseTransport(init)
	paired, museName := linkStatus(client)

	// Headless is the canned end-to-end check: it always mints its own chat and
	// never reads or writes the stored session id, so a --headless run cannot
	// hijack (or be hijacked by) what the TUI will resume.
	if *headless {
		// Headless is the mode a failure gets reported from, so it says where the
		// core's own words were kept before anything else happens.
		fmt.Println("core log:", diagWhere)
		sessionID, err := client.NewSession("")
		if err != nil {
			fatal(fmt.Errorf("session/new failed: %w", err))
		}
		if err := runHeadless(client, sessionID, *prompt); err != nil {
			fatal(err)
		}
		return
	}

	// Interactive: resume the chat an earlier run minted when it can be loaded,
	// otherwise mint a new one. Prepare leaves a stored chat Pending, so this
	// launch can draw its first frame before the history read (measured 1.9 s
	// on vici) and animate that wait. Resume reports every fallback in Notes so
	// the transcript says what happened instead of presenting a clean start.
	store := session.Store{Path: roots.StateFile(session.LastSessionFile)}
	opened, err := session.Prepare(client, store)
	if err != nil {
		fatal(fmt.Errorf("session/new failed: %w", err))
	}
	// What the core actually replayed, not what this build believes it can
	// replay: the banner must never claim an empty chat over a read that was
	// unavailable or unreported (swarm-okq9).
	var historyState ui.HistoryState
	var pendingResume *ui.ResumePlan
	if opened.Pending {
		pendingResume = &ui.ResumePlan{
			SessionID: opened.SessionID,
			Resume: func() (ui.ResumeOutcome, error) {
				resumed, rerr := session.ResumeStored(client, store, opened.SessionID)
				if rerr != nil {
					return ui.ResumeOutcome{}, rerr
				}
				var state ui.HistoryState
				if resumed.Resumed {
					state = readHistoryState(client, resumed.SessionID)
				}
				return ui.ResumeOutcome{
					SessionID: resumed.SessionID,
					Resumed:   resumed.Resumed,
					History:   resumed.History,
					State:     state,
					Notes:     resumed.Notes,
				}, nil
			},
		}
	} else if opened.Resumed {
		historyState = readHistoryState(client, opened.SessionID)
	}

	// The chat list is the app's own record: the Link/ACP channel cannot list
	// historical chats, so the shell can only show what this client recorded.
	// This launch is one of those records — session/new minted it or
	// session/load accepted it — so it is written before the first keystroke,
	// and a failure to write says so in the transcript instead of leaving the
	// list looking complete.
	chatStore := chats.Store{Path: roots.StateFile(chats.IndexFile)}
	index, err := chatStore.Load()
	if err != nil {
		index = chats.Index{}
		opened.Notes = append(opened.Notes, fmt.Sprintf(
			"the chat list could not be read (%v) — showing only this chat", err))
	}
	now := time.Now()
	if err := index.Record(chats.Entry{
		ID: opened.SessionID, Source: chats.SourceMinted, Created: now, Updated: now,
	}); err != nil {
		opened.Notes = append(opened.Notes, fmt.Sprintf(
			"this chat could not be added to the chat list (%v) — the list will not show it", err))
	} else {
		if !hasMainChat(index) {
			index.SetMain(opened.SessionID)
		}
		if err := chatStore.Save(index); err != nil {
			opened.Notes = append(opened.Notes, fmt.Sprintf(
				"the chat list could not be saved (%v) — this list is for this run only", err))
		}
	}

	// From here the core is supervised: acp.Client owns the one exit detector,
	// the supervisor owns the restart budget, and every spawn re-resolves the
	// core and re-opens this same chat id. The spawner is the only place that
	// knows which failures are final, so the marker is applied here and nowhere
	// else: a restart loop on a permanent cause only destroys the evidence.
	sup := supervisor.New(supervisor.Options{
		Spawn: func(ctx context.Context, sessionID string) (*acp.Client, string, error) {
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			// Resolve again rather than replaying the launch argv: a core that was
			// repaired or replaced while the app ran is what should come back.
			again, err := lifecycle.Resolve(lifecycle.Options{
				Override:         override,
				ExeDir:           exeDir(),
				DataRoot:         roots.Data,
				Home:             roots.Home,
				RequiredProtocol: coreProtocol,
			})
			if err != nil {
				return nil, "", acp.Permanent(err)
			}
			c, err := acp.Spawn(again.Argv(spawn), lifecycle.ChildEnv(roots.Home, os.Environ()), spawnOpts...)
			if err != nil {
				wrapped := fmt.Errorf("could not start %s (%s): %w", again.Path, again.Source, err)
				if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
					return nil, "", acp.Permanent(wrapped)
				}
				return nil, "", wrapped
			}
			recordCore(roots, c, again.Path, &live)
			initResult, err := c.Initialize()
			if err == nil {
				// A replacement core speaks its own protocol: the budget must not be
				// spent retrying something that cannot change on the sixth try.
				if nerr := acp.NegotiateProtocol(initResult, coreProtocol); nerr != nil {
					_ = c.Close()
					return nil, "", acp.Permanent(nerr)
				}
			}
			if err != nil {
				_ = c.Close()
				// A wedged core is usually transient and is exactly what the budget
				// is for; an answered-but-wrong handshake will answer the same way
				// on the sixth try.
				if errors.Is(err, acp.ErrHandshakeTimeout) {
					return nil, "", err
				}
				return nil, "", acp.Permanent(fmt.Errorf("ACP initialize failed: %w", err))
			}
			if _, err := c.LoadSession(sessionID, ""); err != nil {
				_ = c.Close()
				return nil, "", fmt.Errorf("session/load %s: %w", sessionID, err)
			}
			return c, again.VersionLine, nil
		},
		Log: func(line string) { fmt.Fprintln(os.Stderr, "muse-tui: core supervisor:", line) },
	})
	defer sup.Stop()
	sup.Attach(client, opened.SessionID, resolved.VersionLine)

	model := ui.New(client, ui.Start{
		SessionID:     opened.SessionID,
		Transport:     transport,
		Paired:        paired,
		MuseName:      museName,
		Resumed:       opened.Resumed && !opened.Pending,
		PendingResume: pendingResume,
		// Recorded says whether this id is already on disk. A minted id is not:
		// session/new mints a chat a live Muse does not have until the first
		// send, and persisting it early is what made every relaunch print a
		// resume error (swarm-c8b4). The model records it once a turn in it
		// has been answered.
		Recorded:     opened.Recorded,
		History:      opened.History,
		HistoryState: historyState,
		Notes:        opened.Notes,
		Save:         store.Write,
		Chats:        index,
		SaveChats:    chatStore.Save,
		Theme:        os.Getenv("MUSE_TUI_THEME"),
		Tier:         *tier,
		DiagWhere:    diagWhere,
		Events:       sup.Events(),
	})
	// The wizard's launch-time facts: the Bluetooth read it uses when S1 opens,
	// the state directory S0 reports, and the startup rule (real mode below L3
	// opens it; mock never does).
	model.SetAdapterProbe(wizard.ReadBluetooth)
	model.SetStateDir(roots.State)
	// The relay tree Muse's sync writes (bead swarm-7zjr). The panels read it
	// through the manifest commit point; with no sync landed they say so. The
	// host is closed on the way out so the local page server does not outlive
	// the app that started it.
	relayHost := ui.NewRelayHost(roots.State, "")
	model.SetRelayHost(relayHost)
	defer relayHost.Close()
	// S4's mechanics (swarm-erj.60): lifecycle's window, with the escalation prefix
	// and the state root it records into, and the presence facts PlanElevation
	// decides from. The wizard supplies the facts; it never draws the decision.
	// The prefix comes from the guarded constructor, so a build that asked for
	// the real escalation binary inside a test would be refused here rather than
	// launched (swarm-l47d.11). A shipped build never sees the error; if it ever
	// did, the window is left unset instead of falling back to running the
	// helper unprivileged, and the reason is printed.
	if prefix, err := provision.PkexecPrefix(); err != nil {
		fmt.Fprintln(os.Stderr, "muse-tui:", err)
	} else {
		model.SetPairWindow(&provision.PairWindow{StateRoot: roots.State, Prefix: prefix})
	}
	model.SetElevationProbe(wizard.ReadElevationFacts)
	model.SetAdapterAddressProbe(wizard.ReadAdapterAddress)
	// swarm-h8tp: the wizard drives the provisioner for the phases that need it. The
	// closure is lifecycle's Provision, called with the wizard's context so esc can
	// cancel the RUN, and with S3's token for the length of that one call.
	model.SetProvisionRun(func(ctx context.Context, token provision.Secret, onProgress func(provision.Progress)) (provision.Result, error) {
		launched := provision.Provision(ctx, provision.Environment{
			DataRoot:     roots.Data,
			StateRoot:    roots.State,
			CacheRoot:    roots.Cache,
			Home:         roots.Home,
			ExeDir:       exeDir(),
			Mock:         wantTransport == "mock",
			ExplicitCore: override != "",
			Token:        token,
			OnProgress:   onProgress,
		}, provision.NewInstaller(roots.Data), resolveCore, os.Stderr)
		if launched.Fatal {
			return launched.Result, errors.New("provisioning could not start")
		}
		return launched.Result, nil
	})
	model.SetTokenSink(model.TokenSinkCheck)
	model.MaybeAutoOpenWizard()
	// WithMouseCellMotion turns on click and wheel reporting shell-wide
	// (swarm-7x2p). Cell motion, not all motion: nothing in the frame draws a
	// hover or pressed state, so per-cell pointer movement would be reported and
	// thrown away. WithMouseAllMotion belongs here only with a hover golden per
	// tier in the same commit (see internal/ui/mouse.go and pointer_test.go).
	// The pi-rooms pump delivers from a goroutine over a captured copy of the
	// model, so delivery enters the event loop through the program
	// (swarm-lf4g.1). Before this the probe queued in the store and the pane
	// never showed an arrival.
	//
	// The seam is bound BEFORE NewProgram, through a late-bound variable, and the
	// ordering is the whole point: NewProgram takes a Model VALUE, so the program
	// owns its own copy. Writing the seam on `model` after NewProgram - which is
	// what this line used to do - binds the CALLER's copy and leaves the program's
	// nil, so the pump falls back to mutating a model nobody renders. Two live runs
	// on 2026-12-11 showed exactly that: the probe reached the store and the pane
	// never moved. `program` is assigned before p.Run and the pump only starts
	// inside the event loop, so no send can precede it.
	var program *tea.Program
	model.SetPiRoomsSend(func(msg tea.Msg) { program.Send(msg) })
	p := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	program = p
	if _, err := p.Run(); err != nil {
		fatal(err)
	}
}

// exeDir is the directory this app's own binary lives in. A packaged app may
// ship a core beside it, which is the bundled tier of the resolution chain.
func exeDir() string {
	here, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(here); err == nil {
		here = resolved
	}
	return filepath.Dir(here)
}

// hasMainChat reports whether the index already has a chat pinned as main.
func hasMainChat(index chats.Index) bool {
	for _, e := range index.Entries {
		if e.Main {
			return true
		}
	}
	return false
}

func runHeadless(client *acp.Client, sessionID, prompt string) error {
	fmt.Println("session:", sessionID)
	fmt.Println("prompt:", prompt)
	var mu sync.Mutex
	var reply strings.Builder
	stopCh := make(chan struct{})
	go func() {
		for {
			select {
			case u := <-client.Updates():
				if u.Kind == "agent_message_chunk" {
					mu.Lock()
					reply.WriteString(u.Text)
					mu.Unlock()
				}
			case <-stopCh:
				return
			}
		}
	}()
	stop, err := client.Prompt(sessionID, prompt)
	close(stopCh)
	if err != nil {
		return fmt.Errorf("session/prompt failed: %w", err)
	}
	// Chunks are sent before the prompt response, but give the pump a
	// moment to drain the buffered channel.
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	text := reply.String()
	mu.Unlock()
	fmt.Println("stopReason:", stop)
	fmt.Println("reply:", text)
	health, err := client.Extension("_ai.apothic/muse/device/health", nil)
	if err != nil {
		return fmt.Errorf("device/health extension failed: %w", err)
	}
	fmt.Println(healthLine(health))
	return nil
}

// healthLine renders the headless health probe's line. The hostname comes from
// the payload-first resolver so a reply that carries only the normalised
// envelope still prints the host, not "<nil>".
func healthLine(health map[string]any) string {
	host, _ := ui.DeviceField(health, "hostname")
	return fmt.Sprintf("device.health hostname: %v", host)
}

// parseTransport pulls the Muse transport out of initialize's _meta.
func parseTransport(init map[string]any) string {
	caps, _ := init["agentCapabilities"].(map[string]any)
	meta, _ := caps["_meta"].(map[string]any)
	muse, _ := meta["ai.apothic/muse"].(map[string]any)
	if t, ok := muse["transport"].(string); ok {
		return t
	}
	return "unknown"
}

// readHistoryState asks the core what its session/load replay actually was.
// A failure or a known:false answer is UNKNOWN, never "there was no history":
// the banner must not claim an empty chat it could not verify (swarm-okq9).
func readHistoryState(client *acp.Client, sessionID string) ui.HistoryState {
	out, err := client.Extension("_ai.apothic/muse/link/history_state",
		map[string]any{"session_id": sessionID})
	if err != nil {
		return ui.HistoryState{}
	}
	if known, _ := out["known"].(bool); !known {
		return ui.HistoryState{}
	}
	state := ui.HistoryState{Known: true}
	state.Source, _ = out["source"].(string)
	state.Note, _ = out["note"].(string)
	state.Truncated, _ = out["truncated"].(bool)
	state.Authoritative, _ = out["authoritative"].(bool)
	if n, ok := out["pages"].(float64); ok {
		state.Pages = int(n)
	}
	if n, ok := out["messages"].(float64); ok {
		state.Messages = int(n)
	}
	return state
}

// linkStatus asks muse-core for its live Link state (best effort).
func linkStatus(client *acp.Client) (paired bool, museName string) {
	out, err := client.Extension("_ai.apothic/muse/link/status", nil)
	if err != nil {
		return false, ""
	}
	paired, _ = out["paired"].(bool)
	museName, _ = out["muse_name"].(string)
	return paired, museName
}

// mismatchMessage is the one sentence a protocol disagreement produces, plus the
// honest state of the repair it names. The sentence is fixed by
// docs/design/lifecycle.md 5.3; what this adds is whether "press r" can actually
// do anything here, because offering a rollback that has no target would be a
// second, quieter lie.
func mismatchMessage(core lifecycle.Core, roots session.Roots, err error) error {
	if core.Source == lifecycle.SourceOverride {
		return fmt.Errorf("%w This core came from --core; update that checkout.", err)
	}
	layout := coreinstall.NewLayout(roots.Data)
	if _, perr := layout.PreviousResolution(); perr != nil {
		if errors.Is(perr, coreinstall.ErrNoPrevious) {
			return fmt.Errorf("%w There is no previous core to roll back to.", err)
		}
		return fmt.Errorf("%w A previous core could not be read: %v", err, perr)
	}
	return fmt.Errorf("%w Rollback can restore the previous core.", err)
}

// recordCore writes the pid record for a freshly spawned core and points the
// interrupt handler at it. Both the launch and every restart use it, so there is
// one place that decides what a reaped core can be identified by.
func recordCore(roots session.Roots, c *acp.Client, artifact string, live *coreHandle) {
	live.set(c)
	if err := lifecycle.WriteCoreRecord(roots.StateFile(corePIDFile), c.Pid(), artifact); err != nil {
		// The app is already running; a record that could not be written only
		// costs the next launch its ability to reap this core.
		fmt.Fprintln(os.Stderr, "muse-tui: core pid record:", err)
	}
}

// coreHandle is the currently running core, shared with the signal handler.
type coreHandle struct {
	mu sync.Mutex
	c  *acp.Client
}

func (h *coreHandle) set(c *acp.Client) {
	h.mu.Lock()
	h.c = c
	h.mu.Unlock()
}

func (h *coreHandle) get() *acp.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.c
}

// transportFor maps the two transport flags onto the core's own vocabulary. It is a
// function rather than an if-chain inside main so the mapping can be asserted: "the
// flagless path is the service socket" is a product promise, not an implementation
// detail, and it was wrong for weeks precisely because nothing tested it.
func transportFor(mock, real bool) string {
	switch {
	case mock:
		return "mock"
	case real:
		return "real"
	default:
		return "service"
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "muse-tui:", err)
	os.Exit(1)
}
