package ui

import (
	"flag"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jclement/herdwatch/internal/watch"
)

var update = flag.Bool("update", false, "rewrite golden files")

func plain() Styles {
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.Ascii)
	return NewStyles(r)
}

func TestRenderFitsScreen(t *testing.T) {
	st := (&watch.Demo{Cfg: watch.DefaultConfig()}).Frame(1)
	for _, size := range [][2]int{{120, 40}, {160, 50}, {100, 30}, {80, 24}, {60, 20}, {40, 12}} {
		w, h := size[0], size[1]
		out := Render(st, plain(), Options{Width: w, Height: h, Footer: true, StallAfter: "5m", Interval: "3s"})
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%dx%d: %d lines", w, h, len(lines))
		}
		for i, l := range lines {
			if lw := lipgloss.Width(l); lw > w {
				t.Errorf("%dx%d: line %d is %d wide: %q", w, h, i, lw, l)
			}
		}
		// Whatever the size, what needs attention is on screen.
		if !strings.Contains(out, "BLOCKED") {
			t.Errorf("%dx%d: blocked agent not shown", w, h)
		}
	}
}

// Colour must not change the layout.
func TestRenderColourSameWidth(t *testing.T) {
	st := (&watch.Demo{Cfg: watch.DefaultConfig()}).Frame(1)
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.TrueColor)
	col := strings.Split(Render(st, NewStyles(r), Options{Width: 120, Height: 40}), "\n")
	pl := strings.Split(Render(st, plain(), Options{Width: 120, Height: 40}), "\n")
	if len(col) != len(pl) {
		t.Fatalf("lines: %d vs %d", len(col), len(pl))
	}
	for i := range col {
		if lipgloss.Width(col[i]) != lipgloss.Width(pl[i]) {
			t.Errorf("line %d: colour %d wide, plain %d", i, lipgloss.Width(col[i]), lipgloss.Width(pl[i]))
		}
	}
}

func TestRenderGolden(t *testing.T) {
	st := (&watch.Demo{Cfg: watch.DefaultConfig()}).Frame(1)
	got := Render(st, plain(), Options{Width: 120, Height: 40, Footer: true, StallAfter: "5m", Interval: "3s"}) + "\n"
	path := "testdata/demo-120x40.txt"
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/ui -update)", err)
	}
	if got != string(want) {
		t.Errorf("demo frame changed; if intended, run: go test ./internal/ui -update\n--- got\n%s", got)
	}
}

func TestRenderEmptyAndError(t *testing.T) {
	st := &watch.State{Host: "box", Err: "herdr api: server not running"}
	st.Attention = watch.Attention(st)
	out := Render(st, plain(), Options{Width: 100, Height: 15})
	if !strings.Contains(out, "server not running") || !strings.Contains(out, "no agents in herdr") {
		t.Errorf("error frame:\n%s", out)
	}
}

// Agents are grouped; inside a group they keep their order unless sorted.
func TestOrdered(t *testing.T) {
	rows := []watch.Row{
		{Name: "a", Status: "idle", CPU: 1},
		{Name: "b", Status: "working", CPU: 5, RSS: 9},
		{Name: "c", Status: "blocked"},
		{Name: "d", Status: "working", CPU: 50, RSS: 1},
		// Settled in the working group though herdr already says idle.
		{Name: "e", Status: "idle", Group: watch.GroupWorking, CPU: 20},
	}
	names := func(rs []watch.Row) string {
		var b strings.Builder
		for _, r := range rs {
			b.WriteString(r.Name)
		}
		return b.String()
	}
	for by, want := range map[string]string{"": "cbdea", "cpu": "cdeba", "mem": "cbdea"} {
		if got := names(ordered(rows, by)); got != want {
			t.Errorf("ordered(%q) = %s, want %s", by, got, want)
		}
	}
}

func TestDoneCollapses(t *testing.T) {
	st := &watch.State{At: time.Now()}
	for _, n := range []string{"a1", "a2", "a3", "a4"} {
		st.Agents = append(st.Agents, watch.Row{Name: n, Status: "done"})
	}
	st.Agents = append(st.Agents, watch.Row{Name: "stuck", Status: "blocked", Question: "Proceed?"})
	st.Attention = watch.Attention(st)
	lines := attention(st, plain(), 120)
	if len(lines) != 3 || !strings.Contains(lines[1], "BLOCKED") || !strings.Contains(lines[2], "4 agents") ||
		!strings.Contains(lines[2], "a1, a2, a3, a4") {
		t.Errorf("strip:\n%s", strings.Join(lines, "\n"))
	}
}

func TestBars(t *testing.T) {
	s := plain()
	for _, w := range []int{1, 7, 30} {
		for _, p := range []float64{-5, 0, 33.3, 99.9, 100, 250} {
			if got := lipgloss.Width(s.meter(p, w, s.Bar)); got != w {
				t.Errorf("meter(%v, %d) is %d wide", p, w, got)
			}
			if got := lipgloss.Width(s.stacked(w, seg{p, "█", s.Bar}, seg{40, "▓", s.Svc})); got != w {
				t.Errorf("stacked(%d, %v) is %d wide", w, p, got)
			}
		}
	}
	if got := s.stacked(10, seg{20, "█", s.Bar}, seg{30, "▓", s.Svc}, seg{10, "▒", s.Other}); got != "██▓▓▓▒░░░░" {
		t.Errorf("stacked = %q", got)
	}
	if got := s.spark([]float64{0, 50, 100, 100}, 3); got != "▅██" {
		t.Errorf("spark = %q", got)
	}
}

// Cut short, the services table keeps the one that is running away.
func TestServicesKeepRunaway(t *testing.T) {
	svc := []watch.Hot{
		{Kind: watch.KindPane, Label: "calm-1", CPU: 1},
		{Kind: watch.KindPane, Label: "calm-2", CPU: 2},
		{Kind: watch.KindPane, Label: "hog", CPU: 300, Runaway: true},
	}
	out := strings.Join(serviceTable(svc, plain(), 80, 2), "\n")
	if !strings.Contains(out, "hog") || strings.Contains(out, "calm-1") || !strings.Contains(out, "2 more") {
		t.Errorf("table:\n%s", out)
	}
}
