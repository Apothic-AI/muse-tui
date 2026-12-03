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
	"strconv"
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

	rows, cols int
	exited     chan struct{}
	code       int
	waitErr    error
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
	tm.rows, tm.cols = rows, cols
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

	tm := &terminal{t: t, master: master, cmd: cmd, rows: rows, cols: cols, exited: make(chan struct{})}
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

// screen renders the stream so far into the grid a person would see. Every caller
// gets a fresh model: a stale grid would answer the previous frame, not this one.
func (tm *terminal) screen() *screenModel {
	sc := newScreenModel(tm.rows, tm.cols)
	sc.apply(tm.rawText())
	return sc
}

// waitForScreenMatch blocks until the screen matches re, and returns what it matched.
// A clause that waits for a LITERAL step name is tied to whichever step the route
// happens to render; waiting for the shape lets the stage change without the clause
// failing for a legitimate reason - the promise is one header per stage, not step 1.
func (tm *terminal) waitForScreenMatch(re *regexp.Regexp, bound time.Duration) string {
	tm.t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if m := re.FindString(tm.screen().text()); m != "" {
			return m
		}
		time.Sleep(25 * time.Millisecond)
	}
	tm.t.Fatalf("the screen never matched %s within %s; screen:\n%s", re, bound, tm.screen().text())
	return ""
}

// waitForScreen blocks until the phrase is on the SCREEN, not merely in the byte
// stream: a capture keeps every repaint, so the stream is a history and the screen
// is a state.
func (tm *terminal) waitForScreen(phrase string, bound time.Duration) {
	tm.t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if tm.screen().count(phrase) > 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	tm.t.Fatalf("the screen never showed %q within %s; screen:\n%s", phrase, bound, tm.screen().text())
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

// screenModel renders a pty byte stream into the grid a person would see.
//
// WHY THIS EXISTS: a pty transcript is an append-only log of every byte ever written,
// including every repaint. Asking "is this phrase on the screen" of that log answers a
// different question - it is how a wizard's earlier step reads as a second live state.
// The model is the difference between the log and the screen.
//
// ITS VOCABULARY IS ENUMERATED FROM WHAT THIS RENDERER ACTUALLY EMITS (captured from a
// real run, then normalised): SGR colours, cursor-home (CSI H), cursor row (CSI n;H),
// erase display (CSI J and 2J), private modes (CSI ?n h/l), device status report
// (CSI 6n), and one OSC sequence. There is NO erase-line and NO cursor-up, because this
// renderer repaints by homing - if that ever changes, this model must fail loudly rather
// than quietly drop the new sequence, which is why unknownControl records every sequence
// it does not implement and callers are expected to fail on a non-empty list.
type screenModel struct {
	rows, cols int
	cells      [][]rune
	r, c       int
	unknown    []string
}

func newScreenModel(rows, cols int) *screenModel {
	cells := make([][]rune, rows)
	for i := range cells {
		cells[i] = make([]rune, cols)
		for j := range cells[i] {
			cells[i][j] = ' '
		}
	}
	return &screenModel{rows: rows, cols: cols, cells: cells}
}

// scroll moves the grid up one row, the way a terminal does at the bottom.
func (s *screenModel) scroll() {
	copy(s.cells, s.cells[1:])
	last := make([]rune, s.cols)
	for i := range last {
		last[i] = ' '
	}
	s.cells[s.rows-1] = last
}

// newline advances the cursor, scrolling at the bottom.
func (s *screenModel) newline() {
	s.r++
	if s.r >= s.rows {
		s.scroll()
		s.r = s.rows - 1
	}
}

// put writes one rune at the cursor and advances it, wrapping at the right edge.
func (s *screenModel) put(ch rune) {
	if s.c >= s.cols {
		s.c = 0
		s.newline()
	}
	s.cells[s.r][s.c] = ch
	s.c++
}

// eraseDisplay implements CSI J: 0 to the end, 1 from the start, 2 everything.
func (s *screenModel) eraseDisplay(mode int) {
	blank := func(r, from, to int) {
		for c := from; c < to && c < s.cols; c++ {
			s.cells[r][c] = ' '
		}
	}
	switch mode {
	case 0:
		blank(s.r, s.c, s.cols)
		for r := s.r + 1; r < s.rows; r++ {
			blank(r, 0, s.cols)
		}
	case 1:
		for r := 0; r < s.r; r++ {
			blank(r, 0, s.cols)
		}
		blank(s.r, 0, s.c+1)
	case 2:
		for r := 0; r < s.rows; r++ {
			blank(r, 0, s.cols)
		}
	}
}

// apply reads the whole stream, in order.
func (s *screenModel) apply(raw string) {
	rs := []rune(raw)
	for i := 0; i < len(rs); i++ {
		ch := rs[i]
		switch ch {
		case 0x1b:
			i = s.escape(rs, i)
		case '\r':
			s.c = 0
		case '\n':
			s.newline()
		case '\b':
			if s.c > 0 {
				s.c--
			}
		case 0x07:
			// BEL: nothing to draw.
		default:
			s.put(ch)
		}
	}
}

// escape consumes one escape sequence starting at rs[start] and returns the index of
// its last rune.
func (s *screenModel) escape(rs []rune, start int) int {
	if start+1 >= len(rs) {
		return start
	}
	switch rs[start+1] {
	case '[':
		j := start + 2
		for j < len(rs) && !(rs[j] >= 0x40 && rs[j] <= 0x7e) {
			j++
		}
		if j >= len(rs) {
			return len(rs) - 1
		}
		s.csi(string(rs[start+2:j]), rs[j])
		return j
	case ']':
		// OSC: skip to BEL or ST.
		j := start + 2
		for j < len(rs) {
			if rs[j] == 0x07 {
				return j
			}
			if rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\' {
				return j + 1
			}
			j++
		}
		return len(rs) - 1
	default:
		s.unknown = append(s.unknown, string(rs[start:min(start+2, len(rs))]))
		return start + 1
	}
}

// csi applies one control sequence.
func (s *screenModel) csi(params string, final rune) {
	// Strip a private-mode prefix, remembering it: "?25l" is not the same as "25l".
	private := strings.HasPrefix(params, "?")
	body := strings.TrimPrefix(params, "?")
	nums := []int{}
	for _, part := range strings.Split(body, ";") {
		if part == "" {
			nums = append(nums, 0)
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			s.unknown = append(s.unknown, "\x1b["+params+string(final))
			return
		}
		nums = append(nums, n)
	}
	at := func(i, def int) int {
		if i < len(nums) && nums[i] > 0 {
			return nums[i]
		}
		return def
	}
	if private {
		switch final {
		case 'h', 'l':
			return // cursor visibility, bracketed paste: nothing to draw
		}
		s.unknown = append(s.unknown, "\x1b["+params+string(final))
		return
	}
	switch final {
	case 'H', 'f':
		s.r = at(0, 1) - 1
		s.c = at(1, 1) - 1
		if s.r >= s.rows {
			s.r = s.rows - 1
		}
		if s.c >= s.cols {
			s.c = s.cols - 1
		}
	case 'J':
		s.eraseDisplay(at(0, 0))
	case 'm':
		return // colours and attributes do not change the text
	case 'n':
		// Device status report: this model has no reply channel. It is recorded as
		// handled because it draws nothing, and the app demonstrably paints without it.
		return
	default:
		s.unknown = append(s.unknown, "\x1b["+params+string(final))
	}
}

// text is the grid as it stands, rows joined.
func (s *screenModel) text() string {
	var b strings.Builder
	for i, row := range s.cells {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strings.TrimRight(string(row), " "))
	}
	return b.String()
}

// count is how many times phrase appears on the SCREEN - not in the byte stream.
func (s *screenModel) count(phrase string) int { return strings.Count(s.text(), phrase) }
