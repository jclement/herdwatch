// Package watch turns herdr, /proc and session logs into one State that the
// UI renders. It is the only place that decides what "stalled", "needs
// attention" and "runaway" mean.
package watch

import (
	"time"

	"github.com/jclement/herdwatch/internal/procs"
)

// Config holds the thresholds the dashboard judges by.
type Config struct {
	Interval   time.Duration // refresh period
	StallAfter time.Duration // working with no activity for this long is stalled
	HotCPU     float64       // a pane or process tree above this CPU% is hot
	HotFor     time.Duration // ...and runaway once it has been hot this long
	HotMem     uint64        // a tree above this RSS is runaway at once
	TailLines  int           // pane lines read for blocked and log-less agents
}

func DefaultConfig() Config {
	return Config{
		Interval:   3 * time.Second,
		StallAfter: 5 * time.Minute,
		HotCPU:     80,
		HotFor:     45 * time.Second,
		HotMem:     4 << 30,
		TailLines:  30,
	}
}

// Row is one pane: an agent, or a non-agent pane running something.
type Row struct {
	PaneID    string
	Workspace string
	WsNum     int
	Tab       string
	TabNum    int
	Agent     string // claude, codex, ... ; empty for a plain pane
	Name      string // herdr agent name, if any
	Status    string
	Seen      bool // herdr: "done" is an unseen completion; idle is seen
	Since     time.Time
	Approx    bool // Since is a lower bound: herdwatch started after the change
	Activity  time.Time
	Stalled   bool
	Offer     bool // finished, and its last message asks Jeff something
	Question  string
	Cwd       string
	Repo      string
	Branch    string
	Title     string // herdr terminal title, usually the task
	Doing     string // last tool call, or last message
	Command   string // foreground command of a plain pane
	CPU       float64
	RSS       uint64
	Procs     int
	Focused   bool
}

// IsAgent reports whether an agent was detected in the pane.
func (r Row) IsAgent() bool { return r.Agent != "" }

// Label is the short name shown for the row.
func (r Row) Label() string {
	if r.Name != "" {
		return r.Name
	}
	if r.Tab != "" && r.Tab != r.Workspace && !numeric(r.Tab) {
		return r.Tab
	}
	if r.Workspace != "" {
		return r.Workspace
	}
	if r.Agent != "" {
		return r.Agent
	}
	return r.PaneID
}

// Place is where the pane lives: "workspace" or "workspace/tab".
func (r Row) Place() string {
	if r.Tab == "" || r.Tab == r.Workspace || numeric(r.Tab) {
		return r.Workspace
	}
	return r.Workspace + "/" + r.Tab
}

func numeric(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// Hot is a process tree using a lot of CPU or memory.
type Hot struct {
	Label   string // what it is: command, container, pane
	Where   string // pane label or "system"
	PID     int
	CPU     float64
	RSS     uint64
	For     time.Duration // how long it has been hot
	Runaway bool
	Agent   bool // the tree is an agent's pane
}

// Attention kinds, in the order they are shown.
const (
	AttnBlocked = "blocked"
	AttnStalled = "stalled"
	AttnOffer   = "asks"
	AttnDone    = "done"
	AttnRunaway = "runaway"
	AttnError   = "error"
)

// Attn is one item in the needs-attention strip.
type Attn struct {
	Kind  string
	Who   string
	Where string
	Text  string
	Since time.Time
}

// State is everything one frame shows.
type State struct {
	At        time.Time
	Host      string
	Herdr     string // herdr version
	Machine   procs.Machine
	AgentsCPU float64
	AgentsRSS uint64
	Agents    []Row
	Panes     []Row // non-agent panes with something running
	Hot       []Hot
	Attention []Attn
	Err       string
	Demo      bool
}

// Counts returns how many agents are in each status.
func (s *State) Counts() map[string]int {
	c := map[string]int{}
	for _, r := range s.Agents {
		c[r.Status]++
		if r.Stalled {
			c["stalled"]++
		}
	}
	return c
}
