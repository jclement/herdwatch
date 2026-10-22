// herdwatch is a read-only terminal dashboard for agentic coding sessions
// running in herdr: what every agent is doing, who is stuck, and what the
// machine is spending on them.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"golang.org/x/term"

	"github.com/jclement/herdwatch/internal/herdr"
	"github.com/jclement/herdwatch/internal/ui"
	"github.com/jclement/herdwatch/internal/watch"
)

var version = "dev"

func main() {
	cfg := watch.DefaultConfig()
	var (
		demo    = flag.Bool("demo", false, "show fake agents instead of reading herdr")
		once    = flag.Bool("once", false, "print one frame as plain text and exit")
		color   = flag.Bool("color", false, "with --once, keep ANSI colours")
		width   = flag.Int("width", 0, "with --once, render at this width (default: terminal width, or 120)")
		height  = flag.Int("height", 0, "with --once, limit to this many lines (default: no limit)")
		bin     = flag.String("herdr", "herdr", "herdr binary")
		showVer = flag.Bool("version", false, "print the version and exit")
	)
	flag.DurationVar(&cfg.Interval, "interval", cfg.Interval, "refresh interval")
	flag.DurationVar(&cfg.StallAfter, "stall", envDuration("HERDWATCH_STALL", cfg.StallAfter), "flag a working agent as stalled after this long without output (env HERDWATCH_STALL)")
	flag.Float64Var(&cfg.HotCPU, "hot-cpu", cfg.HotCPU, "CPU% at which a process tree counts as hot")
	flag.DurationVar(&cfg.HotFor, "hot-for", cfg.HotFor, "how long a tree must stay hot to be called runaway")
	hotMem := flag.Int("hot-mem", int(cfg.HotMem>>20), "MiB of memory at which a tree is runaway")
	flag.Parse()
	cfg.HotMem = uint64(*hotMem) << 20

	if *showVer {
		fmt.Println("herdwatch", version)
		return
	}
	if cfg.Interval < 500*time.Millisecond {
		cfg.Interval = 500 * time.Millisecond
	}

	var collect ui.Collect
	if *demo {
		d := &watch.Demo{Cfg: cfg}
		collect = func(context.Context) *watch.State { return d.Next() }
	} else {
		c := watch.NewCollector(cfg, &herdr.Client{Bin: *bin})
		collect = c.Collect
	}

	if *once {
		os.Exit(runOnce(collect, cfg, *demo, *color, *width, *height))
	}

	p := tea.NewProgram(ui.NewModel(collect, cfg.Interval, cfg.StallAfter), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "herdwatch:", err)
		os.Exit(1)
	}
}

func runOnce(collect ui.Collect, cfg watch.Config, demo, color bool, width, height int) int {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st := collect(ctx)
	if !demo {
		// CPU% is a rate: take a second sample to have something to show.
		time.Sleep(time.Second)
		st = collect(ctx)
	}
	if width <= 0 {
		width = 120
		if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
			width = w
		}
	}
	r := lipgloss.NewRenderer(os.Stdout)
	if color {
		r.SetColorProfile(termenv.TrueColor)
		r.SetHasDarkBackground(true)
	} else {
		r.SetColorProfile(termenv.Ascii)
	}
	fmt.Println(ui.Render(st, ui.NewStyles(r), ui.Options{
		Width: width, Height: height, ShowIdle: height == 0,
		StallAfter: watch.Dur(cfg.StallAfter), Interval: cfg.Interval.String(),
	}))
	if st.Err != "" {
		return 1
	}
	return 0
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
