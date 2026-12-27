package monitor

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Logger appends timestamped lines to monitors.log and, when echo is set, to
// that writer as well. It records monitor names and outcomes, never alert text.
type Logger struct {
	mu   sync.Mutex
	out  io.Writer
	file *os.File
}

// OpenLog opens monitors.log in dir for appending.
func OpenLog(dir string, echo io.Writer) (*Logger, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, logFileName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	var out io.Writer = f
	if echo != nil {
		out = io.MultiWriter(f, echo)
	}
	return &Logger{out: out, file: f}, nil
}

// NewLogger writes to w only.
func NewLogger(w io.Writer) *Logger { return &Logger{out: w} }

// Printf writes one timestamped line. A nil Logger discards it.
func (l *Logger) Printf(format string, args ...any) {
	if l == nil {
		return
	}
	line := time.Now().UTC().Format(time.RFC3339) + " " + fmt.Sprintf(format, args...) + "\n"
	l.mu.Lock()
	defer l.mu.Unlock()
	io.WriteString(l.out, line)
}

// Close closes the log file, if the logger has one.
func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	return l.file.Close()
}
