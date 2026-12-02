package ui

import (
	"strings"
	"testing"
)

// Esc interrupts a prompt in flight and does nothing when idle; quitting is
// Ctrl+C's job.
func TestEscAction(t *testing.T) {
	cases := []struct {
		name    string
		working bool
		want    keyAction
	}{
		{"prompt in flight cancels", true, actionCancel},
		{"idle Esc is a no-op", false, actionNone},
	}
	for _, tc := range cases {
		if got := escAction(tc.working); got != tc.want {
			t.Errorf("%s: escAction(%t) = %v, want %v", tc.name, tc.working, got, tc.want)
		}
	}
}

// An extension reply carrying ok:false is flagged as a failure with its reason,
// so it can never render like a success.
func TestExtCmdFlagsOKFalse(t *testing.T) {
	send := func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{"ok": false, "error": "path must be absolute"}, nil
	}

	msg := extCmd(send, "x", nil, "file.read", jsonBody)()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if !res.failed {
		t.Fatal("a reply with ok:false must be marked failed")
	}
	// The reason is carried, but never on its own: a failure says what failed,
	// what to do and what was not changed (design-system 8.8).
	if !strings.Contains(res.body, "path must be absolute") {
		t.Fatalf("failure body %q dropped the reason", res.body)
	}
	if !strings.Contains(res.body, "nothing was changed") {
		t.Fatalf("failure body %q does not say what was not changed", res.body)
	}
	if res.body == "path must be absolute" {
		t.Fatalf("a failure body may not be the bare reason")
	}
}

// Replies with ok:true, or with no ok at all, keep the ordinary render path.
func TestExtCmdSuccessNotFailed(t *testing.T) {
	replies := []map[string]any{
		{"ok": true, "reply": "heard you"},
		{"hostname": "vici"},
	}
	for _, out := range replies {
		send := func(method string, params map[string]any) (map[string]any, error) {
			return out, nil
		}
		msg := extCmd(send, "x", nil, "health", jsonBody)()
		res, ok := msg.(extResultMsg)
		if !ok {
			t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
		}
		if res.failed {
			t.Fatalf("reply %v must not be marked failed", out)
		}
		if strings.TrimSpace(res.body) == "" {
			t.Fatalf("reply %v rendered an empty body", out)
		}
	}
}
