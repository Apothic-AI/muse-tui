package main

// swarm-iocg - NO POINTER IN v1, and this file is the guard rather than the
// feature.
//
// The shell is keyboard-first end to end: bare letters belong to the composer,
// every surface key is alt+<key>, and the panels take no clicks at all. A
// clickable control on one screen would be the only mouse target in the whole
// app, and a one-off click no other control shares is worse than an honest key.
// The app replicates a desktop GUI but it IS a terminal program, and a partial
// pointer path is worse than none because it teaches a person to reach for the
// mouse where it will not work.
//
// That is a DECISION, dated 2026-12-02 and written where a reader finds it
// (docs/design/design-system.md §13), so the next person does not read "no
// mouse" as "nobody got to it". If it is ever revisited it is shell-wide: one
// pointer model covering the rail, the panels, the composer line and the
// wizard's buttons, with the same words the keys use and a focused-state golden
// at every tier. Whoever lands that deletes this test in the same commit; they
// do not quietly make it stop mattering.
//
// The scan is structural - parsed source, not a grep - because what is
// forbidden is a wire, not a word. A comment may say "mouse"; a failure message
// may name the option. An identifier that installs or consumes a pointer may
// not exist anywhere in the program.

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

// pointerWiring names every identifier that would put a pointer path into the
// program, with the sentence the failure prints. The option and command names
// are bubbletea v1's; the message, event, action and button names cover what a
// surface would switch on, in today's spelling and v2's.
var pointerWiring = map[string]string{
	"WithMouseCellMotion":   "is a program option that turns cell-motion reporting on",
	"WithMouseAllMotion":    "is a program option that turns all-motion reporting on",
	"EnableMouseCellMotion": "is a command that turns cell-motion reporting on at runtime",
	"EnableMouseAllMotion":  "is a command that turns all-motion reporting on at runtime",
	"DisableMouse":          "exists only to switch off mouse mode something switched on",
	"MouseMsg":              "is a pointer message a surface would handle",
	"MouseEvent":            "is a pointer event a surface would handle",
	"MouseAction":           "is the pointer action enum",
	"MouseButton":           "is the pointer button enum",
	"Mouse":                 "is bubbletea v2's pointer message",
}

// pointerLibraries are import paths that are a click target under another name:
// a hit zone only exists to be clicked.
var pointerLibraries = []string{"bubblezone"}

// mustBeScanned pins the files that hold the program's option list and the
// surfaces that would wire a mouse message. A rename makes this test fail on
// purpose: a guard that silently stops looking at the program is worse than no
// guard, because it reads as green.
var mustBeScanned = []string{
	"main.go",
	"internal/ui/model.go",
	"internal/ui/shell.go",
	"internal/ui/surfaces.go",
}

func TestNoSurfaceInstallsAMouseHandler(t *testing.T) {
	fset := token.NewFileSet()
	var (
		scanned   []string
		programs  int
		findings  []string
		walkError error
	)

	walkError = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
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
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		scanned = append(scanned, filepath.ToSlash(path))

		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "NewProgram" {
					programs++
				}
			case *ast.ImportSpec:
				if node.Path == nil {
					return true
				}
				for _, lib := range pointerLibraries {
					if strings.Contains(node.Path.Value, lib) {
						findings = append(findings, fmt.Sprintf(
							"%s: imports %s, which exists to make a region clickable",
							fset.Position(node.Pos()), node.Path.Value))
					}
				}
			case *ast.Ident:
				why, ok := pointerWiring[node.Name]
				if !ok {
					return true
				}
				findings = append(findings, fmt.Sprintf("%s: %s", fset.Position(node.Pos()), why))
			}
			return true
		})
		return nil
	})
	if walkError != nil {
		t.Fatalf("walk the module: %v", walkError)
	}

	for _, f := range findings {
		t.Errorf("%s\n\tv1 has no pointer: the shell is keyboard-first end to end, so a click here "+
			"would be the app's only mouse target (swarm-iocg, docs/design/design-system.md §13). "+
			"Add a key instead.", f)
	}

	// A negative assertion is satisfied by an empty scan, so prove the scan
	// looked: the option list was found, and the files that own the surfaces
	// were parsed.
	if programs == 0 {
		t.Fatalf("no tea.NewProgram call was parsed, so the option list this test exists to keep " +
			"clean was never looked at")
	}
	sort.Strings(scanned)
	for _, want := range mustBeScanned {
		if !contains(scanned, want) {
			t.Fatalf("%s was not scanned, so a mouse handler in it would pass this test; "+
				"update mustBeScanned when the file moves (scanned %d files)", want, len(scanned))
		}
	}
	if len(scanned) < 40 {
		t.Fatalf("scanned only %d non-test Go files; the module has far more, so this walk "+
			"stopped early and the guard is not covering the program", len(scanned))
	}
}

func contains(list []string, want string) bool {
	for _, got := range list {
		if got == want {
			return true
		}
	}
	return false
}
