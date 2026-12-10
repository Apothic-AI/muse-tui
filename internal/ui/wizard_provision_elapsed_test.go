package ui

// swarm-wd8e: an unrecorded start must not become a duration.
//
// The real transport showed 2562047h 47m on a row whose install was seconds old.
// Measured: now.Sub(time.Time{}) prints exactly that, because Go's zero time is
// year 1. The row was reporting the distance from no start at all.

import (
	"testing"
	"time"
)

func TestAnUnrecordedStartIsNotADuration(t *testing.T) {
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

	got := provisionElapsed(time.Time{}, now)
	if got != 0 {
		t.Fatalf("an unrecorded start must yield no elapsed time, got %v", got)
	}
	// The control: the SAME clock against a zero start is the absurd figure, so the
	// guard is doing work rather than passing vacuously.
	if raw := now.Sub(time.Time{}); raw < 2562000*time.Hour {
		t.Fatalf("the control no longer reproduces the observed figure: %v", raw)
	}
}

func TestARecordedStartIsMeasured(t *testing.T) {
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	got := provisionElapsed(now.Add(-42*time.Second), now)
	if got != 42*time.Second {
		t.Fatalf("a recorded start must be measured, got %v", got)
	}
}
