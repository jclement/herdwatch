// Package ui draws a watch.State. Render is a pure function of the state and
// the terminal size, so the live dashboard, --once and the tests share it.
package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/jclement/herdwatch/internal/watch"
)

// Options control one render.
type Options struct {
	Width, Height int  // Height 0 means no limit
	ShowIdle      bool // show idle agents even when space is short
	Footer        bool
	StallAfter    string
	Interval      string
}

// Styles are built from a renderer, so --once can render without colour.
type Styles struct {
	r                                      *lipgloss.Renderer
	Title, Dim, Bold, Head, Sect, Key      lipgloss.Style
	Working, Idle, Blocked, Done, Unknown  lipgloss.Style
	Stalled, Offer, Runaway, Hot, Err, Bar lipgloss.Style
	BarBg, Claude, Codex                   lipgloss.Style
}

func NewStyles(r *lipgloss.Renderer) Styles {
	c := func(light, dark string) lipgloss.AdaptiveColor {
		return lipgloss.AdaptiveColor{Light: light, Dark: dark}
	}
	s := r.NewStyle
	return Styles{
		r:       r,
		Title:   s().Bold(true).Foreground(c("#ffffff", "#1e1e2e")).Background(c("#5b4fd6", "#b4a7ff")).Padding(0, 1),
		Dim:     s().Foreground(c("#8a8a9a", "#6c7086")),
		Bold:    s().Bold(true),
		Head:    s().Foreground(c("#6c6c80", "#7f849c")).Bold(true),
		Sect:    s().Foreground(c("#5b4fd6", "#b4a7ff")).Bold(true),
		Key:     s().Foreground(c("#5b4fd6", "#b4a7ff")),
		Working: s().Foreground(c("#0f8a4f", "#a6e3a1")),
		Idle:    s().Foreground(c("#8a8a9a", "#7f849c")),
		Blocked: s().Foreground(c("#c8102e", "#f38ba8")).Bold(true),
		Done:    s().Foreground(c("#1f6feb", "#89b4fa")).Bold(true),
		Unknown: s().Foreground(c("#9a6700", "#f9e2af")),
		Stalled: s().Foreground(c("#d45b00", "#fab387")).Bold(true),
		Offer:   s().Foreground(c("#a3159b", "#f5c2e7")).Bold(true),
		Runaway: s().Foreground(c("#ffffff", "#1e1e2e")).Background(c("#c8102e", "#f38ba8")).Bold(true),
		Hot:     s().Foreground(c("#d45b00", "#fab387")),
		Err:     s().Foreground(c("#c8102e", "#f38ba8")).Bold(true),
		Bar:     s().Foreground(c("#5b4fd6", "#b4a7ff")),
		BarBg:   s().Foreground(c("#d0d0dc", "#45475a")),
		Claude:  s().Foreground(c("#c15f3c", "#f0a27a")).Bold(true),
		Codex:   s().Foreground(c("#0b7a75", "#94e2d5")).Bold(true),
	}
}

func (s Styles) status(r watch.Row) (icon string, st lipgloss.Style, word string) {
	switch {
	case r.Status == "blocked":
		return "◆", s.Blocked, "BLOCKED"
	case r.Stalled:
		return "◌", s.Stalled, "stalled"
	case r.Status == "working":
		return "●", s.Working, "working"
	case r.Offer:
		return "?", s.Offer, "asks"
	case r.Status == "done":
		return "✔", s.Done, "done"
	case r.Status == "idle":
		return "○", s.Idle, "idle"
	}
	return "·", s.Unknown, r.Status
}

// kind is a one-letter badge for the agent program.
func (s Styles) kind(agent string) string {
	switch agent {
	case "claude":
		return s.Claude.Render("C")
	case "codex":
		return s.Codex.Render("X")
	case "":
		return " "
	}
	return s.Dim.Render(strings.ToUpper(agent[:1]))
}

func (s Styles) attn(kind string) lipgloss.Style {
	switch kind {
	case watch.AttnBlocked, watch.AttnError:
		return s.Blocked
	case watch.AttnStalled:
		return s.Stalled
	case watch.AttnOffer:
		return s.Offer
	case watch.AttnDone:
		return s.Done
	case watch.AttnRunaway:
		return s.Runaway
	}
	return s.Bold
}

// fit truncates or pads plain text to exactly w cells.
func fit(text string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(text) > w {
		text = runewidth.Truncate(text, w, "…")
	}
	return runewidth.FillRight(text, w)
}

func clip(text string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(text) > w {
		return runewidth.Truncate(text, w, "…")
	}
	return text
}

func (s Styles) bar(pct float64, w int) string {
	if w <= 0 {
		return ""
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	full := int(pct/100*float64(w) + 0.5)
	st := s.Bar
	if pct >= 85 {
		st = s.Err
	} else if pct >= 60 {
		st = s.Hot
	}
	return st.Render(strings.Repeat("█", full)) + s.BarBg.Render(strings.Repeat("░", w-full))
}

func pct(f float64) string {
	if f < 0.5 {
		return "·"
	}
	if f < 10 {
		return fmt.Sprintf("%.1f", f)
	}
	return fmt.Sprintf("%.0f", f)
}

func where(r watch.Row) string {
	switch {
	case r.Repo != "" && r.Branch != "":
		return r.Repo + "@" + r.Branch
	case r.Repo != "":
		return r.Repo
	}
	return shortPath(r.Cwd)
}

func shortPath(p string) string {
	if i := strings.Index(p, "/Work/"); i >= 0 {
		return "~" + p[i:]
	}
	return p
}

func age(st *watch.State, r watch.Row) string {
	if r.Since.IsZero() {
		return ""
	}
	a := watch.Dur(st.At.Sub(r.Since))
	if r.Approx {
		a = "≥" + a
	}
	return a
}

// Render draws the whole screen.
func Render(st *watch.State, s Styles, o Options) string {
	w := o.Width
	if w <= 0 {
		w = 120
	}
	var out []string
	out = append(out, header(st, s, w)...)

	attn := attention(st, s, w)
	procs := processes(st, s, w)
	footer := []string{}
	if o.Footer {
		footer = append(footer, footerLine(st, s, o, w))
	}

	// Budget: the agents table gets what is left after the strip, processes and footer.
	budget := -1
	if o.Height > 0 {
		fixed := len(out) + len(footer)
		maxAttn := max(3, (o.Height-fixed)/3)
		if len(attn) > maxAttn {
			more := len(attn) - (maxAttn - 1)
			attn = append(attn[:maxAttn-1], s.Dim.Render(fmt.Sprintf("  … %d more", more)))
		}
		maxProcs := max(2, (o.Height-fixed-len(attn))/4)
		if len(procs) > maxProcs {
			procs = procs[:maxProcs]
		}
		budget = o.Height - fixed - len(attn) - len(procs)
	}
	out = append(out, attn...)
	out = append(out, agents(st, s, w, budget, o.ShowIdle)...)
	out = append(out, procs...)
	if o.Height > 0 {
		for len(out)+len(footer) < o.Height {
			out = append(out, "")
		}
	}
	out = append(out, footer...)
	if o.Height > 0 && len(out) > o.Height {
		out = out[:o.Height]
	}
	return strings.Join(out, "\n")
}

func header(st *watch.State, s Styles, w int) []string {
	c := st.Counts()
	title := s.Title.Render("herdwatch")
	host := " " + s.Bold.Render(st.Host)
	if st.Demo {
		host += s.Offer.Render(" DEMO")
	}
	clock := s.Dim.Render(st.At.Format("15:04:05"))

	var parts []string
	compact := w < 100
	add := func(n int, icon, word string, style lipgloss.Style) {
		if n > 0 {
			if compact {
				parts = append(parts, style.Render(fmt.Sprintf("%s%d", icon, n)))
			} else {
				parts = append(parts, style.Render(fmt.Sprintf("%s%d %s", icon, n, word)))
			}
		}
	}
	add(c["working"]-c["stalled"], "●", "working", s.Working)
	add(c["blocked"], "◆", "blocked", s.Blocked)
	add(c["stalled"], "◌", "stalled", s.Stalled)
	add(c["done"], "✔", "done", s.Done)
	add(c["idle"], "○", "idle", s.Idle)
	add(c["unknown"], "·", "unknown", s.Unknown)
	counts := strings.Join(parts, " ")
	if len(st.Agents) == 0 && st.Err == "" {
		counts = s.Dim.Render("no agents")
	}

	m := st.Machine
	memPct := 0.0
	if m.MemTotal > 0 {
		memPct = 100 * float64(m.MemUsed) / float64(m.MemTotal)
	}
	barW := 10
	if w < 100 {
		barW = 6
	}
	cpu := fmt.Sprintf("%s %s %s", s.Head.Render("CPU"), s.bar(m.CPU, barW), fmt.Sprintf("%3.0f%%", m.CPU))
	mem := fmt.Sprintf("%s %s %s/%s", s.Head.Render("MEM"), s.bar(memPct, barW), watch.Bytes(m.MemUsed), watch.Bytes(m.MemTotal))
	extra := fmt.Sprintf("%s %.2f  %s %.0f%% %s",
		s.Head.Render("load"), m.Load1, s.Head.Render("agents"), st.AgentsCPU, watch.Bytes(st.AgentsRSS))

	line1 := title + host + "  " + counts
	if lipgloss.Width(line1) > w {
		line1 = title + "  " + counts
	}
	line2 := " " + cpu + "   " + mem + "   " + extra
	if m.SwapTotal > 0 && m.SwapUsed > 256<<20 {
		line2 += "  " + s.Head.Render("swap") + " " + watch.Bytes(m.SwapUsed)
	}
	if lipgloss.Width(line1)+lipgloss.Width(clock)+1 <= w {
		line1 += strings.Repeat(" ", w-lipgloss.Width(line1)-lipgloss.Width(clock)) + clock
	}
	if w < 100 {
		line2 = " " + cpu + "  " + mem
	}
	if lipgloss.Width(line2) > w {
		line2 = " " + cpu
	}
	return []string{clipStyled(line1, w), clipStyled(line2, w)}
}

// clipStyled cuts a styled line to w cells.
func clipStyled(line string, w int) string {
	if lipgloss.Width(line) <= w {
		return line
	}
	return ansi.Truncate(line, w, "…")
}

func section(s Styles, name string, w int) string {
	label := s.Sect.Render(name)
	rest := w - lipgloss.Width(label) - 1
	return label + " " + s.Dim.Render(strings.Repeat("─", max(0, rest)))
}

func attention(st *watch.State, s Styles, w int) []string {
	if len(st.Attention) == 0 {
		return []string{section(s, "NEEDS YOU", w), s.Dim.Render("  nothing waiting")}
	}
	lines := []string{section(s, fmt.Sprintf("NEEDS YOU (%d)", len(st.Attention)), w)}
	narrow := w < 100
	for _, a := range st.Attention {
		badge := s.attn(a.Kind).Render(fit(strings.ToUpper(a.Kind), 7))
		who := fit(a.Who, 14)
		ag := ""
		if !a.Since.IsZero() {
			ag = watch.Dur(st.At.Sub(a.Since))
		}
		left := " " + badge + " " + s.Bold.Render(who) + " "
		used := 1 + 7 + 1 + 14 + 1
		if !narrow {
			left += s.Dim.Render(fit(a.Where, 14)) + " "
			used += 15
		}
		left += s.Dim.Render(fit(ag, 6)) + " "
		used += 7
		lines = append(lines, left+clip(a.Text, w-used))
	}
	return lines
}

type col struct {
	name  string
	width int
	right bool
}

func agents(st *watch.State, s Styles, w, budget int, showIdle bool) []string {
	rows := st.Agents
	hidden := 0
	// Out of room: drop idle agents first, the quietest first.
	if budget >= 0 && len(rows)+2 > budget && !showIdle {
		keep := len(rows)
		room := max(1, budget-3)
		var kept []watch.Row
		over := keep - room
		for i := len(rows) - 1; i >= 0; i-- {
			r := rows[i]
			if over > 0 && r.Status == "idle" && !r.Offer {
				over--
				hidden++
				continue
			}
			kept = append([]watch.Row{r}, kept...)
		}
		rows = kept
	}
	// Two lines per agent (task, then what it is doing) when there is room.
	extra := 0
	if hidden > 0 {
		extra = 1
	}
	twoLine := budget < 0 || 2+extra+2*len(rows) <= budget
	more := 0
	if budget >= 0 && !twoLine {
		room := max(0, budget-2-extra)
		if len(rows) > room {
			more = len(rows) - room
			if room > 0 {
				room--
				more++
			}
			rows = rows[:room]
		}
	}

	var cols []col
	wide := w >= 160
	switch {
	case w >= 100:
		cols = []col{{"", 1, false}, {"STATE", 7, false}, {"K", 1, false}, {"WORKSPACE", 12, false}, {"AGENT", 12, false},
			{"REPO@BRANCH", 22, false}, {"FOR", 7, true}, {"CPU%", 5, true}, {"MEM", 5, true}}
		if wide {
			cols[5].width = 32
			cols = append(cols, col{"TASK", 36, false})
		}
	case w >= 70:
		cols = []col{{"", 1, false}, {"AGENT", 14, false}, {"BRANCH", 18, false}, {"FOR", 6, true}, {"CPU%", 5, true}}
	default:
		cols = []col{{"", 1, false}, {"AGENT", 12, false}, {"FOR", 5, true}}
	}
	fixed := 0
	for _, c := range cols {
		fixed += c.width + 1
	}
	doingW := max(8, w-fixed)
	label := "DOING"
	if !wide {
		label = "TASK · DOING"
		if twoLine {
			label = "TASK ↳ DOING"
		}
	}

	lines := []string{section(s, fmt.Sprintf("AGENTS (%d)", len(st.Agents)), w)}
	var head []string
	for _, c := range cols {
		if c.right {
			head = append(head, fmt.Sprintf("%*s", c.width, c.name))
		} else {
			head = append(head, fit(c.name, c.width))
		}
	}
	lines = append(lines, s.Head.Render(strings.Join(head, " ")+" "+label))

	prevWs := ""
	for _, r := range rows {
		icon, stl, word := s.status(r)
		ws := r.Workspace
		wsStyle := s.Dim
		if ws == prevWs {
			ws = "  ″"
		} else {
			wsStyle = s.Bold
		}
		prevWs = r.Workspace
		cpuStyle := s.Dim
		if r.CPU >= 50 {
			cpuStyle = s.Hot
		} else if r.CPU >= 1 {
			cpuStyle = lipgloss.NewStyle()
		}
		var cells []string
		for _, c := range cols {
			switch c.name {
			case "":
				cells = append(cells, stl.Render(icon))
			case "STATE":
				cells = append(cells, stl.Render(fit(word, c.width)))
			case "WORKSPACE":
				cells = append(cells, wsStyle.Render(fit(ws, c.width)))
			case "AGENT":
				st := s.Bold
				if r.Status == "idle" && !r.Offer {
					st = lipgloss.NewStyle()
				}
				cells = append(cells, st.Render(fit(r.Label(), c.width)))
			case "K":
				cells = append(cells, s.kind(r.Agent))
			case "REPO@BRANCH":
				cells = append(cells, fit(where(r), c.width))
			case "BRANCH":
				cells = append(cells, s.Dim.Render(fit(firstNonEmpty(r.Branch, r.Repo), c.width)))
			case "FOR":
				cells = append(cells, s.Dim.Render(fmt.Sprintf("%*s", c.width, clip(age(st, r), c.width))))
			case "CPU%":
				cells = append(cells, cpuStyle.Render(fmt.Sprintf("%*s", c.width, pct(r.CPU))))
			case "MEM":
				cells = append(cells, s.Dim.Render(fmt.Sprintf("%*s", c.width, watch.Bytes(r.RSS))))
			case "TASK":
				cells = append(cells, fit(r.Title, c.width))
			}
		}
		row := strings.Join(cells, " ") + " "
		if !twoLine || wide {
			lines = append(lines, row+doing(r, s, doingW, !wide))
			continue
		}
		task, act := r.Title, r.Doing
		if r.Status == "blocked" && r.Question != "" {
			act = r.Question
		}
		if task == "" || task == "Claude Code" {
			task, act = firstNonEmpty(act, task), ""
		}
		lines = append(lines, row+clip(task, doingW))
		if act != "" {
			st := s.Dim
			if r.Status == "blocked" {
				st = s.Blocked
			}
			// Start under the repo column: the cells to its left are short, the text is not.
			indent := fixed
			if w >= 100 {
				indent = 2 + 8 + 2 + 13 + 13
			}
			lines = append(lines, strings.Repeat(" ", indent)+st.Render(clip("↳ "+act, w-indent)))
		}
	}
	if more > 0 {
		lines = append(lines, s.Dim.Render(clip(fmt.Sprintf("  … %d more agents (make the window taller)", more), w)))
	}
	if hidden > 0 {
		lines = append(lines, s.Dim.Render(clip(fmt.Sprintf("  … %d idle agents hidden (i to show)", hidden), w)))
	}
	if len(st.Agents) == 0 {
		lines = append(lines, s.Dim.Render("  no agents in herdr"))
	}
	return lines
}

func doing(r watch.Row, s Styles, w int, withTitle bool) string {
	d := r.Doing
	if r.Status == "blocked" && r.Question != "" {
		d = r.Question
	}
	if !withTitle || r.Title == "" || r.Title == "Claude Code" {
		return clip(firstNonEmpty(d, r.Title), w)
	}
	t := clip(r.Title, min(w, max(w*55/100, 20)))
	rest := w - runewidth.StringWidth(t) - 3
	if d == "" || rest < 6 {
		return t
	}
	return t + s.Dim.Render(" · "+clip(d, rest))
}

func processes(st *watch.State, s Styles, w int) []string {
	type item struct {
		label, where string
		cpu          float64
		rss          uint64
		runaway      bool
	}
	var items []item
	seen := map[string]bool{}
	for _, h := range st.Hot {
		items = append(items, item{h.Label, h.Where, h.CPU, h.RSS, h.Runaway})
		seen[h.Where+"\x00"+h.Label] = true
	}
	for _, p := range st.Panes {
		if !seen[p.Place()+"\x00"+p.Command] {
			items = append(items, item{p.Command, p.Place(), p.CPU, p.RSS, false})
		}
	}
	if len(items) == 0 {
		return nil
	}
	cellW := 40
	if w < 80 {
		cellW = w
	}
	perLine := max(1, (w+2)/(cellW+2))
	cellW = (w - 2*(perLine-1)) / perLine
	lines := []string{section(s, "PROCESSES & SERVERS", w)}
	var cur []string
	for _, it := range items {
		cpu := pct(it.cpu)
		if cpu != "·" {
			cpu += "%"
		}
		nums := fmt.Sprintf("%6s %5s", cpu, watch.Bytes(it.rss))
		nameW := cellW - len(nums) - 2
		txt := clip(it.label, nameW)
		if wd := runewidth.StringWidth(txt); wd < nameW && it.where != "" {
			where := " " + clip(it.where, nameW-wd-1)
			if !it.runaway {
				where = s.Dim.Render(where)
			}
			txt += where
		}
		pad := cellW - len(nums) - 1 - lipgloss.Width(txt)
		cell := txt + strings.Repeat(" ", max(1, pad)) + nums
		mark := " "
		switch {
		case it.runaway:
			mark = s.Runaway.Render("!")
			cell = s.Hot.Render(cell)
		case it.cpu >= 50:
			mark = s.Hot.Render("▲")
		}
		cur = append(cur, mark+cell)
		if len(cur) == perLine {
			lines = append(lines, strings.Join(cur, " "))
			cur = nil
		}
	}
	if len(cur) > 0 {
		lines = append(lines, strings.Join(cur, " "))
	}
	return lines
}

func footerLine(st *watch.State, s Styles, o Options, w int) string {
	keys := s.Key.Render("q") + " quit  " + s.Key.Render("r") + " refresh  " + s.Key.Render("i") + " idle"
	info := fmt.Sprintf("stall %s · every %s · herdr %s · read-only", o.StallAfter, o.Interval, st.Herdr)
	line := " " + keys
	if lipgloss.Width(line)+len(info)+2 <= w {
		line += strings.Repeat(" ", w-lipgloss.Width(line)-runewidth.StringWidth(info)) + s.Dim.Render(info)
	}
	return line
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
