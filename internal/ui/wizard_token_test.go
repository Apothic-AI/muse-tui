package ui

// S3's guarantees (docs/design/wizard.md S3, provisioning.md section 7;
// swarm-erj.59). The token is the only secret the app handles, so each of these
// tests asserts an absence: from the screen, from the model, from the state
// directory, from argv, and from the child's environment - and one presence, in
// the reply typed at the installer's own terminal prompt, which is the single
// place it is allowed to be (install.sh reads --sdk-token or /dev/tty, and
// nothing else; swarm-l47d.6).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// fakeToken is a well-shaped token for tests: it is not a credential, and every
// character of it is "A" or the final character, so a leak is easy to grep for.
func fakeToken() string {
	return wizard.TokenPrefix + strings.Repeat("A", wizard.TokenBodyLen) + "A"
}

// otherToken differs in the final character, so fingerprints differ.
func otherToken() string {
	return wizard.TokenPrefix + strings.Repeat("A", wizard.TokenBodyLen) + "E"
}

// tokenModel is a model with S3 open and a temp state root.
func tokenModel(t *testing.T, transport string) Model {
	t.Helper()
	m := launchModel(t, transport, false)
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Token)
	return m
}

// pasteToken feeds a whole token to the field the way a terminal paste arrives.
func pasteToken(t *testing.T, m Model, token string) Model {
	t.Helper()
	next, _ := press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(token), Paste: true})
	return next
}

// tokenMaterial reports whether text carries any run of the token long enough to
// be useful to someone reading a file or a screen.
func tokenMaterial(text, token string) bool {
	for i := 0; i+8 <= len(token); i++ {
		if strings.Contains(text, token[i:i+8]) {
			return true
		}
	}
	return false
}

// recordingExec is provision's Exec, recording exactly what the child would see.
type recordingExec struct {
	argv    []string
	env     map[string]string
	answers []provision.Answer
	code    int
}

func (r *recordingExec) Run(_ context.Context, argv []string, env map[string]string) (int, error) {
	r.argv = append([]string{}, argv...)
	r.env = env
	return r.code, nil
}

// RunInteractive is where the token is allowed to be: the reply the app types at
// install.sh's own prompt. install.sh reads the token from --sdk-token (argv) or
// /dev/tty and nothing else, so the environment carries no copy (swarm-l47d.6).
func (r *recordingExec) RunInteractive(_ context.Context, argv []string, answers []provision.Answer) (provision.InteractiveResult, error) {
	r.argv = append([]string{}, argv...)
	r.env = map[string]string{}
	r.answers = append([]provision.Answer{}, answers...)
	result := provision.InteractiveResult{Code: r.code}
	for _, answer := range answers {
		result.Answered = append(result.Answered, answer.Prompt)
	}
	return result, nil
}

// The handoff types the token at the privileged child's own terminal prompt and
// puts it nowhere else: not argv, not the environment, not the screen, not the
// model, not wizard.json, not os.Args.
func TestTokenReachesOnlyTheChildTerminal(t *testing.T) {
	token := fakeToken()
	m := tokenModel(t, "real")
	delivered := 0
	var handed provision.Secret
	m.SetTokenSink(func(s provision.Secret) error {
		delivered++
		handed = s
		return nil
	})
	m = pasteToken(t, m, token)
	if m.input.Value() != "" {
		t.Fatalf("the paste reached the composer: %q", m.input.Value())
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	if delivered != 1 {
		t.Fatalf("the sink was called %d times, want 1", delivered)
	}
	if handed.Raw() != token {
		t.Fatal("the sink did not receive the pasted token")
	}
	if handed.DisplayForm() == token || strings.Contains(fmt.Sprintf("%v %s %q %x", handed, handed, handed, handed), token) {
		t.Fatal("a formatting verb printed the token")
	}

	// What the privileged step does with it: .48's mechanics, unchanged.
	dir := t.TempDir()
	script := filepath.Join(dir, "install.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("#!/bin/sh\nexit 0\n"))
	exec := &recordingExec{}
	err := provision.SDKInstaller{
		Path: script, SHA256: hex.EncodeToString(digest[:]), Exec: exec,
	}.RunInstaller(context.Background(), provision.Privilege{Prefix: []string{"pkexec"}, Token: handed})
	if err != nil {
		t.Fatalf("the privileged step refused: %v", err)
	}
	typedAtPrompt := false
	for _, answer := range exec.answers {
		if answer.Reply.Raw() == token {
			typedAtPrompt = true
		}
	}
	if !typedAtPrompt {
		t.Fatalf("the token was not typed at the installer's prompt: %+v", exec.answers)
	}
	for key, value := range exec.env {
		if strings.Contains(value, token) {
			t.Fatalf("the token is in the child's environment under %s", key)
		}
	}
	for _, arg := range exec.argv {
		if strings.Contains(arg, token) || tokenMaterial(arg, token) {
			t.Fatalf("argv carried token material: %q", arg)
		}
	}

	// Absent from the screen, the model, the state directory and os.Args.
	if tokenMaterial(plain(m.View()), token) {
		t.Fatalf("the rendered view carries token material:\n%s", plain(m.View()))
	}
	if tokenMaterial(fmt.Sprintf("%v", m), token) || tokenMaterial(fmt.Sprintf("%+v", m), token) {
		t.Fatal("the model carries token material in a formatting verb")
	}
	if tokenMaterial(strings.Join(os.Args, " "), token) {
		t.Fatal("os.Args carries token material")
	}
	raw, err := os.ReadFile(filepath.Join(m.stateDir, wizard.FileName))
	if err != nil {
		t.Fatalf("the token step wrote no progress file: %v", err)
	}
	if tokenMaterial(string(raw), token) || strings.Contains(string(raw), wizard.TokenPrefix) {
		t.Fatalf("wizard.json carries token material:\n%s", raw)
	}
	if !strings.Contains(string(raw), wizard.TokenFingerprint(token)) {
		t.Fatalf("wizard.json does not record the fingerprint:\n%s", raw)
	}
	// The step advanced, and the draft is gone.
	if m.wizard == nil || m.wizard.step != wizard.Pairing {
		t.Fatalf("the wizard is at %v, want pairing", m.wizard)
	}
	if m.tokenTyped != 0 || !m.tokenDraft.IsZero() {
		t.Fatal("the draft survived the handoff")
	}
}

// The whole S3 flow writes no file containing token material: the privileged
// step's own 0600 file is the single copy, and the app never makes one.
func TestTokenFlowWritesNoTokenFile(t *testing.T) {
	token := fakeToken()
	m := tokenModel(t, "real")
	m.SetTokenSink(func(provision.Secret) error { return nil })
	m = pasteToken(t, m, token)
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	var files []string
	err := filepath.WalkDir(m.stateDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("the flow wrote nothing at all, so this test proves nothing")
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		if tokenMaterial(string(raw), token) {
			t.Fatalf("%s carries token material", path)
		}
	}
}

// Keys typed while S3 is open belong to the field, never to the composer: a
// credential in the transcript is the failure this screen exists to prevent.
func TestTokenKeysDoNotReachTheComposer(t *testing.T) {
	m := tokenModel(t, "real")
	m = pasteToken(t, m, "hello")
	if got := m.input.Value(); got != "" {
		t.Fatalf("the composer took the paste: %q", got)
	}
	if m.tokenTyped != 5 {
		t.Fatalf("the field took %d characters, want 5", m.tokenTyped)
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.tokenTyped != 4 {
		t.Fatalf("backspace left %d characters", m.tokenTyped)
	}
}

// Esc drops the draft: a value that was never handed on must not outlive the
// screen that held it.
func TestTokenEscDropsTheDraft(t *testing.T) {
	m := tokenModel(t, "real")
	m = pasteToken(t, m, fakeToken())
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if !m.tokenDraft.IsZero() || m.tokenTyped != 0 {
		t.Fatal("esc left the draft in the model")
	}
	// S3's predecessor is S2, provisioning. The gate is not a step to back into.
	if m.wizard == nil || m.wizard.step != wizard.Provision {
		t.Fatalf("esc went to %v, want S2", m.wizard.step)
	}
}

// A refused handoff records nothing and keeps nothing: the person is told, and
// the step stays where it was.
func TestTokenHandoffFailureSavesNothing(t *testing.T) {
	token := fakeToken()
	m := tokenModel(t, "real")
	m.SetTokenSink(func(provision.Secret) error {
		return fmt.Errorf("the privilege dialog did not grant permission")
	})
	m = pasteToken(t, m, token)
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.wizard == nil || m.wizard.step != wizard.Token {
		t.Fatalf("a refused handoff advanced to %v", m.wizard.step)
	}
	if !m.tokenDraft.IsZero() {
		t.Fatal("a refused handoff kept the draft")
	}
	if _, err := os.Stat(filepath.Join(m.stateDir, wizard.FileName)); !os.IsNotExist(err) {
		t.Fatalf("a refused handoff wrote progress: %v", err)
	}
	body := squash(plain(strings.Join(m.wizardFrame(wizard.Token), "\n")))
	if !strings.Contains(body, "privilege dialog did not grant permission") {
		t.Fatalf("the refusal is not on screen:\n%s", body)
	}
	if tokenMaterial(body, token) {
		t.Fatal("the refusal painted token material")
	}
}

// A bad paste is rejected before any handoff, and says which paste it was.
func TestTokenBadPasteIsRejectedBeforeHandoff(t *testing.T) {
	cases := []struct {
		name  string
		paste string
		want  string
	}{
		{"cut off", fakeToken()[:46], "cut off"},
		{"extra characters", fakeToken() + "AA", "extra characters"},
		{"wrong prefix", "mgss_" + fakeToken()[5:], "not an SDK token"},
		{"wrong final character", fakeToken()[:47] + "B", "ends at the wrong character"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			m := tokenModel(t, "real")
			calls := 0
			m.SetTokenSink(func(provision.Secret) error { calls++; return nil })
			m = pasteToken(t, m, c.paste)
			m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
			if calls != 0 {
				t.Fatal("a bad paste reached the handoff")
			}
			body := squash(plain(strings.Join(m.wizardFrame(wizard.Token), "\n")))
			if !strings.Contains(body, c.want) {
				t.Fatalf("the sentence does not say %q:\n%s", c.want, body)
			}
		})
	}
}

// A recorded token resumes as a fingerprint: the app has no copy to re-read, so
// it neither asks again nor pretends it has one.
func TestTokenResumeShowsTheFingerprint(t *testing.T) {
	m := tokenModel(t, "real")
	m.SetTokenSink(func(provision.Secret) error { return nil })
	m = pasteToken(t, m, fakeToken())
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	// Reopen at the token step, the way a resume would.
	m.replaceWizard(wizard.Token)
	body := squash(plain(strings.Join(m.wizardFrame(wizard.Token), "\n")))
	if !strings.Contains(body, wizard.TokenFingerprint(fakeToken())) {
		t.Fatalf("a resumed token step does not show the fingerprint:\n%s", body)
	}
	if !strings.Contains(body, "r to replace") {
		t.Fatalf("a resumed token step offers no way to replace it:\n%s", body)
	}
	if strings.Contains(body, "nothing pasted yet") {
		t.Fatalf("a resumed token step looks empty:\n%s", body)
	}
}

// The field is the app's one door for a token: no environment read, no flag, no
// file drop. A source scan, because the guarantee is about what the code cannot
// do rather than what one test happens to call.
func TestTheTokenHasExactlyOneDoor(t *testing.T) {
	banned := []string{
		`flag.String("token"`, `flag.String("sdk-token"`,
		"os.Getenv(\"MUSEGADGET_SDK_TOKEN\")", "os.Getenv(\"MUSE_SDK_TOKEN\")",
		"sdk_token\")", // reading a token file: the app has none to read
	}
	roots := []string{".", "../wizard"}
	scanned := 0
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(root, e.Name()))
			if err != nil {
				t.Fatalf("reading %s: %v", e.Name(), err)
			}
			scanned++
			text := string(src)
			for _, pattern := range banned {
				if strings.Contains(text, pattern) {
					t.Errorf("%s: %q accepts a token from somewhere other than the field", e.Name(), pattern)
				}
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no source was scanned; the guard would pass on nothing")
	}
}

// S3's four screens, recorded at every tier.
func TestWizardTokenGoldens(t *testing.T) {
	token := fakeToken()
	fixtures := []struct {
		name  string
		saved string
		s     TokenScreen
	}{
		{"wizard_step3_empty", "", TokenScreen{}},
		{"wizard_step3_typed_masked", "", TokenScreen{Typed: wizard.TokenLen, Caret: true}},
		{"wizard_step3_bad_shape", "", TokenScreen{Typed: 46, Problem: wizard.TokenProblem{Reject: wizard.TokenShort, Length: 46}}},
		{"wizard_step3_ok_pending_pairing", "", TokenScreen{Typed: wizard.TokenLen, Saved: ""}},
	}
	_ = token
	fixtures[3].s = TokenScreen{Typed: 0, Saved: wizard.TokenFingerprint(fakeToken())}
	for _, tier := range allTiers {
		for _, f := range fixtures {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return WizardTokenFrame(t, g, mo, 80, f.s)
			})
		}
	}
	_ = otherToken
}
