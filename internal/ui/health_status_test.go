package ui

// The wiring, not the decoding: replies_test.go pins what each decoder says, and
// this pins that /health and /status reach those decoders at all. Without it a
// merge could keep the decoder and restore the envelope at the call site - which
// is exactly what happened when swarm-erj.33 and swarm-erj.54 both answered the
// same question and only one of them could survive.

import (
	"strings"
	"testing"
)

func TestSlashHealthAndStatusReachTheDecoder(t *testing.T) {
	cases := []struct {
		command string
		method  string
		want    string
	}{
		{"/health", deviceHealthMethod, "vici"},
		{"/status", linkStatusMethod, "mock"},
	}
	core := mockCore(t)
	for _, tc := range cases {
		var gotMethod string
		send := func(method string, params map[string]any) (map[string]any, error) {
			gotMethod = method
			return core(method, params)
		}
		msg := Model{send: send, motion: NewMotion(Tier256, false)}.runSlash(tc.command)()
		res, ok := msg.(extResultMsg)
		if !ok {
			t.Fatalf("%s: want extResultMsg, got %T: %#v", tc.command, msg, msg)
		}
		if gotMethod != tc.method {
			t.Fatalf("%s: method = %q, want %q", tc.command, gotMethod, tc.method)
		}
		if res.failed {
			t.Fatalf("%s: a good reply must not be marked failed: %q", tc.command, res.body)
		}
		if !strings.Contains(res.body, tc.want) {
			t.Errorf("%s: body does not show %q, so it did not go through the decoder:\n%s",
				tc.command, tc.want, res.body)
		}
		if strings.Contains(res.body, "{") || strings.Contains(res.body, "\"payload\"") {
			t.Errorf("%s: body is the envelope:\n%s", tc.command, res.body)
		}
	}
}
