package relay

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RefreshRequest is what this side asked Muse for, and when.
//
// This is the whole of the refresh contract on the vici side: write a file,
// show when it was written, and stop claiming anything about what happens next.
// Whether Muse runs on demand or at the next scheduled pass is Muse's decision
// and is not confirmed, so no panel may say "syncing" or "coming soon".
type RefreshRequest struct {
	Path        string
	RequestedAt time.Time
	Content     string
}

// WriteRefreshRequest asks Muse for a sync. It creates or truncates the request
// file and writes one line; it never touches the synced tree.
func WriteRefreshRequest(stateRoot string, now time.Time) (RefreshRequest, error) {
	if strings.TrimSpace(stateRoot) == "" {
		return RefreshRequest{}, errors.New("no state directory to write the refresh request into")
	}
	path := RefreshRequestPath(stateRoot)
	content := fmt.Sprintf("requested %s by muse-tui\n", now.UTC().Format(time.RFC3339))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return RefreshRequest{}, err
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return RefreshRequest{}, err
	}
	return RefreshRequest{Path: path, RequestedAt: now.UTC(), Content: content}, nil
}

// ReadRefreshRequest reads the request file back. ok is false when no request
// has been made; a malformed file is a request whose time cannot be read, which
// is reported rather than hidden.
func ReadRefreshRequest(stateRoot string) (RefreshRequest, bool, error) {
	path := RefreshRequestPath(stateRoot)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RefreshRequest{}, false, nil
		}
		return RefreshRequest{}, false, err
	}
	req := RefreshRequest{Path: path, Content: string(raw)}
	fields := strings.Fields(string(raw))
	for i, f := range fields {
		if f != "requested" || i+1 >= len(fields) {
			continue
		}
		if at, err := time.Parse(time.RFC3339, fields[i+1]); err == nil {
			req.RequestedAt = at
			return req, true, nil
		}
		return req, true, fmt.Errorf("%s does not carry a parseable RFC3339 time", path)
	}
	return req, true, fmt.Errorf("%s carries no 'requested <time>' line", path)
}

// Answered reports whether the snapshot was generated after the request, i.e.
// whether a sync has happened since this side asked.
//
// "Answered" is a fact about two timestamps in files this side can read. It is
// not a promise that Muse acted on the request rather than on its schedule.
func Answered(snap *Snapshot, req RefreshRequest) bool {
	if snap == nil || req.RequestedAt.IsZero() || snap.GeneratedAt.IsZero() {
		return false
	}
	return snap.GeneratedAt.After(req.RequestedAt)
}
