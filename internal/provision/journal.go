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
var ErrCorrupt = errors.New("provision: the provisioning journal is unreadable")

// Step names one phase of provisioning.
type Step string

const (
	Preflight    Step = "P1 preflight"
	CoreArtifact Step = "P2 core artifact"
	SDKService   Step = "P3 sdk service"
	SDKToken     Step = "P4 sdk token"
	Pairing      Step = "P5 pairing window"
	Verify       Step = "P6 verify"
	Finalize     Step = "P7 finalize"
)

// Steps is the order the provisioner runs them in, and the total a progress
// counter counts to.
var Steps = []Step{Preflight, CoreArtifact, SDKService, SDKToken, Pairing, Verify, Finalize}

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
// A file that exists but is not a journal is ErrCorrupt, never a fresh one:
// treating damage as first run is how a resumed install forgets what it did.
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
		return NewJournal(), fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	var journal Journal
	if err := json.Unmarshal(top["version"], &journal.Version); err != nil {
		return NewJournal(), fmt.Errorf("%w: no version", ErrCorrupt)
	}
	if err := json.Unmarshal(top["complete"], &journal.Complete); err != nil && top["complete"] != nil {
		return NewJournal(), fmt.Errorf("%w: bad complete", ErrCorrupt)
	}
	if err := json.Unmarshal(top["records"], &journal.Records); err != nil {
		return NewJournal(), fmt.Errorf("%w: no records", ErrCorrupt)
	}
	if journal.Version != journalVersion {
		return NewJournal(), fmt.Errorf("%w: version %d, want %d", ErrCorrupt, journal.Version, journalVersion)
	}
	known := map[Step]bool{}
	for _, step := range Steps {
		known[step] = true
	}
	seen := map[Step]bool{}
	for _, rec := range journal.Records {
		if !known[rec.Step] {
			return NewJournal(), fmt.Errorf("%w: unknown step %q", ErrCorrupt, rec.Step)
		}
		if seen[rec.Step] {
			return NewJournal(), fmt.Errorf("%w: duplicate step %q", ErrCorrupt, rec.Step)
		}
		seen[rec.Step] = true
		switch rec.Status {
		case Pending, Running, Done, Skipped, Failed, Blocked:
		default:
			return NewJournal(), fmt.Errorf("%w: unknown status %q", ErrCorrupt, rec.Status)
		}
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
