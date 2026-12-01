package ui

import (
	"strings"
	"testing"
)

// /info and /doctor dispatch to the musegadget CLI passthroughs with no params,
// and render their output as an exit status plus lines, never raw JSON.
func TestSlashInfoAndDoctorDispatchParamFree(t *testing.T) {
	cases := []struct {
		command string
		method  string
		stdout  string
	}{
		{"/info", deviceInfoMethod, "node_id: node-abc\npaired: yes\n"},
		{"/doctor", deviceDoctorMethod, "bluetooth: ok\nlink: ok\n"},
	}
	for _, tc := range cases {
		var (
			calls     int
			gotMethod string
			gotParams map[string]any
		)
		send := func(method string, params map[string]any) (map[string]any, error) {
			calls++
			gotMethod, gotParams = method, params
			return map[string]any{
				"ok": true, "method": tc.method, "error": nil,
				"exit_code": float64(0), "stdout": tc.stdout, "stderr": "",
			}, nil
		}

		msg := Model{send: send}.runSlash(tc.command)()
		res, ok := msg.(extResultMsg)
		if !ok {
			t.Fatalf("%s: want extResultMsg, got %T: %#v", tc.command, msg, msg)
		}
		if calls != 1 {
			t.Fatalf("%s: want exactly one call, got %d", tc.command, calls)
		}
		if gotMethod != tc.method {
			t.Fatalf("%s: method = %q, want %q", tc.command, gotMethod, tc.method)
		}
		if len(gotParams) != 0 {
			t.Fatalf("%s: these commands take no params, got %#v", tc.command, gotParams)
		}
		if res.failed {
			t.Fatalf("%s: an exit-0 reply must not be marked failed: %q", tc.command, res.body)
		}
		if !strings.Contains(res.body, "exit status 0") {
			t.Fatalf("%s: body must show the exit status, got %q", tc.command, res.body)
		}
		if !strings.Contains(res.body, strings.Split(tc.stdout, "\n")[0]) {
			t.Fatalf("%s: body must show the check lines, got %q", tc.command, res.body)
		}
		if strings.Contains(res.body, `"stdout"`) || strings.Contains(res.body, "{") {
			t.Fatalf("%s: body must not be raw JSON, got %q", tc.command, res.body)
		}
	}
}

// Output lines are rendered as lines; stderr is marked and a non-zero exit is
// visible on the first line.
func TestCLIRenderShowsStatusAndStderr(t *testing.T) {
	out := map[string]any{
		"ok": true, "exit_code": float64(2),
		"stdout": "checks: 3\nlink: ok\n",
		"stderr": "bluetooth service not running\n",
	}
	body, err := cliRender("doctor")(out)
	if err != nil {
		t.Fatalf("cliRender: %v", err)
	}
	for _, want := range []string{"doctor", "exit status 2", "  checks: 3", "  link: ok", "  ! bluetooth service not running"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %q is missing %q", body, want)
		}
	}
	if strings.Contains(body, "\n\n") {
		t.Fatalf("blank lines must not be emitted, got %q", body)
	}
}

// A reply without an exit code says so and never invents one.
func TestCLIRenderMissingExitCode(t *testing.T) {
	body, err := cliRender("info")(map[string]any{"ok": true, "stdout": "", "stderr": ""})
	if err != nil {
		t.Fatalf("cliRender: %v", err)
	}
	if !strings.Contains(body, "exit status unknown") {
		t.Fatalf("body must admit an unknown exit status, got %q", body)
	}
	if !strings.Contains(body, "(no output)") {
		t.Fatalf("empty output must be stated, got %q", body)
	}
}

// ok:false from the passthrough (e.g. musegadget is not installed) renders as a
// failure with the reason, not as an exit-0 success.
func TestSlashDoctorFailureIsFlagged(t *testing.T) {
	send := func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{
			"ok":    false,
			"error": "musegadget CLI not installed; install the Linux Device SDK",
		}, nil
	}

	msg := Model{send: send}.runSlash("/doctor")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if !res.failed {
		t.Fatal("an ok:false reply must render as a failure")
	}
	if !strings.Contains(res.body, "not installed") {
		t.Fatalf("failure must carry the reason, got %q", res.body)
	}
}
