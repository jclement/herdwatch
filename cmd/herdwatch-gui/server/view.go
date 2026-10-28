package server

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jclement/herdwatch/internal/watch"
)

// View is one frame as the page draws it: the TUI's arithmetic done here,
// so the page only lays things out.
type View struct {
	Seq        int64          `json:"seq"`
	At         string         `json:"at"`
	Host       string         `json:"host"`
	Herdr      string         `json:"herdr"`
	Demo       bool           `json:"demo"`
	Err        string         `json:"err,omitempty"`
	Interval   string         `json:"interval"`
	StallAfter string         `json:"stallAfter"`
	Counts     map[string]int `json:"counts"`
	CPU        CPU            `json:"cpu"`
	Mem        Mem            `json:"mem"`
	Attention  []Attn         `json:"attention"`
	Agents     []Agent        `json:"agents"`
	Services   []Hot          `json:"services"`
	Processes  []Hot          `json:"processes"`
}

// CPU is machine CPU split into agents, services and the rest, each a
// percentage of all CPUs.
type CPU struct {
	Total    float64   `json:"total"`
	Agents   float64   `json:"agents"`
	Services float64   `json:"services"`
	Other    float64   `json:"other"`
	Load1    float64   `json:"load1"`
	CPUs     int       `json:"cpus"`
	History  []float64 `json:"history"`
}

// Mem is memory in use split the same way, each part a percentage of the
// total, with sizes for the legend.
type Mem struct {
	UsedPct     float64   `json:"usedPct"`
	Used        string    `json:"used"`
	Total       string    `json:"total"`
	Agents      float64   `json:"agents"`
	Services    float64   `json:"services"`
	Other       float64   `json:"other"`
	AgentsSize  string    `json:"agentsSize"`
	ServiceSize string    `json:"servicesSize"`
	OtherSize   string    `json:"otherSize"`
	SwapPct     float64   `json:"swapPct"`
	SwapUsed    string    `json:"swapUsed,omitempty"`
	SwapTotal   string    `json:"swapTotal,omitempty"`
	History     []float64 `json:"history"`
}

type Attn struct {
	Kind  string `json:"kind"`
	Who   string `json:"who"`
	Where string `json:"where"`
	Text  string `json:"text"`
	Age   string `json:"age"`
}

type Agent struct {
	ID        string  `json:"id"`
	Group     string  `json:"group"`
	Status    string  `json:"status"`
	Stalled   bool    `json:"stalled"`
	Offer     bool    `json:"offer"`
	Kind      string  `json:"kind"` // C, X, or the agent's initial
	Agent     string  `json:"agent"`
	Workspace string  `json:"workspace"`
	Name      string  `json:"name"`
	Repo      string  `json:"repo"`
	Branch    string  `json:"branch"`
	Age       string  `json:"age"`
	Order     int     `json:"order"` // place order, for going back from a sort
	CPU       float64 `json:"cpu"`   // 100 is one core
	RSS       uint64  `json:"rss"`
	Mem       string  `json:"mem"`
	Title     string  `json:"title"`
	Doing     string  `json:"doing"`
	Question  string  `json:"question,omitempty"`
	Note      string  `json:"note,omitempty"` // why it needs you, worded as the TUI's strip
	Focused   bool    `json:"focused"`
}

type Hot struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Label   string  `json:"label"`
	Where   string  `json:"where"`
	Ports   string  `json:"ports"`
	Count   int     `json:"count"`
	CPU     float64 `json:"cpu"`
	Mem     string  `json:"mem"`
	Runaway bool    `json:"runaway"`
	For     string  `json:"for,omitempty"`
}

// NewView turns a collected state into a frame.
func NewView(st *watch.State, cfg watch.Config) View {
	v := View{
		At:         st.At.Format("15:04:05"),
		Host:       st.Host,
		Herdr:      st.Herdr,
		Demo:       st.Demo,
		Err:        st.Err,
		Interval:   cfg.Interval.String(),
		StallAfter: watch.Dur(cfg.StallAfter),
		Counts:     st.Counts(),
		CPU:        cpuOf(st),
		Mem:        memOf(st),
		Attention:  []Attn{},
		Agents:     []Agent{},
		Services:   []Hot{},
		Processes:  []Hot{},
	}
	for _, a := range st.Attention {
		v.Attention = append(v.Attention, Attn{Kind: a.Kind, Who: a.Who, Where: a.Where, Text: a.Text, Age: age(st, a.Since, false)})
	}
	for i, r := range st.Agents {
		g := r.Group
		if g == "" {
			g = watch.GroupOf(r)
		}
		v.Agents = append(v.Agents, Agent{
			ID: r.PaneID, Group: g, Status: r.Status, Stalled: r.Stalled, Offer: r.Offer,
			Kind: kind(r.Agent), Agent: r.Agent, Workspace: r.Place(), Name: r.Label(),
			Repo: r.Repo, Branch: r.Branch, Age: age(st, r.Since, r.Approx), Order: i,
			CPU: round1(r.CPU), RSS: r.RSS, Mem: watch.Bytes(r.RSS),
			Title: r.Title, Doing: r.Doing, Question: r.Question, Note: note(st, r), Focused: r.Focused,
		})
	}
	for _, h := range st.Hot {
		x := Hot{
			ID: h.Kind + "|" + h.Where + "|" + h.Label, Kind: h.Kind, Label: h.Label, Where: h.Where,
			Ports: Ports(h), Count: h.Count, CPU: round1(h.CPU), Mem: watch.Bytes(h.RSS), Runaway: h.Runaway,
		}
		if h.Runaway && h.For > 0 {
			x.For = watch.Dur(h.For)
		}
		switch {
		case h.IsService():
			v.Services = append(v.Services, x)
		case h.Kind == watch.KindProcess:
			v.Processes = append(v.Processes, x)
		}
	}
	return v
}

func cpuOf(st *watch.State) CPU {
	m := st.Machine
	cpus := float64(max(1, m.CPUs))
	agents := st.AgentsCPU / cpus
	svc := st.ServicesCPU / cpus
	return CPU{
		Total: round1(m.CPU), Agents: round1(agents), Services: round1(svc),
		Other: round1(math.Max(0, m.CPU-agents-svc)), Load1: m.Load1, CPUs: m.CPUs,
		History: nonNil(st.CPUHistory),
	}
}

func memOf(st *watch.State) Mem {
	m := st.Machine
	total := float64(max(1, m.MemTotal))
	used := float64(m.MemUsed)
	// Resident sizes double-count shared pages, so the parts can add up to
	// more than is in use; scale them down to fit, as the TUI does.
	agents, svc := float64(st.AgentsRSS), float64(st.ServicesRSS)
	if agents+svc > used && agents+svc > 0 {
		k := used / (agents + svc)
		agents, svc = agents*k, svc*k
	}
	other := math.Max(0, used-agents-svc)
	mem := Mem{
		UsedPct: round1(100 * used / total), Used: watch.Bytes(m.MemUsed), Total: watch.Bytes(m.MemTotal),
		Agents: round1(100 * agents / total), Services: round1(100 * svc / total), Other: round1(100 * other / total),
		AgentsSize: watch.Bytes(st.AgentsRSS), ServiceSize: watch.Bytes(st.ServicesRSS), OtherSize: watch.Bytes(uint64(other)),
		History: nonNil(st.MemHistory),
	}
	if m.SwapTotal > 0 {
		mem.SwapPct = round1(100 * float64(m.SwapUsed) / float64(m.SwapTotal))
		mem.SwapUsed, mem.SwapTotal = watch.Bytes(m.SwapUsed), watch.Bytes(m.SwapTotal)
	}
	return mem
}

// Ports reads as the TUI's: ":5174 +2", in brackets for a container's own.
func Ports(h watch.Hot) string {
	if len(h.Ports) == 0 {
		return ""
	}
	out := fmt.Sprintf(":%d", h.Ports[0])
	if len(h.Ports) > 1 {
		out += fmt.Sprintf(" +%d", len(h.Ports)-1)
	}
	if h.Inside {
		out = "(" + out + ")"
	}
	return out
}

func age(st *watch.State, since time.Time, approx bool) string {
	if since.IsZero() {
		return ""
	}
	a := watch.Dur(st.At.Sub(since))
	if approx {
		a = "≥" + a
	}
	return a
}

func kind(agent string) string {
	switch agent {
	case "claude":
		return "C"
	case "codex":
		return "X"
	case "":
		return ""
	}
	return strings.ToUpper(agent[:1])
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

func nonNil(f []float64) []float64 {
	if f == nil {
		return []float64{}
	}
	return f
}

// note is the text the needs-you strip would show for this row, so the page
// can say it on the row itself rather than list the agent twice.
func note(st *watch.State, r watch.Row) string {
	for _, a := range watch.Attention(&watch.State{At: st.At, Agents: []watch.Row{r}}) {
		return a.Text
	}
	return ""
}
