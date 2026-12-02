package wizard

// The token's shape rule (swarm-erj.59). These are the cases the bead names, plus
// the two that decide whether the rule is the SDK's or an approximation of it.

import (
	"strings"
	"testing"
	"time"
)

// tokenOf builds a token with the given body and final character.
func tokenOf(body string, final rune) string {
	return TokenPrefix + body + string(final)
}

// goodToken is a well-shaped token: mgst_, 42 base64url characters, and a final
// character from the digest's tail alphabet.
func goodToken() string { return tokenOf(strings.Repeat("A", TokenBodyLen), 'A') }

// The acceptance table: a 48-character token is accepted, and a 47, a 49, a wrong
// prefix and a non-canonical last character each get their own rejection.
func TestTokenShapeTable(t *testing.T) {
	good := goodToken()
	cases := []struct {
		name string
		in   string
		want TokenReject
	}{
		{"48 characters", good, TokenAccepted},
		{"47 characters", good[:47], TokenShort},
		{"49 characters", good + "A", TokenLong},
		{"wrong prefix", "mgss_" + good[5:], TokenWrongPrefix},
		{"no prefix", good[5:], TokenWrongPrefix},
		{"non-canonical last character", good[:47] + "B", TokenFinalCharacter},
		{"base64url character inside the body", TokenPrefix + strings.Repeat("A", 10) + "+" + strings.Repeat("A", 31) + "A", TokenNotBase64},
		{"empty", "", TokenEmpty},
		{"whitespace only", "   ", TokenEmpty},
		{"surrounding newline is tolerated", "\n" + good + "\n", TokenAccepted},
	}
	for _, c := range cases {
		got, problem := CheckToken(c.in)
		if problem.Reject != c.want {
			t.Errorf("%s: reject = %v, want %v", c.name, problem.Reject, c.want)
		}
		if c.want == TokenAccepted {
			if got != good {
				t.Errorf("%s: accepted %q, want the trimmed token", c.name, got)
			}
			continue
		}
		if got != "" {
			t.Errorf("%s: a rejected paste returned %q; it must return nothing", c.name, got)
		}
	}
}

// Every rejection says something different, because four causes need four fixes.
func TestTokenRejectionsAreDistinctSentences(t *testing.T) {
	seen := map[string]TokenReject{}
	for _, reject := range []TokenReject{
		TokenEmpty, TokenWrongPrefix, TokenShort, TokenLong, TokenNotBase64, TokenFinalCharacter,
	} {
		what, do := TokenProblem{Reject: reject, Length: 46, Position: 7}.Say()
		if what == "" || do == "" {
			t.Fatalf("%v has no sentence", reject)
		}
		line := what + " - " + do
		if prev, ok := seen[line]; ok {
			t.Fatalf("%v and %v share the sentence %q", prev, reject, line)
		}
		seen[line] = reject
	}
	if _, do := (TokenProblem{Reject: TokenAccepted}).Say(); do != "" {
		t.Fatal("an accepted token has a rejection sentence")
	}
}

// The rejection sentence may carry positions and lengths, never characters: a
// position index reveals nothing, a character would narrow a 48-character secret.
func TestRejectionNeverQuotesThePaste(t *testing.T) {
	paste := TokenPrefix + strings.Repeat("A", 10) + "+" + strings.Repeat("A", 31) + "A"
	_, problem := CheckToken(paste)
	what, do := problem.Say()
	line := what + " " + do
	for i := 0; i+4 <= len(paste); i++ {
		if strings.Contains(line, paste[i:i+4]) {
			t.Fatalf("the sentence quotes the paste (%q appears in %q)", paste[i:i+4], line)
		}
	}
}

// The fingerprint is the document's shape and carries nothing of the token.
func TestTokenFingerprintIsTheDocumentShape(t *testing.T) {
	one := TokenFingerprint(goodToken())
	if !FingerprintPattern.MatchString(one) {
		t.Fatalf("fingerprint %q does not match %v", one, FingerprintPattern)
	}
	other := TokenFingerprint(tokenOf(strings.Repeat("A", TokenBodyLen), 'E'))
	if one == other {
		t.Fatalf("two tokens share the fingerprint %q", one)
	}
	for i := 0; i+4 <= len(goodToken()); i++ {
		if strings.Contains(one, goodToken()[i:i+4]) && i >= len(TokenPrefix) {
			t.Fatalf("the fingerprint quotes the token: %q", goodToken()[i:i+4])
		}
	}
}

// The document takes the fingerprint and refuses the token itself. This is the
// boundary the screen must not weaken to make itself simpler.
func TestDocumentTakesTheFingerprintAndRefusesTheToken(t *testing.T) {
	doc := NewDocument()
	if err := doc.RecordToken(goodToken(), time.Unix(0, 0)); err == nil {
		t.Fatal("RecordToken accepted a raw token")
	}
	if err := doc.RecordToken(TokenFingerprint(goodToken()), time.Unix(0, 0)); err != nil {
		t.Fatalf("RecordToken refused a fingerprint: %v", err)
	}
	if !doc.Has(Token) {
		t.Fatal("the token step was not recorded")
	}
	if got := doc.Evidence[Token].Fingerprint; got != TokenFingerprint(goodToken()) {
		t.Fatalf("stored fingerprint %q", got)
	}
}

// A partial paste is still compatible while the person types, and stops being so
// the moment a character cannot belong to a token.
func TestCanBeTokenBody(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"m", true},
		{"mgst", true},
		{"mgst_", true},
		{"mgst_AAA", true},
		{"mgx", false},
		{"mgst_AA+A", false},
		{TokenPrefix + strings.Repeat("A", 42) + "B", false},
	}
	for _, c := range cases {
		if got := CanBeTokenBody(c.in); got != c.want {
			t.Errorf("CanBeTokenBody(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
