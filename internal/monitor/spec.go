// Package monitor runs local watches and posts their results into a Muse chat.
package monitor

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The three ways a monitor runs. ModePoll sends once, on the first exit 0.
// ModeRepeat sends on each change from no match to match. ModeStream reads
// stdout line by line for as long as the command runs.
const (
	ModePoll   = "poll"
	ModeRepeat = "repeat"
	ModeStream = "stream"
)

const (
	StatusActive      = "active"
	StatusPaused      = "paused"
	StatusDone        = "done"
	StatusExpired     = "expired"
	StatusStopped     = "stopped"
	StatusInterrupted = "interrupted"
)

const (
	ChatDedicated = "dedicated"
	ChatMain      = "main"

	DefaultEvery = time.Minute
	MinEvery     = 5 * time.Second
	DefaultTTL   = 7 * 24 * time.Hour

	footer      = "Reply in one short sentence."
	maxEvidence = 1500
	maxName     = 64
)

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Spec is one monitor as stored in monitors.json.
type Spec struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Chat      string    `json:"chat"`
	When      string    `json:"when"`
	Message   string    `json:"message"`
	Mode      string    `json:"mode"`
	Match     string    `json:"match,omitempty"`
	EverySec  int64     `json:"every_sec,omitempty"`
	TTLSec    int64     `json:"ttl_sec"`
	Cwd       string    `json:"cwd,omitempty"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	NextRunAt time.Time `json:"next_run_at"`
	LastRunAt time.Time `json:"last_run_at"`
	LastExit  int       `json:"last_exit"`
	LastMatch bool      `json:"last_match"`
	Runs      int       `json:"runs"`
	Note      string    `json:"note,omitempty"`
	Running   bool      `json:"running"`
}

// AddOptions is what `muse monitor add` collects from its flags.
type AddOptions struct {
	Name    string
	Chat    string
	When    string
	Message string
	Mode    string
	Match   string
	Every   time.Duration
	TTL     time.Duration
	Cwd     string
}

// NewSpec validates the options and builds a new active monitor. It does not
// store the monitor; the caller does that under the store lock.
func NewSpec(o AddOptions, now time.Time, newID func() (string, error)) (*Spec, error) {
	when := strings.TrimSpace(o.When)
	msg := strings.TrimSpace(o.Message)
	if when == "" {
		return nil, errors.New("--when must name a command to run")
	}
	if msg == "" {
		return nil, errors.New("--message must say what to post")
	}
	if o.Chat == "" {
		o.Chat = ChatDedicated
	}
	if o.Chat != ChatDedicated && o.Chat != ChatMain && !uuidRE.MatchString(o.Chat) {
		return nil, fmt.Errorf("--chat must be %q, %q or a side chat UUID, not %q", ChatDedicated, ChatMain, o.Chat)
	}
	switch o.Mode {
	case ModeStream:
		if o.Every != 0 {
			return nil, errors.New("--every applies to one-shot and repeat monitors, not --stream")
		}
		if o.Match != "" {
			if _, err := regexp.Compile(o.Match); err != nil {
				return nil, fmt.Errorf("--match is not a valid regular expression: %v", err)
			}
		}
	case ModePoll, ModeRepeat:
		if o.Match != "" {
			return nil, errors.New("--match applies to --stream only; one-shot and repeat monitors use the command's exit code")
		}
		if o.Every == 0 {
			o.Every = DefaultEvery
		}
		if o.Every < MinEvery {
			return nil, fmt.Errorf("--every must be at least %s", MinEvery)
		}
	default:
		return nil, fmt.Errorf("unknown mode %q", o.Mode)
	}
	ttl := o.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if ttl < 0 {
		return nil, errors.New("--ttl must be positive")
	}
	name := strings.TrimSpace(o.Name)
	if len([]rune(name)) > maxName {
		return nil, fmt.Errorf("--name must be at most %d characters", maxName)
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = id
	}
	m := &Spec{
		ID: id, Name: name, Chat: o.Chat, When: when, Message: msg, Mode: o.Mode,
		Match: o.Match, Cwd: o.Cwd, Status: StatusActive, CreatedAt: now,
		ExpiresAt: now.Add(ttl), TTLSec: int64(ttl / time.Second),
	}
	if o.Mode != ModeStream {
		m.EverySec = int64(o.Every / time.Second)
		m.NextRunAt = now
	}
	return m, nil
}

// Every returns the polling interval of a one-shot or repeat monitor.
func (m *Spec) Every() time.Duration { return time.Duration(m.EverySec) * time.Second }

// NewID returns a random 12-character hex identifier.
func NewID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ParseDuration reads a Go duration, plus a "d" suffix for whole days.
func ParseDuration(s string) (time.Duration, error) {
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("bad day count in %q", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// SessionID is the side chat a monitor posts to, or "" for the main chat.
func SessionID(chat, dedicated string) string {
	switch chat {
	case ChatMain:
		return ""
	case ChatDedicated:
		return dedicated
	}
	return chat
}

// Compose builds the text posted to the chat. The name leads so the reader can
// tell which monitor spoke, and the footer asks Muse for a short answer.
func Compose(name, message, evidence string) string {
	var b strings.Builder
	b.WriteString("[" + name + "] " + strings.TrimSpace(message))
	if ev := strings.TrimSpace(evidence); ev != "" {
		b.WriteString("\n\n" + truncate(ev, maxEvidence))
	}
	b.WriteString("\n\n" + footer)
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + " ...(truncated)"
}
