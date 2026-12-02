package wizard

// The SDK token's shape, and what to say when a paste does not match it
// (docs/design/wizard.md S3; swarm-erj.59).
//
// Two rules govern this file and neither is ours to soften:
//
//   - the shape is the SDK's own (musegadget/config.py:41-42), not an
//     approximation: mgst_ + 42 canonical base64url characters + one final
//     character drawn from the set a 32-byte digest ends with. A truncated paste
//     is caught here, before any handoff, because the pairing step would
//     otherwise spend a Bluetooth window discovering it.
//   - nothing in this file returns, logs or keeps the token. It answers "is this
//     shape acceptable" and produces a fingerprint; the value itself travels in
//     provision.Secret, which cannot be printed.
//
// There is no server-side check to mirror: Muse validates the token when the
// gadget pairs (pair.py:112-126), so a well-shaped token earns the honest pending
// sentence below and never a green check.

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// The token's arithmetic, as config.py states it. TokenPrefix itself lives in
// document.go, beside the refusal that uses it: one constant, two readers.
const (
	// TokenLen is the whole token's length, prefix included.
	TokenLen = 48
	// TokenBodyLen is how many base64url characters follow the prefix, before
	// the final character that carries the digest's tail.
	TokenBodyLen = 42
	// TokenFinalAlphabet is the set the last character is drawn from: the
	// characters a 32-byte digest's low bits can encode. Anything else is a
	// paste that lost its tail.
	TokenFinalAlphabet = "AEIMQUYcgkosw048"
)

// TokenReject names why a paste is not a token. The zero value is acceptance.
type TokenReject int

const (
	// TokenAccepted is a well-shaped token.
	TokenAccepted TokenReject = iota
	// TokenEmpty is nothing pasted.
	TokenEmpty
	// TokenWrongPrefix is a paste that is not an SDK token at all.
	TokenWrongPrefix
	// TokenShort is a paste that was cut off.
	TokenShort
	// TokenLong is a paste with something extra on the end.
	TokenLong
	// TokenNotBase64 is a character a token never contains.
	TokenNotBase64
	// TokenFinalCharacter is a right-length paste whose last character cannot
	// end a token: the classic symptom of a selection that stopped one short and
	// picked up whatever came next.
	TokenFinalCharacter
)

// TokenProblem is a rejection with the detail its sentence needs. The details are
// numbers and positions, never the token: a position index reveals nothing, a
// character would.
type TokenProblem struct {
	Reject   TokenReject
	Length   int // what was pasted, in characters
	Position int // the offending 1-based position, 0 when there is none
}

// Accepted reports whether the paste may be handed on.
func (p TokenProblem) Accepted() bool { return p.Reject == TokenAccepted }

// CheckToken applies the SDK's rule to a paste and returns the trimmed value it
// would accept. Whitespace around the value is tolerated - a terminal paste is
// often on its own line - but whitespace inside it is not.
func CheckToken(paste string) (string, TokenProblem) {
	value := strings.TrimSpace(paste)
	length := len([]rune(value))
	if value == "" {
		return "", TokenProblem{Reject: TokenEmpty}
	}
	if !strings.HasPrefix(value, TokenPrefix) {
		return "", TokenProblem{Reject: TokenWrongPrefix, Length: length}
	}
	// These two branches are load-bearing twice over, and removing them is not a
	// cosmetic mutation: they reject a wrong-length paste AND they keep the rune
	// loop below inside the string, so a 46-character paste panics rather than
	// returning a sentence. That is how the mutation showed itself in testing.
	if length < TokenLen {
		return "", TokenProblem{Reject: TokenShort, Length: length}
	}
	if length > TokenLen {
		return "", TokenProblem{Reject: TokenLong, Length: length}
	}
	runes := []rune(value)
	for i := len(TokenPrefix); i < TokenLen-1; i++ {
		if !isBase64URL(runes[i]) {
			return "", TokenProblem{Reject: TokenNotBase64, Length: length, Position: i + 1}
		}
	}
	last := runes[TokenLen-1]
	if !strings.ContainsRune(TokenFinalAlphabet, last) {
		return "", TokenProblem{Reject: TokenFinalCharacter, Length: length, Position: TokenLen}
	}
	return value, TokenProblem{Reject: TokenAccepted, Length: length}
}

// isBase64URL reports whether r belongs to the canonical base64url alphabet.
func isBase64URL(r rune) bool {
	switch {
	case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		return true
	case r == '-' || r == '_':
		return true
	}
	return false
}

// CanBeTokenBody reports whether a prefix of a paste is still compatible with
// the rule, so the field can say "this cannot be right" while the person types
// without claiming it is complete.
func CanBeTokenBody(paste string) bool {
	value := strings.TrimSpace(paste)
	if value == "" {
		return true
	}
	if !strings.HasPrefix(TokenPrefix, value) && !strings.HasPrefix(value, TokenPrefix) {
		return false
	}
	runes := []rune(value)
	body := len(TokenPrefix)
	if len(runes) <= body {
		return true
	}
	for i := body; i < len(runes); i++ {
		if i == TokenLen-1 {
			return strings.ContainsRune(TokenFinalAlphabet, runes[i])
		}
		if !isBase64URL(runes[i]) {
			return false
		}
	}
	return true
}

// TokenFingerprint is the only form of a token this app records or shows: the
// length and a sha256 prefix, which tells two tokens apart and is useless to
// anyone who reads it. The shape is the document's (FingerprintPattern); the SDK
// prints the same digest in provision.Secret.DisplayForm, whose wording this app
// uses in diagnostics - one digest, two audiences.
func TokenFingerprint(token string) string {
	digest := sha256.Sum256([]byte(token))
	return "48 chars, sha256 " + hex.EncodeToString(digest[:])[:8]
}

// TokenPending is the sentence a well-shaped token earns. It is not a check:
// Muse validates only at pairing, so a tick here would be a claim nobody verified.
const TokenPending = "Token format looks right. Muse will check it when the device pairs."

// TokenRejectedAtPairing is the sentence for a token Muse refused at pairing time.
const TokenRejectedAtPairing = "Muse rejected this token when the device paired"

// TokenChangedAfterPairing is the sentence for a token that differs from the one
// this machine paired with.
const TokenChangedAfterPairing = "This is a different token from the one this machine paired with"

// Say is what a rejection tells the person: what is wrong, and what to do about
// it. The wording is per-cause because "that isn't a token" is useless advice to
// someone whose paste lost its last character, and because four different causes
// need four different fixes.
func (p TokenProblem) Say() (what, do string) {
	switch p.Reject {
	case TokenEmpty:
		return "nothing pasted yet", "paste the token with ctrl+shift+v, or type it"
	case TokenWrongPrefix:
		return "that is not an SDK token", "SDK tokens start with mgst_; copy it again from gadgets.muse.ai, Account then SDK tokens"
	case TokenShort:
		return "that paste was cut off", "it is " + itoa(p.Length) + " characters and a token is 48; copy it again"
	case TokenLong:
		return "that paste has extra characters", "it is " + itoa(p.Length) + " characters and a token is 48; copy just the token"
	case TokenNotBase64:
		return "character " + itoa(p.Position) + " of that is not one a token contains", "copy it again from gadgets.muse.ai"
	case TokenFinalCharacter:
		return "that paste ends at the wrong character", "a selection that stops one short looks like this; copy it again"
	}
	return "", ""
}

// itoa is strconv.Itoa without the import, kept local because this package's
// only other use of strconv is in the step frame.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	negative := n < 0
	if negative {
		n = -n
	}
	digits := make([]byte, 0, 8)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if negative {
		return "-" + string(digits)
	}
	return string(digits)
}
