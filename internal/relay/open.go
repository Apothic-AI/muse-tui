package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Opening a space is the unblock technique (swarm-jlu phase 1), reused rather
// than reinvented:
//
//  1. a local HTTP server serves the verified page (see serve.go);
//  2. a herdr pane is split beside this one and pixel is run in it on the URL;
//  3. pixel is OPTIONAL and this app never installs it - resolution follows
//     unblock's order, and absent is a fallback, not an error;
//  4. the pane is closed by its id, which is what ends the renderer's process
//     tree.
//
// It deliberately does NOT run pixel on the TUI's own terminal when no pane can
// be split: that would take the whole interface hostage to a renderer, and
// unblock already established that the URL is the honest fallback. The one
// process this package starts is never a renderer; when herdr runs the command,
// herdr owns the pane's process group and closing the pane is the teardown.

// Pixel is a resolved renderer.
type Pixel struct {
	Path string
	// How names the resolution rule that found it, so a failure report says
	// where it looked instead of "not installed".
	How string
}

// ErrNoPixel means no renderer is installed. It is the default and not an error
// condition of the app.
var ErrNoPixel = errors.New("pixel is not installed")

// PixelPluginRoots lists the unblock plugin roots searched for the opt-in dev
// install. It is a variable so a test can point at a temp directory, and it is
// built rather than hardcoded to one machine's checkout.
var PixelPluginRoots = func() []string {
	var roots []string
	if root := strings.TrimSpace(os.Getenv("UNBLOCK_PLUGIN_ROOT")); root != "" {
		roots = append(roots, root)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return roots
	}
	for _, rel := range []string{
		filepath.Join(".local", "share", "herdr", "plugins", "unblock"),
		filepath.Join(".herdr", "plugins", "unblock"),
		filepath.Join("Code", "yellowstone", "src", "herdr-plugins", "unblock"),
	} {
		roots = append(roots, filepath.Join(home, rel))
	}
	return roots
}

// ResolvePixel finds the renderer, in unblock's order:
//
//  1. $MUSE_PIXEL - an absolute path, or a command resolved on PATH; a
//     set-but-unrunnable value is reported rather than silently skipped.
//  2. pixel on PATH.
//  3. <unblock plugin root>/node_modules/.bin/pixel for each known root.
//  4. absent, which is the default.
func ResolvePixel(getenv func(string) string, lookPath func(string) (string, error), roots []string) (Pixel, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if roots == nil {
		roots = PixelPluginRoots()
	}
	if explicit := strings.TrimSpace(getenv("MUSE_PIXEL")); explicit != "" {
		if strings.ContainsRune(explicit, os.PathSeparator) {
			if info, err := os.Stat(explicit); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return Pixel{Path: explicit, How: "MUSE_PIXEL"}, nil
			}
			return Pixel{}, fmt.Errorf("MUSE_PIXEL=%s is set but is not an executable file: fix it or unset it - the app will not silently ignore an explicit answer", explicit)
		}
		if path, err := lookPath(explicit); err == nil {
			return Pixel{Path: path, How: "MUSE_PIXEL (resolved on PATH)"}, nil
		}
		return Pixel{}, fmt.Errorf("MUSE_PIXEL=%s is set but is not on PATH", explicit)
	}
	if path, err := lookPath("pixel"); err == nil {
		return Pixel{Path: path, How: "pixel on PATH"}, nil
	}
	for _, root := range roots {
		candidate := filepath.Join(root, "node_modules", ".bin", "pixel")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return Pixel{Path: candidate, How: "unblock plugin at " + root}, nil
		}
	}
	return Pixel{}, ErrNoPixel
}

// OpenResult is what opening a space actually achieved, said plainly.
type OpenResult struct {
	URL    string
	How    string // "pane" or "url"
	Pixel  string
	PaneID string
	// Note is the sentence the TUI shows. It never claims a pane that was not
	// opened and never claims a sync it does not control.
	Note string
}

// Opener opens a space in a pane. Its seams are functions so the pane protocol
// is tested without a terminal.
type Opener struct {
	Server   *Server
	Getenv   func(string) string
	LookPath func(string) (string, error)
	Run      func(name string, args ...string) (string, error)
	Roots    []string

	// ReportPath and ReportWait control the renderer check. The defaults put
	// pixel's report in the temp directory and wait up to two seconds; a test
	// points ReportPath at a file it wrote and sets ReportWait to zero.
	ReportPath string
	ReportWait time.Duration
}

// reportPath is where pixel appends its report.
func (o *Opener) reportPath() string {
	if o.ReportPath != "" {
		return o.ReportPath
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("muse-pixel-report-%d.jsonl", os.Getpid()))
}

// degradedReason reads pixel's own report and answers whether it degraded.
// Empty means "no evidence of a half-block render". A report that never appears
// is NOT treated as degradation: the renderer may simply not have written yet,
// and claiming a failure the instrument did not see is the same defect as
// claiming success it did not see.
func degradedReason(report string, wait time.Duration) string {
	if report == "" {
		return ""
	}
	if wait == 0 {
		wait = 2 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		raw, err := os.ReadFile(report)
		if err == nil {
			text := strings.ToLower(string(raw))
			for _, bad := range []string{"degraded", "\"cells\"", "renderer: \"cells\""} {
				if strings.Contains(text, bad) {
					return "pixel reported a degraded renderer (cells: ANSI half-blocks), which cannot show a page"
				}
			}
			return ""
		}
		if time.Now().After(deadline) {
			return ""
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (o *Opener) getenv(key string) string {
	if o.Getenv != nil {
		return o.Getenv(key)
	}
	return os.Getenv(key)
}

func (o *Opener) run(name string, args ...string) (string, error) {
	if o.Run != nil {
		return o.Run(name, args...)
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

var paneIDPattern = regexp.MustCompile("\\bw[0-9A-Za-z]+:p[0-9A-Za-z]+\\b")

// Open opens slug in a split pane when a renderer and a herdr pane are both
// available, and otherwise returns the URL with a sentence saying why.
func (o *Opener) Open(slug string) (OpenResult, error) {
	if o.Server == nil {
		return OpenResult{}, errors.New("no local server: a space cannot be opened before a verified snapshot is loaded")
	}
	if _, ok := o.Server.snapshot().Space(slug); !ok {
		return OpenResult{}, fmt.Errorf("space %q is not in the verified snapshot", slug)
	}
	url := o.Server.URL(slug)
	res := OpenResult{URL: url, How: "url"}

	pixel, err := ResolvePixel(o.getenv, o.LookPath, o.Roots)
	if err != nil {
		res.Note = "pixel is not installed - optional: npm i --no-save @zenbu-labs/pixel inside an unblock plugin checkout, or set MUSE_PIXEL. The page is at " + url
		return res, nil
	}
	res.Pixel = pixel.Path

	herdr := strings.TrimSpace(o.getenv("HERDR_BIN_PATH"))
	if herdr == "" {
		if path, err := o.lookPath()("herdr"); err == nil {
			herdr = path
		}
	}
	pane := strings.TrimSpace(o.getenv("HERDR_PANE_ID"))
	if herdr == "" || pane == "" {
		res.Note = "no herdr pane to split - open the page yourself: " + url +
			" (pixel found at " + pixel.Path + " via " + pixel.How + ")"
		return res, nil
	}

	// Split first, then run: a pane that exists and a command that failed is a
	// failure we can name, and the split's pane id is what teardown needs.
	out, err := o.run(herdr, "pane", "split", "--pane", pane, "--direction", "right", "--ratio", "0.5", "--no-focus")
	if err != nil {
		res.Note = fmt.Sprintf("splitting a pane failed (%v): %s", err, strings.TrimSpace(out))
		return res, nil
	}
	newPane := parsePaneID(out)
	if newPane == "" {
		res.Note = "herdr split a pane but the new pane's id could not be read, so it cannot be closed by this app: " + strings.TrimSpace(out)
		return res, nil
	}
	res.PaneID = newPane
	// UNBLOCK_PIXEL_REPORT is unblock's own switch: pixel appends every key, the
	// engine geometry and every page change, including a degraded renderer. That
	// is how the renderer claim is CHECKED rather than assumed.
	report := o.reportPath()
	if report != "" {
		_ = os.Remove(report)
	}
	args := []string{"pane", "run", newPane}
	if report != "" {
		args = append(args, "env", "UNBLOCK_PIXEL_REPORT="+report)
	}
	args = append(args, pixel.Path, url)
	if out, err := o.run(herdr, args...); err != nil {
		// The pane is closed rather than left showing a failure the operator
		// did not ask for.
		_, _ = o.run(herdr, "pane", "close", newPane)
		res.PaneID = ""
		res.Note = fmt.Sprintf("pixel did not start in pane %s (%v): %s - the page is at %s", newPane, err, strings.TrimSpace(out), url)
		return res, nil
	}
	// A half-block ANSI render of an HTML page is not a page (unblock, measured
	// 2026-11-30). A degraded pane is closed and the URL kept.
	if why := degradedReason(report, o.ReportWait); why != "" {
		_, _ = o.run(herdr, "pane", "close", newPane)
		res.PaneID = ""
		res.Note = fmt.Sprintf("no page renderer in this terminal (%s) - the pane was closed; the page is at %s. For the in-pane view use Kitty, Ghostty or WezTerm", why, url)
		return res, nil
	}
	res.How = "pane"
	res.Note = fmt.Sprintf("opened in pane %s via %s (%s)", newPane, pixel.Path, pixel.How)
	return res, nil
}

// Close ends the renderer by closing its pane. Closing the pane is the whole
// teardown: the pane's process tree goes with it, which is why this app never
// signals a pixel process by name.
func (o *Opener) Close(paneID string) error {
	if strings.TrimSpace(paneID) == "" {
		return nil
	}
	herdr := strings.TrimSpace(o.getenv("HERDR_BIN_PATH"))
	if herdr == "" {
		if path, err := o.lookPath()("herdr"); err == nil {
			herdr = path
		}
	}
	if herdr == "" {
		return errors.New("no herdr binary to close the pane with")
	}
	out, err := o.run(herdr, "pane", "close", paneID)
	if err != nil {
		return fmt.Errorf("closing pane %s: %v: %s", paneID, err, strings.TrimSpace(out))
	}
	return nil
}

// parsePaneID pulls a pane id out of herdr's split output. herdr answers with
// JSON on the builds measured, and a pane id has one shape, so both routes are
// cheap: the shape is what decides, not a fixed key path.
func parsePaneID(out string) string {
	var decoded any
	if err := json.Unmarshal([]byte(out), &decoded); err == nil {
		if id := findPaneString(decoded); id != "" {
			return id
		}
	}
	return paneIDPattern.FindString(out)
}

func findPaneString(v any) string {
	switch t := v.(type) {
	case string:
		if paneIDPattern.MatchString(t) {
			return t
		}
	case map[string]any:
		if p, ok := t["pane"]; ok {
			if id := findPaneString(p); id != "" {
				return id
			}
		}
		for _, key := range []string{"pane_id", "paneId", "id"} {
			if p, ok := t[key]; ok {
				if id := findPaneString(p); id != "" {
					return id
				}
			}
		}
		for _, child := range t {
			if id := findPaneString(child); id != "" {
				return id
			}
		}
	case []any:
		for _, child := range t {
			if id := findPaneString(child); id != "" {
				return id
			}
		}
	}
	return ""
}

// lookPath is the seam with a default.
func (o *Opener) lookPath() func(string) (string, error) {
	if o.LookPath != nil {
		return o.LookPath
	}
	return exec.LookPath
}
