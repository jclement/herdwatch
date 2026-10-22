package watch

import (
	"math"
	"time"

	"github.com/jclement/herdwatch/internal/procs"
)

// Demo produces a believable, slowly changing State with fake agents, so the
// dashboard can be seen without live sessions. Frame n is deterministic.
type Demo struct {
	Cfg   Config
	Start time.Time
	n     int
}

type demoAgent struct {
	ws, tab, name, agent, repo, branch, title string
	status                                    string
	sinceMin                                  float64
	quietMin                                  float64
	doing                                     string
	offer                                     bool
	question                                  string
	cpu                                       float64
	rss                                       uint64
}

var demoAgents = []demoAgent{
	{"orchestrator", "orchestrator", "orchestrator", "claude", "frontdoor", "main", "Front door", "working", 2, 0.1, "Bash: agent-sync status", false, "", 4, 410 << 20},
	{"api", "api", "api-lead", "claude", "api", "develop", "Rate limiter for public API", "working", 14, 0.2, "Edit: limiter.go", false, "", 12, 520 << 20},
	{"api", "rv-sec", "rv-sec", "codex", "api", "feature/rate-limit", "Security review: rate limiter", "working", 6, 0.3, "exec: rg -n 'X-Forwarded-For' internal/", false, "", 9, 260 << 20},
	{"api", "rv-perf", "rv-perf", "codex", "api", "feature/rate-limit", "Performance review: rate limiter", "working", 31, 11, "exec: go test -bench . ./internal/limiter", false, "", 0.4, 240 << 20},
	{"api", "rv-core", "rv-core", "claude", "api", "feature/rate-limit", "Correctness review: rate limiter", "blocked", 3, 3, "Bash: psql -c 'select count(*) from tokens'", false, "Do you want to proceed?", 0.2, 380 << 20},
	{"web", "web", "web-lead", "claude", "web", "main", "Settings page redesign", "done", 4, 4, "Settings page now uses the new form components; all 212 tests pass. Want me to open the PR?", true, "", 0.1, 450 << 20},
	{"web", "dev", "", "", "web", "main", "", "", 0, 0, "vite dev --port 5174", false, "", 3, 380 << 20},
	{"1842-export", "1842-export", "w-1842", "claude", "app", "feature/1842-csv-export", "CSV export for monthly report", "working", 22, 1, "Bash: be test ./export/...", false, "", 38, 1300 << 20},
	{"1842-export", "be", "", "", "app", "feature/1842-csv-export", "", "", 0, 0, "be dev", false, "", 146, 5600 << 20},
	{"2203-map", "2203-map", "w-2203", "claude", "app", "feature/2203-map-layers", "Map layer toggles", "idle", 48, 48, "Pushed feature/2203-map-layers and opened PR 9921.", false, "", 0, 300 << 20},
	{"notes", "notes", "notes", "claude", "notes", "main", "Sync conflict handling", "idle", 190, 190, "Conflicts now keep both copies. Should I also add a merge view?", true, "", 0, 290 << 20},
	{"dotfiles", "dotfiles", "", "codex", "dotfiles", "main", "Hyprland keybinding cleanup", "idle", 600, 600, "Removed 14 duplicate bindings.", false, "", 0, 180 << 20},
	{"voice", "voice", "voice", "claude", "voice", "expr/wake-word", "Wake word latency spike", "working", 9, 0.5, "Read: detector.rs", false, "", 7, 610 << 20},
}

// Next returns the next demo frame.
func (d *Demo) Next() *State {
	d.n++
	return d.Frame(d.n)
}

// Frame builds demo frame n.
func (d *Demo) Frame(n int) *State {
	cfg := d.Cfg
	if cfg.Interval == 0 {
		cfg = DefaultConfig()
	}
	start := d.Start
	if start.IsZero() {
		start = time.Date(2026, 10, 22, 10, 48, 0, 0, time.Local)
	}
	now := start.Add(time.Duration(n) * cfg.Interval)
	min := func(m float64) time.Time { return now.Add(-time.Duration(m * float64(time.Minute))) }
	wobble := func(i int) float64 { return 1 + 0.25*math.Sin(float64(n)/2+float64(i)) }

	st := &State{
		At: now, Host: "relic", Herdr: "demo", Demo: true,
		Machine: procs.Machine{CPUs: 16, Load1: 3.42, MemTotal: 31 << 30, SwapTotal: 8 << 30, SwapUsed: 210 << 20, Uptime: 52 * time.Hour},
	}
	for i, a := range demoAgents {
		r := Row{
			PaneID: "d" + string(rune('A'+i)), Workspace: a.ws, WsNum: i + 1, Tab: a.tab, Agent: a.agent, Name: a.name,
			Status: a.status, Since: min(a.sinceMin), Activity: min(a.quietMin), Repo: a.repo, Branch: a.branch,
			Title: a.title, Doing: a.doing, Offer: a.offer, Question: a.question,
			CPU: a.cpu * wobble(i), RSS: a.rss, Procs: 3 + i%5, Cwd: "~/Work/" + a.repo,
		}
		if a.agent == "" {
			r.Command, r.Doing, r.Status, r.Title = a.doing, "", "", ""
			st.Panes = append(st.Panes, r)
			continue
		}
		r.Approx = a.sinceMin > 100
		r.Stalled = r.Status == "working" && now.Sub(r.Activity) >= cfg.StallAfter
		r.Group = GroupOf(r)
		st.AgentsCPU += r.CPU
		st.AgentsRSS += r.RSS
		st.Agents = append(st.Agents, r)
	}
	ports := map[string][]int{"vite dev --port 5174": {5174}, "be dev": {8080, 8081}}
	for _, p := range st.Panes {
		runaway := p.CPU >= cfg.HotCPU
		st.Hot = append(st.Hot, Hot{Kind: KindPane, Label: p.Command, Where: p.Place(), PID: 40000, Count: p.Procs,
			Ports: ports[p.Command], CPU: p.CPU, RSS: p.RSS, For: 3 * time.Minute, Runaway: runaway})
	}
	st.Hot = append(st.Hot,
		Hot{Kind: KindContainer, Label: "postgres", Where: "docker", PID: 41000, Count: 9, Ports: []int{5432}, Inside: true, CPU: 4.1 * wobble(1), RSS: 900 << 20},
		Hot{Kind: KindContainer, Label: "redis-server", Where: "docker", PID: 41100, Count: 2, Ports: []int{6379}, Inside: true, CPU: 0.6, RSS: 40 << 20},
		Hot{Kind: KindProcess, Label: "chromium", Where: "system", PID: 42000, Count: 31, CPU: 22 * wobble(2), RSS: 4300 << 20},
		Hot{Kind: KindProcess, Label: "code", Where: "system", PID: 42100, Count: 14, CPU: 6 * wobble(3), RSS: 1900 << 20},
		Hot{Kind: KindProcess, Label: "herdr", Where: "system", PID: 42200, Count: 1, CPU: 3.5, RSS: 310 << 20},
		Hot{Kind: KindProcess, Label: "Xwayland", Where: "system", PID: 42300, Count: 1, CPU: 1.2, RSS: 280 << 20},
	)
	SortHot(st.Hot)
	st.Machine.CPU = 0
	for _, h := range st.Hot {
		st.Machine.CPU += h.CPU
		if h.IsService() {
			st.ServicesCPU += h.CPU
			st.ServicesRSS += h.RSS
		}
	}
	st.Machine.CPU = (st.Machine.CPU + st.AgentsCPU) / float64(st.Machine.CPUs)
	st.Machine.MemUsed = 19<<30 + uint64(n%7)<<26
	// A few minutes of history: a build that ramped up and is easing off.
	for i := range 60 {
		k := float64(n + i - 60)
		spike := 55 * math.Exp(-math.Pow((float64(i)-38)/6, 2))
		st.CPUHistory = append(st.CPUHistory, 14+spike+5*math.Sin(k/2.3)+3*math.Sin(k/0.9))
		st.MemHistory = append(st.MemHistory, 55+float64(i)/10+2*math.Sin(k/9))
	}
	st.CPUHistory = append(st.CPUHistory, st.Machine.CPU)
	st.MemHistory = append(st.MemHistory, 100*float64(st.Machine.MemUsed)/float64(st.Machine.MemTotal))
	st.Attention = Attention(st)
	return st
}
