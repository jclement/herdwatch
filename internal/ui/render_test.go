package ui

import (
	"flag"
	"io"
	"os"
	"strings"
	"testing"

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
