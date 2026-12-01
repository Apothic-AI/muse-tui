// Command corectl is the writer's operator surface for the managed core.
//
// It is not on the user's path and it is not a second app: the TUI calls the
// same package (internal/coreinstall) directly. corectl exists for two reasons -
// so "roll back" is one command on a machine where the TUI will not start, and
// so the retention policy has a place to be stated, which
// docs/design/managed-core-seam.md requires of the writer.
//
// It never spawns a core and never builds spawn arguments; that is the reader's
// half (swarm-erj.35). The only execution here is the seam's handshake:
// `bin/muse-core --version`.
package main

import (
	"fmt"
	"os"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
	"github.com/Apothic-AI/muse-tui/internal/session"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "corectl:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usage()
	}
	roots, err := session.ResolveRoots("")
	if err != nil {
		return err
	}
	layout := coreinstall.NewLayout(roots.Data)

	switch args[0] {
	case "status":
		return showStatus(layout)
	case "install":
		if len(args) != 2 {
			return fmt.Errorf("usage: corectl install <artifact-dir>")
		}
		if err := roots.Ensure(); err != nil {
			return err
		}
		result, err := coreinstall.Install(layout, args[1])
		if err != nil {
			return err
		}
		fmt.Printf("current: %s\n", result.ID)
		fmt.Printf("  directory: %s\n", result.Dir)
		fmt.Printf("  handshake: muse-core %s protocol %d\n",
			result.Info.Version, result.Info.Protocol)
		if result.HashVerified {
			fmt.Println("  artifact hash: verified")
		} else {
			fmt.Println("  artifact hash: not shipped in the directory; launcher handshake only")
		}
		if result.Replaced != "" {
			fmt.Printf("  previous: %s\n", result.Replaced)
		}
		return nil
	case "rollback":
		result, err := coreinstall.Rollback(layout)
		if err != nil {
			return err
		}
		fmt.Printf("current: %s (rolled back from %s)\n", result.To, result.From)
		fmt.Println("  the replaced version is referenced by neither link; the next gc may remove it")
		return nil
	case "gc":
		removed, err := coreinstall.Collect(layout, args[1:]...)
		if err != nil {
			return err
		}
		if len(removed) == 0 {
			fmt.Println("gc: nothing to remove")
		} else {
			fmt.Printf("gc: removed %v\n", removed)
		}
		fmt.Println("  policy:", coreinstall.RetentionSentence())
		return nil
	default:
		return usage()
	}
}

func showStatus(layout coreinstall.Layout) error {
	state := layout.Status()
	fmt.Println("root:", state.Root)
	if state.CurrentErr != nil {
		fmt.Println("current:", state.CurrentErr)
	} else {
		fmt.Printf("current: %s\n  directory: %s\n", state.Current.ID, state.Current.Dir)
	}
	if state.PreviousErr != nil {
		fmt.Println("previous:", state.PreviousErr)
	} else {
		fmt.Println("previous:", state.Previous.ID)
	}
	fmt.Printf("versions: %v\n", state.Versions)
	fmt.Println("policy:", coreinstall.RetentionSentence())
	return nil
}

func usage() error {
	return fmt.Errorf("usage: corectl <status | install <artifact-dir> | rollback | gc [id...]>")
}
