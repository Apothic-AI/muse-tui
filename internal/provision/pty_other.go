//go:build !linux

package provision

// The pty path is Linux-only by build tag, not by runtime skip: the fleet's
// support target is Linux (AGENTS.md), and a silently skipped clause reads as a
// pass. On any other platform the token has no channel, and saying so is
// better than pretending the install worked.

import (
	"context"
	"errors"
)

func (OSExec) RunInteractive(context.Context, []string, []Answer) (InteractiveResult, error) {
	return InteractiveResult{}, errors.New("provision: this build has no way to give the installer a terminal")
}
