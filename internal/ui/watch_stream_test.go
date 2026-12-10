package ui

// A stream is read line by line, so each case drives one line and asserts what the
// session did with it. The queue is the observable: a delivered prompt is in
// m.queued, and a skipped one is not. m.messages is already []string, so a test
// joins it rather than flattening anything.

import (
	"strings"
	"testing"
)

func linesOf(lines ...string) streamSource {
	remaining := append([]string(nil), lines...)
	return func() (string, bool) {
		if len(remaining) == 0 {
			return "", false
		}
		line := remaining[0]
		remaining = remaining[1:]
		return line, true
	}
}

func shown(m *Model) string { return strings.Join(m.messages, "\n") }

func TestAStreamLineQueuesItsPrompt(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":4,"id":"m1","from":"tom","body":"run the eval","at":"2026-12-10T12:00:00Z"}`
	m := &Model{}
	m.pumpPiRooms(linesOf(line))
	if len(m.queued) != 1 || m.queued[0] != "run the eval" {
		t.Fatalf("want the body queued, got %#v", m.queued)
	}
	if !strings.Contains(shown(m), "arrived from tom") {
		t.Fatalf("the sender must be named: %s", shown(m))
	}
}

func TestAStreamLineWithNoBodyIsSkippedNotQueued(t *testing.T) {
	line := `{"kind":"post","room":"ops","seq":5,"id":"m2","from":"tom","body":"   ","at":"x"}`
	m := &Model{}
	m.pumpPiRooms(linesOf(line))
	if len(m.queued) != 0 {
		t.Fatalf("a blank body must not be queued: %#v", m.queued)
	}
	if !strings.Contains(shown(m), "no body") {
		t.Fatal("the skipped event must be reported by reason")
	}
}

func TestAMalformedLineIsNamedRatherThanDropped(t *testing.T) {
	m := &Model{}
	m.pumpPiRooms(linesOf("{not json"))
	if len(m.queued) != 0 {
		t.Fatalf("nothing should be queued: %#v", m.queued)
	}
	if !strings.Contains(shown(m), "not JSON") {
		t.Fatal("a malformed line must be named")
	}
}

func TestANonObjectLineIsNamedRatherThanDropped(t *testing.T) {
	m := &Model{}
	m.pumpPiRooms(linesOf("123"))
	if !strings.Contains(shown(m), "not an object") {
		t.Fatal("a non-object entry must be reported by shape")
	}
}

func TestBlankLinesAreCounted(t *testing.T) {
	m := &Model{}
	m.pumpPiRooms(linesOf("", "  ", ""))
	if got := strings.Count(shown(m), "blank line"); got != 3 {
		t.Fatalf("want each blank line reported, got %d", got)
	}
}

func TestTwoLinesArriveInOrder(t *testing.T) {
	first := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"first","at":"x"}`
	second := `{"kind":"dm","room":"ops","seq":2,"id":"b","from":"tom","body":"second","at":"x"}`
	m := &Model{}
	m.pumpPiRooms(linesOf(first, second))
	if len(m.queued) != 2 || m.queued[0] != "first" || m.queued[1] != "second" {
		t.Fatalf("want both queued in order, got %#v", m.queued)
	}
}

func TestAClosingSourceEndsTheLoop(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"first","at":"x"}`
	m := &Model{}
	m.pumpPiRooms(linesOf(line))
	if len(m.queued) != 1 {
		t.Fatalf("want exactly one delivery before the close: %#v", m.queued)
	}
}
