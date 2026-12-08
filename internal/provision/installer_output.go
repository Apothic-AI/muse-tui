package provision

// The installer's own words (swarm-l47d.7).
//
// Every refusal install.sh prints is a sentence written for a person - "couldn't
// write $dest: it is a directory or a symbolic link", "choose the account your
// Muse's commands run as with --run-as USER" - and until this file OSExec.Run
// merged both streams into a strings.Builder no code ever read, so the person was
// told "the installer exited 3".
//
// What is kept is deliberately small. The installer's refusal is its LAST line:
// die() prints and exits, so the line worth quoting is at the end. Earlier lines
// are kept only far enough to make that reliable (a trailing colour reset or a
// blank line must not blank the quote), and the whole buffer is capped, because
// the child is a script this app did not write and must not be able to grow this
// process's memory by printing.

import (
	"strings"
	"unicode/utf8"
)

const (
	// tailByteCap bounds what one run can make this process hold. It is small on
	// purpose: a sentence quotes one line, so 4 KiB is already generous, and the
	// cap is what makes a hostile installer unable to turn a capture into a leak.
	tailByteCap = 4096
	// tailLineCap bounds the non-empty lines kept, so a script that prints a
	// hundred lines to push its refusal out of the window cannot: the refusal is
	// last, and the window is the last five lines.
	tailLineCap = 5
	// quoteMax bounds the one line the failure sentence quotes, in bytes. A
	// runaway printf is clipped here rather than wrapped across the screen.
	quoteMax = 200
)

// installerTail is the bounded tail of one child's output. It is an io.Writer so
// os/exec can write the child's stdout and stderr straight into it: one capture,
// no goroutine of ours, and no unbounded buffer in between.
type installerTail struct {
	buf []byte
	// cut records that the front of the stream was dropped, so the first line in
	// buf may be a fragment of a line and must not be quoted as if it were one.
	cut bool
}

func newInstallerTail() *installerTail { return &installerTail{} }

// Write keeps the last tailByteCap bytes and reports a full write every time:
// the child must never be blocked or failed because the capture is full. The
// return value is len(p) even when most of p was thrown away, because io.Writer's
// contract is about the child's bytes being accepted, not about them being kept.
func (t *installerTail) Write(p []byte) (int, error) {
	taken := len(p)
	if taken >= tailByteCap {
		// The write alone overflows the cap: keep its own tail and nothing older.
		t.buf = append(t.buf[:0], p[taken-tailByteCap:]...)
		t.cut = true
		return taken, nil
	}
	if overflow := len(t.buf) + taken - tailByteCap; overflow > 0 {
		copy(t.buf, t.buf[overflow:])
		t.buf = t.buf[:len(t.buf)-overflow]
		t.cut = true
	}
	t.buf = append(t.buf, p...)
	return taken, nil
}

// Bytes is how much the capture is holding. It never exceeds tailByteCap, which
// is the bound a test asserts rather than infers.
func (t *installerTail) Bytes() int { return len(t.buf) }

// Lines is the last tailLineCap non-empty lines, oldest first, each one made
// safe to quote. A partial first line (the capture was cut mid-line) is dropped:
// half a sentence quoted as one is a sentence the installer did not write.
func (t *installerTail) Lines() []string {
	parts := strings.Split(string(t.buf), "\n")
	// A cut stream starts mid-line, so its first part is a fragment rather than
	// something the installer wrote. It is dropped when any whole line follows
	// it, and kept when none does - there, a truncated tail is the only thing the
	// child said, and a blank quote would report that it said nothing.
	fragment := ""
	if t.cut && len(parts) > 0 {
		fragment = installerLine(parts[0])
		parts = parts[1:]
	}
	lines := make([]string, 0, len(parts))
	for _, part := range parts {
		if line := installerLine(part); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 && fragment != "" {
		lines = append(lines, fragment)
	}
	if len(lines) > tailLineCap {
		lines = lines[len(lines)-tailLineCap:]
	}
	return lines
}

// Last is the line a failure sentence quotes: the installer's own last words,
// sanitised and clipped. Empty means the child printed nothing readable, and the
// sentence then says only what the exit status says.
func (t *installerTail) Last() string {
	lines := t.Lines()
	if len(lines) == 0 {
		return ""
	}
	return clipQuote(lines[len(lines)-1])
}

// installerLine turns one line of a child's output into words a sentence can
// carry: terminal escape sequences removed (upstream's die() colours "error:"),
// control bytes and carriage-return overstrike removed, whitespace collapsed.
//
// The escapes matter: writing "\x1b[31merror:\x1b[0m ..." into a sentence puts a
// rendering accident on the failure screen, and the TUI draws the sentence as
// plain text.
func installerLine(line string) string {
	var out strings.Builder
	for i := 0; i < len(line); {
		switch b := line[i]; {
		case b == 0x1b:
			i = skipEscape(line, i)
		case b == '\r' || b == '\t':
			out.WriteByte(' ')
			i++
		case b < 0x20 || b == 0x7f:
			// Other control bytes carry nothing readable.
			i++
		default:
			out.WriteByte(b)
			i++
		}
	}
	// Fields splits on any whitespace run and trims, so a line that was mostly
	// spacing does not arrive as a sentence full of gaps.
	return strings.Join(strings.Fields(out.String()), " ")
}

// skipEscape returns the index just past the escape sequence that starts at
// s[start], which is always an ESC. CSI (the colours and cursor moves the
// installer uses) and OSC (window titles) are skipped whole; anything else is
// ESC plus one byte, which is what the sequences in this output actually are.
func skipEscape(s string, start int) int {
	if start+1 >= len(s) {
		return len(s)
	}
	switch s[start+1] {
	case '[':
		for i := start + 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']':
		for i := start + 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	}
	return start + 2
}

// clipQuote keeps the beginning of a line too long for a sentence, cuts on a
// rune boundary so a clipped quote cannot end mid-character, and says it was
// clipped. The beginning is the part worth keeping: "error: couldn't write ..."
// names the failure in its first words.
func clipQuote(line string) string {
	if len(line) <= quoteMax {
		return line
	}
	cut := quoteMax - len("...")
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return strings.TrimSpace(line[:cut]) + "..."
}
