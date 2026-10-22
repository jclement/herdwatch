package watch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jclement/herdwatch/internal/herdr"
	"github.com/jclement/herdwatch/internal/procs"
	"github.com/jclement/herdwatch/internal/transcript"
)

// Source is the read-only part of herdr that the collector needs.
type Source interface {
	Snapshot(ctx context.Context) (*herdr.Snapshot, error)
	ProcessInfo(ctx context.Context, paneID string) (*herdr.ProcessInfo, error)
	ReadTail(ctx context.Context, paneID string, lines int) (string, error)
}

// Collector builds a State on each call to Collect. It is not safe for
// concurrent use: the UI calls it from one goroutine at a time.
type Collector struct {
	Cfg     Config
	Src     Source
	Sampler *procs.Sampler
	Logs    *transcript.Reader
	Now     func() time.Time

	tracker  *Tracker
	shellPID map[string]int // pane id -> shell pid, from process-info
	cmdlines map[int]string
	host     string
}

func NewCollector(cfg Config, src Source) *Collector {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	return &Collector{
		Cfg:      cfg,
		Src:      src,
		Sampler:  procs.NewSampler(),
		Logs:     transcript.NewReader(home),
		Now:      time.Now,
		tracker:  NewTracker(),
		shellPID: map[string]int{},
		cmdlines: map[int]string{},
		host:     host,
	}
}

var shells = map[string]bool{
	"bash": true, "zsh": true, "fish": true, "sh": true, "dash": true, "nu": true,
	"login": true, "sudo": true, "env": true, "mise": true, "tmux": true, "xonsh": true,
}

const parallel = 8

// Collect gathers one frame.
func (c *Collector) Collect(ctx context.Context) *State {
	now := c.Now()
	st := &State{At: now, Host: c.host}
	sample := c.Sampler.Sample()
	st.Machine = sample.Machine

	snap, err := c.Src.Snapshot(ctx)
	if err != nil {
		st.Err = err.Error()
		st.Attention = append(st.Attention, Attn{Kind: AttnError, Who: "herdr", Text: err.Error(), Since: now})
		st.Hot = c.hot(sample, nil, now)
		return st
	}
	st.Herdr = snap.Version

	wsLabel, wsNum := map[string]string{}, map[string]int{}
	for _, w := range snap.Workspaces {
		wsLabel[w.WorkspaceID], wsNum[w.WorkspaceID] = w.Label, w.Number
	}
	tabLabel, tabNum := map[string]string{}, map[string]int{}
	for _, t := range snap.Tabs {
		tabLabel[t.TabID], tabNum[t.TabID] = t.Label, t.Number
	}

	// The agents list carries fields (the agent's name) that panes lack.
	panes := append([]herdr.Pane(nil), snap.Panes...)
	byPane := map[string]herdr.Pane{}
	for _, a := range snap.Agents {
		byPane[a.PaneID] = a
	}
	for i, p := range panes {
		if a, ok := byPane[p.PaneID]; ok {
			if p.Name == "" {
				panes[i].Name = a.Name
			}
			if p.Agent == "" {
				panes[i].Agent = a.Agent
			}
			if p.AgentSession == nil {
				panes[i].AgentSession = a.AgentSession
			}
		}
	}

	c.resolveShells(ctx, panes, sample)

	// Session logs, and pane tails for the agents a log cannot explain.
	summaries := make([]transcript.Summary, len(panes))
	hasLog := make([]bool, len(panes))
	tails := make([]string, len(panes))
	var wg sync.WaitGroup
	sem := make(chan struct{}, parallel)
	for i, p := range panes {
		if p.Agent == "" {
			continue
		}
		summaries[i], hasLog[i] = c.summary(p)
		if p.AgentStatus == herdr.StatusBlocked || p.AgentStatus == herdr.StatusUnknown || !hasLog[i] {
			wg.Add(1)
			go func(i int, id string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				tails[i], _ = c.Src.ReadTail(ctx, id, c.Cfg.TailLines)
			}(i, p.PaneID)
		}
	}
	wg.Wait()

	for i, p := range panes {
		r := Row{
			PaneID:    p.PaneID,
			Workspace: wsLabel[p.WorkspaceID],
			WsNum:     wsNum[p.WorkspaceID],
			Tab:       tabLabel[p.TabID],
			TabNum:    tabNum[p.TabID],
			Agent:     p.Agent,
			Name:      p.Name,
			Status:    p.AgentStatus,
			Cwd:       firstNonEmpty(p.ForegroundCwd, p.Cwd),
			Title:     p.TitleStripped,
			Focused:   p.Focused,
		}
		r.Repo, r.Branch = GitInfo(r.Cwd)
		if pid := c.shellPID[p.PaneID]; pid > 0 {
			t := sample.Tree(pid)
			r.CPU, r.RSS, r.Procs = t.CPU, t.RSS, t.Count
			if r.Agent == "" {
				r.Command = c.foreground(sample, pid)
			}
		}

		if r.Agent == "" {
			if r.Command != "" {
				st.Panes = append(st.Panes, r)
			}
			continue
		}

		sum := summaries[i]
		obs := Observation{Status: r.Status, Hint: sum.ModTime}
		if hasLog[i] {
			obs.Fingerprint = sum.ModTime.String()
			r.Doing = firstNonEmpty(sum.LastTool, sum.LastText)
			if r.Status != herdr.StatusWorking {
				r.Doing = firstNonEmpty(sum.LastText, sum.LastTool)
				r.Offer = sum.Offer
			}
		} else {
			obs.Fingerprint = Fingerprint(tails[i])
			r.Doing = TailSummary(tails[i])
		}
		if r.Status == herdr.StatusBlocked {
			r.Question = TailQuestion(tails[i])
		}
		res := c.tracker.Observe(p.PaneID, obs, now, c.Cfg.StallAfter)
		r.Since, r.Approx, r.Activity, r.Stalled = res.Since, res.Approx, res.Activity, res.Stalled
		st.AgentsCPU += r.CPU
		st.AgentsRSS += r.RSS
		st.Agents = append(st.Agents, r)
	}
	c.tracker.Sweep()

	byPlace := func(rs []Row) {
		sort.SliceStable(rs, func(a, b int) bool {
			if rs[a].WsNum != rs[b].WsNum {
				return rs[a].WsNum < rs[b].WsNum
			}
			if rs[a].TabNum != rs[b].TabNum {
				return rs[a].TabNum < rs[b].TabNum
			}
			return rs[a].PaneID < rs[b].PaneID
		})
	}
	byPlace(st.Agents)
	byPlace(st.Panes)

	st.Hot = c.hot(sample, append(st.Agents, st.Panes...), now)
	st.Attention = Attention(st)
	return st
}

func (c *Collector) summary(p herdr.Pane) (transcript.Summary, bool) {
	if p.AgentSession == nil || p.AgentSession.Value == "" {
		return transcript.Summary{}, false
	}
	switch p.Agent {
	case "claude":
		return c.Logs.Claude(p.Cwd, p.AgentSession.Value)
	case "codex":
		return c.Logs.Codex(p.AgentSession.Value)
	}
	return transcript.Summary{}, false
}

// resolveShells asks herdr for the shell pid of each pane it has not seen,
// or whose shell has gone. Pids are cached, so this is usually free.
func (c *Collector) resolveShells(ctx context.Context, panes []herdr.Pane, sample *procs.Sample) {
	live := map[string]bool{}
	var need []string
	for _, p := range panes {
		live[p.PaneID] = true
		if pid, ok := c.shellPID[p.PaneID]; !ok || (pid > 0 && sample.Procs[pid] == nil) {
			need = append(need, p.PaneID)
		}
	}
	for id := range c.shellPID {
		if !live[id] {
			delete(c.shellPID, id)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, parallel)
	for _, id := range need {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			pid := 0
			if info, err := c.Src.ProcessInfo(ctx, id); err == nil {
				pid = info.ShellPID
			}
			mu.Lock()
			c.shellPID[id] = pid
			mu.Unlock()
		}(id)
	}
	wg.Wait()
}

// foreground names what a plain pane is running: its first non-shell descendant.
func (c *Collector) foreground(sample *procs.Sample, shell int) string {
	for _, p := range sample.Descendants(shell) {
		if shells[p.Comm] {
			continue
		}
		cl, ok := c.cmdlines[p.PID]
		if !ok {
			cl = c.Sampler.Cmdline(p.PID)
			if len(c.cmdlines) > 4096 {
				c.cmdlines = map[int]string{}
			}
			c.cmdlines[p.PID] = cl
		}
		return ShortCommand(firstNonEmpty(cl, p.Comm))
	}
	return ""
}

// ShortCommand trims a command line for display: the program's base name and its arguments.
func ShortCommand(cl string) string {
	f := strings.Fields(cl)
	if len(f) == 0 {
		return ""
	}
	f[0] = filepath.Base(f[0])
	// "node /path/to/vite dev" reads better as "vite dev".
	if (f[0] == "node" || f[0] == "bun" || f[0] == "python" || f[0] == "python3") && len(f) > 1 && strings.Contains(f[1], "/") {
		f = append([]string{filepath.Base(f[1])}, f[2:]...)
	}
	return transcript.OneLine(strings.Join(f, " "))
}

// hot lists the heaviest process trees: panes, containers, and anything else
// on the machine using a lot of CPU.
func (c *Collector) hot(sample *procs.Sample, rows []Row, now time.Time) []Hot {
	var hs []Hot
	counted := map[int]bool{}
	for _, r := range rows {
		pid := c.shellPID[r.PaneID]
		if pid <= 0 {
			continue
		}
		for _, d := range sample.Descendants(pid) {
			counted[d.PID] = true
		}
		counted[pid] = true
		label := r.Command
		if r.IsAgent() {
			label = r.Agent
		}
		hs = append(hs, Hot{Label: label, Where: r.Place(), PID: pid, CPU: r.CPU, RSS: r.RSS, Agent: r.IsAgent()})
	}
	for pid, p := range sample.Procs {
		if counted[pid] {
			continue
		}
		if strings.HasPrefix(p.Comm, "containerd-shim") || p.Comm == "conmon" {
			t := sample.Tree(pid)
			for _, d := range sample.Descendants(pid) {
				counted[d.PID] = true
			}
			name := "container"
			if kids := sample.Descendants(pid); len(kids) > 0 {
				name = "container " + kids[0].Comm
			}
			hs = append(hs, Hot{Label: name, Where: "docker", PID: pid, CPU: t.CPU, RSS: t.RSS})
		}
	}
	for pid, p := range sample.Procs {
		if counted[pid] || (p.CPU < 20 && p.RSS < 1<<30) {
			continue
		}
		hs = append(hs, Hot{Label: p.Comm, Where: "system", PID: pid, CPU: p.CPU, RSS: p.RSS})
	}
	var out []Hot
	for _, h := range hs {
		key := fmt.Sprintf("%d", h.PID)
		h.For = c.tracker.Hot(key, h.CPU >= c.Cfg.HotCPU, now)
		h.Runaway = (h.CPU >= c.Cfg.HotCPU && h.For >= c.Cfg.HotFor) || (c.Cfg.HotMem > 0 && h.RSS >= c.Cfg.HotMem)
		// Agents already show their own CPU and memory; list them here only when runaway.
		if h.Runaway || (!h.Agent && (h.CPU >= 5 || h.RSS >= 512<<20)) {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Runaway != out[b].Runaway {
			return out[a].Runaway
		}
		return out[a].CPU > out[b].CPU || (out[a].CPU == out[b].CPU && out[a].RSS > out[b].RSS)
	})
	return out
}

// Attention builds the needs-attention strip from a State's rows and hot list.
func Attention(st *State) []Attn {
	var as []Attn
	if st.Err != "" {
		as = append(as, Attn{Kind: AttnError, Who: "herdr", Text: st.Err, Since: st.At})
	}
	for _, r := range st.Agents {
		where := r.Workspace
		switch {
		case r.Status == herdr.StatusBlocked:
			as = append(as, Attn{Kind: AttnBlocked, Who: r.Label(), Where: where, Text: firstNonEmpty(r.Question, r.Title), Since: r.Since})
		case r.Stalled:
			as = append(as, Attn{Kind: AttnStalled, Who: r.Label(), Where: where,
				Text: fmt.Sprintf("quiet %s · %s", Dur(st.At.Sub(r.Activity)), firstNonEmpty(r.Doing, r.Title)), Since: r.Activity})
		case r.Offer && (r.Status == herdr.StatusIdle || r.Status == herdr.StatusDone):
			as = append(as, Attn{Kind: AttnOffer, Who: r.Label(), Where: where, Text: firstNonEmpty(r.Doing, r.Title), Since: r.Since})
		case r.Status == herdr.StatusDone:
			as = append(as, Attn{Kind: AttnDone, Who: r.Label(), Where: where, Text: firstNonEmpty(r.Doing, r.Title), Since: r.Since})
		}
	}
	for _, h := range st.Hot {
		if h.Runaway {
			as = append(as, Attn{Kind: AttnRunaway, Who: h.Label, Where: h.Where,
				Text: fmt.Sprintf("%.0f%% CPU · %s", h.CPU, Bytes(h.RSS)), Since: st.At.Add(-h.For)})
		}
	}
	rank := map[string]int{AttnError: 0, AttnBlocked: 1, AttnRunaway: 2, AttnStalled: 3, AttnOffer: 4, AttnDone: 5}
	sort.SliceStable(as, func(a, b int) bool {
		if rank[as[a].Kind] != rank[as[b].Kind] {
			return rank[as[a].Kind] < rank[as[b].Kind]
		}
		return as[a].Since.After(as[b].Since)
	})
	return as
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// Dur formats a duration compactly: 42s, 7m, 3h12m, 2d4h.
func Dur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 10*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// Bytes formats a byte count compactly: 812M, 3.4G.
func Bytes(b uint64) string {
	switch {
	case b >= 10<<30:
		return fmt.Sprintf("%.0fG", float64(b)/(1<<30))
	case b >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0fM", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0fK", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%dB", b)
	}
}
