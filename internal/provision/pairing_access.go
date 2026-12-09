package provision

// Making the pairing state readable by the user who runs the app (swarm-okq9).
//
// The deterministic history read opens the Muse SDK service's pairing file to
// start an unregistered direct-Link session. That file is device state the SDK
// installer creates root-owned, and on `vici` the directory above it is 0700
// root:root - so a user-run muse-core cannot even resolve the path, the history
// read degrades to the live buffer, and a relaunch shows no earlier messages.
//
// Tom's decision (2026-12-09, swarm-okq9 comment): make the pairing readable by
// the user who runs the app, as PRODUCT BEHAVIOUR rather than a one-off chmod.
// So this file is the whole of it: what a launch can observe without
// privileges, the least repair that makes the known path openable, the exact
// command the elevated child runs, and a post-check that PROVES the repair by
// opening the file again - an exit code is not evidence.
//
// Three rules hold throughout:
//
//   - the FILE never becomes group- or world-readable, and never wider than
//     0600; its ownership moves to the account that runs the app;
//   - the DIRECTORY is never chowned to the user and never made listable: the
//     least widening that lets a known name be resolved is the other-execute
//     bit, measured 2026-12-09 (0700, 0710 and 0750 all fail; 0701 and 0711
//     both work, so 0701 is the least);
//   - a machine that is already correct is a no-op that says so and spawns
//     nothing, so a healthy launch never asks for a password.
//
// Nothing here reads the pairing's CONTENTS. The file is a device token, and
// the only things this code learns about it are whether open() succeeded and
// what the metadata says.

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	// PairingStateDir is the Muse SDK service's state directory. It is the
	// SDK's own default (`musegadget/config.py`: DEFAULT_STATE_DIR), which is
	// what a core spawned with the app's allowlisted environment resolves - the
	// app never passes MUSEGADGET_STATE_DIR, so the two sides cannot disagree
	// about which file the core will read.
	PairingStateDir = "/var/lib/musegadget"
	// PairingFile is the pairing state inside it (config.py: PAIRING_FILE).
	PairingFile = PairingStateDir + "/pairing.json"
	// PairingDirMode is the mode the repair gives the state directory when the
	// user cannot traverse it: owner rwx, group nothing, other execute only.
	PairingDirMode os.FileMode = 0o701
	// PairingFileMode is the mode the repair gives the pairing file: readable
	// and writable by its owner, and by nobody else.
	PairingFileMode os.FileMode = 0o600
)

// PairingAccessFacts is what a launch can observe about the pairing, with no
// privileges and no gadget.
//
// Opens is the fact that matters: it is the same open() the core performs, so
// it cannot be satisfied by a stat that only proves a name exists.
type PairingAccessFacts struct {
	// Path is the file that was asked about, and Dir is its directory.
	Path string
	Dir  string
	// DirExists is true when the directory was found.
	DirExists bool
	// DirMode is the directory's permission bits.
	DirMode os.FileMode
	// DirTraversableForUser reports the other-execute bit: the one that lets a
	// user who is neither the directory's owner nor in its group resolve a
	// known name inside it.
	DirTraversableForUser bool
	// Found is true when the file was found by stat.
	Found bool
	// Unknown is true when the directory hid the answer: the stat was refused,
	// so "no pairing yet" and "a pairing we cannot see" are indistinguishable
	// from here. The repair resolves this rather than guessing.
	Unknown bool
	// Opens is true when this process opened the file for reading.
	Opens bool
	// FileMode and OwnerUID are the file's metadata when Found is true.
	FileMode os.FileMode
	OwnerUID int
	// Err is the stat error, kept for the log and never shown as a sentence.
	Err error
}

// ReadPairingAccess observes the pairing file. It never returns an error and
// never reads the file's contents: a missing file, a refused open and a wrong
// owner are all facts in the returned struct.
func ReadPairingAccess(path string) PairingAccessFacts {
	if path == "" {
		path = PairingFile
	}
	access := PairingAccessFacts{Path: path, Dir: filepath.Dir(path)}
	if info, err := os.Stat(access.Dir); err == nil && info.IsDir() {
		access.DirExists = true
		access.DirMode = info.Mode().Perm()
		access.DirTraversableForUser = access.DirMode&0o001 != 0
	}

	info, err := os.Stat(path)
	switch {
	case err == nil:
		access.Found = true
		access.FileMode = info.Mode().Perm()
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			access.OwnerUID = int(stat.Uid)
		}
	case os.IsNotExist(err):
		// No pairing yet. Not a fault and not an unknown: nothing to do.
	case os.IsPermission(err):
		access.Unknown = true
		access.Err = err
	default:
		access.Err = err
	}

	// The open is attempted whatever the stat said, because it is the only
	// evidence that the core's own read will succeed: a file that stats cleanly
	// can still refuse to open.
	if handle, err := os.Open(path); err == nil {
		access.Opens = true
		handle.Close()
	}
	return access
}

// PairingFix is what the repair has to change, decided from the facts.
type PairingFix struct {
	// Dir is true when the directory's other-execute bit is missing.
	Dir bool
	// File is true when the file needs its ownership and mode set.
	File bool
	// Guarded is true when the file's presence is not knowable yet (the
	// directory hid it), so the elevated child must check before it touches the
	// file. It is what keeps an unpaired machine from being asked to chown a
	// file that is not there.
	Guarded bool
}

// Any reports whether the fix has work in it.
func (f PairingFix) Any() bool { return f.Dir || f.File }

// NeedsRepair decides what has to change, from the observed facts alone.
//
// It is deliberately a method on the facts rather than a second trip to the
// filesystem, so a test can describe a root-owned file, an untraversable
// directory or a regressed mode without being root.
func (a PairingAccessFacts) NeedsRepair(uid int) PairingFix {
	fix := PairingFix{}
	if !a.DirTraversableForUser {
		fix.Dir = true
	}
	switch {
	case a.Unknown:
		// The directory hid the file. Fix the directory, and let the elevated
		// child decide about the file once it can see it.
		fix.File = true
		fix.Guarded = true
	case a.Found:
		// Owner-only for the account that runs the app: owned by it, readable
		// by it, and granting nothing to group or other. A narrower 0400 is
		// accepted - it is not a regression, and prompting over it would be
		// noise - but the repair always writes the canonical 0600.
		if a.OwnerUID != uid || a.FileMode&0o400 == 0 || a.FileMode&0o077 != 0 {
			fix.File = true
		}
	}
	return fix
}

// AccessStatus is how one ensure attempt ended.
type AccessStatus int

const (
	// AccessNoPairing: there is nothing on this machine to make readable.
	AccessNoPairing AccessStatus = iota
	// AccessHealthy: it was already readable; nothing ran.
	AccessHealthy
	// AccessRepaired: the repair ran and the post-check proved the result.
	AccessRepaired
	// AccessDeclined: the privilege dialog was dismissed (or there is no
	// agent). Nothing was changed.
	AccessDeclined
	// AccessUnavailable: this machine has no way to ask for permission, so the
	// repair is a command the person runs.
	AccessUnavailable
	// AccessFailed: the repair ran and the result is not what was asked, or it
	// could not run at all.
	AccessFailed
)

// AccessOutcome is the whole answer: what was true, what ran, and the one
// sentence a person reads.
type AccessOutcome struct {
	Status AccessStatus
	Path   string
	// Sentence is the line to show. It names the commands when a repair ran and
	// the repair that is still available when one did not.
	Sentence string
	// Ran is the command the elevated child was asked to execute, as argv,
	// empty when no child was spawned. It is evidence for a test and a log,
	// never shown to anyone.
	Ran [][]string
	// Why is for the log only: a refusal, an exec error, the facts the decision
	// was made from.
	Why string
}

// Degraded reports whether this outcome leaves history replay unavailable for
// the account that runs the app.
func (o AccessOutcome) Degraded() bool {
	switch o.Status {
	case AccessDeclined, AccessUnavailable, AccessFailed:
		return true
	}
	return false
}

// AccessOptions is everything the ensure needs, so a test supplies the machine
// instead of pretending to be one.
type AccessOptions struct {
	// Path is the pairing file. Empty means PairingFile.
	Path string
	// Account is the user who runs the app. Empty means Operator().
	Account string
	// Prefix is the escalation command, e.g. ["pkexec"]. It may never be the
	// real one inside a test process (guardEscalation).
	Prefix []string
	// Exec runs the elevated child. Nil means OSExec.
	Exec Exec
	// Available reports whether this machine can ask for permission at all.
	// Nil means PkexecAvailable.
	Available func() bool
}

// EnsurePairingReadable makes the pairing readable by the account that runs the
// app, or explains why it did not.
//
// The order is the product's: observe, decide, ask once, prove. A machine that
// is already correct returns AccessHealthy with no child spawned at all, which
// is what makes a healthy launch password-free.
func EnsurePairingReadable(ctx context.Context, opts AccessOptions) AccessOutcome {
	path := opts.Path
	if path == "" {
		path = PairingFile
	}
	access := ReadPairingAccess(path)
	outcome := AccessOutcome{Path: path}

	if !access.DirExists {
		outcome.Status = AccessNoPairing
		outcome.Sentence = "The Muse SDK is not installed on this machine yet, so there is no pairing to make readable."
		outcome.Why = "no state directory at " + access.Dir
		return outcome
	}

	account := opts.Account
	if account == "" {
		account = Operator()
	}
	uid, group, identifyErr := identify(account)

	// The directory hid the answer and there is no other-execute bit: the repair
	// is the only way to learn whether a pairing is there. Everything else is
	// decided from what the stat said.
	fix := access.NeedsRepair(uid)
	if !fix.Any() {
		if !access.Found {
			outcome.Status = AccessNoPairing
			outcome.Sentence = "There is no Muse pairing on this machine yet, so there is nothing to make readable."
			outcome.Why = "the state directory is traversable and holds no pairing.json"
			return outcome
		}
		outcome.Status = AccessHealthy
		outcome.Sentence = "The Muse pairing is already readable by " + account + "; nothing had to change."
		return outcome
	}

	if identifyErr != nil {
		outcome.Status = AccessFailed
		outcome.Sentence = "Earlier messages will not be replayed: Muse cannot tell which user runs the app, so it cannot " +
			"make the pairing readable. Run Muse as your own desktop user and relaunch."
		outcome.Why = identifyErr.Error()
		return outcome
	}

	plan, err := newPairingRepair(path, account, group, fix)
	if err != nil {
		outcome.Status = AccessFailed
		outcome.Sentence = "Earlier messages will not be replayed: " + err.Error() +
			". Run this once: " + RepairCommandLine(path, account, group, fix)
		outcome.Why = err.Error()
		return outcome
	}

	available := opts.Available
	if available == nil {
		available = PkexecAvailable
	}
	if !available() {
		outcome.Status = AccessUnavailable
		outcome.Sentence = "Earlier messages will not be replayed: making the pairing readable by " + account +
			" needs administrator permission, and this machine has no privilege dialog. Run this once: " +
			RepairCommandLine(path, account, group, fix)
		outcome.Why = "no escalation tool on this machine"
		return outcome
	}

	if err := guardEscalation(opts.Prefix); err != nil {
		// A test process that named the real escalation gets the refusal, and
		// no child is created. The sentence is for the screen; the refusal is
		// for whoever wrote the caller.
		outcome.Status = AccessFailed
		outcome.Sentence = "Earlier messages will not be replayed: the permission change could not be asked for."
		outcome.Why = err.Error()
		return outcome
	}

	execer := opts.Exec
	if execer == nil {
		execer = OSExec{}
	}
	argv := append(append([]string{}, opts.Prefix...), plan.argv()...)
	outcome.Ran = plan.commands()
	code, runErr := execer.Run(ctx, argv, map[string]string{})
	switch {
	case runErr != nil:
		outcome.Status = AccessFailed
		outcome.Sentence = "Earlier messages will not be replayed: the permission change could not be started. " +
			"Run this once: " + RepairCommandLine(path, account, group, fix)
		outcome.Why = runErr.Error()
		return outcome
	case code == ExitNotAuthorized || code == ExitNoAgent:
		outcome.Status = AccessDeclined
		outcome.Sentence = "Earlier messages will not be replayed: the change that makes the Muse pairing readable by " +
			account + " was declined. Relaunch Muse and approve it to restore history in old chats."
		outcome.Why = fmt.Sprintf("the privilege dialog exited %d", code)
		return outcome
	case code != 0:
		// The exit code stays in the log, not on the screen: the screen's
		// sentence names the repair that is still available.
		outcome.Status = AccessFailed
		outcome.Sentence = "Earlier messages will not be replayed: changing the pairing's permissions failed. " +
			"Run this once: " + RepairCommandLine(path, account, group, fix)
		outcome.Why = fmt.Sprintf("the elevated child exited %d", code)
		return outcome
	}

	// PROVE IT. A child that exits 0 is a claim; the open is the evidence. The
	// post-check is the same observation the core's own read performs, made
	// after the child is gone.
	after := ReadPairingAccess(path)
	switch {
	case after.Opens && after.Found && after.OwnerUID == uid && after.FileMode&0o077 == 0:
		outcome.Status = AccessRepaired
		outcome.Sentence = "Made the Muse pairing readable by " + account + ": " + plan.Sentence()
		return outcome
	case !after.Found && !after.Unknown && after.DirTraversableForUser:
		// The directory was the whole repair and there is no pairing behind it
		// yet. Say that, rather than claiming a file was fixed.
		outcome.Status = AccessRepaired
		outcome.Sentence = "Made the Muse SDK's state directory traversable by " + account +
			" so the pairing can be read; there is no pairing on this machine yet."
		outcome.Why = "post-check found no pairing.json"
		return outcome
	}
	outcome.Status = AccessFailed
	outcome.Sentence = "Earlier messages will not be replayed: the permission change reported success, but " + account +
		" still cannot read the Muse pairing. Run this once: " + RepairCommandLine(path, account, group, fix)
	outcome.Why = fmt.Sprintf("post-check: dir=%#o traversable=%v found=%v unknown=%v opens=%v owner=%d mode=%#o",
		after.DirMode, after.DirTraversableForUser, after.Found, after.Unknown, after.Opens, after.OwnerUID, after.FileMode)
	return outcome
}

// RepairCommandLine is the copyable form of the same repair, for a machine with
// no privilege dialog. It is the fallback the existing elevation plan uses, and
// it never contains anything but commands, paths and a user name.
func RepairCommandLine(path, account, group string, fix PairingFix) string {
	dir := "sudo chmod " + dirModeString() + " " + filepath.Dir(path)
	file := "sudo chown " + chownTarget(account, group) + " " + path +
		" && sudo chmod " + modeString(PairingFileMode) + " " + path
	switch {
	case fix.Dir && fix.File:
		if fix.Guarded {
			// The file may not be there yet, so the copyable line must not fail
			// on the first command of a three-command chain.
			file = "[ -e " + path + " ] && " + file
		}
		return dir + " && " + file
	case fix.Dir:
		return dir
	case fix.File:
		return file
	}
	return "nothing - the pairing is already readable"
}

// pairingRepair is the exact elevated command: the commands, the argv and the
// sentence that names them.
type pairingRepair struct {
	path    string
	account string
	group   string
	fix     PairingFix
	dirCmds [][]string
	fileCmd [][]string
}

func newPairingRepair(path, account, group string, fix PairingFix) (pairingRepair, error) {
	if err := validAccount(account); err != nil {
		return pairingRepair{}, err
	}
	plan := pairingRepair{path: path, account: account, group: group, fix: fix}
	if fix.Dir {
		chmod, err := systemBin("chmod")
		if err != nil {
			return pairingRepair{}, err
		}
		plan.dirCmds = [][]string{{chmod, dirModeString(), filepath.Dir(path)}}
	}
	if fix.File {
		chown, err := systemBin("chown")
		if err != nil {
			return pairingRepair{}, err
		}
		chmod, err := systemBin("chmod")
		if err != nil {
			return pairingRepair{}, err
		}
		plan.fileCmd = [][]string{
			{chown, chownTarget(account, group), path},
			{chmod, modeString(PairingFileMode), path},
		}
	}
	return plan, nil
}

// commands is the command list, for the journal and for a test.
func (p pairingRepair) commands() [][]string {
	out := make([][]string, 0, len(p.dirCmds)+len(p.fileCmd))
	for _, cmd := range append(append([][]string{}, p.dirCmds...), p.fileCmd...) {
		out = append(out, append([]string{}, cmd...))
	}
	return out
}

// argv is what the escalated child is asked to run: one shell that executes the
// exact commands above, and nothing else.
//
// One child, not one per command, because each spawn is a separate privilege
// prompt: three commands through three dialogs is a worse product than one
// dialog that says what it will do. The shell and the utilities are absolute
// paths, so no directory the user can write decides which binary runs as root.
func (p pairingRepair) argv() []string {
	shell, err := systemBin("sh")
	if err != nil {
		// Unreachable on a Linux machine with /bin/sh; newPairingRepair has
		// already resolved chmod and chown, so a build with neither fails there
		// with its own sentence rather than here.
		shell = "/bin/sh"
	}
	return []string{shell, "-c", p.script()}
}

// script is the shell text: `set -e`, then the commands, each word
// single-quoted so nothing in a path or a name can become syntax. When the
// file's presence is not knowable yet, the file commands are guarded - that is
// what keeps an unpaired machine from being asked to chown a file that is not
// there.
func (p pairingRepair) script() string {
	stmts := []string{"set -e"}
	for _, cmd := range p.dirCmds {
		stmts = append(stmts, quoteCommand(cmd))
	}
	if len(p.fileCmd) > 0 {
		if p.fix.Guarded {
			quoted := make([]string, 0, len(p.fileCmd))
			for _, cmd := range p.fileCmd {
				quoted = append(quoted, quoteCommand(cmd))
			}
			stmts = append(stmts, "if [ -e "+shellQuote(p.path)+" ]; then "+strings.Join(quoted, "; ")+"; fi")
		} else {
			for _, cmd := range p.fileCmd {
				stmts = append(stmts, quoteCommand(cmd))
			}
		}
	}
	return strings.Join(stmts, "; ")
}

// Sentence names every command, in the order the child runs them and without
// quoting: it is prose for a person, not the argv.
func (p pairingRepair) Sentence() string {
	lines := make([]string, 0, len(p.dirCmds)+len(p.fileCmd))
	for _, cmd := range append(append([][]string{}, p.dirCmds...), p.fileCmd...) {
		// The binary by name, its arguments as given: "chmod 701 <dir>", which
		// is what a person would recognise and what the journal should hold.
		lines = append(lines, strings.Join(append([]string{filepath.Base(cmd[0])}, cmd[1:]...), " "))
	}
	if p.fix.Guarded {
		return strings.Join(lines, ", ") + " (the change is skipped when no pairing exists yet)"
	}
	return strings.Join(lines, ", ")
}

// validAccount refuses a user name that is not a plain account name. The words
// are shell-quoted, so this is not the guard against injection; it is the guard
// against a name that chown would read as something else entirely.
func validAccount(name string) error {
	if name == "" {
		return fmt.Errorf("this process cannot tell which user runs the app")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return fmt.Errorf("the account name %q is not a plain user name", name)
		}
	}
	return nil
}

// identify resolves the account to its uid and primary group, the two things a
// chown needs. An unresolvable account is not a crash: the caller refuses the
// repair with a sentence, because a chown to a name nobody can resolve would
// fail inside the elevated child where nobody is watching.
func identify(account string) (int, string, error) {
	if err := validAccount(account); err != nil {
		return -1, "", err
	}
	entry, err := user.Lookup(account)
	if err != nil {
		return -1, "", fmt.Errorf("the account %q cannot be resolved on this machine", account)
	}
	uid, err := strconv.Atoi(entry.Uid)
	if err != nil {
		return -1, "", fmt.Errorf("the account %q has no numeric uid", account)
	}
	group := ""
	if gid, gidErr := strconv.Atoi(entry.Gid); gidErr == nil {
		if g, gErr := user.LookupGroupId(strconv.Itoa(gid)); gErr == nil {
			group = g.Name
		}
	}
	return uid, group, nil
}

// chownTarget is what chown is given: the user, and its primary group when that
// resolves. An unresolvable group leaves the user alone rather than guessing a
// same-named group.
func chownTarget(account, group string) string {
	if group == "" {
		return account
	}
	return account + ":" + group
}

// systemBin resolves a coreutils program to a fixed absolute path.
//
// It deliberately does not consult PATH: this argv is executed as root, and a
// PATH lookup would let a directory the user can write choose which binary runs
// with those privileges.
func systemBin(name string) (string, error) {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s is not installed at a standard path", name)
}

func modeString(mode os.FileMode) string { return fmt.Sprintf("%03o", mode.Perm()) }
func dirModeString() string              { return modeString(PairingDirMode) }

// quoteCommand renders one command as shell words.
func quoteCommand(cmd []string) string {
	words := make([]string, 0, len(cmd))
	for _, word := range cmd {
		words = append(words, shellQuote(word))
	}
	return strings.Join(words, " ")
}

// shellQuote makes one word safe inside a /bin/sh script. Single quotes are the
// only quoting that means anything literal to sh, and the closing-quote dance
// is the standard way to carry a single quote inside them.
func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// -- the launch and the journaled step -------------------------------------

// pairingPath is the file this launch checks: the SDK's default, or the test's
// own directory.
func (e Environment) pairingPath() string {
	if e.PairingPath != "" {
		return e.PairingPath
	}
	return PairingFile
}

// pairingAccount is the user the repair makes the pairing readable by: the
// account the app runs as, resolved the way install.sh's choose_account() would
// resolve it (SUDO_USER, then PKEXEC_UID, then this process's own account).
func (e Environment) pairingAccount() string {
	if e.Account != "" {
		return e.Account
	}
	return Operator()
}

// pairingAccessNeeded reports whether the pairing-access step's work is needed
// on this machine right now. It observes; it changes nothing and it asks for
// nothing - no elevation, no file mode, no child.
//
// It exists because a journal record can stop being true without the journal
// changing: an SDK reinstall recreates /var/lib/musegadget root-owned, so the
// step that made the pairing readable reads "done" on a machine where the
// condition it established is gone (swarm-okq9).
func (e Environment) pairingAccessNeeded() bool {
	access := ReadPairingAccess(e.pairingPath())
	if !access.DirExists {
		// No SDK here: there is nothing to make readable, and reopening the step
		// on every launch of an uninstalled machine would be journal churn.
		return false
	}
	uid, _, err := identify(e.pairingAccount())
	if err != nil {
		// An unresolvable account is reported by the step itself, with its own
		// sentence; the launch's cheap question must not guess a repair it
		// cannot describe.
		return false
	}
	return access.NeedsRepair(uid).Any()
}

// ensurePairing is P5b: make the pairing readable by the user who runs the app.
//
// It is the journaled form of EnsurePairingReadable: skipped when there is
// nothing to do (no pairing, or already correct - and no elevation in either
// case), noted when it repaired or when history replay is left degraded. It is
// never a failure, because a declined password must not stop Muse from starting:
// the app runs, and the sentence says what is missing from the transcript.
func (e Environment) ensurePairing(ctx context.Context, report Report, outcome *AccessOutcome) error {
	if e.Mock {
		// A mock run must not touch the system (provisioning.md 4.1): no
		// elevation, no chmod, nothing.
		return fmt.Errorf("%w: a mock run does not change system permissions", ErrSkipped)
	}
	prefix, err := e.escalationPrefix()
	if err != nil {
		// The guard refused before any child existed (swarm-l47d.11). The
		// refusal names the binary and the way out, so it is its own sentence.
		return err
	}
	report(0, 0, "Making the Muse pairing readable")
	result := EnsurePairingReadable(ctx, AccessOptions{
		Path:      e.pairingPath(),
		Account:   e.pairingAccount(),
		Prefix:    prefix,
		Exec:      e.InstallerExec,
		Available: e.pkexecAvailable,
	})
	if outcome != nil {
		*outcome = result
	}
	switch result.Status {
	case AccessHealthy, AccessNoPairing:
		return fmt.Errorf("%w: %s", ErrSkipped, result.Sentence)
	}
	return fmt.Errorf("%w: %s", ErrNoted, result.Sentence)
}
