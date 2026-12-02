package ui

// The token layer's contract, pinned: the tier is decided in one place and from
// the environment; mono carries every meaning without colour or weight; the
// palette has exactly one home per theme; and no component writes a colour
// number.
//
// The golden frames in testdata/tokens are the same chrome rendered at all four
// tiers. They are the proof that a palette change is a change to the palette and
// nothing else.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetectTier(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		tty  bool
		want Tier
	}{
		{"NO_COLOR wins even on truecolor", map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor", "TERM": "xterm-256color"}, true, TierMono},
		{"stdout piped is mono", map[string]string{"TERM": "xterm-256color"}, false, TierMono},
		{"TERM dumb is mono", map[string]string{"TERM": "dumb"}, true, TierMono},
		{"empty TERM is mono", map[string]string{}, true, TierMono},
		{"COLORTERM truecolor", map[string]string{"COLORTERM": "truecolor", "TERM": "xterm-256color"}, true, TierTruecolor},
		{"COLORTERM 24bit", map[string]string{"COLORTERM": "24bit", "TERM": "screen-256color"}, true, TierTruecolor},
		{"256color", map[string]string{"TERM": "screen-256color"}, true, Tier256},
		{"plain tty is 16", map[string]string{"TERM": "xterm"}, true, Tier16},
	}
	for _, c := range cases {
		if got := DetectTier(envFrom(c.env), c.tty); got != c.want {
			t.Errorf("%s: DetectTier = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestTierNamesAndColour(t *testing.T) {
	want := map[Tier]string{TierMono: "mono", Tier16: "16", Tier256: "256", TierTruecolor: "truecolor"}
	for tier, name := range want {
		if got := tier.String(); got != name {
			t.Errorf("Tier(%d).String() = %q, want %q", tier, got, name)
		}
		if tier.HasColour() != (tier != TierMono) {
			t.Errorf("%s: HasColour = %v", name, tier.HasColour())
		}
	}
}

// TestMonoRendersNoStyling is the mono contract's first half: nothing painted,
// nothing bold, no escape bytes at all.
func TestMonoRendersNoStyling(t *testing.T) {
	mono := NewTokens(TierMono, Dark)
	g := GlyphsFor(TierMono)
	for _, role := range AllRoles() {
		if got := mono.Style(role).Render("x"); got != "x" {
			t.Errorf("role %s styled in mono: %q", role, got)
		}
		if got := mono.EmphasisStyle(role).Render("x"); got != "x" {
			t.Errorf("role %s emphasised in mono: %q", role, got)
		}
	}
	for _, st := range AllStates() {
		line := st.Render(mono, g)
		if strings.ContainsRune(line, 0x1b) {
			t.Errorf("state %s rendered an escape sequence in mono: %q", st.Name, line)
		}
		for _, r := range line {
			if r > 0x7f {
				t.Errorf("state %s rendered non-ASCII %q in mono: %q", st.Name, r, line)
			}
		}
	}
}

// TestMonoStateIsDistinguishableByText is the mono contract's second half: the
// word alone separates all seven states.
func TestMonoStateIsDistinguishableByText(t *testing.T) {
	mono := NewTokens(TierMono, Dark)
	g := GlyphsFor(TierMono)
	seen := map[string]StateID{}
	rendered := map[string]StateID{}
	for _, st := range AllStates() {
		if strings.TrimSpace(st.Text) == "" {
			t.Fatalf("state %s has an empty text form", st.Name)
		}
		if other, dup := seen[st.Text]; dup {
			name, _ := StateOf(other)
			t.Fatalf("states %s and %s share the text %q", st.Name, name.Name, st.Text)
		}
		seen[st.Text] = st.ID
		line := st.Render(mono, g)
		if other, dup := rendered[line]; dup {
			name, _ := StateOf(other)
			t.Fatalf("states %s and %s render identically in mono: %q", st.Name, name.Name, line)
		}
		rendered[line] = st.ID
		if strings.ContainsRune(line, 0x1b) {
			t.Fatalf("state %s is styled in mono: %q", st.Name, line)
		}
	}
	if len(seen) != 7 {
		t.Fatalf("expected seven states, counted %d", len(seen))
	}
}

// TestTierDoesNotChangeVisibleWidth keeps the mono tier from being "garbage":
// colour must never change a line's width, so a layout computed once is correct
// at every tier.
func TestTierDoesNotChangeVisibleWidth(t *testing.T) {
	for _, tier := range []Tier{TierMono, Tier16, Tier256, TierTruecolor} {
		tokens := NewTokens(tier, Dark)
		g := GlyphsFor(tier)
		for _, role := range AllRoles() {
			plain := "muse is working"
			painted := tokens.EmphasisStyle(role).Render(plain)
			if got, want := ansi.StringWidth(painted), ansi.StringWidth(plain); got != want {
				t.Errorf("%s/%s: painted width %d, plain width %d", tier, role, got, want)
			}
		}
		for _, st := range AllStates() {
			line := st.Render(tokens, g)
			if got := ansi.StringWidth(line); got == 0 {
				t.Errorf("%s/%s: state rendered zero width", tier, st.Name)
			}
		}
	}
}

// TestThresholdsAreAdoptedFromShell is now an IDENTITY check, not an adoption
// check: after swarm-erj.70 the token file defines the layout numbers and shell.go
// re-exports them, so this asserts that the re-export still points at the token
// file's values. The adopted numbers are pinned underneath, so a change to any of
// them has to be a conscious edit to the design record rather than a quiet drift.
func TestThresholdsAreAdoptedFromShell(t *testing.T) {
	check := func(name string, got, shell, adopted int) {
		t.Helper()
		if got != shell {
			t.Errorf("%s: tokens say %d, the shell says %d", name, got, shell)
		}
		if got != adopted {
			t.Errorf("%s: adopted value changed to %d (recorded: %d)", name, got, adopted)
		}
	}
	check("full-layout threshold", ThresholdFullFrom, FullFrom, 80)
	check("rail-only threshold", ThresholdRailOnlyFrom, RailOnlyFrom, 24)
	check("rail width", ThresholdRailWidth, RailWidth, 9)
	check("chats width", ThresholdChatsWidth, ChatsWidth, 30)
}

// TestStateRolesMatchShellPalette ties the role table to the palette values.
//
// There is no longer a separate theme.go (swarm-erj.70 folded the chrome palette
// into tokens.go), so this is an identity check over one file's own table: it fails
// if a role stops reading the palette it claims to read.
func TestStateRolesMatchShellPalette(t *testing.T) {
	dark := NewTokens(Tier256, Dark)
	light := NewTokens(Tier256, Light)
	pairs := []struct {
		role Role
		d, l lipgloss.Color
	}{
		{RoleInk, Dark.PaneFG, Light.PaneFG},
		{RoleInkDim, Dark.PaneMuted, Light.PaneMuted},
		{RoleInkFaint, Dark.Rule, Light.Rule},
		{RoleAccent, Dark.Accent, Light.Accent},
		{RoleOK, Dark.Running, Light.Running},
		{RoleWarn, Dark.Waiting, Light.Waiting},
		{RoleSurface, Dark.PaneBG, Light.PaneBG},
		{RoleSurfaceEdge, Dark.Rule, Light.Rule},
	}
	for _, p := range pairs {
		if got := dark.colour256(p.role); got != p.d {
			t.Errorf("dark role %s = %s, shell palette says %s", p.role, got, p.d)
		}
		if got := light.colour256(p.role); got != p.l {
			t.Errorf("light role %s = %s, shell palette says %s", p.role, got, p.l)
		}
	}
}

// TestNoColourLiteralsOutsideTokens is the anti-drift guard: a colour number may
// only be written in tokens.go.
//
// After swarm-erj.70 there is no theme.go at all - the chrome palette lives in
// tokens.go with the state roles - and the surfaces lane has migrated its styles
// too, so the allowlist is now EMPTY: every colour number outside tokens.go fails
// this test. The map stays so the next exception has to be written down with its
// reason rather than added as a silent skip.
func TestNoColourLiteralsOutsideTokens(t *testing.T) {
	migrating := map[string]string{}
	literal := "lipgloss.Color("
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "tokens.go" {
			continue
		}
		if _, ok := migrating[name]; ok {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.Contains(line, literal) {
				t.Errorf("%s:%d writes a colour literal; use a role from tokens.go:\n\t%s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

func TestReducedMotion(t *testing.T) {
	if !ReducedMotion(envFrom(map[string]string{"NO_MOTION": "1"})) {
		t.Error("NO_MOTION=1 should still the animation")
	}
	if !ReducedMotion(envFrom(map[string]string{"TERM": "dumb"})) {
		t.Error("TERM=dumb should still the animation")
	}
	if ReducedMotion(envFrom(map[string]string{"TERM": "xterm-256color"})) {
		t.Error("an ordinary terminal should animate")
	}
}

func TestMotionCadencesAreTheDocumentedOnes(t *testing.T) {
	if TickInterval.Milliseconds() != 100 {
		t.Errorf("tick %v, want 100ms", TickInterval)
	}
	if PulseCycle.Milliseconds() != 400 {
		t.Errorf("pulse %v, want 400ms", PulseCycle)
	}
	if BarSmooth.Milliseconds() != 250 {
		t.Errorf("bar smoothing %v, want 250ms", BarSmooth)
	}
	if CaretBlink.Milliseconds() != 500 {
		t.Errorf("caret %v, want 500ms", CaretBlink)
	}
	if BusyDotPulse.Milliseconds() != 800 {
		t.Errorf("busy dot %v, want 800ms", BusyDotPulse)
	}
	if CountdownTick.Milliseconds() != 1000 || ElapsedTick.Milliseconds() != 1000 {
		t.Errorf("countdown %v / elapsed %v, want 1s", CountdownTick, ElapsedTick)
	}
	if SubPerceptual.Milliseconds() != 200 {
		t.Errorf("sub-perceptual %v, want 200ms", SubPerceptual)
	}
}

// chromeLines renders the header and status the single-column view shows, from
// the token layer, at 80 columns. It exists because model.go's View is owned by
// another lane this tranche: when that file can take a tier, this helper moves
// into the real view and the goldens keep their names.
func chromeLines(t Tokens) []string {
	g := GlyphsFor(t.Tier())
	s := stylesForTokens(t)
	header := s.header.Render(" "+g.Text(GlyphMuse)+" muse ") +
		"  " + s.muted.Render("session 01a2307b") +
		"  " + s.muted.Render("link: mock") +
		"  " + s.muted.Render("paired: no")
	sep := " " + g.Text(GlyphSep) + " "
	working, _ := StateOf(StateWorking)
	failed, _ := StateOf(StateFailed)
	mock, _ := StateOf(StateMock)
	return []string{
		header,
		"",
		s.user.Render("you") + "   hello Muse",
		s.assistant.Render("Muse") + "  the link is up",
		"",
		working.RenderWith(t, g, "4s"+sep+"esc to stop"),
		failed.RenderWith(t, g, "link is not registered"+sep+"press r"),
		mock.RenderWith(t, g, "nothing verified"),
	}
}

func TestGoldenChromeAtFourTiers(t *testing.T) {
	for _, tier := range allTiers {
		tier := tier
		// The one recorder owns the path and the header (swarm-51sj), so this test
		// states only the frame: the chrome, drawn at each tier.
		frame(t, tier, 80, "tokens-chrome", func(Tokens, Glyphs, Motion) []string {
			lines := chromeLines(NewTokens(tier, Dark))
			if len(lines) > 24 {
				t.Errorf("%s: %d lines, want <= 24", tier, len(lines))
			}
			return lines
		})
	}
}

// TestShellReExportsTheTokens makes the alias structural rather than numeric.
//
// The identity check above compares VALUES, so it cannot tell an alias from a copy
// whose number happens to match - setting shell.go's FullFrom back to a literal 80
// left it green. This reads the file instead: shell.go must assign each of these
// names to the token file's constant and must contain no numeric assignment for
// them. That is the same shape as the claim-word guard, and for the same reason: a
// property that only holds while two numbers agree is not a property.
func TestShellReExportsTheTokens(t *testing.T) {
	src, err := os.ReadFile("shell.go")
	if err != nil {
		t.Fatalf("read shell.go: %v", err)
	}
	text := string(src)
	for _, pair := range []struct{ shell, token string }{
		{"RailWidth", "ThresholdRailWidth"},
		{"ChatsWidth", "ThresholdChatsWidth"},
		{"FullFrom", "ThresholdFullFrom"},
		{"RailOnlyFrom", "ThresholdRailOnlyFrom"},
	} {
		// gofmt aligns the run of constants, so the separator can be more than one
		// space: the check is about the assignment, not about the padding.
		alias := regexp.MustCompile(`(?m)^\s*` + pair.shell + `\s*=\s*` + pair.token + `\s*$`)
		if !alias.MatchString(text) {
			t.Errorf("shell.go does not re-export %s from %s", pair.shell, pair.token)
		}
		for _, bad := range []string{pair.shell + " = 1", pair.shell + " = 2", pair.shell + " = 3",
			pair.shell + " = 4", pair.shell + " = 5", pair.shell + " = 6", pair.shell + " = 7",
			pair.shell + " = 8", pair.shell + " = 9", pair.shell + " = 0"} {
			if strings.Contains(text, bad) {
				t.Errorf("shell.go assigns %s a numeric literal; the value belongs in tokens.go", pair.shell)
			}
		}
	}
}
