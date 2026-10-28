package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jclement/herdwatch/internal/procs"
	"github.com/jclement/herdwatch/internal/watch"
)

func demoState() *watch.State {
	return (&watch.Demo{Cfg: watch.DefaultConfig()}).Frame(1)
}

func TestViewFromDemo(t *testing.T) {
	v := NewView(demoState(), watch.DefaultConfig())
	if len(v.Agents) == 0 || len(v.Attention) == 0 || len(v.Services) == 0 || len(v.Processes) == 0 {
		t.Fatalf("empty sections: %d agents, %d attention, %d services, %d processes",
			len(v.Agents), len(v.Attention), len(v.Services), len(v.Processes))
	}
	groups := map[string]bool{}
	for _, a := range v.Agents {
		groups[a.Group] = true
		if a.ID == "" || a.Name == "" {
			t.Errorf("agent without id or name: %+v", a)
		}
	}
	for _, g := range watch.Groups {
		if !groups[g] {
			t.Errorf("no agent in group %q", g)
		}
	}
	var ports []string
	for _, s := range v.Services {
		if s.Kind != watch.KindPane && s.Kind != watch.KindContainer {
			t.Errorf("%q (%s) in services", s.Label, s.Kind)
		}
		ports = append(ports, s.Ports)
	}
	if p := strings.Join(ports, " "); !strings.Contains(p, ":5174") || !strings.Contains(p, "(:5432)") {
		t.Errorf("ports = %q", p)
	}
	// Each agent that needs you says why on its own row: the strip's text.
	notes := 0
	for _, a := range v.Agents {
		if a.Note != "" {
			notes++
		}
		if a.Status == "blocked" && a.Note == "" {
			t.Errorf("blocked %s has no note", a.Name)
		}
		if a.Status == "working" && !a.Stalled && a.Note != "" {
			t.Errorf("working %s has note %q", a.Name, a.Note)
		}
	}
	if notes == 0 {
		t.Error("no agent has a note")
	}
	for _, p := range v.Processes {
		if p.Kind != watch.KindProcess {
			t.Errorf("%q (%s) in processes", p.Label, p.Kind)
		}
	}
	// The JSON the page reads: lists are never null.
	b, _ := json.Marshal(NewView(&watch.State{At: time.Now()}, watch.DefaultConfig()))
	for _, k := range []string{`"agents":[]`, `"attention":[]`, `"services":[]`, `"processes":[]`, `"history":[]`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("empty view lacks %s: %s", k, b)
		}
	}
}

// The parts of memory are scaled to what is in use, as in the TUI.
func TestMemScaled(t *testing.T) {
	st := &watch.State{
		Machine:   procs.Machine{CPUs: 4, CPU: 50, MemTotal: 100, MemUsed: 50},
		AgentsRSS: 60, ServicesRSS: 40, AgentsCPU: 100, ServicesCPU: 40,
	}
	m := memOf(st)
	if m.Agents != 30 || m.Services != 20 || m.Other != 0 || m.UsedPct != 50 {
		t.Errorf("mem = %+v", m)
	}
	c := cpuOf(st)
	if c.Agents != 25 || c.Services != 10 || c.Other != 15 {
		t.Errorf("cpu = %+v", c)
	}
}

func TestPorts(t *testing.T) {
	for want, h := range map[string]watch.Hot{
		"":           {},
		":5174":      {Ports: []int{5174}},
		":8080 +1":   {Ports: []int{8080, 8081}},
		"(:5432 +2)": {Ports: []int{5432, 1, 2}, Inside: true},
	} {
		if got := Ports(h); got != want {
			t.Errorf("Ports(%v) = %q, want %q", h.Ports, got, want)
		}
	}
}

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	prefs := filepath.Join(t.TempDir(), "herdwatch", "gui.json")
	d := &watch.Demo{Cfg: watch.DefaultConfig()}
	s := New(watch.DefaultConfig(), func(context.Context) *watch.State { return d.Next() }, prefs)
	s.wait = 200 * time.Millisecond
	return s, prefs
}

func TestStateLongPoll(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler(false)
	get := func(url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		return w
	}
	// Nothing collected yet: the poll times out empty.
	if w := get("/api/state"); w.Code != http.StatusNoContent {
		t.Fatalf("before any frame: %d", w.Code)
	}
	s.step(context.Background())
	w := get("/api/state")
	var v View
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Seq != 1 || !v.Demo {
		t.Fatalf("first frame: %d %v %+v", w.Code, err, v.Seq)
	}
	// Asking for a newer frame waits until one is published.
	got := make(chan *httptest.ResponseRecorder)
	s.wait = 5 * time.Second
	go func() { got <- get("/api/state?after=1") }()
	time.Sleep(50 * time.Millisecond)
	s.step(context.Background())
	select {
	case w := <-got:
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Seq != 2 {
			t.Errorf("waited frame: %d %v seq %d", w.Code, err, v.Seq)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("long-poll did not return when a frame was published")
	}
}

func TestPrefsRoundTrip(t *testing.T) {
	s, path := newTestServer(t)
	h := s.Handler(false)
	put := httptest.NewRequest("PUT", "/api/prefs", strings.NewReader(`{"theme":"lcars","sort":"cpu"}`))
	put.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, put)
	if w.Code != http.StatusNoContent {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), `"lcars"`) {
		t.Fatalf("prefs file: %v %s", err, b)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/prefs", nil))
	var p Prefs
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.Theme != "lcars" || p.Sort != "cpu" {
		t.Errorf("get: %v %+v", err, p)
	}
	// A form post (what a cross-site page can send without asking) is refused.
	form := httptest.NewRequest("PUT", "/api/prefs", strings.NewReader(`{"theme":"paper"}`))
	form.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, form)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain put: %d", w.Code)
	}
}

func TestServesPage(t *testing.T) {
	s, _ := newTestServer(t)
	for _, path := range []string{"/", "/app.js", "/app.css", "/fonts/Antonio.ttf"} {
		w := httptest.NewRecorder()
		s.Handler(false).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Errorf("%s: %d, %d bytes", path, w.Code, w.Body.Len())
		}
	}
}

// --serve answers only requests addressed to loopback, and refuses
// cross-site writes.
func TestLoopbackOnly(t *testing.T) {
	s, _ := newTestServer(t)
	s.step(context.Background())
	h := s.Handler(true)
	for host, want := range map[string]int{
		"127.0.0.1:7878":       http.StatusOK,
		"localhost:7878":       http.StatusOK,
		"[::1]:7878":           http.StatusOK,
		"evil.example:7878":    http.StatusForbidden,
		"rebind.example.com":   http.StatusForbidden,
		"192.168.1.10:7878":    http.StatusForbidden,
		"127.0.0.1.nip.io:80":  http.StatusForbidden,
		"localhost.evil:7878":  http.StatusForbidden,
		"0.0.0.0:7878":         http.StatusForbidden,
		"[::ffff:7f00:1]:7878": http.StatusOK,
	} {
		r := httptest.NewRequest("GET", "/api/state", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Host %s: %d, want %d", host, w.Code, want)
		}
	}
	r := httptest.NewRequest("PUT", "/api/prefs", strings.NewReader(`{}`))
	r.Host = "127.0.0.1:7878"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-site put: %d", w.Code)
	}
}
