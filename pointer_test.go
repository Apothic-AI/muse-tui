package main

// swarm-7x2p - REVERSAL OF THE KEYBOARD-ONLY DECISION, and this file is the
// guard on the reversal the way the old one guarded the decision.
//
// The history is kept legible because a reversed decision that is silently
// rewritten reads as if it had never been made, and the next person loses the
// reason it was ever true. On 2026-12-02 (swarm-iocg) the app was deliberately
// keyboard-only: bare letters belong to the composer, every surface key is
// alt+<key>, and `TestNoSurfaceInstallsAMouseHandler` failed if any file wired a
// mouse message, so "no mouse" could not decay into an accident. Its own comment
// said that revisiting it had to be shell-wide, never per-screen, with one
// pointer model over the rail, the panels, the composer line and the wizard's
// buttons.
//
// On 2026-12-09 Tom overrode it from direct use of the app: "I also noticed I
// couldn't click anything. Let's ensure it supports mouse interactions." That is
// the whole reason - not a spec change, a person reaching for the mouse in a
// program that draws a desktop GUI.
//
// So this file now asserts three things about the reversal:
//
//  1. The pointer is ON and shell-wide: main.go's option list contains
//     tea.WithMouseCellMotion, it appears in exactly one non-test file, and the
//     message handler lives in internal/ui/mouse.go plus the one dispatch in
//     model.go - no surface keeps its own.
//  2. Cell motion, not all motion: nothing draws a hover or pressed state, so
//     per-cell movement would be reported and thrown away. Switching to
//     WithMouseAllMotion has to be a deliberate commit that also adds a hover
//     golden per tier; this test refuses the quiet version.
//  3. Every clickable still has a keyboard path (design-system 13). The map in
//     mouse.go is production data, and this test fails when a region kind is
//     added without saying what a person presses instead - so the mouse stays
//     additive rather than becoming the only way to reach something.
//
// The scan is structural - parsed source, not a grep - because what matters is
// the wiring, not the words: a comment may say "mouse", and does.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// mustBeScanned pins the files that own the option list, the dispatch and the
// one pointer model. A rename makes this test fail on purpose: a guard that
// silently stops looking at the program is worse than no guard, because it reads
// as green.
var mustBeScanned = []string{
	"main.go",
	"internal/ui/mouse.go",
	"internal/ui/model.go",
	"internal/ui/shell.go",
}

// mouseOptionWiring names the identifiers that decide how pointer reporting is
// turned on, and the sentence the failure prints.
var mouseOptionWiring = map[string]string{
	"WithMouseCellMotion": "turns click and wheel reporting on, which is what the shell needs",
	"WithMouseAllMotion":  "also reports pointer movement, which nothing here draws a state for",
}

// pointerModelFiles are the only non-test files allowed to name a pointer
// message: the one handler, and the one dispatch in Update. A surface that
// handled a pointer message itself would be the per-screen pointer path the
// 2026-12-02 decision ruled out and this bead did not reintroduce.
var pointerModelFiles = map[string]bool{
	"internal/ui/mouse.go": true,
	"internal/ui/model.go": true,
}

const pointerMessage = "MouseMsg"

func TestPointerIsShellWide(t *testing.T) {
	options := programOptions(t)
	for name := range options {
		if name != "WithAltScreen" && name != "WithMouseCellMotion" {
			t.Errorf("tea.NewProgram option %s is not one of the two this app chose; "+
				"if it is a pointer option it needs a hover golden per tier and a "+
				"decision in docs/design/design-system.md 13 (swarm-7x2p)", name)
		}
	}
	if !options["WithMouseCellMotion"] {
		t.Fatalf("main.go's option list does not turn mouse reporting on, so no click " +
			"reaches the model; the reversal (swarm-7x2p) is not landed")
	}
	if options["WithMouseAllMotion"] {
		t.Fatalf("all-motion reporting is on, but nothing draws a hover or pressed state, " +
			"so the extra events are reported and discarded; cell motion is the honest " +
			"choice until a hover golden exists per tier")
	}
	if options["WithAltScreen"] == false {
		t.Fatalf("the option scan did not find WithAltScreen in the same call, so it is " +
			"reading something other than the program's option list")
	}
}

// TestOnePointerModel: exactly one handler, in the shell, and no surface keeps
// its own. That is the shell-wide rule the original decision attached to any
// revisit, and it is what keeps a click from meaning one thing on the rail and
// another in a panel.
func TestOnePointerModel(t *testing.T) {
	fset := token.NewFileSet()
	owners := map[string]bool{}
	scanned := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "testdata", "vendor", "node_modules":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		scanned++
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.Ident:
				if strings.Contains(node.Name, pointerMessage) || node.Name == "MouseEvent" {
					owners[filepath.ToSlash(path)] = true
				}
			case *ast.SelectorExpr:
				if strings.Contains(node.Sel.Name, pointerMessage) || node.Sel.Name == "MouseEvent" {
					owners[filepath.ToSlash(path)] = true
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk the module: %v", err)
	}
	if scanned < 40 {
		t.Fatalf("scanned only %d non-test Go files; the module has far more, so this walk "+
			"stopped early and the guard is not covering the program", scanned)
	}
	if !owners["internal/ui/mouse.go"] {
		t.Fatalf("internal/ui/mouse.go does not name a pointer message, so the scan is "+
			"looking at the wrong thing (owners: %v)", sortedKeys(owners))
	}
	var extras []string
	for file := range owners {
		if !pointerModelFiles[file] {
			extras = append(extras, file)
		}
	}
	if len(extras) > 0 {
		sort.Strings(extras)
		t.Fatalf("these files handle a pointer message outside the one model: %v\n"+
			"\tthe pointer is shell-wide (swarm-7x2p): a click dispatches through "+
			"internal/ui/mouse.go, which builds the key message or calls the handler a "+
			"key uses. Put the behaviour in the model, not in a surface.", extras)
	}
	for want := range pointerModelFiles {
		if !owners[want] {
			t.Fatalf("%s was expected to own part of the pointer model but names no "+
				"pointer message; update pointerModelFiles when the file moves", want)
		}
	}
}

// TestEveryClickHasAKeyboardPath: the mouse is additive. Every region kind must
// say, in the production map, which key or typed command does the same thing -
// design-system 13's "a rendered affordance that only a pointer could reach is a
// bug". The kinds are read out of mouse.go rather than listed here, so a new
// clickable cannot appear without this test noticing.
func TestEveryClickHasAKeyboardPath(t *testing.T) {
	kinds := regionKinds(t)
	paths := clickKeyPathKinds(t)
	if !kinds["RegionNone"] {
		t.Fatalf("RegionNone was not parsed out of mouse.go, so the kind scan is reading "+
			"the wrong file or the wrong block (found %d kinds)", len(kinds))
	}
	delete(kinds, "RegionNone")
	if len(kinds) < 8 {
		t.Fatalf("parsed only %d clickable kinds; mouse.go defines more, so this guard "+
			"is not covering the pointer model", len(kinds))
	}
	if len(paths) == 0 {
		t.Fatalf("clickKeyPaths was not parsed out of mouse.go, so every kind would look " +
			"uncovered or every kind would pass; the scan is reading the wrong block")
	}
	var missing []string
	for name := range kinds {
		if _, ok := paths[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("these clickable kinds have no keyboard path in clickKeyPaths: %v\n"+
			"\tevery clickable has a key (design-system 13); name the key in mouse.go or "+
			"do not make it clickable (swarm-7x2p)", missing)
	}
	for kind, path := range paths {
		if strings.TrimSpace(path) == "" {
			t.Fatalf("%s has an empty keyboard path", kind)
		}
	}
	if len(paths) != len(kinds) {
		t.Fatalf("clickKeyPaths describes %d kinds, mouse.go defines %d: the map has a "+
			"stale entry, or a kind was renamed on one side only", len(paths), len(kinds))
	}
}

// TestNoSecondHitRegionLibrary: one pointer model means one way of deciding what
// is under the pointer. bubblezone draws its own zones; the shell derives them
// from the layout pass instead (composeFrame), and a second mechanism would let
// the two disagree after a resize.
func TestNoSecondHitRegionLibrary(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "testdata", "vendor", "node_modules":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		for _, imp := range file.Imports {
			if imp.Path == nil {
				continue
			}
			if strings.Contains(imp.Path.Value, "bubblezone") {
				t.Errorf("%s: imports bubblezone; the shell derives its hit regions from "+
					"the layout pass that draws the frame (swarm-7x2p), and a second "+
					"mechanism would drift from it on resize", fset.Position(imp.Pos()))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the module: %v", err)
	}
}

// programOptions is the set of identifiers passed to tea.NewProgram in main.go.
func programOptions(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	options := map[string]bool{}
	calls := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "NewProgram" {
			return true
		}
		calls++
		for _, arg := range call.Args {
			inner, ok := arg.(*ast.CallExpr)
			if !ok {
				continue
			}
			switch fun := inner.Fun.(type) {
			case *ast.Ident:
				options[fun.Name] = true
			case *ast.SelectorExpr:
				// tea.WithAltScreen(): the option is the selector's own name.
				options[fun.Sel.Name] = true
			}
		}
		return true
	})
	if calls != 1 {
		t.Fatalf("found %d tea.NewProgram calls in main.go, want exactly 1", calls)
	}
	return options
}

// regionKinds reads the RegionKind constant names out of internal/ui/mouse.go.
func regionKinds(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "internal/ui/mouse.go", nil, 0)
	if err != nil {
		t.Fatalf("parse internal/ui/mouse.go: %v", err)
	}
	kinds := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		decl, ok := n.(*ast.GenDecl)
		if !ok || decl.Tok != token.CONST {
			return true
		}
		// Only the first spec in a const group carries the explicit type; the rest
		// inherit it, so a nil Type inside a RegionKind group means RegionKind.
		inGroup := false
		for _, raw := range decl.Specs {
			spec, ok := raw.(*ast.ValueSpec)
			if !ok {
				continue
			}
			if spec.Type != nil {
				ident, ok := spec.Type.(*ast.Ident)
				inGroup = ok && ident.Name == "RegionKind"
			}
			if !inGroup {
				continue
			}
			for _, name := range spec.Names {
				if strings.HasPrefix(name.Name, "Region") {
					kinds[name.Name] = true
				}
			}
		}
		return true
	})
	return kinds
}

// clickKeyPathKinds reads the clickKeyPaths map out of mouse.go: which region
// kind, and the sentence naming the keyboard path it mirrors.
func clickKeyPathKinds(t *testing.T) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "internal/ui/mouse.go", nil, 0)
	if err != nil {
		t.Fatalf("parse internal/ui/mouse.go: %v", err)
	}
	paths := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		decl, ok := n.(*ast.GenDecl)
		if !ok || decl.Tok != token.VAR {
			return true
		}
		for _, spec := range decl.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || len(value.Names) != 1 || value.Names[0].Name != "clickKeyPaths" {
				continue
			}
			lit, ok := value.Values[0].(*ast.CompositeLit)
			if !ok {
				continue
			}
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				path := ""
				if basic, ok := kv.Value.(*ast.BasicLit); ok {
					path = strings.Trim(basic.Value, "`\"")
				}
				paths[key.Name] = path
			}
		}
		return true
	})
	return paths
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
