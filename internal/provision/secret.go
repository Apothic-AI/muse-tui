package provision

// The SDK token, and the one rule that governs it (swarm-erj.48).
//
// The token is a credential. Three things are true of it and none is a style
// choice:
//
//   - it reaches the installer through that installer's own terminal prompt,
//     never through argv (world-readable /proc/<pid>/cmdline) and never through
//     the environment (pkexec strips it, and install.sh never reads it);
//   - this app never writes it anywhere: not to provision.json, not to the
//     diagnostics log, not to a transcript;
//   - the only form this app may display or log is the length plus a sha256
//     prefix, which is enough to tell two tokens apart and useless to anyone
//     who reads it (the SDK prints exactly this form, config.py:110-118).
//
// The type below exists to make the second and third rule hard to break by
// accident: a Secret formats as its display form in every verb, including
// %v/%s/%q/%x and GoString, so the only way to leak it is to deliberately call
// Raw(), which is used in exactly one place - the reply typed into the
// privileged child's terminal (pty_linux.go).

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// TokenPrefix is what every Muse SDK token starts with. It is also the check
// that produces the token-rejected sentence, so it lives beside it.
const TokenPrefix = "mgst_"

// TokenLength is the length a Muse SDK token has. config.py's ValueError names
// both the prefix and this figure, which is why the sentence quotes them.
const TokenLength = 48

// Secret is a credential that cannot be printed.
type Secret struct {
	value string
}

// NewSecret wraps a token. It does not validate: an invalid token must be
// rejected with a sentence, and that is ValidToken's job at the paste site.
func NewSecret(value string) Secret { return Secret{value: value} }

// Raw is the credential itself. It exists for one caller: the reply typed at
// the installer's own /dev/tty prompt. Nothing logs its return value.
func (s Secret) Raw() string { return s.value }

// IsZero reports whether no token was set.
func (s Secret) IsZero() bool { return s.value == "" }

// ValidToken reports whether a pasted string could be a Muse SDK token, and
// why not when it could not.
func ValidToken(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ErrToken
	}
	if !strings.HasPrefix(trimmed, TokenPrefix) {
		return ErrToken
	}
	if len(trimmed) != TokenLength {
		return ErrToken
	}
	return nil
}

// DisplayForm is the only form this app may show or log: the length and a
// sha256 prefix, so a person can tell which token is in use without the token
// being recoverable.
func (s Secret) DisplayForm() string {
	if s.value == "" {
		return "no token set"
	}
	return DisplayForm(s.value)
}

// DisplayForm is DisplayForm for a raw string, so a caller that has not built a
// Secret yet cannot reach for fmt by mistake.
func DisplayForm(value string) string {
	digest := sha256.Sum256([]byte(value))
	prefix := hex.EncodeToString(digest[:])[:8]
	return fmt.Sprintf("%d characters, sha256 %s", len(value), prefix)
}

// Every formatting verb goes to the display form. A credential that can be
// printed with %v is a credential that will be, in a log line nobody reviewed.
func (s Secret) String() string                { return s.DisplayForm() }
func (s Secret) GoString() string              { return s.DisplayForm() }
func (s Secret) Format(f fmt.State, verb rune) { fmt.Fprint(f, s.DisplayForm()) }

// MarshalJSON refuses rather than redacting: a redacted value written to disk
// would still be a token-shaped field in a file, and the next reader would
// assume it is the real one. A field that can never be set cannot be leaked.
func (s Secret) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("provision: a Secret must never be serialised")
}

// UnmarshalJSON refuses for the same reason: nothing may read a token off disk
// through this type, because this app never writes one.
func (s *Secret) UnmarshalJSON([]byte) error {
	return fmt.Errorf("provision: a Secret must never be read from disk")
}
