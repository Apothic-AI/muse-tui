package provision

// The provisioning journal: one record per named step, saved to
// <state root>/provision.json after the step changes state.
//
// Resumability is the whole point. A crash must not cost a download or a
// pairing, so the journal is written where the step is, not when the run ends:
// a record that reached done is not repeated, and a record left running is
// retried at the same step. The write is atomic (temp file in the same
// directory, then rename) because the alternative is a half-written journal
// that reads as corrupt and discards the only evidence of what already ran.
//
// Steps are named, not numbered. The words are what the UI shows and what the
// journal holds, so a reordered step never renames a completed one.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// JournalName is the journal file inside the state root.
const JournalName = "provision.json"

// ErrCorrupt reports a journal file that exists but cannot be read as one.
//
// It is deliberately never swallowed: a journal that is silently replaced
// takes the record of which steps already ran with it, and the next launch
// re-downloads or re-pairs work that was already done.
//
// ErrCorrupt is the UMBRELLA, not the answer. errors.Is matches it for both
// facts below, so a caller that only knows "this record cannot be trusted" keeps
// working. A caller that can say more asks for the specific fact, because the
// remedies differ: a record from a newer Muse means update the app (and it must
// NOT be auto-cleared, because clearing a newer record can discard a working
// install's history), while a damaged record means re-provision (swarm-h8tp,
// ruled by the leader). ErrCorrupt is returned directly only when the file
// exists but cannot be READ at all (a permission or I/O error), which is neither
// a version fact nor damage.
var ErrCorrupt = errors.New("provision: the provisioning journal is unreadable")

// ErrJournalVersion: this build and the journal do not speak the same version.
// The records may be perfectly good - the two sides just disagree about their
// shape. It is a VERSION fact, not damage, and the remedy follows from which
// side is newer: a record from a newer Muse means update the app (and it must
// NOT be auto-cleared, because clearing a newer record can discard the history
// of a working install), while an older one means this build cannot tell whether
// the older records mean what it expects.
var ErrJournalVersion = errors.New("provision: the journal is a different version of the format")

// ErrJournalDamaged: the bytes are not a journal. Never silently replaced.
var ErrJournalDamaged = errors.New("provision: the provisioning journal is damaged")

// VersionMismatch is the version fact in machine-readable form, so a screen picks
// the remedy from a bool instead of parsing a sentence. Newer true means the file
// came from a newer Muse: update the app, and never auto-clear.
type VersionMismatch struct {
	Found int  // the version the journal says
	Want  int  // the version this build speaks
	Newer bool // Found > Want
}

// Error names BOTH numbers: a person forwarding a bug report needs them, and the
// direction is part of the sentence so the two remedies read differently.
func (v *VersionMismatch) Error() string {
	direction := "an older Muse wrote it"
	if v.Newer {
		direction = "a newer Muse wrote it"
	}
	return fmt.Sprintf("it says version %d, this build reads %d, and %s", v.Found, v.Want, direction)
}

// journalError is one specific journal fact that ALSO matches ErrCorrupt, so the
// umbrella keeps working without the sentence repeating itself.
type journalError struct {
	fact  error // ErrJournalVersion or ErrJournalDamaged
	why   string
	cause error // the VersionMismatch, for errors.As; nil for damage
}

// Error composes the umbrella's plain noun with the specific reason. The reason
// comes from why, or from the cause when the cause IS the reason (a version
// disagreement has nothing to say beyond its two numbers).
func (e *journalError) Error() string {
	reason := e.why
	if reason == "" && e.cause != nil {
		reason = e.cause.Error()
	}
	if reason == "" {
		return e.fact.Error()
	}
	return e.fact.Error() + ": " + reason
}
func (e *journalError) Unwrap() []error {
	if e.cause != nil {
		return []error{e.fact, e.cause}
	}
	return []error{e.fact}
}
func (e *journalError) Is(target error) bool { return target == ErrCorrupt }

func versionError(found int) error {
	return &journalError{
		fact:  ErrJournalVersion,
		cause: &VersionMismatch{Found: found, Want: journalVersion, Newer: found > journalVersion},
	}
}

func damagedError(why string) error { return &journalError{fact: ErrJournalDamaged, why: why} }

// Step names one phase of provisioning.
type Step string

const (
	Preflight    Step = "P1 preflight"
	CoreArtifact Step = "P2 core artifact"
	SDKService   Step = "P3 sdk service"
	SDKToken     Step = "P4 sdk token"
	Pairing      Step = "P5 pairing window"
	// PairingAccess is P5b: make the pairing readable by the user who runs the
	// app (swarm-okq9). It is named after P5 rather than renumbering P6/P7
	// because a step name is what the journal holds: renaming a step that a
	// machine already recorded as done would make that record unreadable, and
	// reordering must never do that (see the header).
	PairingAccess Step = "P5b pairing access"
	// DropinTools is P6b: place the agent's drop-in file tools (swarm-e4cl).
	// Like P5b it is appended rather than renumbered, because a step name is
	// what a machine's journal already holds.
	DropinTools Step = "P6b drop-in tools"
	Verify      Step = "P6 verify"
	Finalize    Step = "P7 finalize"
)

// Steps is the order the provisioner runs them in, and the total a progress
// counter counts to.
var Steps = []Step{Preflight, CoreArtifact, SDKService, SDKToken, Pairing, PairingAccess, DropinTools, Verify, Finalize}

// Status is how one step stands. Running and Failed are both unfinished: a
// crash leaves a record running, and either state resumes at that step.
type Status string

const (
	Pending Status = "pending"
	Running Status = "running"
	Done    Status = "done"
	Skipped Status = "skipped"
	Failed  Status = "failed"
	// Blocked is "stopped here until something outside this run happens". It is
	// deliberately not Skipped: a skipped step has nothing to do, and a blocked
	// one has something to do that it cannot do yet. Only the person at S3 can
	// unblock P3, and a run that recorded it as skipped would report a machine
	// as provisioned when the SDK service was never installed
	// (swarm-8jdb).
	Blocked Status = "blocked"
)

// Record is one step, as the journal holds it.
type Record struct {
	Step       Step   `json:"step"`
	Status     Status `json:"status"`
	Detail     string `json:"detail,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// Journal is the whole record of a provisioning run.
type Journal struct {
	Version  int      `json:"version"`
	Records  []Record `json:"records"`
	Complete bool     `json:"complete"`
}

const journalVersion = 1

// NewJournal is a journal with every step pending, in order.
func NewJournal() Journal {
	records := make([]Record, 0, len(Steps))
	for _, step := range Steps {
		records = append(records, Record{Step: step, Status: Pending})
	}
	return Journal{Version: journalVersion, Records: records}
}

func (j Journal) index(step Step) int {
	for i := range j.Records {
		if j.Records[i].Step == step {
			return i
		}
	}
	return -1
}

// record returns one step's record, for callers that need what was written
// rather than only whether it finished.
func (j Journal) record(step Step) (Record, bool, error) {
	if i := j.index(step); i >= 0 {
		return j.Records[i], true, nil
	}
	return Record{}, false, nil
}

// Status is how step stands, and Pending when the journal does not know it.
func (j Journal) Status(step Step) Status {
	if i := j.index(step); i >= 0 {
		return j.Records[i].Status
	}
	return Pending
}

func (j *Journal) set(step Step, status Status, now time.Time, detail string) {
	i := j.index(step)
	if i < 0 {
		j.Records = append(j.Records, Record{Step: step})
		i = len(j.Records) - 1
	}
	rec := &j.Records[i]
	rec.Status = status
	rec.Detail = detail
	stamp := now.UTC().Format(time.RFC3339)
	if rec.StartedAt == "" {
		rec.StartedAt = stamp
	}
	if status == Done || status == Skipped || status == Failed || status == Blocked {
		rec.FinishedAt = stamp
	}
}

// Begin marks step as running, so a crash inside it resumes at the same step.
func (j *Journal) Begin(step Step, now time.Time, detail string) {
	j.set(step, Running, now, detail)
}

// Finish marks step done. Detail is words, never a raw error string.
func (j *Journal) Finish(step Step, now time.Time, detail string) {
	j.set(step, Done, now, detail)
}

// Skip marks step skipped: it had nothing to do on this machine.
func (j *Journal) Skip(step Step, now time.Time, detail string) {
	j.set(step, Skipped, now, detail)
}

// Block marks step waiting on something outside this run.
//
// The detail says what, in words a person can act on ("waiting for the SDK
// token"), because the next launch reads this record and decides from it.
func (j *Journal) Block(step Step, now time.Time, detail string) {
	j.set(step, Blocked, now, detail)
}

// Fail marks step failed, which leaves it as the step to resume at.
func (j *Journal) Fail(step Step, now time.Time, detail string) {
	j.set(step, Failed, now, detail)
}

// Reopen returns a finished step to Pending, so the next run repeats it.
//
// A step's record says what was true when it last ran, and one of them can stop
// being true on a machine that has not changed its journal: the pairing file's
// ownership is reset by an SDK reinstall, so "P5b pairing access" can be done
// on a machine where the condition it established is gone (swarm-okq9). The
// caller asks the cheap question first; this is how the answer turns back into
// work.
//
// A step that is already pending, running, failed or blocked is left alone: it
// already has work to do, and reopening it would rewrite the reason it stopped.
// A journal that cannot be read is not repaired here - the runner reads it next
// and reports its own typed failure, so this never becomes a second, different
// story about the same file.
func Reopen(stateRoot string, step Step) (bool, error) {
	journal, err := Load(stateRoot)
	if err != nil {
		return false, err
	}
	switch journal.Status(step) {
	case Done, Skipped:
	default:
		return false, nil
	}
	i := journal.index(step)
	if i < 0 {
		return false, nil
	}
	journal.Records[i] = Record{Step: step, Status: Pending}
	if err := Save(stateRoot, journal); err != nil {
		return false, err
	}
	return true, nil
}

// Next is the first step that is not done and not skipped, and false when
// every step is finished.
func (j Journal) Next() (Step, bool) {
	for _, step := range Steps {
		switch j.Status(step) {
		case Done, Skipped:
			continue
		default:
			return step, true
		}
	}
	return "", false
}

// Progress is how many steps are finished, and how many there are.
func (j Journal) Progress() (done, total int) {
	for _, step := range Steps {
		switch j.Status(step) {
		case Done, Skipped:
			done++
		}
	}
	return done, len(Steps)
}

// Path is the journal inside a state root.
func Path(stateRoot string) string { return filepath.Join(stateRoot, JournalName) }

// Load reads the journal, or returns a fresh one when there is no file yet.
//
// A file that exists but is not a journal is an error, never a fresh one:
// treating damage as first run is how a resumed install forgets what it did.
// The error names which fact it is - newer, older, or damaged - and all of them
// still match ErrCorrupt.
// Load reads the record at a state root, and its whole answer is one of these:
//
//	root has no file          -> a fresh journal of seven pending steps, no error.
//	                             The first run is not a fault, and a stack of
//	                             pending steps is what "not started" looks like.
//	file exists, cannot read  -> a fresh journal AND a typed failure (ErrCorrupt).
//	                             The caller shows the failure; the fresh journal
//	                             only keeps the value usable.
//	bytes are not a journal   -> a fresh journal AND ErrJournalDamaged.
//	version this build lacks  -> a fresh journal AND ErrJournalVersion.
//
// There is deliberately NO answer that is "zero records and no error" (swarm-9e5v).
// Every journal this build writes has one record per step, so a file that parses and
// lists none did not come from this build: it is damage, and it is reported as damage
// so the screen offers the archive rather than a sentence about a fault nobody can
// act on. That rule is enforced in decode, which is why Load can say it here.
func Load(stateRoot string) (Journal, error) {
	raw, err := os.ReadFile(Path(stateRoot))
	if errors.Is(err, os.ErrNotExist) {
		return NewJournal(), nil
	}
	if err != nil {
		return NewJournal(), fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	journal, err := decode(raw)
	if err != nil {
		return NewJournal(), err
	}
	return journal, nil
}

func decode(raw []byte) (Journal, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return NewJournal(), damagedError(err.Error())
	}
	var journal Journal
	if err := json.Unmarshal(top["version"], &journal.Version); err != nil {
		return NewJournal(), damagedError("it names no version")
	}
	if err := json.Unmarshal(top["complete"], &journal.Complete); err != nil && top["complete"] != nil {
		return NewJournal(), damagedError("its complete flag is not true or false")
	}
	if err := json.Unmarshal(top["records"], &journal.Records); err != nil {
		return NewJournal(), damagedError("it lists no records")
	}
	// The version is decided BEFORE any record is examined: a newer journal is
	// expected to hold steps and statuses this build has never heard of, and
	// reporting it as damage would tell a person to throw away a good record.
	if journal.Version != journalVersion {
		return NewJournal(), versionError(journal.Version)
	}
	known := map[Step]bool{}
	for _, step := range Steps {
		known[step] = true
	}
	seen := map[Step]bool{}
	for _, rec := range journal.Records {
		if !known[rec.Step] {
			return NewJournal(), damagedError(fmt.Sprintf("it names a step this build does not know: %q", rec.Step))
		}
		if seen[rec.Step] {
			return NewJournal(), damagedError(fmt.Sprintf("it names the step %q twice", rec.Step))
		}
		seen[rec.Step] = true
		switch rec.Status {
		case Pending, Running, Done, Skipped, Failed, Blocked:
		default:
			return NewJournal(), damagedError(fmt.Sprintf("it gives a status this build does not know: %q", rec.Status))
		}
	}
	if len(journal.Records) == 0 {
		// A journal this build wrote has one record per step, so an empty list is a
		// file nothing here produced: damage, not a first run (swarm-9e5v). Without
		// this, the load returns a journal with no phases and no error, which is a
		// state no screen can decide honestly.
		return NewJournal(), damagedError("it lists no records")
	}
	return journal, nil
}

// Save writes the journal atomically: a temp file in the same directory, then
// rename. The temp file is 0600 and removed on any failure.
func Save(stateRoot string, journal Journal) error {
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		return fmt.Errorf("cannot create %s: %w", stateRoot, err)
	}
	tmp, err := os.CreateTemp(stateRoot, ".provision-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(journal); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, Path(stateRoot))
}

// ArchiveJournal moves the journal aside so the next launch starts from nothing,
// KEEPING the record: the file is renamed to a timestamped .reset sibling and
// never unlinked (swarm-ca6x). The install record is the evidence of what was
// done on this machine, and a person pressing "start the install over" should
// still be able to read what it said.
//
// The archived name is unique and an existing archive is never overwritten: two
// resets on one machine must leave two records, not one. A machine with no
// journal is not an error - there is nothing to set aside - so the result names
// no file and the caller does not have to special-case it.
func ArchiveJournal(stateRoot string) (string, error) {
	src := Path(stateRoot)
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	for attempt := 0; attempt < 1000; attempt++ {
		name := JournalName + "." + stamp
		if attempt > 0 {
			name += fmt.Sprintf("-%d", attempt)
		}
		dst := filepath.Join(stateRoot, name+".reset")
		if _, err := os.Lstat(dst); err == nil {
			continue // never overwrite an earlier record
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err := os.Rename(src, dst); err != nil {
			// The journal vanished between the stat and the rename: somebody else
			// already set it aside, which is the outcome we wanted anyway.
			if errors.Is(err, os.ErrNotExist) {
				return "", nil
			}
			return "", err
		}
		return dst, nil
	}
	return "", fmt.Errorf("provision: no free name to archive the journal under in %s", stateRoot)
}
