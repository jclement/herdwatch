package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestParseClaudeWorking(t *testing.T) {
	s := ParseClaude(open(t, "claude.jsonl"))
	if s.LastTool != "Bash: Run the unit tests" {
		t.Errorf("LastTool = %q", s.LastTool)
	}
	if s.LastText != "I'll start by reading the router." {
		t.Errorf("LastText = %q", s.LastText)
	}
	if want := time.Date(2026, 10, 22, 16, 41, 0, 0, time.UTC); !s.LastAt.Equal(want) {
		t.Errorf("LastAt = %v", s.LastAt)
	}
	if s.Offer {
		t.Error("Offer set on a working session")
	}
}

func TestParseClaudeOffer(t *testing.T) {
	s := ParseClaude(open(t, "claude-offer.jsonl"))
	if !s.Offer {
		t.Error("Offer not detected")
	}
	if s.LastTool != "" {
		t.Errorf("LastTool = %q, want it cleared by the later message", s.LastTool)
	}
	if !strings.HasPrefix(s.LastText, "The limiter is in") || strings.Contains(s.LastText, "\n") {
		t.Errorf("LastText = %q", s.LastText)
	}
}

func TestParseCodex(t *testing.T) {
	s := ParseCodex(open(t, "codex.jsonl"))
	if s.LastTool != "exec: rg -n 'X-Forwarded-For' internal/" {
		t.Errorf("LastTool = %q", s.LastTool)
	}
	if s.LastText != "F3: the token table has 6.3 million rows." {
		t.Errorf("LastText = %q", s.LastText)
	}
}

func TestIsOffer(t *testing.T) {
	for text, want := range map[string]bool{
		"Done.": false,
		"":      false,
		"All tests pass. Want me to open the PR?":              true,
		"Should I also add a merge view?":                      true,
		"Pushed.\n\nLet me know if you want the docs updated.": true,
		"Is it a bug?\n\nNo: it was the config. Fixed.":        false,
		"Ready for review (PR 12).":                            false,
		"Which do you prefer: A or B?**":                       true,
	} {
		if got := IsOffer(text); got != want {
			t.Errorf("IsOffer(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestClaudeDir(t *testing.T) {
	for in, want := range map[string]string{
		"/home/dev/Work/be":                          "-home-dev-Work-be",
		"/home/dev/.herdr/worktrees/be/feature-x":    "-home-dev--herdr-worktrees-be-feature-x",
		"/home/dev/.local/share/claude-agent/front_": "-home-dev--local-share-claude-agent-front-",
	} {
		if got := ClaudeDir(in); got != want {
			t.Errorf("ClaudeDir(%q) = %q, want %q", in, got, want)
		}
	}
}

// A session that ends in large non-assistant lines must still be summarised.
func TestReaderWidensWindow(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", ClaudeDir("/w/api"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(`{"type":"assistant","timestamp":"2026-10-22T16:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Halfway there."}]}}` + "\n")
	big := strings.Repeat("x", 100<<10)
	for range 5 {
		b.WriteString(`{"type":"attachment","content":"` + big + `"}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "s1.jsonl"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewReader(home)
	s, ok := r.Claude("/w/api", "s1")
	if !ok || s.LastText != "Halfway there." {
		t.Fatalf("Claude() = %+v, %v", s, ok)
	}
	// Found again by id when the cwd has changed since the session started.
	if s, ok := r.Claude("/elsewhere", "s1"); !ok || s.LastText != "Halfway there." {
		t.Errorf("fallback lookup = %+v, %v", s, ok)
	}
	if _, ok := r.Claude("/w/api", "missing"); ok {
		t.Error("missing session reported found")
	}
}

func TestReaderCodex(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, ".codex", "sessions", time.Now().Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	src, _ := os.ReadFile("testdata/codex.jsonl")
	if err := os.WriteFile(filepath.Join(day, "rollout-2026-10-22T10-45-38-abc123.jsonl"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	s, ok := NewReader(home).Codex("abc123")
	if !ok || !strings.HasPrefix(s.LastTool, "exec:") {
		t.Errorf("Codex() = %+v, %v", s, ok)
	}
}
