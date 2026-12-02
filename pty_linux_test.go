//go:build linux

package main

// A pty harness for driving the REAL program in a REAL terminal.
//
// Everything else in this space asserts the model's frames; this file exists because
// those assertions cannot see the program. It opens a pty with plain syscalls (no new
// module dependency for a test), starts the built binary with it as its controlling
// terminal, and reads what the terminal actually received.
//
// Linux only, and it says so in the build tag rather than skipping at runtime: the
// fleet's support target is Linux, and a silently skipped clause reads as a pass.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// ansi matches the escape sequences a terminal program emits. The transcript
// assertions are about what a person would read, so the sequences are stripped for
// text checks and kept for the alternate-screen checks.
var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// terminal is one pty with a child attached to it.
type terminal struct {
	t      *testing.T
	master *os.File
	cmd    *exec.Cmd

	mu  sync.Mutex
	raw []byte

	exited  chan struct{}
	code    int
	waitErr error
}

// openPTY allocates a pty pair with TIOCSPTLCK/TIOCGPTN, the sequence every terminal
// emulator uses. Stdlib syscalls only: adding a dependency for four clauses is not a
// trade this repo needs to make.
func openPTY() (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK,
		uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		master.Close()
		return nil, nil, fmt.Errorf("unlocking the pty: %w", errno)
	}
	var n int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN,
		uintptr(unsafe.Pointer(&n))); errno != 0 {
		master.Close()
		return nil, nil, fmt.Errorf("reading the pty number: %w", errno)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("opening the pty slave: %w", err)
	}
	return master, slave, nil
}

// setWinsize asks the pty to be cols x rows. The kernel sends SIGWINCH to the
// foreground process group when this changes, which is exactly what a terminal
// emulator's resize does - no signal is sent by hand.
func setWinsize(fd uintptr, cols, rows int) error {
	ws := struct {
		Row, Col, Xpixel, Ypixel uint16
	}{Row: uint16(rows), Col: uint16(cols)}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCSWINSZ,
		uintptr(unsafe.Pointer(&ws))); errno != 0 {
		return fmt.Errorf("TIOCSWINSZ: %w", errno)
	}
	return nil
}

// setSize resizes the terminal mid-run.
func (tm *terminal) setSize(cols, rows int) {
	tm.t.Helper()
	if err := setWinsize(tm.master.Fd(), cols, rows); err != nil {
		tm.t.Fatalf("resizing the terminal to %dx%d: %v", cols, rows, err)
	}
}

// startTerminal runs argv on a fresh pty of the given size and begins collecting
// everything the terminal receives.
func startTerminal(t *testing.T, argv, env []string, cols, rows int) *terminal {
	t.Helper()
	master, slave, err := openPTY()
	if err != nil {
		t.Fatalf("allocating a pty: %v", err)
	}
	if err := setWinsize(master.Fd(), cols, rows); err != nil {
		master.Close()
		slave.Close()
		t.Fatalf("sizing the pty: %v", err)
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	// A new session with this pty as its controlling terminal: the child sees a real
	// terminal, and its own process group is what a Ctrl-C from the terminal reaches.
	// Ctty is an index into the CHILD's descriptor table, and the slave is the child's
	// stdin, so it is 0 - passing the parent's fd number is rejected by fork/exec.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		slave.Close()
		t.Fatalf("starting %v on a pty: %v", argv, err)
	}
	slave.Close()

	tm := &terminal{t: t, master: master, cmd: cmd, exited: make(chan struct{})}
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				tm.mu.Lock()
				tm.raw = append(tm.raw, buf[:n]...)
				tm.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		tm.waitErr = cmd.Wait()
		if cmd.ProcessState != nil {
			tm.code = cmd.ProcessState.ExitCode()
		}
		close(tm.exited)
	}()
	t.Cleanup(func() {
		select {
		case <-tm.exited:
		default:
			_ = cmd.Process.Kill()
			<-tm.exited
		}
		_ = master.Close()
	})
	return tm
}

// bytes is everything the terminal has received so far.
func (tm *terminal) bytes() []byte {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return append([]byte(nil), tm.raw...)
}

// rawText is the transcript including escape sequences.
func (tm *terminal) rawText() string { return string(tm.bytes()) }

// visible is the transcript as the person reads it.
func (tm *terminal) visible() string {
	s := ansi.ReplaceAllString(tm.rawText(), "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// waitFor blocks until the visible transcript contains want, or fails with the tail
// of what the terminal actually received.
func (tm *terminal) waitFor(want string, bound time.Duration) {
	tm.t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if strings.Contains(tm.visible(), want) {
			return
		}
		select {
		case <-tm.exited:
			// The process is gone: report what it left rather than waiting out the bound.
			tm.t.Fatalf("the program exited (status %d) before drawing %q; terminal tail:\n%s",
				tm.code, want, tm.tail())
		case <-time.After(25 * time.Millisecond):
		}
	}
	tm.t.Fatalf("the program did not draw %q within %s; terminal tail:\n%s", want, bound, tm.tail())
}

// waitForCount blocks until the visible transcript contains want at least n times.
// A terminal writes DIFFS, not whole frames, so a redraw does not re-emit text that
// did not change - "the composer is still there" can only be seen by making the
// program say something new.
func (tm *terminal) waitForCount(want string, n int, bound time.Duration) {
	tm.t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if strings.Count(tm.visible(), want) >= n {
			return
		}
		select {
		case <-tm.exited:
			tm.t.Fatalf("the program exited (status %d) before saying %q %d times; terminal tail:\n%s",
				tm.code, want, n, tm.tail())
		case <-time.After(25 * time.Millisecond):
		}
	}
	tm.t.Fatalf("the program did not say %q %d times within %s; terminal tail:\n%s", want, n, bound, tm.tail())
}

// waitExit waits for the process to end and returns its status.
func (tm *terminal) waitExit(bound time.Duration) int {
	tm.t.Helper()
	select {
	case <-tm.exited:
		return tm.code
	case <-time.After(bound):
		tm.t.Fatalf("the program did not exit within %s; terminal tail:\n%s", bound, tm.tail())
		return -1
	}
}

// send writes keystrokes as the terminal would deliver them.
func (tm *terminal) send(keys string) {
	tm.t.Helper()
	if _, err := tm.master.WriteString(keys); err != nil {
		tm.t.Fatalf("writing %q to the terminal: %v", keys, err)
	}
}

// tail is the last part of the visible transcript, for failure messages.
func (tm *terminal) tail() string {
	v := strings.TrimRight(tm.visible(), "\n")
	if len(v) > 3000 {
		v = v[len(v)-3000:]
	}
	return v
}

// buildProgram builds this package's binary and returns its path.
func buildProgram(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "muse-tui")
	cmd := exec.Command("go", "build", "-o", out, ".")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the program: %v: %s", err, raw)
	}
	return out
}

// buildCoreDouble builds the scripted core with a fault baked at link time, the same
// way every other clause in this space does it: an environment variable would be an
// on-switch, and a double that reads one can also ignore it.
func buildCoreDouble(t *testing.T, fault string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "core")
	cmd := exec.Command("go", "build", "-o", out, "-ldflags", "-X main.fault="+fault, "./testdata/fakecore")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the %s core double: %v: %s", fault, err, raw)
	}
	return out
}

// terminalEnv is the environment a terminal program is started with: a TERM, an
// isolated HOME, and nothing that could reach a real gadget.
func terminalEnv(stateDir string) []string {
	return []string{
		"TERM=xterm-256color",
		"HOME=" + stateDir,
		"PATH=/usr/bin:/bin:/usr/local/bin",
	}
}

// lastIndexByte is bytes.LastIndexByte under a name that reads in a sentence.
func lastIndexByte(s string, b byte) int { return bytes.LastIndexByte([]byte(s), b) }

// mark records how much the terminal has received, so a caller can look at only what
// was written from then on - a terminal transcript is cumulative, and a frame drawn
// before a resize must not be judged against the width after it.
func (tm *terminal) mark() int {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return len(tm.raw)
}

// since returns the visible text produced after mark.
func (tm *terminal) since(mark int) string {
	tm.mu.Lock()
	raw := string(tm.raw[min(mark, len(tm.raw)):])
	tm.mu.Unlock()
	s := ansi.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// widestLine is the longest line in s, in runes: the width contract can only be
// checked against what the terminal was told the width is.
func widestLine(s string) int {
	widest := 0
	for _, line := range strings.Split(s, "\n") {
		if n := len([]rune(line)); n > widest {
			widest = n
		}
	}
	return widest
}
