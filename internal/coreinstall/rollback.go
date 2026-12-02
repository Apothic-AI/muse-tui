package coreinstall

import (
	"errors"
	"fmt"
)

// RollbackResult describes one rollback.
type RollbackResult struct {
	// From is the version that was current.
	From string
	// To is the version that is now current (the old `previous`).
	To string
}

// Rollback is the whole repair: one motion repoints `current` at `previous`,
// exactly as docs/design/managed-core-seam.md specifies.
//
// It refuses to roll back to a version that fails its own --version check: a
// repair that lands on a broken core is not a repair. In that case nothing
// moves and the error names what is wrong.
//
// One motion has one consequence worth saying out loud: afterwards `current`
// and `previous` point at the same version, so the version that was just
// replaced is referenced by neither link. Collect may therefore remove it on
// the next pass. That is why the caller runs Collect only after a successful
// launch, never as part of a rollback - a repair must not also delete the thing
// it repaired from before the user has confirmed the repair worked.
func Rollback(l Layout) (RollbackResult, error) {
	current, err := l.CurrentResolution()
	if err != nil {
		if errors.Is(err, ErrNotInstalled) {
			return RollbackResult{}, fmt.Errorf("%w: nothing is current", ErrNotInstalled)
		}
		return RollbackResult{}, err
	}
	previous, err := l.PreviousResolution()
	if err != nil {
		return RollbackResult{}, err
	}
	if _, err := VerifyDir(previous.Dir); err != nil {
		// Both facts wrapped, for the same reason as install.go: the ID says which
		// version refused, and the refusal's type survives for a caller that wants
		// the launcher's own sentence (swarm-ozw7).
		return RollbackResult{}, fmt.Errorf("%w: %s: %w", ErrBrokenVersion, previous.ID, err)
	}
	if err := writeLink(l.Current(), previous.ID); err != nil {
		return RollbackResult{}, err
	}
	return RollbackResult{From: current.ID, To: previous.ID}, nil
}
