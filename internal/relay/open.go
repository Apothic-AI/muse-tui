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
//  2. a herdr pane is split beside this one and pixel is run in it through
//     unblock's pixel-app entry (node <pixel> <pixel-app.cjs> -- <url>):
//     pixel's bin takes an entry app, not a bare URL, and resolveEntry
//     rejects a URL before Electron ever starts;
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
	// Root is the install root the binary was derived from
	// (<root>/node_modules/.bin/pixel), empty when the binary does not sit in
	// that layout. App is <root>/plugin/pixel-app.cjs when it exists -- the
	// entry pixel must be handed -- and Module is
	// <root>/node_modules/@zenbu-labs/pixel/dist/index.js when it exists,
	// passed to the app as UNBLOCK_PIXEL_MODULE.
	Root   string
	App    string
	Module string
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
				return enrichPixel(explicit, "MUSE_PIXEL"), nil
			}
			return Pixel{}, fmt.Errorf("MUSE_PIXEL=%s is set but is not an executable file: fix it or unset it - the app will not silently ignore an explicit answer", explicit)
		}
		if path, err := lookPath(explicit); err == nil {
			return enrichPixel(path, "MUSE_PIXEL (resolved on PATH)"), nil
		}
		return Pixel{}, fmt.Errorf("MUSE_PIXEL=%s is set but is not on PATH", explicit)
	}
	if path, err := lookPath("pixel"); err == nil {
		return enrichPixel(path, "pixel on PATH"), nil
	}
	for _, root := range roots {
		candidate := filepath.Join(root, "node_modules", ".bin", "pixel")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return enrichPixel(candidate, "unblock plugin at "+root), nil
		}
	}
	return Pixel{}, ErrNoPixel
}

// enrichPixel derives the install root, app entry and module entry from a
// resolved pixel binary. Pixel's bin takes an ENTRY APP, not a URL
// (resolveEntry path-resolves its argument and rejects a URL before Electron
// starts), so a binary without its app entry cannot open anything: unblock
// runs node <pixel> <root>/plugin/pixel-app.cjs -- <url> and hands the app
// UNBLOCK_PIXEL_MODULE when its binary lives outside the plugin root. The
// root is read from the conventional layout
// (<root>/node_modules/.bin/pixel); a binary anywhere else reports no root
// and the caller falls back to the URL rather than guessing an entry.
//
// The derivation must not resolve the .bin symlink first: npm links
// .bin/pixel -> ../@zenbu-labs/pixel/dist/bin.js, so the resolved path ends
// in dist/bin.js and no longer carries the node_modules/.bin marker. The
// UNRESOLVED path is what names the install root, and on this host it is the
// only form that does. A resolved path is tried as a fallback for installs
// whose binary genuinely sits under .bin.
func enrichPixel(path, how string) Pixel {
	p := Pixel{Path: path, How: how}
	for _, candidate := range []string{path, resolvedPath(path)} {
		if candidate == "" {
			continue
		}
		marker := filepath.Join("node_modules", ".bin", "pixel")
		if !strings.HasSuffix(candidate, marker) {
			continue
		}
		root := strings.TrimSuffix(candidate, marker)
		root = strings.TrimSuffix(root, string(filepath.Separator))
		if root == "" {
			continue
		}
		p.Root = root
		if app := filepath.Join(root, "plugin", "pixel-app.cjs"); fileExists(app) {
			p.App = app
		}
		if mod := filepath.Join(root, "node_modules", "@zenbu-labs", "pixel", "dist", "index.js"); fileExists(mod) {
			p.Module = mod
		}
		break
	}
	return p
}

func resolvedPath(path string) string {
	if link, err := filepath.EvalSymlinks(path); err == nil {
		return link
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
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

	// Node is the node binary used to run pixel's bin, resolved on PATH when
	// empty (unblock runs `node <pixel> <app> -- <url>`). It is a seam so a
	// test can name a fake instead of measuring the host's PATH.
	Node string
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
		if degraded, _, _, _ := reportReason(report); degraded != "" {
			return degraded
		}
		if _, err := os.Stat(report); err == nil {
			// The file exists and says nothing about degradation. A later
			// degraded line is caught by verifyPane's polling, not here.
			return ""
		}
		if time.Now().After(deadline) {
			return ""
		}
		time.Sleep(100 * time.Millisecond)
	}
}

var (
	rendererRe    = regexp.MustCompile(`"renderer"\s*:\s*"([^"]+)"`)
	crashMarkerRe = regexp.MustCompile(`(?i)pixel crashed[^\n]*|degraded renderer[^\n]*|ERR_[A-Z_]{3,}[^\n]*|require\(\) cannot be used[^\n]*|Cannot find module[^\n]*|SyntaxError:[^\n]*`)
)

// reportReason reads the app's own report (UNBLOCK_PIXEL_REPORT): the info
// line names the renderer pixel chose, and a terminal that cannot do kitty
// graphics makes the app say so itself. reported is false until the app has
// actually written, so an absent or empty file is evidence of nothing.
func reportReason(report string) (degraded, crash, renderer string, reported bool) {
	if report == "" {
		return "", "", "", false
	}
	raw, err := os.ReadFile(report)
	if err != nil || len(raw) == 0 {
		return "", "", "", false
	}
	text := string(raw)
	if m := rendererRe.FindStringSubmatch(text); m != nil {
		renderer = m[1]
		if !strings.EqualFold(renderer, "kitty") {
			degraded = fmt.Sprintf("pixel reported a degraded renderer (%q: ANSI half-blocks), which cannot show a page", renderer)
		}
	}
	if strings.Contains(strings.ToLower(text), "degraded") && degraded == "" {
		degraded = "pixel reported a degraded renderer (cells: ANSI half-blocks), which cannot show a page"
	}
	if c := crashReasonInText(text); c != "" && degraded == "" {
		crash = c
	}
	reported = strings.Contains(text, "[unblock] info") || strings.Contains(text, "[unblock] page") || strings.Contains(text, "[unblock] key") || renderer != ""
	return degraded, crash, renderer, reported
}

// crashReasonInText returns the first crash marker a pane shows, or "". These
// are unblock's markers (plugin/open-page.js): a dead pixel leaves one of
// these in the pane, a merely slow page leaves none.
func crashReasonInText(text string) string {
	hit := crashMarkerRe.FindString(text)
	if hit == "" {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(hit, "\n", 2)[0])
}

// paneVerdict is what verification of a just-opened pane concluded, and why.
type paneVerdict struct {
	alive    bool
	reason   string
	renderer string
}

// verifyPane asks whether pixel actually rendered in the pane it was sent to.
// Sending the command is not rendering the page (unblock measured five
// "successful" opens that died a second later), so this polls, bounded by
// ReportWait, for positive evidence either way: the app's own report, pixel
// as the pane's foreground process, or a crash marker. A crash is concluded
// only from positive evidence; a pane that simply has not started yet is
// left alone rather than killed on a guess, and the verdict says so.
func (o *Opener) verifyPane(herdr, paneID string, pixel Pixel, report string) paneVerdict {
	wait := o.ReportWait
	if wait == 0 {
		wait = 2 * time.Second
	}
	deadline := time.Now().Add(wait)
	sawProcessInfo := false
	for {
		degraded, crash, renderer, reported := reportReason(report)
		if degraded != "" {
			return paneVerdict{alive: false, reason: degraded, renderer: renderer}
		}
		if crash != "" {
			return paneVerdict{alive: false, reason: crash, renderer: renderer}
		}
		if reported {
			return paneVerdict{alive: true, reason: "pixel reported in", renderer: renderer}
		}
		if out, err := o.run(herdr, "pane", "process-info", "--pane", paneID); err == nil && strings.TrimSpace(out) != "" {
			sawProcessInfo = true
			if pixel.App != "" && strings.Contains(out, filepath.Base(pixel.App)) {
				return paneVerdict{alive: true, reason: "pixel is running in the pane"}
			}
		}
		if out, err := o.run(herdr, "pane", "read", paneID, "--lines", "30"); err == nil && strings.TrimSpace(out) != "" {
			if c := crashReasonInText(out); c != "" {
				return paneVerdict{alive: false, reason: c}
			}
			if strings.Contains(out, "[unblock] ") {
				return paneVerdict{alive: true, reason: "pixel reported in"}
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sawProcessInfo {
		return paneVerdict{alive: true, reason: "no crash reported; pixel did not confirm rendering within " + wait.String()}
	}
	return paneVerdict{alive: true, reason: "the pane did not report process state; no crash seen within " + wait.String()}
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
	if pixel.App == "" {
		res.Note = "pixel found at " + pixel.Path + " via " + pixel.How + ", but its app entry (plugin/pixel-app.cjs) is not beside it, so there is nothing to hand pixel - the page is at " + url
		return res, nil
	}
	nodeBin := strings.TrimSpace(o.Node)
	if nodeBin == "" {
		if path, err := o.lookPath()("node"); err == nil {
			nodeBin = path
		}
	}
	if nodeBin == "" {
		res.Note = "pixel found at " + pixel.Path + " via " + pixel.How + ", but no node binary is on PATH to run it - the page is at " + url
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
	// The pane runs unblock's invocation, not a bare URL: pixel's bin takes
	// an entry app, and the app takes the URL after `--`.
	args := []string{"pane", "run", newPane, "env"}
	if report != "" {
		args = append(args, "UNBLOCK_PIXEL_REPORT="+report)
	}
	if pixel.Module != "" {
		args = append(args, "UNBLOCK_PIXEL_MODULE="+pixel.Module)
	}
	for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY"} {
		if v := strings.TrimSpace(o.getenv(key)); v != "" {
			args = append(args, key+"="+v)
		}
	}
	args = append(args, nodeBin, pixel.Path, pixel.App, "--", url)
	if out, err := o.run(herdr, args...); err != nil {
		// The pane is closed rather than left showing a failure the operator
		// did not ask for.
		_, _ = o.run(herdr, "pane", "close", newPane)
		res.PaneID = ""
		res.Note = fmt.Sprintf("pixel did not start in pane %s (%v): %s - the page is at %s", newPane, err, strings.TrimSpace(out), url)
		return res, nil
	}
	// A half-block (cells) render of an HTML page is not a page (unblock,
	// measured 2026-11-30), and a pixel that died a second after the send is
	// not a page either. Verification is positive-evidence-only: a pane that
	// crashed or degraded is closed and the URL kept.
	verdict := o.verifyPane(herdr, newPane, pixel, report)
	if !verdict.alive {
		_, _ = o.run(herdr, "pane", "close", newPane)
		res.PaneID = ""
		res.Note = fmt.Sprintf("pixel did not render in pane %s (%s) - the pane was closed; the page is at %s. For the in-pane view use Kitty, Ghostty or WezTerm", newPane, verdict.reason, url)
		return res, nil
	}
	res.How = "pane"
	if verdict.renderer != "" {
		res.Note = fmt.Sprintf("opened in pane %s via %s (%s); pixel reports renderer %q there", newPane, pixel.Path, pixel.How, verdict.renderer)
	} else {
		res.Note = fmt.Sprintf("opened in pane %s via %s (%s); %s", newPane, pixel.Path, pixel.How, verdict.reason)
	}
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
