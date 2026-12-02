package acp

import "errors"

// ErrCoreExited matches every failure caused by the core no longer answering: a
// request that was in flight when stdout ended, or a call made on a client whose
// protocol channel is already gone.
//
// The marker and the sentence are deliberately separate. Callers branch on the
// cause -- the supervisor must tell "the core died" from "the core never
// started", and the UI from "you stopped this turn" -- while the transcript
// paints err.Error(), which carries the exit status and the core's own last
// stderr line. Matching on message text would make that branch break the first
// time someone improves the wording.
var ErrCoreExited = errors.New("muse-core exited")

// coreExited is the error a request in flight gets. It is a value type with one
// sentence, so errors.Is reaches ErrCoreExited through any wrapping (withStderr
// adds the child's last words with %w) without exporting a constructor.
type coreExited struct{ msg string }

func (e coreExited) Error() string { return e.msg }

// Is reports this error as ErrCoreExited, and as nothing else.
func (e coreExited) Is(target error) bool { return target == ErrCoreExited }

// exitedf builds a core-exited failure. The sentence stays at the call site.
func exitedf(msg string) error { return coreExited{msg: msg} }
