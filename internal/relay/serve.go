package relay

import (
	"fmt"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// Server serves the verified relay tree to a local renderer on loopback only.
//
// It exists because a Space is a web page: the unblock technique (swarm-jlu
// phase 1) is a local HTTP server plus pixel in a split pane, and the page must
// come from an origin the embedded page can use. Nothing here binds anything
// but 127.0.0.1, and nothing is served that the snapshot has not verified.
type Server struct {
	ln     net.Listener
	srv    *http.Server
	mu     sync.RWMutex
	snap   *Snapshot
	closed bool
}

// NewServer starts a server on an ephemeral loopback port serving snap.
func NewServer(snap *Snapshot) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listening on loopback: %w", err)
	}
	s := &Server{ln: ln, snap: snap}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handle)
	s.srv = &http.Server{Handler: mux}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s, nil
}

// SetSnapshot swaps the snapshot a manifest change produced. A request in
// flight finishes against the snapshot it started with; the next one sees the
// new commit.
func (s *Server) SetSnapshot(snap *Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap = snap
}

// snapshot is the commit this server is serving. It is read under the lock so
// a manifest swap is never observed half-applied.
func (s *Server) snapshot() *Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// Port is the port the page is served on.
func (s *Server) Port() int {
	if tcp, ok := s.ln.Addr().(*net.TCPAddr); ok {
		return tcp.Port
	}
	return 0
}

// URL is a space's page URL.
func (s *Server) URL(slug string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/s/%s/%s", s.Port(), slug, IndexFile)
}

// Base is the server's origin.
func (s *Server) Base() string { return fmt.Sprintf("http://127.0.0.1:%d", s.Port()) }

// Close stops the server. It is safe to call twice.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	return s.srv.Close()
}

// handle serves /s/<slug>/<file>. Everything else is 404: there is no
// directory listing and no path that reaches outside a space's declared files.
func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "only GET and HEAD are served", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(path.Clean(r.URL.Path), "/"), "/")
	if len(parts) != 3 || parts[0] != "s" || parts[1] == "" || parts[2] == "" {
		http.Error(w, "not found: pages are at /s/<slug>/index.html", http.StatusNotFound)
		return
	}
	slug, name := parts[1], parts[2]
	s.mu.RLock()
	snap := s.snap
	s.mu.RUnlock()
	if snap == nil {
		http.Error(w, "no relay snapshot is loaded", http.StatusServiceUnavailable)
		return
	}
	raw, digest, err := snap.Verify(slug, name)
	if err != nil {
		// A file that disagrees with the manifest is refused, and the pane shows
		// the refusal rather than stale-or-new bytes under a page that looks
		// current. 409 is the honest code: the resource exists, this version of
		// it does not match what the commit point says.
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		switch name {
		case IndexFile:
			ct = "text/html; charset=utf-8"
		case SpaceFile:
			ct = "application/json"
		case IconFile:
			ct = "image/webp"
		default:
			ct = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	// The digest is the manifest's, so a page that loaded is a page this
	// snapshot verified; it also makes the served bytes checkable by eye.
	w.Header().Set("X-Relay-Sha256", digest)
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(raw)
}
