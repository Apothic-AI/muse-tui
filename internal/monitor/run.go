package monitor

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

const (
	pollTimeout = 30 * time.Second
	outputCap   = 64 << 10
	waitDelay   = 5 * time.Second
)

// cappedBuffer keeps the first outputCap bytes written to it and discards the rest.
type cappedBuffer struct {
	buf bytes.Buffer
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := outputCap - c.buf.Len(); room > 0 {
		if n > room {
			p = p[:room]
		}
		c.buf.Write(p)
	}
	return n, nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }

// shellCommand builds `sh -c when` in dir, in its own process group, so a stop
// reaches everything the command started.
func shellCommand(ctx context.Context, when, dir string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", when)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	return cmd
}

// PollResult is one run of a one-shot or repeat monitor's command.
type PollResult struct {
	Exit     int // -1 when the command was killed, or never started
	Stdout   string
	Stderr   string
	TimedOut bool
	StartErr error
}

// RunOnce runs when in dir and waits for it, for at most pollTimeout.
func RunOnce(ctx context.Context, when, dir string) PollResult {
	rctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	var out, errOut cappedBuffer
	cmd := shellCommand(rctx, when, dir)
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	res := PollResult{Exit: -1, Stdout: out.String(), Stderr: errOut.String()}
	switch {
	case errors.Is(rctx.Err(), context.DeadlineExceeded):
		res.TimedOut = true
	case err == nil:
		res.Exit = 0
	default:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.Exit = ee.ExitCode()
		} else {
			res.StartErr = err
		}
	}
	return res
}
