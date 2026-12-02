// Command release builds the layout the resolver looks for first (swarm-m9aa).
//
//	cd muse-tui && go run ./cmd/release -out ../dist/release
//
// It prints the paths and the sizes, because "the release ships a core" is a claim
// that has to be checkable by looking at a tree, not by trusting a script.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/Apothic-AI/muse-tui/internal/release"
)

func main() {
	module := flag.String("module", ".", "muse-tui module directory")
	core := flag.String("core", "../muse-core", "muse-core checkout")
	out := flag.String("out", "dist/release", "output tree")
	python := flag.String("python", "python3", "interpreter used to build (the release runs on the system python3)")
	flag.Parse()

	t, err := release.Build(context.Background(), release.Options{
		ModuleDir: *module, CoreDir: *core, OutDir: *out, Python: *python,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	printlnf("release tree: %s", t.Root)
	printlnf("binary:       %s (total tree %s)", t.Binary, mebibytes(t.TotalBytes))
	printlnf("core:         %s", t.VersionDir)
	printlnf("artifact:     %s (version %s, protocol %d)", t.Artifact, t.Version, t.CoreProtocol)
	printlnf("artifact sha: %s", t.ArtifactSHA256)
	printlnf("core lib/:    %s, python %s", mebibytes(t.LibBytes), t.RequiresPython)
	printlnf("dependencies: %v", t.Dependencies)
	printlnf("total:        %s", mebibytes(t.TotalBytes))
}

// printlnf prints one line. It exists because a format string carrying an escape
// can be turned into a real newline by the tooling that writes this file, which
// is a mistake that has cost this lane time twice today.
func printlnf(format string, args ...any) {
	fmt.Println(fmt.Sprintf(format, args...))
}

func mebibytes(n int64) string {
	if n < 1024*1024 {
		return fmt.Sprintf("%d KiB", n/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}
