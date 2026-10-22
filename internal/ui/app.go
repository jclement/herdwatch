package ui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jclement/herdwatch/internal/watch"
)

// Collect produces one frame; it is the live collector or the demo.
type Collect func(ctx context.Context) *watch.State

type frameMsg struct{ st *watch.State }
type tickMsg time.Time

// Model is the Bubble Tea model for the live dashboard.
type Model struct {
	collect  Collect
	interval time.Duration
	stall    string
	styles   Styles
	st       *watch.State
	w, h     int
	showIdle bool
	sort     string
	busy     bool
}

func NewModel(collect Collect, interval time.Duration, stall time.Duration) Model {
	return Model{
		collect:  collect,
		interval: interval,
		stall:    watch.Dur(stall),
		styles:   NewStyles(lipgloss.DefaultRenderer()),
		busy:     true,
	}
}

func (m Model) fetch() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return frameMsg{m.collect(ctx)}
	}
}

func (m Model) tick() tea.Cmd {
	return tea.Tick(m.interval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m Model) Init() tea.Cmd { return tea.Batch(m.fetch(), m.tick()) }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			return m, tea.Quit
		case "r":
			if !m.busy {
				m.busy = true
				return m, m.fetch()
			}
		case "i":
			m.showIdle = !m.showIdle
		case "s":
			m.sort = map[string]string{"": "cpu", "cpu": "mem", "mem": ""}[m.sort]
		}
	case tickMsg:
		cmds := []tea.Cmd{m.tick()}
		if !m.busy {
			m.busy = true
			cmds = append(cmds, m.fetch())
		}
		return m, tea.Batch(cmds...)
	case frameMsg:
		m.st, m.busy = msg.st, false
	}
	return m, nil
}

func (m Model) View() string {
	if m.st == nil {
		return "herdwatch: reading herdr…"
	}
	return Render(m.st, m.styles, Options{
		Width: m.w, Height: m.h, ShowIdle: m.showIdle, Sort: m.sort, Footer: true,
		StallAfter: m.stall, Interval: m.interval.String(),
	})
}
