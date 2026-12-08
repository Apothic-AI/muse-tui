//go:build linux

package provision

// The installer's own terminal (swarm-l47d.6).
//
// install.sh has exactly two ways to receive the SDK token: --sdk-token on its
// command line, and a prompt it prints to /dev/tty and reads back. This app
// refuses the first (a credential in /proc/<pid>/cmdline is readable by every
// account on the machine) and used to supply the second not at all - it set
// MUSEGADGET_SDK_TOKEN, which install.sh never reads, and pkexec strips the
// environment anyway.
//
// So the child gets a real controlling terminal and the token is typed into it.
// That is the only channel that reaches save_sdk_token()'s write of
// /var/lib/musegadget/sdk_token, and it keeps the credential out of argv, out of
// the environment, and out of every log: echo is switched off on the terminal
// before the child starts, so the reply is not even readable from the master
// side, and nothing here writes the transcript anywhere.
//
// The syscalls are the same four every terminal emulator uses
// (TIOCSPTLCK/TIOCGPTN to open the pair, then setsid + TIOCSCTTY in the child).
// They are written out rather than pulled in as a dependency because this repo
// builds with three and a pty is not worth a fourth.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// openPTY allocates a pty pair.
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
	var number int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN,
		uintptr(unsafe.Pointer(&number))); errno != 0 {
		master.Close()
		return nil, nil, fmt.Errorf("reading the pty number: %w", errno)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("opening the pty slave: %w", err)
	}
	return master, slave, nil
}

// quietTerminal turns echo off on the pty before the child starts.
//
// install.sh's prompt uses `read -s`, which turns echo off only for the read.
// Doing it here as well means a token typed a moment early - before the read
// has started - is not echoed back through the master either, so there is no
// window in which the credential exists in output this process could keep.
func quietTerminal(file *os.File) error {
	var termios syscall.Termios
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, file.Fd(), syscall.TCGETS,
		uintptr(unsafe.Pointer(&termios)), 0, 0, 0); errno != 0 {
		return errno
	}
	termios.Lflag &^= syscall.ECHO | syscall.ECHOE | syscall.ECHOK | syscall.ECHONL
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, file.Fd(), syscall.TCSETS,
		uintptr(unsafe.Pointer(&termios)), 0, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// RunInteractive implements Interactive: the child runs on its own controlling
// terminal, and each Answer whose Prompt appears in the child's output is
// replied to once.
//
// The prompt text is matched on a short rolling tail, so a prompt split across
// two reads still matches. Every reply is written with a newline, which is what
// the installer's `read` is waiting for.
func (e OSExec) RunInteractive(ctx context.Context, argv []string, answers []Answer) (InteractiveResult, error) {
	if len(argv) == 0 {
		return InteractiveResult{}, errors.New("provision: nothing to run")
	}
	master, slave, err := openPTY()
	if err != nil {
		return InteractiveResult{}, err
	}
	defer master.Close()

	if err := quietTerminal(slave); err != nil {
		slave.Close()
		return InteractiveResult{}, fmt.Errorf("provision: the installer's terminal could not be made quiet: %w", err)
	}

	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Env = os.Environ()
	command.Stdin, command.Stdout, command.Stderr = slave, slave, slave
	// Setsid + Setctty, so the installer's /dev/tty IS this pty: without a
	// controlling terminal its prompt is a write to a device that answers ENXIO,
	// which is the failure this bead removes.
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := command.Start(); err != nil {
		slave.Close()
		return InteractiveResult{}, err
	}
	// The parent keeps only the master: an open slave here would keep the
	// reader from ever seeing the child's exit.
	slave.Close()
	process := command.Process

	var mu sync.Mutex
	result := InteractiveResult{}
	answered := make([]bool, len(answers))
	readerDone := make(chan struct{})
	// capture is what the child said, kept for a failure sentence
	// (swarm-l47d.7). The rolling string below exists to match prompts and is
	// reset after every answer, so it cannot double as this: a refusal printed
	// after the token prompt would be thrown away with the matched tail.
	capture := newInstallerTail()

	go func() {
		defer close(readerDone)
		chunk := make([]byte, 1024)
		tail := ""
		for {
			n, readErr := master.Read(chunk)
			if n > 0 {
				text := string(chunk[:n])
				// Tests observe the terminal here; nothing in the app sets it.
				if e.onOutput != nil {
					e.onOutput(text)
				}
				if _, captureErr := capture.Write(chunk[:n]); captureErr != nil {
					return
				}
				tail += text
				if len(tail) > 4096 {
					tail = tail[len(tail)-2048:]
				}
				for index, answer := range answers {
					if answered[index] || !strings.Contains(tail, answer.Prompt) {
						continue
					}
					answered[index] = true
					// The prompt has been answered; match the next one on what
					// follows it, never on this text again.
					tail = ""
					mu.Lock()
					result.Answered = append(result.Answered, answer.Prompt)
					mu.Unlock()
					if _, writeErr := master.WriteString(answer.Reply.Raw() + "\n"); writeErr != nil {
						// The child cannot be answered, so it must not be left
						// waiting on a reply that will never come.
						_ = process.Kill()
						return
					}
				}
			}
			if readErr != nil {
				return
			}
		}
	}()

	waitErr := command.Wait()
	// If a grandchild still holds the pty, the reader is blocked on Read; the
	// close unblocks it.
	master.Close()
	<-readerDone
	// Read after the reader goroutine has finished, so the capture is complete
	// and no lock is needed for it.
	result.Output = capture.Last()

	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			mu.Lock()
			result.Code = exitErr.ExitCode()
			mu.Unlock()
		} else {
			return result, waitErr
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return result, nil
}
