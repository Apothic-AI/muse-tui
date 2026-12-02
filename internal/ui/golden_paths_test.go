package ui

// One golden convention: testdata/<tier>/<name>.golden (swarm-51sj).
//
// The one recorder put the tier in the path, and the parity work then made the
// assertions read tier directories. The OLD shape survived beside it - a file
// named <tier>.golden in a flat directory, or a frame with no tier at all - so the
// tree had two conventions and the coverage, parity and escape assertions could
// not see half the frames. A frame in the legacy shape is not covered by anything
// and nothing fails when it rots.
//
// This guard is the part that keeps the migration done. It fails on a frame
// written anywhere except a tier directory, and it names the file and the path the
// frame should have. Migrating is one afternoon; the guard is what stops the
// split coming back the next time someone adds a fixture in a hurry.
//
// Two exemptions exist because those files belong to beads that are mid-edit
// (surfaces: swarm-erj.33/.55/.71; wizard: swarm-erj.65; the width recordings:
// swarm-erj.55). They are NAMED with their owner rather than removed from the
// walk, so the gap is visible on every run and the guard still refuses a NEW stray
// file anywhere else.
//
// A file that is not a frame does not belong in this tree at all unless it says
// what it is: fixtures live under testdata/fixtures/<subject>/, never in a
// directory named like a frame family. capability/core-surfaces.json is the first
// of those (see the note in the migration commit): it is a recorded JSON payload,
// not a rendered frame, so a directory called "capability" next to "mono" and
// "256" invites exactly the wrong assumption.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// tierDirs are the only directories under testdata that may hold a frame.
var tierDirs = map[string]bool{
	"mono": true, "16": true, "256": true, "truecolor": true,
}

// fiducialsDir holds recorded payloads that are not frames.
const fiducialsDir = "fixtures"

// legacyGoldenFamilies names the families still in the old shape, each with the
// bead that owns its files. A new file inside one of these directories is still
// reported; the exemption is about the migration being deferred, not about the
// directory being allowed to grow.
// EMPTY. wizard/ came off when swarm-erj.65 closed (its frames are recorded at all
// four tiers through the one recorder), and surfaces/ and width/ came off with
// swarm-erj.55/.33/.71: every family in the tree records through frame() into
// testdata/<tier>/ now, so every frame is one the coverage, parity and escape
// assertions can see. The map stays because the guard's other edge - a new
// directory must be named with its owner - is what stops a fourth convention
// appearing, and a stale entry failing here is what tells the next lane to delete
// an excuse rather than leave it behind.
var legacyGoldenFamilies = map[string]string{}

// expectedGoldenPath is the sentence a stray frame gets: where it should live.
//
// The legacy shapes carry the tier in the FILE name ("mono.golden",
// "tag_mock-256.golden") or not at all ("reply-80x24.golden"). A suggestion that
// ignored that would tell the reader to create "testdata/256/mono.golden", which
// is a second wrong path rather than a fix, so the suffix is read where it exists
// and the remainder becomes the frame's name.
func expectedGoldenPath(name, tier string) string {
	base := strings.TrimSuffix(filepath.Base(name), ".golden")
	if tier == "" {
		// A trailing -<tier> is the legacy spelling of the directory.
		for candidate := range tierDirs {
			if strings.HasSuffix(base, "-"+candidate) {
				tier, base = candidate, strings.TrimSuffix(base, "-"+candidate)
				break
			}
		}
		// A file named exactly after its tier ("16.golden") keeps a real name.
		if tierDirs[base] {
			tier, base = base, "chrome"
		}
	}
	if tier == "" {
		tier = "256"
	}
	return filepath.Join("testdata", tier, base+".golden")
}

// TestNoGoldenOutsideATierDirectory is the guard.
func TestNoGoldenOutsideATierDirectory(t *testing.T) {
	err := filepath.WalkDir("testdata", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel("testdata", path)
		if relErr != nil {
			return relErr
		}
		parts := strings.Split(rel, string(filepath.Separator))
		top := parts[0]

		if strings.HasSuffix(d.Name(), ".golden") {
			// A frame: only a tier directory may hold it.
			if len(parts) == 2 && tierDirs[top] {
				return nil
			}
			if owner, deferred := legacyGoldenFamilies[top]; deferred && len(parts) == 2 {
				t.Logf("%s: still in the legacy shape, deferred to %s (expected %s)",
					path, owner, expectedGoldenPath(path, ""))
				return nil
			}
			t.Errorf("%s is a frame outside a tier directory: a golden lives at testdata/<tier>/<name>.golden "+
				"with tier one of mono, 16, 256, truecolor - expected %s",
				path, expectedGoldenPath(path, ""))
			return nil
		}

		// Not a frame: it says so by living under fixtures/<subject>/.
		if top == fiducialsDir && len(parts) >= 3 {
			return nil
		}
		t.Errorf("%s is not a frame and not under testdata/%s/<subject>/: a recorded payload "+
			"must say what it is, so it cannot sit in a directory that looks like a frame family",
			path, fiducialsDir)
		return nil
	})
	if err != nil {
		t.Fatalf("walking testdata: %v", err)
	}
}

// TestLegacyFamiliesAreNamedWithTheirOwner keeps the exemption list honest: an
// entry that no longer exists is a stale excuse, and a family that still exists
// must still be listed, so a directory cannot quietly reappear.
func TestLegacyFamiliesAreNamedWithTheirOwner(t *testing.T) {
	var present []string
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatalf("reading testdata: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() || tierDirs[e.Name()] || e.Name() == fiducialsDir {
			continue
		}
		if _, known := legacyGoldenFamilies[e.Name()]; !known {
			t.Errorf("testdata/%s is neither a tier directory nor a named legacy family: "+
				"add it to legacyGoldenFamilies with the bead that owns it, or migrate it", e.Name())
		}
		present = append(present, e.Name())
	}
	sort.Strings(present)
	for name := range legacyGoldenFamilies {
		found := false
		for _, p := range present {
			if p == name {
				found = true
			}
		}
		if !found {
			t.Errorf("legacyGoldenFamilies still names %q, but testdata/%s no longer exists: "+
				"remove the stale exemption", name, name)
		}
	}
	_ = fmt.Sprint(present)
}
