// Package ui draws a watch.State. Render is a pure function of the state and
// the terminal size, so the live dashboard, --once and the tests share it.
package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
	"github.com/muesli/termenv"

	"github.com/jclement/herdwatch/internal/watch"
)

// Options control one render.
type Options struct {
	Width, Height int    // Height 0 means no limit
	ShowIdle      bool   // show idle agents even when space is short
	Sort          string // order inside each agent group: "" (by place), "cpu" or "mem"
	Footer        bool
	StallAfter    string
	Interval      string
}

// Styles are built from a renderer, so --once can render without colour.
type Styles struct {
	r                                      *lipgloss.Renderer
	color                                  bool // without colour, bar segments are told apart by shading
	Title, Dim, Bold, Head, Sect, Key      lipgloss.Style
	Working, Idle, Blocked, Done, Unknown  lipgloss.Style
	Stalled, Offer, Runaway, Hot, Err, Bar lipgloss.Style
	BarBg, Claude, Codex, Svc, Other       lipgloss.Style
}

func NewStyles(r *lipgloss.Renderer) Styles {
	c := func(light, dark string) lipgloss.AdaptiveColor {
		return lipgloss.AdaptiveColor{Light: light, Dark: dark}
	}
	s := r.NewStyle
	return Styles{
		r:       r,
		color:   r.ColorProfile() != termenv.Ascii,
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
		BarBg:   s().Foreground(c("#e4e4ec", "#313244")),
		Claude:  s().Foreground(c("#c15f3c", "#f0a27a")).Bold(true),
		Codex:   s().Foreground(c("#0b7a75", "#94e2d5")).Bold(true),
		Svc:     s().Foreground(c("#0b7a75", "#94e2d5")),
		Other:   s().Foreground(c("#a8a8bc", "#6c7086")),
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

// level picks a colour for a percentage: calm, warm, then alarming.
func (s Styles) level(pct float64) lipgloss.Style {
	switch {
	case pct >= 85:
		return s.Err
	case pct >= 70:
		return s.Hot
	}
	return s.Bar
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

var eighths = []string{"", "▏", "▎", "▍", "▌", "▋", "▊", "▉"}

// meter is a bar of w cells for pct (0-100), to an eighth of a cell, over a
// dim track. Width is always w.
func (s Styles) meter(pct float64, w int, st lipgloss.Style) string {
	if w <= 0 {
		return ""
	}
	n := int(clamp(pct, 0, 100) / 100 * float64(w) * 8)
	full, part := n/8, eighths[n%8]
	bar := strings.Repeat("█", full) + part
	pad := w - full
	if part != "" {
		pad--
	}
	return st.Render(bar) + s.BarBg.Render(strings.Repeat(s.track(), pad))
}

// shade is the character for a bar segment: in colour every segment is a
// solid block and the colour tells them apart.
func (s Styles) shade(ch string) string {
	if s.color {
		return "█"
	}
	return ch
}

func (s Styles) track() string {
	if s.color {
		return "█"
	}
	return "░"
}

// seg is one part of a stacked bar: a share of the whole, in percent.
type seg struct {
	pct float64
	ch  string
	st  lipgloss.Style
}

// stacked draws segments side by side in w cells over a ░ track. Each
// segment has its own character as well as its own colour, so the bar reads
// the same without colour.
func (s Styles) stacked(w int, segs ...seg) string {
	var b strings.Builder
	cum, used := 0.0, 0
	for _, sg := range segs {
		cum += clamp(sg.pct, 0, 100)
		end := min(w, int(math.Round(clamp(cum, 0, 100)/100*float64(w))))
		if n := end - used; n > 0 {
			b.WriteString(sg.st.Render(strings.Repeat(s.shade(sg.ch), n)))
			used = end
		}
	}
	b.WriteString(s.BarBg.Render(strings.Repeat(s.track(), w-used)))
	return b.String()
}

var sparks = []rune("▁▂▃▄▅▆▇█")

// spark draws the last w values (0-100) as a sparkline, coloured by level.
func (s Styles) spark(vals []float64, w int) string {
	if w <= 0 || len(vals) == 0 {
		return ""
	}
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	var b strings.Builder
	var run []rune
	var runSt lipgloss.Style
	flush := func() {
		if len(run) > 0 {
			b.WriteString(runSt.Render(string(run)))
			run = run[:0]
		}
	}
	for i, v := range vals {
		st := s.level(v)
		if i > 0 && st.GetForeground() != runSt.GetForeground() {
			flush()
		}
		runSt = st
		run = append(run, sparks[int(clamp(v, 0, 100)/100*float64(len(sparks)-1)+0.5)])
	}
	flush()
	return b.String()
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
	footer := []string{}
	if o.Footer {
		footer = append(footer, footerLine(st, s, o, w))
	}

	// Budget: the agents table gets what is left after the strip, the bottom
	// tables at their smallest, and the footer. The bottom tables then grow
	// into whatever the agents leave.
	if o.Height <= 0 {
		out = append(out, attn...)
		ag, _ := agents(st, s, w, -1, o)
		out = append(out, ag...)
		out = append(out, machineTables(st, s, w, -1, true)...)
	} else {
		fixed := len(out) + len(footer)
		maxAttn := max(3, (o.Height-fixed)/3)
		if len(attn) > maxAttn {
			more := len(attn) - (maxAttn - 1)
			attn = append(attn[:maxAttn-1], s.Dim.Render(fmt.Sprintf("  … %d more", more)))
		}
		fixed += len(attn)
		room := o.Height - fixed
		// Agents come first: if the bottom tables at their smallest would cut
		// agents off, the tables give way. Runaways are in the strip anyway.
		// Try the bottom tables smaller and smaller, then not at all.
		var ag []string
		for _, b := range [][]string{machineTables(st, s, w, 2, true), machineTables(st, s, w, 1, true), machineTables(st, s, w, 1, false), nil} {
			if len(b) > 0 && room-len(b) < 4 {
				continue
			}
			var cut bool
			if ag, cut = agents(st, s, w, max(0, room-len(b)), o); !cut {
				break
			}
		}
		bottom := fitTables(st, s, w, room-len(ag))
		out = append(out, attn...)
		out = append(out, ag...)
		out = append(out, bottom...)
	}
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
	line1 := title + host + "  " + counts
	if lipgloss.Width(line1) > w {
		line1 = title + "  " + counts
	}
	if lipgloss.Width(line1)+lipgloss.Width(clock)+1 <= w {
		line1 += strings.Repeat(" ", w-lipgloss.Width(line1)-lipgloss.Width(clock)) + clock
	}
	return []string{clipStyled(line1, w), clipStyled(cpuLine(st, s, w), w), clipStyled(memLine(st, s, w), w)}
}

func barWidth(w int) int { return int(clamp(float64(w)/4, 10, 40)) }

// cpuLine is the machine's CPU, split into agents, services and the rest,
// and its recent history.
func cpuLine(st *watch.State, s Styles, w int) string {
	m := st.Machine
	cpus := float64(max(1, m.CPUs))
	agents := st.AgentsCPU / cpus
	svc := st.ServicesCPU / cpus
	other := math.Max(0, m.CPU-agents-svc)
	bar := s.stacked(barWidth(w), seg{agents, "█", s.Bar}, seg{svc, "▓", s.Svc}, seg{other, "▒", s.Other})
	line := " " + s.Head.Render("CPU") + " " + bar + " " + s.level(m.CPU).Render(fmt.Sprintf("%3.0f%%", m.CPU))
	tail := ""
	if w >= 100 {
		tail = fmt.Sprintf("  %s %.2f/%d", s.Head.Render("load"), m.Load1, m.CPUs)
	}
	if room := w - lipgloss.Width(line) - lipgloss.Width(tail) - 2; room >= 8 {
		line += "  " + s.spark(st.CPUHistory, min(room, 60))
	}
	return line + tail
}

// memLine is memory in use, split the same way, with a legend that names
// the parts, and swap.
func memLine(st *watch.State, s Styles, w int) string {
	m := st.Machine
	total := float64(max(1, m.MemTotal))
	used := float64(m.MemUsed)
	// Resident sizes double-count shared pages, so the parts can add up to
	// more than is in use; scale them down to fit rather than overflow.
	agents, svc := float64(st.AgentsRSS), float64(st.ServicesRSS)
	if agents+svc > used && agents+svc > 0 {
		k := used / (agents + svc)
		agents, svc = agents*k, svc*k
	}
	other := used - agents - svc
	usedPct := 100 * used / total
	bar := s.stacked(barWidth(w),
		seg{100 * agents / total, "█", s.Bar}, seg{100 * svc / total, "▓", s.Svc}, seg{100 * other / total, "▒", s.Other})
	line := " " + s.Head.Render("MEM") + " " + bar + " " +
		s.level(usedPct).Render(fmt.Sprintf("%s/%s", watch.Bytes(m.MemUsed), watch.Bytes(m.MemTotal)))
	legend := []string{
		s.Bar.Render("█") + " agents " + watch.Bytes(st.AgentsRSS),
		s.Svc.Render(s.shade("▓")) + " services " + watch.Bytes(st.ServicesRSS),
		s.Other.Render(s.shade("▒")) + " other " + watch.Bytes(uint64(math.Max(0, other))),
	}
	if w < 100 {
		legend = []string{s.Bar.Render("█") + watch.Bytes(st.AgentsRSS), s.Svc.Render(s.shade("▓")) + watch.Bytes(st.ServicesRSS)}
	}
	for _, l := range legend {
		if lipgloss.Width(line)+2+lipgloss.Width(l) > w {
			return line
		}
		line += "  " + l
	}
	if m.SwapTotal > 0 {
		swapPct := 100 * float64(m.SwapUsed) / float64(m.SwapTotal)
		sw := fmt.Sprintf("   %s %s %s/%s", s.Head.Render("swap"), s.meter(swapPct, 6, s.level(swapPct)),
			watch.Bytes(m.SwapUsed), watch.Bytes(m.SwapTotal))
		if lipgloss.Width(line)+lipgloss.Width(sw) <= w {
			line += sw
		}
	}
	return line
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
	// Finished-and-unseen is the least urgent kind; when there are several,
	// one line names them all (each still has its row in the table below).
	items := st.Attention
	var done []string
	for _, a := range items {
		if a.Kind == watch.AttnDone {
			done = append(done, a.Who)
		}
	}
	if len(done) >= 3 {
		var kept []watch.Attn
		for _, a := range items {
			if a.Kind != watch.AttnDone {
				kept = append(kept, a)
			} else if len(kept) == 0 || kept[len(kept)-1].Kind != watch.AttnDone {
				kept = append(kept, watch.Attn{Kind: watch.AttnDone, Who: fmt.Sprintf("%d agents", len(done)),
					Text: strings.Join(done, ", "), Since: a.Since})
			}
		}
		items = kept
	}
	for _, a := range items {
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

var groupNames = map[string]string{watch.GroupAttn: "needs you", watch.GroupWorking: "working", watch.GroupIdle: "idle"}

func (s Styles) group(g string) lipgloss.Style {
	switch g {
	case watch.GroupAttn:
		return s.Offer
	case watch.GroupWorking:
		return s.Working
	}
	return s.Idle
}

func groupOf(r watch.Row) string {
	if r.Group != "" {
		return r.Group
	}
	return watch.GroupOf(r)
}

// ordered returns the agents grouped (needs you, working, idle). Inside a
// group they keep the collector's workspace order, so rows do not move
// unless asked to: by "cpu" or "mem".
func ordered(rows []watch.Row, by string) []watch.Row {
	rank := map[string]int{}
	for i, g := range watch.Groups {
		rank[g] = i
	}
	out := append([]watch.Row(nil), rows...)
	sort.SliceStable(out, func(a, b int) bool {
		ga, gb := rank[groupOf(out[a])], rank[groupOf(out[b])]
		if ga != gb {
			return ga < gb
		}
		switch by {
		case "cpu":
			return out[a].CPU > out[b].CPU
		case "mem":
			return out[a].RSS > out[b].RSS
		}
		return false
	})
	return out
}

// twoLines reports whether a row gets a second "↳ doing" line when there
// is room: working agents do. The others' last word is in the strip above.
func twoLines(r watch.Row) bool { return groupOf(r) == watch.GroupWorking && r.Doing != "" }

func agents(st *watch.State, s Styles, w, budget int, o Options) ([]string, bool) {
	rows := ordered(st.Agents, o.Sort)
	height := func(rows []watch.Row, two bool, notes int) int {
		n := 2 + notes + len(rows)
		prev := ""
		for _, r := range rows {
			if g := groupOf(r); g != prev {
				n++
				prev = g
			}
			if two && twoLines(r) {
				n++
			}
		}
		return n
	}
	hidden := 0
	// Out of room: drop idle agents first, from the bottom.
	if budget >= 0 && !o.ShowIdle {
		for height(rows, false, min(1, hidden)) > budget && len(rows) > 0 && groupOf(rows[len(rows)-1]) == watch.GroupIdle {
			rows = rows[:len(rows)-1]
			hidden++
		}
	}
	notes := min(1, hidden)
	twoLine := budget < 0 || height(rows, true, notes) <= budget
	more := 0
	if budget >= 0 && !twoLine {
		for height(rows, false, notes+min(1, more)) > budget && len(rows) > 0 {
			rows = rows[:len(rows)-1]
			more++
		}
	}

	var cols []col
	wide := w >= 160
	cpuBar := w >= 110
	switch {
	case w >= 100:
		repo := 16
		if w >= 120 {
			repo = 22
		}
		cpuW := 5
		if cpuBar {
			cpuW = 9
		}
		cols = []col{{"", 1, false}, {"STATE", 7, false}, {"K", 1, false}, {"WORKSPACE", 12, false}, {"AGENT", 12, false},
			{"REPO@BRANCH", repo, false}, {"FOR", 7, true}, {"CPU%", cpuW, true}, {"MEM", 5, true}}
		if wide {
			cols[5].width = 32
			cols = append(cols, col{"TASK", 36, false})
		}
	case w >= 70:
		cols = []col{{"", 1, false}, {"AGENT", 14, false}, {"BRANCH", 18, false}, {"FOR", 6, true}, {"CPU%", 5, true}}
	default:
		cols = []col{{"", 1, false}, {"AGENT", 12, false}, {"FOR", 6, true}}
	}
	fixed := 0
	for _, c := range cols {
		fixed += c.width + 1
	}
	doingW := max(8, w-fixed)
	anyTwo := false
	for _, r := range rows {
		anyTwo = anyTwo || twoLines(r)
	}
	label := "DOING"
	if !wide {
		label = "TASK · DOING"
		if twoLine && anyTwo {
			label = "TASK ↳ DOING"
		}
	}

	title := fmt.Sprintf("AGENTS (%d)", len(st.Agents))
	if o.Sort != "" {
		title += " by " + o.Sort
	}
	lines := []string{section(s, title, w)}
	var head []string
	for _, c := range cols {
		if c.right {
			head = append(head, fmt.Sprintf("%*s", c.width, c.name))
		} else {
			head = append(head, fit(c.name, c.width))
		}
	}
	lines = append(lines, s.Head.Render(strings.Join(head, " ")+" "+label))

	sizes := map[string]int{}
	for _, r := range st.Agents {
		sizes[groupOf(r)]++
	}
	prevWs, prevGroup := "", ""
	for _, r := range rows {
		if g := groupOf(r); g != prevGroup {
			lines = append(lines, " "+s.group(g).Render(groupNames[g])+s.Dim.Render(fmt.Sprintf(" %d", sizes[g])))
			prevGroup, prevWs = g, ""
		}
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
				num := cpuStyle.Render(fmt.Sprintf("%4s", pct(r.CPU)))
				switch {
				case c.width > 5 && r.CPU*float64(c.width-5)*8/100 >= 1:
					// One core is a full bar.
					cells = append(cells, s.meter(r.CPU, c.width-5, s.level(r.CPU))+" "+num)
				case c.width > 5:
					cells = append(cells, strings.Repeat(" ", c.width-4)+num)
				default:
					cells = append(cells, fmt.Sprintf("%*s", c.width-4, "")+num)
				}
			case "MEM":
				memStyle := s.Dim
				if r.RSS >= 1<<30 {
					memStyle = s.Hot
				}
				cells = append(cells, memStyle.Render(fmt.Sprintf("%*s", c.width, watch.Bytes(r.RSS))))
			case "TASK":
				cells = append(cells, fit(r.Title, c.width))
			}
		}
		row := strings.Join(cells, " ") + " "
		if groupOf(r) == watch.GroupAttn && !wide && len(st.Attention) > 0 {
			// Why it needs you is in the strip above; here, what it was working on.
			t := r.Title
			if t == "Claude Code" {
				t = ""
			}
			lines = append(lines, row+clip(firstNonEmpty(t, r.Doing), doingW))
			continue
		}
		if !twoLine || wide || !twoLines(r) {
			lines = append(lines, row+doing(r, s, doingW, !wide))
			continue
		}
		task, act := r.Title, r.Doing
		if task == "" || task == "Claude Code" {
			task, act = firstNonEmpty(act, task), ""
		}
		lines = append(lines, row+clip(task, doingW))
		if act != "" {
			// Start under the repo column: the cells to its left are short, the text is not.
			indent := fixed
			if w >= 100 {
				indent = 2 + 8 + 2 + 13 + 13
			}
			lines = append(lines, strings.Repeat(" ", indent)+s.Dim.Render(clip("↳ "+act, w-indent)))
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
	return lines, more > 0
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

func ports(h watch.Hot) string {
	if len(h.Ports) == 0 {
		return ""
	}
	ps := make([]string, len(h.Ports))
	for i, p := range h.Ports {
		ps[i] = fmt.Sprint(p)
	}
	out := ":" + ps[0]
	if len(ps) > 1 {
		out += fmt.Sprintf(" +%d", len(ps)-1)
	}
	if h.Inside {
		// The container's own ports; what the host publishes may differ.
		out = "(" + out + ")"
	}
	return out
}

// machineTables are the two tables under the agents: services (what plain
// panes and containers are running) and the machine's other heaviest
// processes. They sit side by side when there is room. rows limits each
// table's rows; -1 means no limit.
func machineTables(st *watch.State, s Styles, w, rows int, withProcs bool) []string {
	var svc, other []watch.Hot
	for _, h := range st.Hot {
		switch {
		case h.IsService():
			svc = append(svc, h)
		case h.Kind == watch.KindProcess:
			other = append(other, h)
		}
	}
	if len(svc) == 0 && len(other) == 0 {
		return nil
	}
	if !withProcs {
		other = nil
	}
	nOther := min(len(other), max(3, len(svc)), 6)
	if rows >= 0 {
		nOther = min(nOther, rows)
	}
	if w < 110 || nOther == 0 {
		left := serviceTable(svc, s, w, rows)
		if nOther == 0 {
			return left
		}
		return append(left, processTable(other[:nOther], s, w)...)
	}
	lw := w * 58 / 100
	rw := w - lw - 2
	left := serviceTable(svc, s, lw, rows)
	right := processTable(other[:nOther], s, rw)
	var out []string
	for i := range max(len(left), len(right)) {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, l+strings.Repeat(" ", max(0, lw-lipgloss.Width(l)))+"  "+r)
	}
	return out
}

// fitTables is the largest version of the bottom tables that fits in room
// lines: both tables, else services alone, else nothing.
func fitTables(st *watch.State, s Styles, w, room int) []string {
	var best []string
	for _, procs := range []bool{true, false} {
		for rows := 1; rows <= 12; rows++ {
			b := machineTables(st, s, w, rows, procs)
			if len(b) > room {
				break
			}
			best = b
		}
		if best != nil {
			return best
		}
	}
	return nil
}

func serviceTable(svc []watch.Hot, s Styles, w, rows int) []string {
	lines := []string{section(s, fmt.Sprintf("SERVICES (%d)", len(svc)), w)}
	if len(svc) == 0 {
		return append(lines, s.Dim.Render(clip("  nothing running in plain panes or containers", w)))
	}
	whereW, portW := 16, 12
	if w < 60 {
		whereW, portW = 0, 0
	}
	nameW := max(8, w-2-whereW-portW-6-6-boolInt(whereW > 0)-boolInt(portW > 0))
	if nameW > 44 {
		grow := min(nameW-44, 16)
		whereW, nameW = whereW+grow, nameW-grow
	}
	head := " " + fit("NAME", nameW+1)
	if whereW > 0 {
		head += fit("WHERE", whereW) + " "
	}
	if portW > 0 {
		head += fit("PORTS", portW) + " "
	}
	lines = append(lines, s.Head.Render(head+fmt.Sprintf("%5s %5s", "CPU%", "MEM")))
	shown := svc
	if rows >= 0 && len(shown) > rows {
		// Keep the runaway and busiest ones, in their usual order.
		idx := make([]int, len(svc))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool {
			x, y := svc[idx[a]], svc[idx[b]]
			if x.Runaway != y.Runaway {
				return x.Runaway
			}
			return x.CPU > y.CPU
		})
		idx = idx[:max(1, rows-1)]
		sort.Ints(idx)
		shown = nil
		for _, i := range idx {
			shown = append(shown, svc[i])
		}
	}
	for _, h := range shown {
		mark, st := " ", lipgloss.NewStyle()
		switch {
		case h.Runaway:
			mark, st = s.Runaway.Render("!"), s.Hot
		case h.CPU >= 50:
			mark = s.Hot.Render("▲")
		}
		line := st.Render(fit(h.Label, nameW)) + " "
		if whereW > 0 {
			line += s.Dim.Render(fit(h.Where, whereW)) + " "
		}
		if portW > 0 {
			line += s.Svc.Render(fit(ports(h), portW)) + " "
		}
		line += st.Render(fmt.Sprintf("%5s %5s", pct(h.CPU), watch.Bytes(h.RSS)))
		lines = append(lines, mark+line)
	}
	if len(shown) < len(svc) {
		lines = append(lines, s.Dim.Render(fmt.Sprintf("  … %d more", len(svc)-len(shown))))
	}
	return lines
}

func processTable(other []watch.Hot, s Styles, w int) []string {
	lines := []string{section(s, "TOP PROCESSES", w)}
	if len(other) == 0 {
		return append(lines, s.Dim.Render("  nothing heavy"))
	}
	nameW := max(6, w-1-4-6-6)
	lines = append(lines, s.Head.Render(" "+fit("NAME", nameW)+fmt.Sprintf("%4s %5s %5s", "N", "CPU%", "MEM")))
	for _, h := range other {
		mark, st := " ", lipgloss.NewStyle()
		switch {
		case h.Runaway:
			mark, st = s.Runaway.Render("!"), s.Hot
		case h.CPU >= 50:
			mark = s.Hot.Render("▲")
		}
		n := ""
		if h.Count > 1 {
			n = fmt.Sprintf("×%d", h.Count)
		}
		lines = append(lines, mark+st.Render(fit(h.Label, nameW))+s.Dim.Render(fmt.Sprintf("%4s", n))+
			st.Render(fmt.Sprintf(" %5s %5s", pct(h.CPU), watch.Bytes(h.RSS))))
	}
	return lines
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func footerLine(st *watch.State, s Styles, o Options, w int) string {
	sortBy := o.Sort
	if sortBy == "" {
		sortBy = "place"
	}
	keys := s.Key.Render("q") + " quit  " + s.Key.Render("r") + " refresh  " + s.Key.Render("i") + " idle  " +
		s.Key.Render("s") + " sort:" + sortBy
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
