package provision

// The failure catalogue (provisioning.md 4.3), one entry per class.
//
// A failure here is words and an action, never an error value. The point of the
// catalogue is that the sentence is fixed and tested, so a stack trace, a bare
// exit code or a raw os error cannot reach the screen through an accident: the
// only way to be shown is to be matched to a class and given that class's line.
//
// Action wiring is an interface (Remedies) rather than a closure table because
// the mechanisms differ in ownership: retry and repair are this half, polkit is
// swarm-erj.48, the service socket is another. The catalogue states the action;
// the host supplies the hand. A kind with no case in Apply is a test failure.

import (
	"errors"
	"fmt"
	"strings"
)

// Class is one way provisioning stops.
type Class int

const (
	// NoNetwork: DNS or connect failed during P2/P3.
	NoNetwork Class = iota
	// PrivilegeDeclined: polkit said not authorized, or the dialog was dismissed.
	PrivilegeDeclined
	// NoSpace: ENOSPC while extracting.
	NoSpace
	// ChecksumMismatch: the downloaded artifact does not hash to its manifest.
	ChecksumMismatch
	// HalfExtracted: current dangles, or its manifest does not parse.
	HalfExtracted
	// ServiceWontStart: the unit failed right after install.
	ServiceWontStart
	// BluetoothUnavailable: no controller, or BlueZ absent.
	BluetoothUnavailable
	// TokenRejected: the pasted token is not a Muse SDK token.
	TokenRejected
	// TrustStoreRefused: the installer exited 78 on CA certificates.
	TrustStoreRefused
	// JournalUnusable: the install record on disk cannot be used. It is a class of
	// its own because the remedy acts on the record, not on the machine's setup.
	JournalUnusable
	// classCount bounds the table; keep it last.
	classCount
)

// Kind is what an action does. The UI renders Label; the runner calls Apply.
//
// Two kinds look alike and are deliberately different: DownloadAgain is the
// whole repair for "the download is damaged" - delete that one cache entry,
// then fetch it again (provisioning.md 4.3 row 4) - while DeleteCacheEntry is
// the first half on its own, offered when the state table names the deletion
// and a following [retry] finishes the job (section 5, corrupt cache). The
// hand that implements them owns "then re-fetch"; the catalogue only promises
// that the deletion happens, in both cases.
type Kind int

const (
	Retry Kind = iota
	AskAgain
	DownloadAgain
	Repair
	ShowLog
	Quit
	ReopenPaste
	DeleteStateCopy
	StartService
	ContinueInMock
	Reinstall
	DeleteCacheEntry
	FlipToPrevious
	// ResetJournal archives the install record so the next run starts from
	// nothing while the record itself survives (swarm-ca6x). It is deliberately
	// NOT DeleteCacheEntry: that one removes a download cache entry, and offering
	// it as "start the install over" on a damaged journal would leave the record
	// in place and the person pressing a button that did nothing (rule 10).
	ResetJournal
	kindCount
)

// Remedy is one offered action: the words on the key, and what it does.
type Remedy struct {
	Label string
	Kind  Kind
}

// KindLabel is the ONE set of words for an action, so a call site cannot type a
// label that disagrees with the kind (rule 10: a remedy's label and its kind are
// two facts, and only one of them was tested). A screen chooses a KIND and takes
// the words from here.
//
// Where a class gives class-specific advice on the same action ("free space"
// rather than "retry"), that advice belongs in the class's SENTENCE - the action
// itself keeps its own name, because the button performs the action whatever the
// class had to say about it.
func KindLabel(kind Kind) string {
	switch kind {
	case Retry:
		return "retry"
	case AskAgain:
		return "ask again"
	case DownloadAgain:
		return "download again"
	case Repair:
		return "repair"
	case ShowLog:
		return "show log"
	case Quit:
		return "quit"
	case ReopenPaste:
		return "paste again"
	case DeleteStateCopy:
		return "delete it"
	case StartService:
		return "start it"
	case ContinueInMock:
		return "continue in mock"
	case Reinstall:
		return "reinstall"
	case DeleteCacheEntry:
		return "delete the download"
	case FlipToPrevious:
		return "repair"
	case ResetJournal:
		// The words a person sees for archiving the record, and they say what
		// happens: the install starts over, and the old record is kept.
		return "start the install over"
	}
	return ""
}

// unreadableJournal is the fact with no action: the file exists and could not be
// read, so it is neither a version fact nor damage. One predicate, because two
// copies of this test is how the entry points below would come to disagree.
func unreadableJournal(err error) bool {
	var mismatch *VersionMismatch
	return errors.Is(err, ErrCorrupt) && !errors.Is(err, ErrJournalDamaged) && !errors.As(err, &mismatch)
}

// JournalFailureForAt is JournalFailureFor for a screen that knows the state root, so
// the record's location arrives as data instead of the screen constructing it. The
// path lands in File, NEVER in the sentence: a path inside prose wraps with it, and
// at 60 columns that produced two half-paths pointing at neither (measured by wizard,
// swarm-x1n2). The catalogue owns the fact; the screen draws the row.
func JournalFailureForAt(err error, stateRoot string) (Failure, bool) {
	failure, ok := JournalFailureFor(err)
	if !ok || strings.TrimSpace(stateRoot) == "" || !unreadableJournal(err) {
		return failure, ok
	}
	failure.File = Path(stateRoot)
	return failure, true
}

// RemedyFor is the action with its canonical label. ok is false for a kind this
// build does not know, which is an error a caller must not paper over.
func RemedyFor(kind Kind) (Remedy, bool) {
	label := KindLabel(kind)
	if label == "" {
		return Remedy{}, false
	}
	return Remedy{Label: label, Kind: kind}, true
}

// Failure is a class, its one sentence, and the actions offered with it.
type Failure struct {
	Class    Class
	Sentence string
	Remedies []Remedy
	// File is a path the SENTENCE deliberately does not contain. A path inside a
	// sentence wraps with the prose and breaks across rows at 60 columns - two
	// half-paths pointing at neither - while a path in its own field can be drawn
	// as one row and middle-clipped. The catalogue owns the fact; the screen owns
	// the layout (swarm-x1n2, measured by wizard).
	File string
}

// FailureFor is the catalogue: the one sentence for class, and its actions.
//
// detail is interpolated only where the table says so (the service journal's
// first line); every other sentence is fixed, so a test can assert it exactly.
func FailureFor(class Class, detail string) Failure {
	switch class {
	case NoNetwork:
		return failure(class, "Can't reach the internet to finish setup.",
			Remedy{"retry", Retry})
	case PrivilegeDeclined:
		return failure(class, "Setup needs administrator permission to install the Muse SDK.",
			Remedy{"ask again", AskAgain})
	case NoSpace:
		need, free := spaceFigures(detail)
		return failure(class, fmt.Sprintf("Not enough free disk space: %s needed, %s free.", need, free),
			Remedy{"free space", Retry})
	case TrustStoreRefused:
		return failure(class, "Setup refused to continue because this machine's CA certificates are not trusted.",
			Remedy{"show the installer line", ShowLog},
			Remedy{"quit", Quit})
	case ChecksumMismatch:
		return failure(class, "The downloaded copy of muse-core is damaged.",
			Remedy{"download again", DownloadAgain})
	case HalfExtracted:
		return failure(class, "The app's copy of muse-core is incomplete.",
			Remedy{"repair", Repair})
	case ServiceWontStart:
		return failure(class, serviceSentence(detail),
			Remedy{"show log", ShowLog},
			Remedy{"retry", Retry})
	case BluetoothUnavailable:
		return failure(class, "This machine has no Bluetooth adapter, so it can't connect to a Muse.",
			Remedy{"quit", Quit},
			Remedy{"use mock mode", ContinueInMock})
	case TokenRejected:
		return failure(class, "That token isn't a Muse SDK token (it should start with mgst_ and be 48 characters).",
			Remedy{"paste again", ReopenPaste})
	case JournalUnusable:
		// The detail is the reason in words (journalFailureFor builds it); with no
		// detail the sentence stays true without naming a cause.
		sentence := "This machine's install record can't be used, so this screen can't say what was done."
		if why := strings.TrimSpace(detail); why != "" {
			sentence = "This machine's install record can't be used: " + why + "."
		}
		return Failure{Class: JournalUnusable, Sentence: sentence}
	}
	return Failure{Class: class, Sentence: "Setup stopped unexpectedly.",
		Remedies: []Remedy{{"quit", Quit}}}
}

func failure(class Class, sentence string, remedies ...Remedy) Failure {
	return Failure{Class: class, Sentence: sentence, Remedies: remedies}
}

// JournalFailureFor turns a record this build cannot use into the sentence its
// remedy needs (swarm-h8tp split, wired by swarm-ca6x). The catalogue owns the
// words AND the action, so a screen chooses nothing here but how to draw it: the
// label in each remedy is KindLabel's, by construction rather than by typing
// (rule 10).
//
// The four facts are separate because the safe recovery differs:
//   - a NEWER record than this build reads: update the app. Nothing here clears
//     it - clearing a newer record can discard a working install's history - so
//     the action is to leave rather than to repair.
//   - an OLDER record: starting over is safe, and archiving keeps the evidence.
//   - damage: neither version fact; the bytes are not a journal. Archive it and
//     start over, which is what "start the install over" means.
//   - unreadable: the bytes were never seen, so nothing is archived and nothing
//     is deleted. The action shows the log, which is all this half can do.
func JournalFailureFor(err error) (Failure, bool) {
	var mismatch *VersionMismatch
	if errors.As(err, &mismatch) {
		// The fact is its own sentence, then the instruction: "), or start the
		// install over" had nothing to be the alternative of, because the
		// parenthetical is not a clause a person can choose between (wizard read
		// it back verbatim). Grammar is not something a containment test can see.
		sentence := fmt.Sprintf("This machine's install record was written by an older Muse (record version %d, this build reads %d). Start the install over; starting over keeps the record.", mismatch.Found, mismatch.Want)
		if mismatch.Newer {
			// "Install the newer Muse", not "update the app": this build has no
			// update path, and naming a mechanism the app does not have is the
			// same defect as a remedy whose label disagrees with its kind. Both
			// options are the person's to take outside the app or through it, and
			// the second one is offered as a button because the sentence names it.
			sentence = fmt.Sprintf("This machine's install record was written by a newer Muse (record version %d, this build reads %d). Install the newer Muse, or start the install over; starting over keeps the record.", mismatch.Found, mismatch.Want)
		}
		// ResetJournal in both directions, and never automatically: starting over
		// ARCHIVES the record rather than clearing it, so a newer record's history
		// survives even when a person deliberately chooses to start over.
		return Failure{Class: JournalUnusable, Sentence: sentence,
			Remedies: []Remedy{mustRemedy(ResetJournal)}}, true
	}
	if errors.Is(err, ErrJournalDamaged) {
		return Failure{Class: JournalUnusable,
			Sentence: "This machine's install record is damaged, so this screen can't say what was done. Start the install over; doing so keeps the damaged record.",
			Remedies: []Remedy{mustRemedy(ResetJournal)},
		}, true
	}
	if unreadableJournal(err) {
		// No action: the bytes were never seen, so there is nothing to archive,
		// reset or delete, and no button this build can honestly offer. The
		// screen names the path (provision.Path) because a path is a fact, not a
		// sentence it has to write.
		return Failure{Class: JournalUnusable,
			Sentence: "This machine's install record couldn't be read, so this screen can't say what was done. Its contents were never seen.",
		}, true
	}
	return Failure{}, false
}

func mustRemedy(kind Kind) Remedy {
	r, ok := RemedyFor(kind)
	if !ok {
		panic("provision: remedy kind " + fmt.Sprint(int(kind)) + " has no words")
	}
	return r
}

// serviceSentence quotes the unit journal's first line, or says it had none.
func serviceSentence(detail string) string {
	line := strings.TrimSpace(strings.SplitN(detail, "\n", 2)[0])
	if line == "" {
		return "The Muse service didn't start, and its journal was empty."
	}
	return "The Muse service didn't start: " + line
}

// spaceFigures turns two byte counts into the human-size words the sentence uses.
// An absent or unreadable figure keeps the sentence true: "<unknown>" is not "0 MB".
func spaceFigures(detail string) (need, free string) {
	need, free, ok := strings.Cut(detail, "|")
	if ok && strings.TrimSpace(need) != "" && strings.TrimSpace(free) != "" {
		return strings.TrimSpace(need), strings.TrimSpace(free)
	}
	return "200 MB", "unknown"
}

// Errors the runner classifies into a class. Wrapping one of these is how a step
// says what kind of stop it was without inventing its own words.
var (
	ErrNoNetwork     = errors.New("provision: no network")
	ErrNoSpace       = errors.New("provision: no space")
	ErrChecksum      = errors.New("provision: checksum mismatch")
	ErrHalfExtracted = errors.New("provision: half-extracted artifact")
	ErrService       = errors.New("provision: service did not start")
	ErrNoBluetooth   = errors.New("provision: no bluetooth adapter")
	ErrToken         = errors.New("provision: token rejected")
	ErrTrustStore    = errors.New("provision: trust store refused")
	ErrPrivilege     = errors.New("provision: privilege declined")
)

// sentinels in class order, for DetailOf. The wrapped error is always a sentinel
// followed by ": " and the class-specific fact, so the fact is recoverable.
var sentinels = []error{
	ErrNoNetwork, ErrPrivilege, ErrNoSpace, ErrChecksum, ErrHalfExtracted,
	ErrService, ErrNoBluetooth, ErrToken, ErrTrustStore,
}

// DetailOf is the class-specific fact an error carries, e.g. the free space or
// the unit journal line, and "" when it carries none. FailureFor quotes it; it is
// never shown raw.
func DetailOf(err error) string {
	for _, sentinel := range sentinels {
		if !errors.Is(err, sentinel) {
			continue
		}
		prefix := sentinel.Error() + ": "
		if rest, ok := strings.CutPrefix(err.Error(), prefix); ok {
			return rest
		}
		return ""
	}
	return ""
}

// Classify maps an error to a class, and reports false when it does not name one.
//
// The false case is deliberate: an unclassified error must not be dressed as a
// known one, because every known sentence tells the person something specific
// and a wrong sentence sends them to the wrong repair.
func Classify(err error) (Class, bool) {
	switch {
	case err == nil:
		return 0, false
	case errors.Is(err, ErrNoNetwork):
		return NoNetwork, true
	case errors.Is(err, ErrNoSpace):
		return NoSpace, true
	case errors.Is(err, ErrChecksum):
		return ChecksumMismatch, true
	case errors.Is(err, ErrHalfExtracted):
		return HalfExtracted, true
	case errors.Is(err, ErrService):
		return ServiceWontStart, true
	case errors.Is(err, ErrNoBluetooth):
		return BluetoothUnavailable, true
	case errors.Is(err, ErrToken):
		return TokenRejected, true
	case errors.Is(err, ErrTrustStore):
		return TrustStoreRefused, true
	case errors.Is(err, ErrPrivilege):
		return PrivilegeDeclined, true
	}
	return 0, false
}

// Remedies is the hand that performs an action. The privileged mechanisms live
// behind it (polkit in swarm-erj.48), so the catalogue can state an action this
// half does not own without pretending to perform it.
type Remedies interface {
	Retry(ctx Context) error
	AskAgain(ctx Context) error
	DownloadAgain(ctx Context) error
	Repair(ctx Context) error
	ShowLog(ctx Context) error
	Quit() error
	ReopenPaste() error
	DeleteStateCopy() error
	StartService(ctx Context) error
	ContinueInMock() error
	Reinstall(ctx Context) error
	DeleteCacheEntry(ctx Context) error
	FlipToPrevious(ctx Context) error
	ResetJournal() error
}

// Context is what a remedy may need: the journal to amend, the step it was
// reached at, and the host's own hooks. It is an interface so the tests can pass
// a recorder and no real polkit, socket or Bluetooth is touched.
type Context interface {
	Journal() *Journal
	Step() Step
	Save() error
}

// Apply performs the action. Every Kind has a case: an unhandled kind is where a
// "wired" claim would quietly become a no-op, so it is an error, not a return.
func Apply(kind Kind, hand Remedies, ctx Context) error {
	switch kind {
	case Retry:
		return hand.Retry(ctx)
	case AskAgain:
		return hand.AskAgain(ctx)
	case DownloadAgain:
		return hand.DownloadAgain(ctx)
	case Repair:
		return hand.Repair(ctx)
	case ShowLog:
		return hand.ShowLog(ctx)
	case Quit:
		return hand.Quit()
	case ReopenPaste:
		return hand.ReopenPaste()
	case DeleteStateCopy:
		return hand.DeleteStateCopy()
	case StartService:
		return hand.StartService(ctx)
	case ContinueInMock:
		return hand.ContinueInMock()
	case Reinstall:
		return hand.Reinstall(ctx)
	case DeleteCacheEntry:
		return hand.DeleteCacheEntry(ctx)
	case FlipToPrevious:
		return hand.FlipToPrevious(ctx)
	case ResetJournal:
		return hand.ResetJournal()
	}
	return fmt.Errorf("provision: action %d is not wired", int(kind))
}

// Validate holds the catalogue to the doc: every class has a sentence and at
// least one action, and every action is one Apply knows.
func Validate() error {
	for class := Class(0); class < classCount; class++ {
		f := FailureFor(class, "")
		if strings.TrimSpace(f.Sentence) == "" {
			return fmt.Errorf("provision: class %d has no sentence", int(class))
		}
		// JournalUnusable is the one class that may offer NO action: when the
		// record cannot be read there is nothing this build can honestly do to
		// it, and inventing a button would be the defect rule 10 exists for.
		// Every other class stops a run the person can move, so it must say how.
		if len(f.Remedies) == 0 && class != JournalUnusable {
			return fmt.Errorf("provision: class %d has no action", int(class))
		}
		for _, r := range f.Remedies {
			if r.Kind < 0 || r.Kind >= kindCount {
				return fmt.Errorf("provision: class %d action %q has kind %d", int(class), r.Label, int(r.Kind))
			}
			if strings.TrimSpace(r.Label) == "" {
				return fmt.Errorf("provision: class %d has an action with no label", int(class))
			}
		}
	}
	return nil
}
