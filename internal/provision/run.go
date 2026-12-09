package provision

// The runner walks Steps in order, journaling each one, and turns an
// interruption into a Failure a person can act on.
//
// Resume is a property of the journal alone. Run takes no starting step: it
// reads the journal and begins at Next(), so a crash between two steps
// resumes at the second and the first is never re-run.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrSkipped is how a step says it had nothing to do on this machine. It is a
// sentinel and not an error: the runner records the step as skipped, which
// counts as finished for resumption, and no sentence is shown.
var ErrSkipped = errors.New("provision: skipped")

// ErrNeedsToken is how P3 says it cannot run yet: the SDK token only exists
// after the person hands it over at S3, which happens after launch. The runner
// records the step as BLOCKED and stops - it never marks it done, and a later
// run resumes at exactly this step (swarm-8jdb).
var ErrNeedsToken = errors.New("provision: waiting for the SDK token")

// ErrNoted is how a step finishes and keeps its own sentence.
//
// ErrSkipped already carries a detail ("already active and enabled"), and that
// detail is the only thing that makes an idempotent run checkable afterwards.
// A step that DID something, or that stopped short without failing the launch,
// needs the same thing: the journal is the record of what happened on this
// machine, and "P5b pairing access: done" with no words is a receipt, not a
// record (swarm-okq9).
//
// It is deliberately not an error class: a noted step is finished. Only
// ErrSkipped and ErrNoted treat the error as carrying words; anything else is
// still a failure the catalogue turns into a sentence.
var ErrNoted = errors.New("provision: noted")

// Report is how a step says it is moving. total <= 0 means no denominator
// exists (the installer reports nothing), and the runner keeps the heartbeat.
type Report func(done, total int, detail string)

// StepFunc does one step's work. An error wrapping a sentinel from this
// package is classified; any other error is reported as unexpected.
type StepFunc func(ctx context.Context, report Report) error

// Result is what a run did, and where it stopped.
type Result struct {
	Journal Journal
	// Step is the step that failed; empty when the run finished.
	Step Step
	// Failure is the sentence and actions for a person, nil on success.
	Failure *Failure
	// Err is for the log only. It must never reach the screen: a stack
	// trace, an exit code or a raw os error is what Failure replaces.
	Err error
	// Complete is true when every step is done or skipped.
	Complete bool
	// Blocked is true when the run stopped at a step that is waiting on the
	// person, and BlockedWhat says what it is waiting for. A blocked run is not
	// a failure: nothing is wrong, something is simply not there yet.
	Blocked     bool
	BlockedWhat string
}

// Runner runs Steps against a journal in StateRoot.
type Runner struct {
	StateRoot string
	Steps     map[Step]StepFunc
	// OnProgress is called on every visible change. Nil is allowed.
	OnProgress func(Progress)
	// Now and HeartbeatInterval exist so tests can be deterministic.
	Now               func() time.Time
	HeartbeatInterval time.Duration
}

func (r Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r Runner) heartbeat() time.Duration {
	if r.HeartbeatInterval > 0 {
		return r.HeartbeatInterval
	}
	return Heartbeat
}

func (r Runner) emit(p Progress) {
	if r.OnProgress != nil {
		r.OnProgress(p)
	}
}

// Total is the number of steps a progress counter counts to.
func Total() int { return len(Steps) }

// Run resumes at the first unfinished step and stops there on failure.
//
// The journal is read from disk, not assumed, so what already happened is
// never a guess. A cancelled context is not a failure: the step stays
// running in the journal and the next launch resumes it.
func (r Runner) Run(ctx context.Context) (Result, error) {
	journal, err := Load(r.StateRoot)
	if err != nil {
		return Result{Journal: journal}, err
	}

	for {
		step, more := journal.Next()
		if !more {
			journal.Complete = true
			if err := Save(r.StateRoot, journal); err != nil {
				return Result{Journal: journal, Complete: true}, err
			}
			return Result{Journal: journal, Complete: true}, nil
		}

		work, ok := r.Steps[step]
		if !ok {
			return Result{Journal: journal}, fmt.Errorf("provision: step %q has no work wired", step)
		}

		journal.Begin(step, r.now(), StepName(step))
		if err = Save(r.StateRoot, journal); err != nil {
			return Result{Journal: journal}, err
		}
		r.emit(Progress{Step: step, Done: doneCount(journal), Total: Total(), Detail: StepName(step)})

		err = r.runOne(ctx, step, work)
		if errors.Is(err, ErrNeedsToken) {
			// A named stop, recorded so the next launch resumes here. Never
			// Done, never Skipped, never a failure.
			journal.Block(step, r.now(), "waiting for the SDK token")
			if saveErr := Save(r.StateRoot, journal); saveErr != nil {
				return Result{Journal: journal, Step: step, Blocked: true,
					BlockedWhat: "the SDK token"}, saveErr
			}
			return Result{Journal: journal, Step: step, Blocked: true,
				BlockedWhat: "the SDK token"}, nil
		}
		if errors.Is(err, ErrSkipped) {
			// Nothing to do here: recorded as finished, never as a failure, and
			// never shown to anyone as an error.
			// The step's own words survive: "already active and enabled" is
			// evidence, and it is what makes an idempotent run checkable after
			// the fact rather than a flag this app remembers alone.
			detail := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrSkipped.Error()+":"))
			if detail == "" {
				detail = StepName(step) + " does not apply here"
			}
			journal.Skip(step, r.now(), detail)
			if saveErr := Save(r.StateRoot, journal); saveErr != nil {
				return Result{Journal: journal, Step: step}, saveErr
			}
			r.emit(Progress{Step: step, Done: doneCount(journal), Total: Total(),
				Detail: StepName(step)})
			continue
		}
		if errors.Is(err, ErrNoted) {
			// Work was done, or was stopped short on purpose, and the step's own
			// sentence is what the next reader needs. Same shape as ErrSkipped,
			// different status: this one finished DONE.
			detail := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrNoted.Error()+":"))
			if detail == "" {
				detail = StepName(step)
			}
			journal.Finish(step, r.now(), detail)
			if saveErr := Save(r.StateRoot, journal); saveErr != nil {
				return Result{Journal: journal, Step: step}, saveErr
			}
			r.emit(Progress{Step: step, Done: doneCount(journal), Total: Total(),
				Detail: StepName(step)})
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return Result{Journal: journal}, ctx.Err()
			}
			journal.Fail(step, r.now(), "stopped at "+StepName(step))
			if saveErr := Save(r.StateRoot, journal); saveErr != nil {
				return Result{Journal: journal, Step: step, Err: err}, saveErr
			}
			failure := failureForError(err)
			return Result{Journal: journal, Step: step, Failure: &failure, Err: err}, nil
		}

		journal.Finish(step, r.now(), StepName(step))
		if err := Save(r.StateRoot, journal); err != nil {
			return Result{Journal: journal}, err
		}
		r.emit(Progress{Step: step, Done: doneCount(journal), Total: Total(), Detail: StepName(step)})
	}
}

// runOne runs a step off the caller's goroutine, so the heartbeat and the
// context stay live while it works. A step that blocks cannot starve the
// visible change, and a cancelled context returns without waiting for it.
func (r Runner) runOne(ctx context.Context, step Step, work StepFunc) error {
	done := make(chan error, 1)
	reports := make(chan Progress, 1)

	report := func(done int, total int, detail string) {
		select {
		case reports <- Progress{Step: step, Done: done, Total: total, Detail: detail}:
		default: // a slow consumer must not block the step
		}
	}

	go func() { done <- work(ctx, report) }()

	ticker := time.NewTicker(r.heartbeat())
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return err
		case p := <-reports:
			r.emit(p)
		case <-ticker.C:
			// Nothing said since the last tick: say so ourselves, so no
			// wait is silent and an honest row never pretends to have a
			// denominator it does not have.
			r.emit(Progress{Step: step, Done: -1, Total: 0,
				Detail: "Working - the installer doesn't report progress."})
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func doneCount(j Journal) int {
	done, _ := j.Progress()
	return done
}

// failureForError is the one place an error becomes words for a person.
//
// An unclassified error still gets words, and honest ones: the sentence says
// setup stopped and offers the log. The error itself stays in Result.Err.
func failureForError(err error) Failure {
	class, ok := Classify(err)
	if !ok {
		return Failure{
			Sentence: "Setup stopped unexpectedly. The details are in the app log.",
			Remedies: []Remedy{{"quit", Quit}, {"show log", ShowLog}},
		}
	}
	return FailureFor(class, DetailOf(err))
}
