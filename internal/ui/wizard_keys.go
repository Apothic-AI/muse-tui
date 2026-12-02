package ui

// The keys each wizard screen says it has (swarm-otte).
//
// The rule this file exists for: a footer or a sentence must not name a keystroke
// the screen does not bind. A person who types the word the screen just printed and
// gets nothing has been lied to by the copy, and that is the same defect class as a
// sentence claiming a state the app does not hold.
//
// So the key set is DATA, one entry per screen, and a test reads every frame that
// screen can draw and fails if it names a key outside the set. The copy can change;
// the set has to change with it.

import (
	"sort"
	"strings"
)

// ScreenKeys is the set of keystrokes one screen binds, as data.
type ScreenKeys struct {
	Step wizardKeysStep
	Keys []string
}

// wizardKeysStep names a screen. It is a local type so this table cannot drift into
// being a second copy of the route's step ids.
type wizardKeysStep string

const (
	keysReadiness  wizardKeysStep = "S0 readiness"
	keysBluetooth  wizardKeysStep = "S1 bluetooth"
	keysProvision  wizardKeysStep = "S2 provisioning"
	keysToken      wizardKeysStep = "S3 token"
	keysElevation  wizardKeysStep = "G1 elevation"
	keysPairing    wizardKeysStep = "S4 pairing"
	keysRegister   wizardKeysStep = "S5 registration"
	keysVerify     wizardKeysStep = "S6 verification"
	keysDone       wizardKeysStep = "S7 done"
	keysCtrlCQuits                = "ctrl+c"
)

// screenKeyTable is every screen's bound keys. It is asserted against the handlers by
// the guard test, so an entry here that no handler implements fails there.
var screenKeyTable = []ScreenKeys{
	{keysReadiness, []string{"enter", "esc", keysCtrlCQuits}},
	{keysBluetooth, []string{"enter", "esc", keysCtrlCQuits}},
	{keysProvision, []string{"enter", "esc", "r", keysCtrlCQuits}},
	// r replaces an already-recorded token; enter validates and hands the paste on.
	{keysToken, []string{"enter", "esc", "r", "ctrl+v", "ctrl+shift+v", keysCtrlCQuits}},
	{keysElevation, []string{"esc", "r", keysCtrlCQuits}},
	{keysPairing, []string{"esc", "r", "p", "v", keysCtrlCQuits}},
	{keysRegister, []string{"esc", "r", keysCtrlCQuits}},
	{keysVerify, []string{"esc", "r", "p", keysCtrlCQuits}},
	{keysDone, []string{"enter", "esc", keysCtrlCQuits}},
}

// has reports whether the screen binds a key.
func (s ScreenKeys) has(key string) bool {
	for _, k := range s.Keys {
		if k == key {
			return true
		}
	}
	return false
}

// sortedKeys is the set as a stable list, for a failure message.
func (s ScreenKeys) sortedKeys() []string {
	out := append([]string{}, s.Keys...)
	sort.Strings(out)
	return out
}

// keysFor is one screen's set.
func keysFor(step wizardKeysStep) ScreenKeys {
	for _, set := range screenKeyTable {
		if set.Step == step {
			return set
		}
	}
	return ScreenKeys{Step: step}
}

// keyMentionsIn finds the keystrokes a piece of copy names.
//
// Two shapes count, and the copy is expected to use one of them: "press <key>", and
// the named keys every terminal knows (esc, enter, ctrl+c, ctrl+v and the paste
// variants). A bare letter in prose is not read as a key - that is how "a" or "I"
// would become false positives, and it is why the convention is "press x".
func keyMentionsIn(text string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(key string) {
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, key)
	}
	lower := strings.ToLower(text)
	for _, named := range []string{"ctrl+shift+v", "ctrl+v", "ctrl+c", "ctrl+l", "esc", "enter", "tab"} {
		// Word-bounded: "tab" is not a key mention inside "stable", and a scanner that
		// says it is would force the copy to avoid ordinary words.
		if containsWord(lower, named) {
			add(named)
		}
	}
	// "press x" and "press x," - the key is the token straight after "press".
	words := strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '+'
	})
	for i, word := range words {
		if word != "press" || i+1 >= len(words) {
			continue
		}
		next := words[i+1]
		if len([]rune(next)) == 1 || next == "esc" || next == "enter" || strings.HasPrefix(next, "ctrl+") {
			add(next)
		}
	}
	return out
}

// containsWord reports whether text contains word as a whole word.
func containsWord(text, word string) bool {
	for _, field := range strings.FieldsFunc(text, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '+'
	}) {
		if field == word {
			return true
		}
	}
	return false
}
