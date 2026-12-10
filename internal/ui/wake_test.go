package ui

// The mapping is the part that can be wrong silently, so it is the part tested:
// an event with no body would otherwise be sent as a turn that says nothing, and
// a non-object entry would be indistinguishable from one that never arrived.

import (
	"strings"
	"testing"
)

func TestDeliveredPromptsMapsEventBodies(t *testing.T) {
	events := []any{
		map[string]any{"kind": "dm", "from": "tom", "body": "hello", "at": "2026-12-10T12:00:00Z"},
		map[string]any{"kind": "post", "room": "ops", "from": "mia", "body": "stand up"},
	}
	prompts, skipped := deliveredPrompts(events)
	if len(prompts) != 2 || len(skipped) != 0 {
		t.Fatalf("want 2 prompts and 0 skipped, got %d and %d", len(prompts), len(skipped))
	}
	if prompts[0].From != "tom" || prompts[0].Text != "hello" {
		t.Fatalf("first prompt wrong: %+v", prompts[0])
	}
	if prompts[1].From != "mia" {
		t.Fatalf("second sender wrong: %+v", prompts[1])
	}
}

func TestAnEventWithoutABodyIsSkippedAndCounted(t *testing.T) {
	events := []any{
		map[string]any{"from": "tom", "body": "  "},
		map[string]any{"from": "tom", "body": "real"},
	}
	prompts, skipped := deliveredPrompts(events)
	if len(prompts) != 1 {
		t.Fatalf("want 1 prompt, got %d", len(prompts))
	}
	// Counted, not dropped: an empty result alone cannot say which happened.
	if len(skipped) != 1 {
		t.Fatalf("want 1 skipped, got %d", len(skipped))
	}
}

func TestANonObjectEntryIsReportedByName(t *testing.T) {
	prompts, skipped := deliveredPrompts([]any{"plain string", nil})
	if len(prompts) != 0 || len(skipped) != 2 {
		t.Fatalf("want 0 prompts and 2 skipped, got %d and %d", len(prompts), len(skipped))
	}
	for _, entry := range skipped {
		if entry == "" {
			t.Fatal("a skipped entry must say which one it was")
		}
	}
}

func TestAnEmptyEventListProducesNoPrompts(t *testing.T) {
	// A quiet poll. Zero prompts with zero skipped is the healthy answer.
	prompts, skipped := deliveredPrompts(nil)
	if len(prompts) != 0 || len(skipped) != 0 {
		t.Fatalf("want empty, got %d prompts and %d skipped", len(prompts), len(skipped))
	}
}

func TestADeliveredPromptIsQueuedNotDropped(t *testing.T) {
	m := &Model{}
	m.deliverFromPiRooms("tom", "hello")
	if m.queuedCount() != 1 {
		t.Fatalf("want the prompt queued, got %d", m.queuedCount())
	}
	found := false
	for _, msg := range m.messages {
		if strings.Contains(msg, "arrived from tom") {
			found = true
		}
	}
	if !found {
		t.Fatal("the sender must be named, so an arrival is attributable")
	}
}

func TestAMissingSenderIsNamedRatherThanBlank(t *testing.T) {
	m := &Model{}
	m.deliverFromPiRooms("", "hello")
	if m.queuedCount() != 1 {
		t.Fatalf("want the prompt queued, got %d", m.queuedCount())
	}
}
