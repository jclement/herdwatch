// Package server is everything herdwatch-gui does except open a window: it
// collects on an interval with internal/watch, and serves the page and its
// frames over HTTP, either to the native window in-process or to a browser.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/jclement/herdwatch/internal/watch"
)

//go:embed web
var web embed.FS

// Collect returns the next state, as the TUI's collector and demo do.
type Collect func(context.Context) *watch.State

// Server holds the latest frame and hands it to every viewer, so viewers
// never cause collection: the herdr calls are the loop's alone.
type Server struct {
	cfg     watch.Config
	collect Collect
	prefs   string        // file the page's preferences are kept in
	wait    time.Duration // longest a long-poll waits for a new frame

	mu    sync.Mutex
	frame []byte
	seq   int64
	next  chan struct{} // closed when a new frame is published
}

// New makes a server. prefs is the file that keeps the page's preferences;
// empty means they are not kept.
func New(cfg watch.Config, collect Collect, prefs string) *Server {
	return &Server{cfg: cfg, collect: collect, prefs: prefs, wait: 25 * time.Second, next: make(chan struct{})}
}

// PrefsPath is where preferences live by default.
func PrefsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "herdwatch", "gui.json")
}

// Run collects every interval until ctx ends.
func (s *Server) Run(ctx context.Context) {
	t := time.NewTicker(s.cfg.Interval)
	defer t.Stop()
	for {
		s.step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) step(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	st := s.collect(cctx)
	if st == nil {
		return
	}
	s.publish(NewView(st, s.cfg))
}

func (s *Server) publish(v View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	v.Seq = s.seq
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.frame = b
	close(s.next)
	s.next = make(chan struct{})
}

// Handler serves the page, /api/state and /api/prefs. local restricts it to
// requests addressed to the loopback host, for --serve; the native window
// passes false, as its requests never touch the network.
func (s *Server) Handler(local bool) http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(web, "web")
	mux.Handle("GET /", http.FileServerFS(sub))
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/prefs", s.getPrefs)
	mux.HandleFunc("PUT /api/prefs", s.putPrefs)
	var h http.Handler = mux
	if local {
		h = loopbackOnly(h)
	}
	return noStore(h)
}

// state returns the latest frame, or, with ?after=N, waits (up to 25s) for
// one newer than N: the page long-polls, so frames arrive as soon as they
// are collected.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	timeout := time.NewTimer(s.wait)
	defer timeout.Stop()
	for {
		s.mu.Lock()
		frame, seq, next := s.frame, s.seq, s.next
		s.mu.Unlock()
		if frame != nil && seq > after {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(frame)
			return
		}
		select {
		case <-next:
		case <-timeout.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

// Prefs is what the page remembers between runs.
type Prefs struct {
	Theme   string `json:"theme,omitempty"`
	Sort    string `json:"sort,omitempty"`
	Idle    string `json:"idle,omitempty"`    // "chips" (default), "rows" or "hidden"
	Density string `json:"density,omitempty"` // "auto" (default), "roomy", "compact" or "dense"
}

func (s *Server) getPrefs(w http.ResponseWriter, _ *http.Request) {
	p := Prefs{}
	if s.prefs != "" {
		if b, err := os.ReadFile(s.prefs); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(p)
}

func (s *Server) putPrefs(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "want application/json", http.StatusUnsupportedMediaType)
		return
	}
	var p Prefs
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&p); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.prefs != "" {
		b, _ := json.MarshalIndent(p, "", "  ")
		if err := os.MkdirAll(filepath.Dir(s.prefs), 0o755); err == nil {
			_ = os.WriteFile(s.prefs, append(b, '\n'), 0o644)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// loopbackOnly refuses requests whose Host is not a loopback name, so a web
// page cannot reach the dashboard through DNS rebinding, and cross-site
// writes.
func loopbackOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}
