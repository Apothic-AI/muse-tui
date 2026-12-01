package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Themes are flat and quiet: each surface sits one step from its neighbour and
// nothing is decorative. Colour is never the only carrier of meaning — every
// state the shell draws also has a word or a marker next to it, so a monochrome
// terminal, a screen reader, or a colour-blind eye loses no information.
type ThemeName string

const (
	ThemeDark   ThemeName = "dark"
	ThemeLight  ThemeName = "light"
	ThemeSystem ThemeName = "system"
)

// Palette is one theme's colour set as 256-colour indices.
type Palette struct {
	Name string
	Dark bool

	// Rail: the narrow icon column.
	RailBG       lipgloss.Color
	RailFG       lipgloss.Color
	RailActiveBG lipgloss.Color
	RailActiveFG lipgloss.Color

	// Chats column.
	ColumnBG       lipgloss.Color
	ColumnFG       lipgloss.Color
	ColumnMuted    lipgloss.Color
	ColumnActiveBG lipgloss.Color
	ColumnActiveFG lipgloss.Color

	// Conversation pane and its chrome.
	PaneBG    lipgloss.Color
	PaneFG    lipgloss.Color
	PaneMuted lipgloss.Color

	// Rule is the divider between surfaces: one step from the pane beside it.
	Rule lipgloss.Color

	// State accents. Each one is backed by a word in the UI, never by hue
	// alone.
	Running lipgloss.Color
	Waiting lipgloss.Color
	Accent  lipgloss.Color
}

// Dark is the default: neutral greys with a single accent, flat steps between
// rail (236), column (234) and pane (232).
var Dark = Palette{
	Name: "dark", Dark: true,
	RailBG: "236", RailFG: "252", RailActiveBG: "238", RailActiveFG: "255",
	ColumnBG: "234", ColumnFG: "252", ColumnMuted: "245",
	ColumnActiveBG: "236", ColumnActiveFG: "255",
	PaneBG: "232", PaneFG: "252", PaneMuted: "245",
	Rule: "238", Running: "114", Waiting: "221", Accent: "111",
}

// Light mirrors the dark set one step at a time in the other direction: rail
// 253, column 254, pane 255.
var Light = Palette{
	Name: "light", Dark: false,
	RailBG: "253", RailFG: "238", RailActiveBG: "251", RailActiveFG: "232",
	ColumnBG: "254", ColumnFG: "238", ColumnMuted: "244",
	ColumnActiveBG: "252", ColumnActiveFG: "232",
	PaneBG: "255", PaneFG: "236", PaneMuted: "244",
	Rule: "250", Running: "28", Waiting: "130", Accent: "62",
}

// resolveTheme turns a requested theme name into a palette. "system" reads the
// terminal's own light/dark answer from COLORFGBG (the last field is the
// background index; >= 7 is light) and otherwise stays on dark, which is this
// app's default. An unknown name is dark, and never an empty palette.
func resolveTheme(name, colorfgbg string) Palette {
	switch ThemeName(strings.ToLower(strings.TrimSpace(name))) {
	case ThemeLight:
		return Light
	case ThemeSystem:
		if strings.TrimSpace(colorfgbg) != "" {
			fields := strings.Split(colorfgbg, ";")
			if bg := strings.TrimSpace(fields[len(fields)-1]); bg != "" {
				// Classic ANSI: 0-6 dark, 7-15 light.
				switch bg {
				case "7", "8", "9", "10", "11", "12", "13", "14", "15":
					return Light
				}
			}
		}
		return Dark
	default:
		return Dark
	}
}

// shellStyles turns a palette into the reusable styles the shell paints with.
// Blocks are styled after their text is laid out, so styling can never change a
// line's width.
type shellStyles struct {
	rail, railActive         lipgloss.Style
	column, columnTitle      lipgloss.Style
	columnMuted, columnRule  lipgloss.Style
	columnActive             lipgloss.Style
	menuCursor               lipgloss.Style
	pane, paneMuted          lipgloss.Style
	divider                  lipgloss.Style
	running, waiting, accent lipgloss.Style
}

func stylesFor(p Palette) shellStyles {
	base := lipgloss.NewStyle().Background(p.PaneBG).Foreground(p.PaneFG)
	return shellStyles{
		rail:         lipgloss.NewStyle().Background(p.RailBG).Foreground(p.RailFG),
		railActive:   lipgloss.NewStyle().Background(p.RailActiveBG).Foreground(p.RailActiveFG).Bold(true),
		column:       lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.ColumnFG),
		columnTitle:  lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.ColumnMuted).Bold(true),
		columnMuted:  lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.ColumnMuted),
		columnRule:   lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.Rule),
		columnActive: lipgloss.NewStyle().Background(p.ColumnActiveBG).Foreground(p.ColumnActiveFG).Bold(true),
		menuCursor:   lipgloss.NewStyle().Background(p.ColumnActiveBG).Foreground(p.Accent).Bold(true),
		pane:         base,
		paneMuted:    lipgloss.NewStyle().Background(p.PaneBG).Foreground(p.PaneMuted),
		divider:      lipgloss.NewStyle().Background(p.PaneBG).Foreground(p.Rule),
		running:      lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.Running).Bold(true),
		waiting:      lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.Waiting).Bold(true),
		accent:       lipgloss.NewStyle().Background(p.ColumnBG).Foreground(p.Accent).Bold(true),
	}
}
