package ui

// Every model field a wizard frame reads must be JUSTIFIED, by name, with where its
// value comes from (swarm-anau).
//
// Five beads in one evening were one shape: a frame rendered a field that only one
// path filled, so the screen showed a zero value wearing a fact's name - and every one
// of them had a green test whose fixture CONSTRUCTED the value it passed in. A grep for
// unassigned fields answers nothing: m.provJournal IS assigned somewhere, just not on
// the ladder's path.
//
// So the enumeration comes from the FRAMES, not from a list someone remembered: this
// file parses the package's own source, walks the call graph from m.wizardFrame, and
// collects every m.<field> those functions read. Each one must appear in the table below
// with a source and a setter that the SAME PARSE verifies exists and assigns it. A new
// field read by a frame therefore fails this guard until someone says where it comes
// from, and a deleted read fails as an unjustified entry - deleting the defect cannot
// silence the guard.
//
// The runtime half (that these fields equal what the state root / Start / the probe say
// after a real startup) is a separate clause; this one is about completeness, which is
// the half that catches a field nobody has thought about yet.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// source is where a field's value comes from.
type source string

const (
	fromRoot   source = "root"   // the state root on disk
	fromStart  source = "start"  // the launch: Start, the theme/tier, the clock
	fromProbe  source = "probe"  // a function main injects
	fromScreen source = "screen" // the screen that is running
)

type ladderField struct {
	field  string
	source source
	// why names the function(s) that SET it. The parse verifies each name exists and
	// assigns this field, so a justification cannot be prose that drifted.
	why string
}

// ladderFields is the table. Keep it alphabetical: a diff then shows whether a field
// was added, removed or relabelled, rather than a reshuffle.
var ladderFields = []ladderField{
	{"adapterProbe", fromProbe, "SetAdapterProbe"},
	{"call", fromStart, "New"},
	{"client", fromStart, "adopt"},
	{"down", fromScreen, "applySupervision"},
	{"gaveUp", fromScreen, "applySupervision"},
	{"motion", fromStart, "New"},
	{"museName", fromStart, "New"},
	{"now", fromStart, "New"},
	{"pairDevice", fromProbe, "enterPairing"},
	{"pairOutcome", fromScreen, "setPairOutcome"},
	{"pairPlan", fromProbe, "enterPairing"},
	{"pairRehearsed", fromScreen, "pairTick"},
	{"pairState", fromScreen, "enterPairing"},
	{"paired", fromStart, "New"},
	{"palette", fromStart, "setTheme"},
	{"pending", fromScreen, "Update"},
	{"permission", fromScreen, "showPermission"},
	{"provEvent", fromScreen, "applyProvisionProgress"},
	{"provFailure", fromScreen, "loadJournal"},
	{"provJournal", fromRoot, "loadJournal"},
	{"provRunning", fromScreen, "startProvisionRun"},
	{"provStarted", fromScreen, "enterProvision"},
	{"provStopped", fromScreen, "applyProvision"},
	{"provisionRun", fromProbe, "SetProvisionRun"},
	{"restart", fromScreen, "applySupervision"},
	{"resuming", fromStart, "New,Update"},
	{"stateDir", fromRoot, "SetStateDir"},
	{"surfaces", fromStart, "New"},
	{"tokenFailed", fromScreen, "saveWizardDocument"},
	{"tokenProblem", fromScreen, "submitToken"},
	{"tokenTyped", fromScreen, "tokenKey"},
	{"transport", fromStart, "New"},
	{"verifyAt", fromScreen, "setVerifyOutcome"},
	{"verifyChars", fromScreen, "recordVerifyArrival"},
	{"verifyOutcome", fromScreen, "setVerifyOutcome"},
	{"verifyReply", fromScreen, "recordVerifyArrival"},
	{"viewport", fromStart, "New"},
	{"wizard", fromScreen, "openWizard"},
	{"wizardDoc", fromRoot, "wizardDocument"},
	{"working", fromScreen, "Update"},
}

// ladderScan is what the parse found: the fields the frames read, and the functions
// that assign each one.
type ladderScan struct {
	walked  int
	reads   map[string][]string
	assigns map[string]map[string]bool
}

// scanLadderFrames parses the package's non-test source and walks the frame call graph.
func scanLadderFrames(t *testing.T) ladderScan {
	t.Helper()
	fset := token.NewFileSet()
	type fn struct {
		body *ast.BlockStmt
		name string
	}
	methods := map[string]fn{}
	funcs := map[string]fn{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("globbing the package: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		for _, decl := range parsed.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				recv := fd.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					methods[id.Name+"."+fd.Name.Name] = fn{fd.Body, fd.Name.Name}
					continue
				}
			}
			funcs[fd.Name.Name] = fn{fd.Body, fd.Name.Name}
		}
	}

	scan := ladderScan{reads: map[string][]string{}, assigns: map[string]map[string]bool{}}
	seen := map[string]bool{}
	var walk func(string, fn, int)
	walk = func(label string, f fn, depth int) {
		if seen[label] || depth > 6 {
			return
		}
		seen[label] = true
		// A call target is not a field read: m.glyphsFor() reads a METHOD.
		called := map[*ast.SelectorExpr]bool{}
		ast.Inspect(f.body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if se, ok := call.Fun.(*ast.SelectorExpr); ok {
					called[se] = true
				}
			}
			return true
		})
		ast.Inspect(f.body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if id, ok := fun.X.(*ast.Ident); ok && id.Name == "m" {
					if target, ok := methods["Model."+fun.Sel.Name]; ok {
						walk("Model."+fun.Sel.Name, target, depth+1)
					}
				}
			case *ast.Ident:
				if target, ok := funcs[fun.Name]; ok {
					walk(fun.Name, target, depth+1)
				}
			}
			return true
		})
		ast.Inspect(f.body, func(n ast.Node) bool {
			se, ok := n.(*ast.SelectorExpr)
			if !ok || called[se] {
				return true
			}
			if id, ok := se.X.(*ast.Ident); ok && id.Name == "m" {
				scan.reads[se.Sel.Name] = append(scan.reads[se.Sel.Name], f.name)
			}
			return true
		})
	}
	if _, ok := methods["Model.wizardFrame"]; !ok {
		t.Fatalf("no m.wizardFrame in this package: the frame entry point moved, and this guard is scanning nothing")
	}
	walk("Model.wizardFrame", methods["Model.wizardFrame"], 0)
	scan.walked = len(seen)

	record := func(body *ast.BlockStmt, name string) {
		ast.Inspect(body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range as.Lhs {
				if se, ok := lhs.(*ast.SelectorExpr); ok {
					if id, ok := se.X.(*ast.Ident); ok && id.Name == "m" {
						if scan.assigns[se.Sel.Name] == nil {
							scan.assigns[se.Sel.Name] = map[string]bool{}
						}
						scan.assigns[se.Sel.Name][name] = true
					}
				}
			}
			return true
		})
	}
	for _, f := range methods {
		record(f.body, f.name)
	}
	for _, f := range funcs {
		record(f.body, f.name)
	}
	return scan
}

// TestEveryLadderFrameFieldIsJustified is the completeness guard.
func TestEveryLadderFrameFieldIsJustified(t *testing.T) {
	scan := scanLadderFrames(t)

	// ANTI-VACUITY: a scan that found nothing would pass every check below.
	if scan.walked < 60 || len(scan.reads) < 30 {
		t.Fatalf("the scan walked %d functions and found %d fields, which is too few to be the wizard's frame path - the entry point or the parser broke, and this guard is asserting nothing", scan.walked, len(scan.reads))
	}

	table := map[string]ladderField{}
	categories := map[source]int{}
	for _, entry := range ladderFields {
		if _, dup := table[entry.field]; dup {
			t.Errorf("%s is listed twice", entry.field)
		}
		table[entry.field] = entry
		categories[entry.source]++
		if entry.why == "" {
			t.Errorf("%s has no setter named, which is the whole justification", entry.field)
		}
	}

	// Every category must be represented: a table where everything is one source would
	// pass while proving nothing about the wiring.
	//
	// NOTE for whoever mutates this: replacing "fromRoot," everywhere does NOT move a
	// single category, because it also rewrites the list below - the expectation travels
	// with the mutation and the check still passes, which reads like a broken guard and
	// is actually a broken instrument. Mutate the TABLE entries ("fromRoot, \"") and leave
	// these constants alone; that fires, and names the category it lost.
	for _, want := range []source{fromRoot, fromStart, fromProbe, fromScreen} {
		if categories[want] == 0 {
			t.Errorf("no field is sourced from %q: the table has degenerated to one category", want)
		}
	}

	// A new field read by a frame fails here until someone justifies it.
	var unjustified []string
	for field := range scan.reads {
		if _, ok := table[field]; !ok {
			unjustified = append(unjustified, field)
		}
	}
	sort.Strings(unjustified)
	for _, field := range unjustified {
		t.Errorf("m.%s is read by the wizard's frames (in %s) but is not in ladderFields: say where its value comes from", field, strings.Join(scan.reads[field], ", "))
	}

	// A deleted read fails as an entry nobody reads: removing the frame's read must not
	// silence the guard.
	var unused []string
	for field := range table {
		if _, ok := scan.reads[field]; !ok {
			unused = append(unused, field)
		}
	}
	sort.Strings(unused)
	for _, field := range unused {
		t.Errorf("%s is in ladderFields but no wizard frame reads it: if the read was deleted deliberately, delete the entry in the same change", field)
	}

	// Each justification must name a setter the parse agrees assigns the field. "New"
	// is the constructor, whose struct literal sets the start-sourced fields, and is
	// accepted for those.
	for _, entry := range ladderFields {
		setters := scan.assigns[entry.field]
		named := false
		for _, name := range strings.Split(entry.why, ",") {
			if setters[strings.TrimSpace(name)] {
				named = true
			}
		}
		if entry.source == fromStart && entry.why == "New" {
			continue // constructed from Start, not assigned through a method
		}
		if !named {
			t.Errorf("%s is justified by %q, but that function does not assign it (the parse saw: %v)", entry.field, entry.why, sortedKeys(setters))
		}
	}

	// And nothing but a wizard frame field should be in the table: a field the frames
	// stopped reading must not linger as a plausible-looking entry.
	if len(ladderFields) != len(scan.reads) {
		t.Errorf("the table has %d entries and the frames read %d fields; they must match one for one", len(ladderFields), len(scan.reads))
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
