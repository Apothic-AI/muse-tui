package acp

// A stored session id whose chat Muse no longer has is a REQUEST the client can
// act on - mint a fresh chat - and not a fault. muse-core answers it with a
// typed JSON-RPC error instead of a bare ValueError (swarm-c8b4), and this file
// is the client's half of that contract: one code, one question, so a caller
// never has to match on a sentence.

import (
	"errors"
	"fmt"
)

// MissingSessionCode is resource-not-found, with the session id in the error's
// data. muse-core raises it from session/load and session/prompt when the id
// names no chat on the Link side.
const MissingSessionCode = -32002

// IsMissingSession reports whether err is the core's "no such chat" answer.
//
// The distinction decides something a sentence cannot: a missing chat may be
// FORGOTTEN (the stored id will never load), while a load that failed because
// the link was unpaired or the core restarted must keep the id, since the chat
// may still be there.
func IsMissingSession(err error) bool {
	var rpc *rpcError
	return errors.As(err, &rpc) && rpc.Code == MissingSessionCode
}

// MissingSession builds the error the core answers for an unknown chat. It is
// exported so a test can hand a caller the same shape the wire carries, rather
// than a lookalike string that could drift from it.
func MissingSession(sessionID string) error {
	return &rpcError{
		Code:    MissingSessionCode,
		Message: fmt.Sprintf("no Muse side chat with id %s", sessionID),
	}
}
