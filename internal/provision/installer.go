package provision

// The installer half of the launch path: what exactly is "broken" and what the
// repair does.
//
// Split out from app.go so the launch logic stays testable against a fake, and
// so the one place that decides a version directory is intact is the installer
// package itself rather than a second opinion here.

import (
	"errors"
	"fmt"
	"os"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
)

// Installer is the real Repairer: it reads the managed layout under the data
// root and promotes previous over a broken current.
type Installer struct {
	Layout coreinstall.Layout
}

// NewInstaller is the Repairer for one data root.
func NewInstaller(dataRoot string) Installer {
	return Installer{Layout: coreinstall.NewLayout(dataRoot)}
}

// CurrentBroken reports a current that resolves to nothing, or one whose
// version directory does not verify. A machine with nothing installed is not
// broken: it has simply never been provisioned, and saying otherwise would
// offer a repair that cannot work.
func (i Installer) CurrentBroken() (bool, string) {
	current := i.Layout.Current()
	info, err := os.Lstat(current)
	if errors.Is(err, coreinstall.ErrNotInstalled) || errors.Is(err, os.ErrNotExist) {
		return false, ""
	}
	if err != nil {
		return true, "the current copy cannot be read"
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return true, "current is a file, not a link to a version"
	}
	resolution, err := i.Layout.CurrentResolution()
	if err != nil {
		return true, "current points at nothing"
	}
	if _, err := coreinstall.VerifyDir(resolution.Dir); err != nil {
		return true, "current's manifest does not verify"
	}
	return false, ""
}

// Repair promotes previous over broken current.
//
// Two shapes of broken, and they need different code because the installer's
// Rollback resolves current first and so cannot express the first:
//
//   - current points at a version that is gone. There is no "from" to resolve,
//     so this repoints current straight at previous after verifying it.
//   - current resolves but does not verify. coreinstall.Rollback owns that.
//
// Both verify previous before touching anything: a repair that promotes a
// broken previous has made the machine worse and said nothing.
func (i Installer) Repair() (string, string, error) {
	previous, err := i.Layout.PreviousResolution()
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrNoPrevious, err)
	}
	// Validate the backup BEFORE flipping anything. A rollback that promotes a
	// directory whose manifest disagrees with its own binary reports success and
	// leaves the app unable to start - the failure is then worse than no repair,
	// because the evidence of what happened has been replaced by a claim that it
	// worked (swarm-erj.47).
	info, err := coreinstall.VerifyDir(previous.Dir)
	if err != nil {
		return "", "", UnusablePrevious{ID: previous.ID, Why: "it does not answer --version with a core version"}
	}
	manifest, err := coreinstall.LoadManifest(previous.Dir)
	if err != nil {
		return "", "", UnusablePrevious{ID: previous.ID, Why: "its manifest is not a usable core manifest"}
	}
	if version := info.Version; version != manifest.Version {
		return "", "", UnusablePrevious{
			ID:  previous.ID,
			Why: fmt.Sprintf("it reports version %s but its manifest says %s", version, manifest.Version),
		}
	}

	from := ""
	if resolution, err := i.Layout.CurrentResolution(); err == nil {
		from = resolution.ID
		result, rollbackErr := coreinstall.Rollback(i.Layout)
		if rollbackErr != nil {
			return "", "", rollbackErr
		}
		return result.From, result.To, nil
	}

	if err := i.repointCurrent(previous.ID); err != nil {
		return "", "", err
	}
	return from, previous.ID, nil
}

// repointCurrent replaces the current link atomically: a temp link in the same
// directory, then rename over the old one, so a crash mid-repair leaves either
// the old link or the new one and never neither.
func (i Installer) repointCurrent(id string) error {
	current := i.Layout.Current()
	temp := current + ".repair"
	_ = os.Remove(temp)
	if err := os.Symlink(id, temp); err != nil {
		return err
	}
	if err := os.Rename(temp, current); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}

// ErrNoPrevious means there is no backup to go back to.
var ErrNoPrevious = errors.New("no previous core to go back to")

// UnusablePrevious is a backup that must not be promoted: it is present, but it
// is not a working core, and saying so is the whole point. The words are for a
// person; the identifier is there so the message can name what it refused.
type UnusablePrevious struct {
	ID  string
	Why string
}

func (e UnusablePrevious) Error() string {
	return fmt.Sprintf("the previous core (%s) is unusable: %s", e.ID, e.Why)
}

// NoInstaller is the Repairer for a run that owns no layout (tests, and any
// future embedded artifact): it never claims anything is broken.
type NoInstaller struct{}

func (NoInstaller) CurrentBroken() (bool, string)   { return false, "" }
func (NoInstaller) Repair() (string, string, error) { return "", "", nil }
