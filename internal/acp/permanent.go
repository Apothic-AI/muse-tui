package acp

// PermanentError marks a failure that retrying cannot fix: a core that cannot be
// resolved, an entry point that is missing, a protocol this app does not speak.
// The supervisor reports these once and stops. A restart loop on a permanent
// cause only destroys the evidence and animates a broken screen.
//
// It lives in this package because both halves of a spawn (resolution in
// internal/lifecycle, and the child's own answer here) need the marker, and
// this is the one package both already depend on.

import "errors"

// PermanentError wraps a cause that is final.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Permanent marks err as final. A nil error stays nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

// IsPermanent reports whether err carries the marker, at any depth.
func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}
