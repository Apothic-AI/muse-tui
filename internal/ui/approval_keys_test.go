package ui

// The approval path keeps the property swarm-erj.52 must not lose: the card
// answers exactly once, only an explicit yes sends anything, and Esc cancels
// without a request. These are the keys, not the pixels: a card that owns the
// interrupt is the defect swarm-erj.64 fixed, and ctrl+c is handled by Update
// before any card sees a key.

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// pendingWriteModel is a sized shell with a /write waiting for confirmation.
func pendingWriteModel(t *testing.T, answer string) (Model, *int, *[]string) {
	t.Helper()
	path := writeTemp(t, "confirm.txt", []byte("original\n"))
	plan, err := planWrite([]string{path, "replacement"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}
	calls := 0
	methods := []string{}
	m := convModel(t, false)
	m.send = func(method string, params map[string]any) (map[string]any, error) {
		calls++
		methods = append(methods, method)
		return map[string]any{
			"ok": true,
			"payload": map[string]any{
				"path": path, "size": float64(len("replacement")),
				"sha256": digest("replacement"), "complete": true,
			},
		}, nil
	}
	m.pendingWrite = &plan
	m.input.SetValue(answer)
	return m, &calls, &methods
}

// Only an explicit yes writes. Anything else - including a bare "y" - cancels
// without a request, which is the behaviour the confirmation existed for.
func TestApprovalAcceptsOnlyAnExplicitYes(t *testing.T) {
	for _, answer := range []string{"yes", "YES", "/yes"} {
		m, calls, methods := pendingWriteModel(t, answer)
		_, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
		if cmd == nil {
			t.Fatalf("%q: no command", answer)
		}
		msg := cmd()
		if _, ok := msg.(errMsg); ok {
			t.Fatalf("%q: the write failed: %#v", answer, msg)
		}
		if *calls != 1 {
			t.Fatalf("%q: sent %d requests, want 1", answer, *calls)
		}
		if len(*methods) != 1 || !strings.Contains((*methods)[0], "file_write") {
			t.Fatalf("%q: sent %v, want one file_write", answer, *methods)
		}
	}
	for _, answer := range []string{"", "y", "n", "no", "maybe", "ok"} {
		m, calls, _ := pendingWriteModel(t, answer)
		_, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
		if cmd == nil {
			t.Fatalf("%q: no command", answer)
		}
		msg := cmd()
		res, ok := msg.(extResultMsg)
		if !ok {
			t.Fatalf("%q: want a cancellation, got %#v", answer, msg)
		}
		if !res.warn || !strings.Contains(res.title+" "+res.body, "cancelled") {
			t.Fatalf("%q: cancellation = %q / %q", answer, res.title, res.body)
		}
		if !strings.Contains(res.body, "not modified") {
			t.Fatalf("%q: cancellation does not say the file was left alone: %q", answer, res.body)
		}
		if *calls != 0 {
			t.Fatalf("%q: a declined overwrite sent %d requests", answer, *calls)
		}
	}
}

// Esc cancels the pending overwrite and sends nothing, whatever has been typed.
func TestApprovalEscCancelsWithoutARequest(t *testing.T) {
	m, calls, _ := pendingWriteModel(t, "yes please")
	m2, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m2.pendingWrite != nil {
		t.Fatal("esc left the approval pending")
	}
	if cmd == nil {
		t.Fatal("esc produced no cancellation command")
	}
	if msg, ok := cmd().(extResultMsg); !ok || !strings.Contains(msg.body, "not modified") {
		t.Fatalf("esc did not report that the file was left alone: %#v", msg)
	}
	if *calls != 0 {
		t.Fatalf("esc sent %d requests, want none", *calls)
	}
}

// The plan the card shows names the file and the bytes that would be replaced,
// so a person can answer it without opening anything.
func TestApprovalQuestionNamesWhatWouldBeReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.md")
	plan, err := planWrite([]string{path, "new"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}
	_ = plan
	question := overwriteQuestion(writePlan{path: path, size: 17, exists: true})
	for _, want := range []string{path, "17 B", "yes"} {
		if !strings.Contains(question, want) {
			t.Fatalf("confirmation %q is missing %q", question, want)
		}
	}
}
