package monitor

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/session"
)

const unitName = "muse-monitor.service"

// unitText is the systemd user unit that keeps the monitor daemon running.
func unitText(exe, socket string) string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=Muse for Linux monitor daemon\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("ExecStart=" + systemdQuote(exe) + " monitor run\n")
	if socket != "" {
		b.WriteString("Environment=" + socketEnv + "=" + socket + "\n")
	}
	b.WriteString("Restart=on-failure\nRestartSec=5\n\n")
	b.WriteString("[Install]\nWantedBy=default.target\n")
	return b.String()
}

func systemdQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"\\") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// cmdInstall prints the unit by default. With --yes it writes the file. It
// never enables or starts the unit; that step stays with the operator.
func cmdInstall(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("muse monitor install", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "write the unit file (nothing is enabled or started)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	roots, err := session.ResolveRoots("")
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(roots.Config), "systemd", "user", unitName)
	text := unitText(exe, os.Getenv(socketEnv))
	if !*yes {
		fmt.Fprintf(out, "would write %s:\n\n%s\nrun again with --yes to write it; nothing is enabled or started\n", path, text)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s\nto start it: systemctl --user daemon-reload && systemctl --user enable --now %s\n", path, unitName)
	return nil
}
