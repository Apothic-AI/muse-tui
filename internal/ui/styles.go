package ui

// The single-column chrome's style set, built from roles.
//
// Nothing here names a colour: every style asks tokens.go for a role, and the
// tier decides what that role becomes. In mono every style is weightless and
// colourless, and the input's box is drawn with ASCII, so a monochrome terminal
// gets a plain but complete chrome rather than escape-code soup.
//
// The package-level names below are what model.go already paints with, so this
// file stays a vocabulary change, not a rewrite of the view.

import "github.com/charmbracelet/lipgloss"

// uiStyles is one tier's resolved style set.
type uiStyles struct {
	muted, header, user, assistant, tool, failure, warn, err lipgloss.Style

	// input is the composer's box. It is tokens.InputStyle and nothing else: the
	// shape decision (rounded or ASCII) belongs to the token layer, and a second
	// copy of the style here is what kept a rounded box in monochrome frames.
	input lipgloss.Style
}

// stylesForTokens resolves the chrome for a tier. It never reads the
// environment: the caller passes the tier in.
func stylesForTokens(t Tokens) uiStyles {
	muted := t.Style(RoleInkDim)
	header := t.EmphasisStyle(RoleAccent).Background(t.Colour(RoleAccentSoft)).Padding(0, 1)
	if !t.Tier().HasColour() {
		// Mono: padding is layout and stays; weight and colour go.
		header = lipgloss.NewStyle().Padding(0, 1)
	}
	// The composer's box is not built here. tokens.InputStyle owns it, because a
	// second copy of this style is what kept a rounded box in monochrome frames:
	// the copy is what the shell painted, so the token set's ASCII border was true
	// of the method and false of the screen (swarm-erj.33, swarm-mueb). .69's
	// tier-resolved borderFor call and this decision agree; only one of them may
	// hold the style.
	failure := t.EmphasisStyle(RoleError)
	if t.Bolds() {
		failure = failure.Underline(true)
	}
	return uiStyles{
		muted:     muted,
		header:    header,
		user:      t.EmphasisStyle(RoleInk),
		assistant: t.EmphasisStyle(RoleAccent),
		tool:      t.EmphasisStyle(RoleOK),
		failure:   failure,
		warn:      t.EmphasisStyle(RoleWarn),
		err:       t.EmphasisStyle(RoleError),
		input:     t.InputStyle(),
	}
}

// defaultStyles is what the chrome paints with in this process.
var defaultStyles = stylesForTokens(defaultTokens)

var (
	muted = defaultStyles.muted

	headerStyle = defaultStyles.header

	userStyle = defaultStyles.user

	assistantStyle = defaultStyles.assistant

	toolStyle = defaultStyles.tool

	// failureStyle marks an extension reply that came back ok:false. It must
	// never be mistakable for the green success style: in a colour tier it is
	// red and underlined, in mono it is the word "failed".
	failureStyle = defaultStyles.failure

	// warnStyle marks a deliberate non-error outcome, such as a cancelled
	// write or a pending confirmation: attention, not failure.
	warnStyle = defaultStyles.warn

	errStyle = defaultStyles.err
)
