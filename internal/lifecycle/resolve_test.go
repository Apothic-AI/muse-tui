package lifecycle

// The reader half of the managed-core seam, tested at its own boundary: a
// candidate is a working core only when its own entry point answers --version
// with the contract line; every fault is one sentence naming the path; an
// explicit override never falls through; and the child is spawned with the
// allowlisted environment and the flags, never an inherited variable.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const sha = "9f2a1c33"

// artifact fabricates one installed core at root/core/<version>-<sha8> with a
// current symlink, an executable entry point and a manifest that agrees with it.
func artifact(t *testing.T, root, version string, proto int) string {
	t.Helper()
	dir := filepath.Join(root, "core", version+"-"+sha)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "bin", "muse-core")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then\n" +
		"  echo 'muse-core " + version + " protocol " + strconv.Itoa(proto) + "'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 0\n"
	if err := os.WriteFile(entry, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := "{\"version\":\"" + version + "\",\"artifact_sha256\":\"" + strings.Repeat("a", 64) +
		"\",\"core_protocol\":" + strconv.Itoa(proto) + ",\"sdk_commit\":\"deadbeef\"}"
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(root, "core", "current")
	_ = os.Remove(current)
	if err := os.Symlink(filepath.Base(dir), current); err != nil {
		t.Fatal(err)
	}
	return dir
}

func options(bundled, managed string) Options {
	return Options{
		ExeDir:           bundled,
		DataRoot:         managed,
		Home:             "/home/test",
		RequiredProtocol: 1,
	}
}

// A packaged core beside the binary wins over the managed install.
func TestResolvePrefersBundledOverManaged(t *testing.T) {
	bundled, managed := t.TempDir(), t.TempDir()
	want := artifact(t, bundled, "0.1.0", 1)
	artifact(t, managed, "0.2.0", 1)

	core, err := Resolve(options(bundled, managed))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if core.Source != SourceBundled {
		t.Fatalf("source = %v, want bundled", core.Source)
	}
	if core.Dir != want && core.Dir != filepath.Join(bundled, "core", "0.1.0-"+sha) {
		t.Fatalf("dir = %q, want the bundled versioned directory", core.Dir)
	}
	if core.Manifest.Version != "0.1.0" || core.Manifest.CoreProtocol != 1 {
		t.Fatalf("manifest = %#v", core.Manifest)
	}
	if !strings.Contains(core.VersionLine, "protocol 1") {
		t.Fatalf("version line = %q", core.VersionLine)
	}
}

// No bundled core falls through to the managed install.
func TestResolveFallsThroughToManaged(t *testing.T) {
	bundled, managed := t.TempDir(), t.TempDir()
	artifact(t, managed, "0.1.0", 1)

	core, err := Resolve(options(bundled, managed))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if core.Source != SourceManaged {
		t.Fatalf("source = %v, want managed", core.Source)
	}
}

// A missing core directory is not an error by itself; a launch with nothing
// installed says so, and names every path it tried.
func TestResolveWithNothingInstalledNamesEveryPath(t *testing.T) {
	bundled, managed := t.TempDir(), t.TempDir()
	_, err := Resolve(options(bundled, managed))
	if err == nil {
		t.Fatal("Resolve with no core returned no error")
	}
	for _, want := range []string{
		filepath.Join(bundled, "core", "current"),
		filepath.Join(managed, "core", "current"),
		"--core",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("sentence does not name %q: %v", want, err)
		}
	}
	if strings.Count(err.Error(), ";") != 1 {
		t.Errorf("expected one sentence per tier, got %v", err)
	}
}

// Each fault is one sentence, and it names the path it tried.
func TestResolveSentencesNameThePathAndTheCause(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(t *testing.T, root string)
		want   string
	}{
		{"dangling current", func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "core"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("0.0.1-deadbeef", filepath.Join(root, "core", "current")); err != nil {
				t.Fatal(err)
			}
		}, "dangling link"},
		{"manifest unreadable", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
				t.Fatal(err)
			}
		}, "manifest.json cannot be read"},
		{"manifest does not parse", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "manifest.json does not parse"},
		{"manifest has no protocol", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			body := "{\"version\":\"0.1.0\",\"artifact_sha256\":\"" + strings.Repeat("a", 64) + "\"}"
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "manifest.json has no core_protocol"},
		{"entry point is not executable", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			if err := os.Chmod(filepath.Join(dir, "bin", "muse-core"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "is missing or not executable"},
		{"handshake prints the wrong line", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			entry := filepath.Join(dir, "bin", "muse-core")
			if err := os.WriteFile(entry, []byte("#!/bin/sh\necho hello\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "not \"muse-core <version> protocol <int>\""},
		{"handshake exits non-zero", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			entry := filepath.Join(dir, "bin", "muse-core")
			if err := os.WriteFile(entry, []byte("#!/bin/sh\nexit 3\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "did not answer --version"},
		{"manifest and core disagree on version", func(t *testing.T, root string) {
			dir := artifact(t, root, "0.1.0", 1)
			body := "{\"version\":\"9.9.9\",\"core_protocol\":1}"
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "but its manifest says 9.9.9"},
		{"core protocol does not match", func(t *testing.T, root string) {
			artifact(t, root, "0.1.0", 2)
		}, "speaks protocol 2, this app needs 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			c.break_(t, root)
			_, err := Resolve(options(root, t.TempDir()))
			if err == nil {
				t.Fatalf("%s: Resolve returned no error", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%s: sentence = %q, want %q", c.name, err, c.want)
			}
			if !strings.Contains(err.Error(), filepath.Join(root, "core", "current")) &&
				!strings.Contains(err.Error(), "bin/muse-core") {
				t.Fatalf("%s: sentence does not name the path it tried: %q", c.name, err)
			}
		})
	}
}

// An explicit override never silently downgrades, even when a managed core is
// installed and the override is broken.
func TestOverrideNeverDowngrades(t *testing.T) {
	managed := t.TempDir()
	artifact(t, managed, "0.1.0", 1)

	_, err := Resolve(Options{
		Override: filepath.Join(t.TempDir(), "missing", "run.sh"),
		ExeDir:   t.TempDir(), DataRoot: managed, Home: "/home/test", RequiredProtocol: 1,
	})
	if err == nil {
		t.Fatal("a broken --core fell through to the managed install")
	}
	if !strings.Contains(err.Error(), "from --core") || !strings.Contains(err.Error(), "Remove the flag") {
		t.Fatalf("override sentence = %q", err)
	}
}

// An override that is a command with arguments keeps its arguments and is
// spawned with the flags after them.
func TestOverrideMayBeACommandWithArguments(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-core")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nif [ \"$2\" = \"--version\" ]; then echo 'muse-core 0.1.0 protocol 1'; fi\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	core, err := Resolve(Options{Override: script + " --flag", Home: "/home/test", RequiredProtocol: 1})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	argv := core.Argv(Spawn{Transport: "mock", StateDir: "/state/mock"})
	want := []string{script, "--flag", "--transport", "mock", "--state-dir", "/state/mock"}
	if strings.Join(argv, " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %q, want %q", argv, want)
	}
}

// The config file's [core] path is an override too, and a broken config is an
// error rather than a silently ignored line.
func TestConfigCorePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if got, err := ConfigCorePath(path); got != "" || err != nil {
		t.Fatalf("absent config = %q, %v; want empty, nil", got, err)
	}
	if err := os.WriteFile(path, []byte("[ui]\ntheme = \"dark\"\n[core]\npath = \"/opt/core/run.sh\" # dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ConfigCorePath(path)
	if err != nil || got != "/opt/core/run.sh" {
		t.Fatalf("[core] path = %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("[core]\npath = \"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfigCorePath(path); err == nil {
		t.Fatal("an empty [core] path was accepted")
	}
}

// -- a launcher that refuses says why, and that is what a person is shown --
// (swarm-7jr2: the launcher's sentence names both python versions and the fix;
// "exit status 78" names nothing anybody can act on)

const launcherSentence = "muse-core: this core was built for python 3.14 and this machine has python 3.13. [reinstall]: reinstall Muse, or install python 3.14."

func refusingArtifact(t *testing.T, root string) string {
	t.Helper()
	dir := artifact(t, root, "0.1.0", 1)
	entry := filepath.Join(dir, "bin", "muse-core")
	script := "#!/bin/sh\necho \"" + launcherSentence + "\" >&2\nexit 78\n"
	if err := os.WriteFile(entry, []byte(script), 0o700); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	return entry
}

func TestARefusingLauncherIsReportedInItsOwnWords(t *testing.T) {
	root := t.TempDir()
	refusingArtifact(t, root)

	_, err := Resolve(Options{ExeDir: root, DataRoot: filepath.Join(root, "data")})
	if err == nil {
		t.Fatal("a refusing tree resolved as a core")
	}
	message := err.Error()
	if !strings.Contains(message, "built for python 3.14") {
		t.Fatalf("the refusal sentence did not reach the person:\n%s", message)
	}
	// The exit code alone is what this bead is about: it must not be the whole
	// account, and it should not be dressed up as one.
	if strings.Contains(message, "(exit status 78)") {
		t.Fatalf("the refusal was collapsed into a bare exit code:\n%s", message)
	}
	if !strings.Contains(message, "reinstall") {
		t.Fatalf("the actionable half of the sentence was dropped:\n%s", message)
	}
}

func TestARefusingOverrideIsReportedInItsOwnWords(t *testing.T) {
	root := t.TempDir()
	entry := refusingArtifact(t, root)

	_, err := Resolve(Options{Override: entry})
	if err == nil {
		t.Fatal("a refusing --core resolved as a core")
	}
	if !strings.Contains(err.Error(), "built for python 3.14") {
		t.Fatalf("the refusal sentence did not reach the person:\n%s", err)
	}
	if !strings.Contains(err.Error(), "from --core") {
		t.Fatalf("the message does not say which tier refused:\n%s", err)
	}
}

func TestALauncherThatDiesSilentlyStillSaysWhatHappened(t *testing.T) {
	// No sentence to quote: fall back to the exit, but keep saying which check
	// failed, because "exit status 3" alone would leave a person nowhere.
	root := t.TempDir()
	dir := artifact(t, root, "0.1.0", 1)
	entry := filepath.Join(dir, "bin", "muse-core")
	if err := os.WriteFile(entry, []byte("#!/bin/sh\nexit 3\n"), 0o700); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	_, err := Resolve(Options{ExeDir: root, DataRoot: filepath.Join(root, "data")})
	if err == nil {
		t.Fatal("a silently dying tree resolved as a core")
	}
	if !strings.Contains(err.Error(), "did not answer --version") {
		t.Fatalf("a silent exit was not described as a failed check:\n%s", err)
	}
}
