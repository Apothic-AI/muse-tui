package monitor

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	batchWindow   = 200 * time.Millisecond
	maxBatchLines = 20
	dedupeWindow  = time.Minute
	maxPerMinute  = 5
	stopGrace     = 5 * time.Second
	maxLine       = 1 << 20
)

// endReason says why a stream stopped.
type endReason int

const (
	endExited endReason = iota
	endExpired
	endRateLimited
	endPaused
	endRemoved
	endShutdown
)

// Stream runs one stream monitor's command and turns matching stdout lines into
// alerts. The daemon supplies emit, which queues the evidence for one alert, and
// end, which runs once when the command stops and says why.
type Stream struct {
	name  string
	when  string
	match *regexp.Regexp
	emit  func(evidence string)
	end   func(reason endReason, exit int, evidence string)
	log   *Logger

	pid     int
	exited  chan struct{}
	waitErr error
	stderr  *cappedBuffer
	timer   *time.Timer

	mu        sync.Mutex
	requested bool
	reason    endReason
}

// StartStream runs the monitor's command in dir and returns once it is running.
// The stream ends by itself when the command exits, when ExpiresAt passes, when
// it is rate limited, or when Stop is called.
func StartStream(spec *Spec, dir string, emit func(string), end func(endReason, int, string), log *Logger) (*Stream, error) {
	var match *regexp.Regexp
	if spec.Match != "" {
		re, err := regexp.Compile(spec.Match)
		if err != nil {
			return nil, err
		}
		match = re
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stderr := &cappedBuffer{}
	cmd := shellCommand(context.Background(), spec.When, dir)
	cmd.Stdout = pw
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return nil, err
	}
	pw.Close()
	s := &Stream{
		name: spec.Name, when: spec.When, match: match, emit: emit, end: end, log: log,
		pid: cmd.Process.Pid, exited: make(chan struct{}), stderr: stderr,
	}
	s.timer = time.AfterFunc(time.Until(spec.ExpiresAt), func() { s.Stop(endExpired) })
	go func() {
		s.waitErr = cmd.Wait()
		close(s.exited)
	}()
	go s.run(pr)
	return s, nil
}

// Stop ends the command with reason. The first reason wins; later calls do nothing.
func (s *Stream) Stop(reason endReason) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requested {
		return
	}
	s.requested = true
	s.reason = reason
	s.signal(syscall.SIGTERM)
	time.AfterFunc(stopGrace, func() { s.signal(syscall.SIGKILL) })
}

// signal sends sig to the monitor's own process group. A group that is already
// gone reports ESRCH, which is ignored.
func (s *Stream) signal(sig syscall.Signal) {
	_ = syscall.Kill(-s.pid, sig)
}

func (s *Stream) scan(pr *os.File, lines chan<- string) {
	defer close(lines)
	defer pr.Close()
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		lines <- sc.Text()
	}
	if err := sc.Err(); err != nil {
		s.log.Printf("%s: output stopped being read: %v", s.name, err)
		io.Copy(io.Discard, pr)
	}
}

func (s *Stream) run(pr *os.File) {
	lines := make(chan string)
	go s.scan(pr, lines)

	var (
		batch    []string
		window   <-chan time.Time
		sent     []time.Time
		seen     = map[string]time.Time{}
		dropping bool
	)
	flush := func(now time.Time) {
		window = nil
		if len(batch) == 0 || dropping {
			batch = nil
			return
		}
		text := strings.Join(batch, "\n")
		batch = nil
		sent = pruneBefore(sent, now.Add(-time.Minute))
		if len(sent) >= maxPerMinute {
			dropping = true
			s.Stop(endRateLimited)
			return
		}
		sent = append(sent, now)
		s.emit(text)
	}
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				<-s.exited
				flush(time.Now())
				s.finish()
				return
			}
			if dropping {
				continue
			}
			now := time.Now()
			if s.match != nil && !s.match.MatchString(line) {
				continue
			}
			key := strings.TrimRight(line, " \t")
			if t, ok := seen[key]; ok && now.Sub(t) < dedupeWindow {
				continue
			}
			seen[key] = now
			if len(seen) > 1000 {
				for k, t := range seen {
					if now.Sub(t) >= dedupeWindow {
						delete(seen, k)
					}
				}
			}
			batch = append(batch, line)
			if len(batch) >= maxBatchLines {
				flush(now)
				continue
			}
			if window == nil {
				window = time.After(batchWindow)
			}
		case now := <-window:
			flush(now)
		}
	}
}

func (s *Stream) finish() {
	s.timer.Stop()
	s.mu.Lock()
	reason := endExited
	if s.requested {
		reason = s.reason
	}
	s.mu.Unlock()
	s.end(reason, exitCode(s.waitErr), strings.TrimSpace(s.stderr.String()))
}

func pruneBefore(ts []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(ts) && ts[i].Before(cutoff) {
		i++
	}
	return ts[i:]
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}
