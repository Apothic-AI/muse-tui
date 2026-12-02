package ui

// The claim words (docs/design/design-system.md section 12, wizard.md section 6;
// swarm-erj.62).
//
// Three words can only be true when facts back them: "linked" needs the four
// facts, "verified" needs a real reply over real Link, and "live" needs a real
// transport. Everything else in the UI may not type them, which is why they live
// here and in the two tables (states.go, tags.go) and nowhere else - and why a
// test walks the package's own source to check it.
//
// The rule this file exists for: a mock run may say any of these words only with
// "mock" in the same breath. A rehearsal that says "linked" without it is a
// developer being told something the app cannot know.

import (
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// claimWords are the words that assert a fact about Muse. The guard test reads
// this list, so it is the single definition of "a claim".
func claimWords() []string { return []string{"linked", "verified", "live"} }

// ClaimFor is the one sentence a level may say about itself. Mock is qualified in
// the sentence itself, so a caller that forgets the tag cannot produce a bare
// claim: the word and the qualifier arrive together.
func ClaimFor(level wizard.Level) string {
	switch level {
	case wizard.LevelLinked:
		return "real - paired - registered"
	case wizard.LevelPairedNotRegistered:
		return "paired - not registered - not linked"
	case wizard.LevelTransportNotStarted:
		return "paired - transport not started - not linked"
	case wizard.LevelMock:
		return wizard.MockTerminal
	}
	return "not linked"
}

// MockQualified puts the qualification on a sentence that makes a claim, once.
// It is idempotent: a sentence that already says mock is returned unchanged, so
// calling it twice cannot produce "mock mock".
func MockQualified(sentence string) string {
	lower := strings.ToLower(sentence)
	if strings.Contains(lower, "mock") {
		return sentence
	}
	if !hasClaimWord(sentence) {
		return sentence
	}
	return "mock link - " + sentence
}

// hasClaimWord reports whether a sentence makes a claim at all.
func hasClaimWord(sentence string) bool {
	for _, word := range claimWords() {
		if hasWordIn(sentence, word) {
			return true
		}
	}
	return false
}

// hasWordIn reports whether text carries word as a whole word.
func hasWordIn(text, word string) bool {
	for _, f := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	}) {
		if f == word {
			return true
		}
	}
	return false
}

// linkedWordIn is the older name the wizard entry uses; it now delegates, so
// there is one tokeniser rather than two that could disagree.
func linkedWordIn(text string) bool { return hasWordIn(text, "linked") }
