package ui

// One fixture, read by both decoders. The Go pump (streamPrompts) and the Python
// bridge (rooms.decode_stream) read the SAME lines, and they disagree about what to
// do with an undecodable one - Python keeps it as text, Go names it. What they must
// not disagree about is that every line is accounted for: a line neither decoded nor
// reported would be lost without a trace.
//
// There is deliberately NO blank line here. Blank lines are tested in
// watch_stream_test.go, where Go counts them; mixing them into the shared fixture
// would make the two suites assert on different populations.

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// A recorded payload lives at testdata/fixtures/<subject>/: TestNoGoldenOutsideATierDirectory
// refuses it in a directory that looks like a frame family, and it was right to.
const sharedFixture = "testdata/fixtures/pi-rooms/pi-rooms-stream.jsonl"

func readSharedFixture(t *testing.T) []string {
	file, err := os.Open(sharedFixture)
	if err != nil {
		t.Fatalf("the shared fixture is missing: %v", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("reading the fixture failed: %v", err)
	}
	// Positive control: a fixture that read back as empty would let every
	// per-line assertion below pass for the wrong reason.
	if len(lines) == 0 {
		t.Fatal("the shared fixture read back empty")
	}
	return lines
}

func TestEverySharedLineIsAccountedFor(t *testing.T) {
	lines := readSharedFixture(t)
	m := &Model{}
	m.pumpPiRooms(linesOf(lines...))

	accounted := len(m.queued) + strings.Count(shown(m), "pi-rooms: ")
	if accounted != len(lines) {
		t.Fatalf("want every line accounted for: %d lines, %d accounted", len(lines), accounted)
	}
	if len(m.queued) != 1 || m.queued[0] != "run the eval" {
		t.Fatalf("want exactly the one body-bearing event queued: %#v", m.queued)
	}
}
