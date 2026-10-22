package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jclement/herdwatch/internal/herdr"
	"github.com/jclement/herdwatch/internal/procs"
	"github.com/jclement/herdwatch/internal/transcript"
)

var t0 = time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC)

func TestTrackerStall(t *testing.T) {
	tr := NewTracker()
	stall := 5 * time.Minute
	obs := Observation{Status: "working", Fingerprint: "a"}

	r := tr.Observe("p", obs, t0, stall)
	if !r.Approx || !r.Since.Equal(t0) || r.Stalled {
		t.Fatalf("first sight = %+v", r)
	}
	// Same output for 4m: not yet stalled.
	if r := tr.Observe("p", obs, t0.Add(4*time.Minute), stall); r.Stalled {
		t.Error("stalled after 4m")
	}
	// 5m with no change: stalled.
	if r := tr.Observe("p", obs, t0.Add(5*time.Minute), stall); !r.Stalled {
		t.Error("not stalled after 5m")
	}
	// New output clears it.
	obs.Fingerprint = "b"
	r = tr.Observe("p", obs, t0.Add(6*time.Minute), stall)
	if r.Stalled || !r.Activity.Equal(t0.Add(6*time.Minute)) {
		t.Errorf("after output = %+v", r)
	}
	// A newer session-log mtime also counts as activity.
	r = tr.Observe("p", Observation{Status: "working", Fingerprint: "b", Hint: t0.Add(10 * time.Minute)}, t0.Add(12*time.Minute), stall)
	if r.Stalled || !r.Activity.Equal(t0.Add(10*time.Minute)) {
		t.Errorf("after log write = %+v", r)
	}
	// Idle agents are never stalled, however quiet.
	if r := tr.Observe("p", Observation{Status: "idle", Fingerprint: "b"}, t0.Add(60*time.Minute), stall); r.Stalled {
		t.Error("idle agent stalled")
	}
	// A zero threshold disables the check.
	if r := tr.Observe("q", obs, t0, 0); r.Stalled {
		t.Error("stalled with threshold 0")
	}
}

func TestTrackerStatusChange(t *testing.T) {
	tr := NewTracker()
	tr.Observe("p", Observation{Status: "working"}, t0, time.Minute)
	r := tr.Observe("p", Observation{Status: "idle"}, t0.Add(3*time.Minute), time.Minute)
	if r.Approx || !r.Since.Equal(t0.Add(3*time.Minute)) {
		t.Errorf("after change = %+v", r)
	}
	r = tr.Observe("p", Observation{Status: "idle"}, t0.Add(9*time.Minute), time.Minute)
	if !r.Since.Equal(t0.Add(3 * time.Minute)) {
		t.Errorf("since moved: %+v", r)
	}
}

func TestTrackerSeedsFromLog(t *testing.T) {
	tr := NewTracker()
	hint := t0.Add(-2 * time.Hour)
	// Idle at first sight: idle at least since the log was last written.
	r := tr.Observe("idle", Observation{Status: "idle", Hint: hint}, t0, 5*time.Minute)
	if !r.Approx || !r.Since.Equal(hint) {
		t.Errorf("idle seed = %+v", r)
	}
	// Working at first sight with an old log: stalled at once, but its
	// state age is unknown, so it starts now.
	r = tr.Observe("work", Observation{Status: "working", Hint: hint}, t0, 5*time.Minute)
	if !r.Stalled || !r.Since.Equal(t0) {
		t.Errorf("working seed = %+v", r)
	}
}

func TestTrackerSweepAndHot(t *testing.T) {
	tr := NewTracker()
	tr.Observe("gone", Observation{Status: "idle"}, t0, 0)
	tr.Sweep()
	tr.Sweep()
	if len(tr.panes) != 0 {
		t.Errorf("sweep kept %d panes", len(tr.panes))
	}
	if d := tr.Hot("k", true, t0); d != 0 {
		t.Errorf("first hot = %v", d)
	}
	if d := tr.Hot("k", true, t0.Add(time.Minute)); d != time.Minute {
		t.Errorf("hot for = %v", d)
	}
	tr.Hot("k", false, t0.Add(2*time.Minute))
	if d := tr.Hot("k", true, t0.Add(3*time.Minute)); d != 0 {
		t.Errorf("hot not reset: %v", d)
	}
}

func TestTrackerSettle(t *testing.T) {
	tr := NewTracker()
	hold := 6 * time.Second
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	settle := func(group string, sec int) string {
		tr.Observe("p", Observation{Status: "x"}, at(sec), 0)
		return tr.Settle("p", group, at(sec), hold)
	}
	if g := settle(GroupWorking, 0); g != GroupWorking {
		t.Fatalf("first sight = %s", g)
	}
	// A one-refresh flicker to idle does not move the row.
	if g := settle(GroupIdle, 3); g != GroupWorking {
		t.Errorf("after 0s idle = %s", g)
	}
	if g := settle(GroupWorking, 6); g != GroupWorking {
		t.Errorf("back to working = %s", g)
	}
	// Idle that holds for the settle time does.
	settle(GroupIdle, 9)
	if g := settle(GroupIdle, 12); g != GroupWorking {
		t.Errorf("idle 3s = %s", g)
	}
	if g := settle(GroupIdle, 15); g != GroupIdle {
		t.Errorf("idle 6s = %s", g)
	}
	// Without a settle time rows move at once; unknown panes pass through.
	if g := tr.Settle("p", GroupAttn, at(16), 0); g != GroupAttn {
		t.Errorf("hold 0 = %s", g)
	}
	if g := tr.Settle("nobody", GroupAttn, at(16), hold); g != GroupAttn {
		t.Errorf("unknown pane = %s", g)
	}
}

func TestGroupOf(t *testing.T) {
	for want, rows := range map[string][]Row{
		GroupAttn:    {{Status: "blocked"}, {Status: "done"}, {Status: "working", Stalled: true}, {Status: "idle", Offer: true}},
		GroupWorking: {{Status: "working"}, {Status: "working", Offer: true}},
		GroupIdle:    {{Status: "idle"}, {Status: "unknown"}},
	} {
		for _, r := range rows {
			if g := GroupOf(r); g != want {
				t.Errorf("GroupOf(%+v) = %s, want %s", r, g, want)
			}
		}
	}
}

func TestAttentionOrder(t *testing.T) {
	st := &State{At: t0, Agents: []Row{
		{Name: "idle", Status: "idle"},
		{Name: "done", Status: "done", Since: t0.Add(-time.Minute)},
		{Name: "asks", Status: "idle", Offer: true},
		{Name: "stall", Status: "working", Stalled: true, Activity: t0.Add(-7 * time.Minute), Doing: "Bash: make"},
		{Name: "block", Status: "blocked", Question: "Do you want to proceed?"},
		{Name: "work", Status: "working"},
	}, Hot: []Hot{{Label: "vite", Where: "web/dev", CPU: 180, Runaway: true}, {Label: "calm", CPU: 30}}}
	as := Attention(st)
	var got []string
	for _, a := range as {
		got = append(got, a.Kind+":"+a.Who)
	}
	want := "blocked:block runaway:vite stalled:stall asks:asks done:done"
	if strings.Join(got, " ") != want {
		t.Errorf("attention = %v\nwant %s", got, want)
	}
	if as[0].Text != "Do you want to proceed?" || !strings.Contains(as[2].Text, "quiet 7m") {
		t.Errorf("texts: %q / %q", as[0].Text, as[2].Text)
	}
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTails(t *testing.T) {
	if q := TailQuestion(readFixture(t, "tail-claude-blocked.txt")); q != "Do you want to proceed?" {
		t.Errorf("blocked question = %q", q)
	}
	if s := TailSummary(readFixture(t, "tail-codex-done.txt")); !strings.HasPrefix(s, "No substantiated deployment blockers found.") {
		t.Errorf("codex summary = %q", s)
	}
	s := TailSummary(readFixture(t, "tail-claude-working.txt"))
	if strings.Contains(s, "auto mode") || strings.Contains(s, "Tip:") || strings.Contains(s, "───") {
		t.Errorf("claude summary is UI chrome: %q", s)
	}
	// Spinners and timers do not change the fingerprint; new words do.
	a := Fingerprint("✻ Thinking… (3m 12s)\nRan tests")
	b := Fingerprint("✢ Thinking… (3m 15s)\nRan tests")
	c := Fingerprint("✢ Thinking… (3m 15s)\nRan tests\nFixed bug")
	if a != b || a == c {
		t.Errorf("fingerprints: %s %s %s", a, b, c)
	}
}

func TestGitInfo(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "api")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(main, ".git", "worktrees", "feat"), 0o755))
	must(os.MkdirAll(filepath.Join(main, "internal", "x"), 0o755))
	must(os.WriteFile(filepath.Join(main, ".git", "HEAD"), []byte("ref: refs/heads/develop\n"), 0o644))
	must(os.WriteFile(filepath.Join(main, ".git", "worktrees", "feat", "HEAD"), []byte("ref: refs/heads/feature/rate-limit\n"), 0o644))
	wt := filepath.Join(root, "worktrees", "api", "feature-rate-limit")
	must(os.MkdirAll(wt, 0o755))
	must(os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(main, ".git", "worktrees", "feat")+"\n"), 0o644))
	det := filepath.Join(root, "det")
	must(os.MkdirAll(filepath.Join(det, ".git"), 0o755))
	must(os.WriteFile(filepath.Join(det, ".git", "HEAD"), []byte("0123456789abcdef0123\n"), 0o644))

	for dir, want := range map[string]string{
		filepath.Join(main, "internal", "x"): "api@develop",
		wt:                                   "api@feature/rate-limit",
		det:                                  "det@01234567",
		root:                                 "@",
	} {
		r, b := GitInfo(dir)
		if r+"@"+b != want {
			t.Errorf("GitInfo(%s) = %s@%s, want %s", dir, r, b, want)
		}
	}
}

// fakeSource replays the recorded snapshot.
type fakeSource struct {
	snap  []byte
	err   error
	tails map[string]string
	pids  map[string]int
	mu    sync.Mutex
	reads []string
}

func (f *fakeSource) Snapshot(context.Context) (*herdr.Snapshot, error) {
	if f.err != nil {
		return nil, f.err
	}
	return herdr.ParseSnapshot(f.snap)
}

func (f *fakeSource) ProcessInfo(_ context.Context, id string) (*herdr.ProcessInfo, error) {
	return &herdr.ProcessInfo{PaneID: id, ShellPID: f.pids[id]}, nil
}

func (f *fakeSource) ReadTail(_ context.Context, id string, _ int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, id)
	return f.tails[id], nil
}

func newTestCollector(t *testing.T, src *fakeSource, now *time.Time) *Collector {
	t.Helper()
	c := NewCollector(DefaultConfig(), src)
	c.Logs = transcript.NewReader(t.TempDir()) // no session logs: tails only
	c.Sampler = &procs.Sampler{Root: t.TempDir()}
	c.Now = func() time.Time { return *now }
	c.host = "box"
	return c
}

func TestCollectFromFixture(t *testing.T) {
	snap, err := os.ReadFile("../herdr/testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{snap: snap, tails: map[string]string{}}
	now := t0
	c := newTestCollector(t, src, &now)

	st := c.Collect(context.Background())
	if st.Err != "" {
		t.Fatal(st.Err)
	}
	if len(st.Agents) != 23 || st.Herdr != "0.9.5" {
		t.Fatalf("agents = %d herdr = %q", len(st.Agents), st.Herdr)
	}
	// Names come from the agents list; rows are in workspace order.
	if st.Agents[0].Label() != "orchestrator" || st.Agents[0].Workspace != "orchestrator" {
		t.Errorf("first row = %+v", st.Agents[0])
	}
	for i := 1; i < len(st.Agents); i++ {
		if st.Agents[i].WsNum < st.Agents[i-1].WsNum {
			t.Fatalf("rows out of order at %d", i)
		}
	}
	// Without session logs every agent's tail is read.
	if len(src.reads) != 23 {
		t.Errorf("tail reads = %d", len(src.reads))
	}

	// Ten minutes of identical output: every working agent is stalled.
	now = t0.Add(10 * time.Minute)
	st = c.Collect(context.Background())
	c2 := st.Counts()
	if c2["stalled"] != c2["working"] || c2["working"] == 0 {
		t.Errorf("counts after quiet period = %v", c2)
	}
	stalled := 0
	for _, a := range st.Attention {
		if a.Kind == AttnStalled {
			stalled++
		}
	}
	if stalled != c2["working"] {
		t.Errorf("stalled in strip = %d, want %d", stalled, c2["working"])
	}
}

// A plain pane running a dev server, a container and a browser, in a fake /proc.
func TestCollectServicesAndProcesses(t *testing.T) {
	snap, err := os.ReadFile("../herdr/testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	proc := func(pid, ppid int, comm string, rssPages int) {
		t.Helper()
		write(fmt.Sprintf("%d/stat", pid), fmt.Sprintf("%d (%s) S %d 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0 0 %d 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0", pid, comm, ppid, rssPages))
		write(fmt.Sprintf("%d/cmdline", pid), comm)
	}
	listen := "  sl local rem st tx rx tr retr uid timeout inode\n   0: 00000000:1436 00000000:0000 0A 0:0 0:0 0 1000 0 777 1\n"
	write("meminfo", "MemTotal: 1000000 kB\nMemAvailable: 500000 kB\n")
	write("stat", "cpu  0 0 0 0 0 0 0 0\n")
	write("net/tcp", listen)
	proc(100, 1, "bash", 100)
	proc(101, 100, "vite", 50000)
	if err := os.MkdirAll(filepath.Join(root, "101/fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[777]", filepath.Join(root, "101/fd/3")); err != nil {
		t.Fatal(err)
	}
	proc(200, 1, "containerd-shim", 100)
	proc(201, 200, "postgres", 100000)
	write("201/net/tcp", strings.ReplaceAll(listen, "1436", "1538"))
	proc(300, 1, "chromium", 200000)
	proc(301, 300, "chromium", 200000)
	proc(400, 1, "tiny", 10)

	src := &fakeSource{snap: snap, tails: map[string]string{}, pids: map[string]int{"w5Y:p3": 100}}
	now := t0
	c := newTestCollector(t, src, &now)
	c.Sampler = &procs.Sampler{Root: root}
	st := c.Collect(context.Background())

	got := map[string]Hot{}
	for _, h := range st.Hot {
		got[h.Kind+":"+h.Label] = h
	}
	if h := got["pane:vite"]; len(h.Ports) != 1 || h.Ports[0] != 5174 || h.Inside {
		t.Errorf("dev server = %+v", h)
	}
	if h := got["container:postgres"]; len(h.Ports) != 1 || h.Ports[0] != 5432 || !h.Inside {
		t.Errorf("container = %+v", h)
	}
	if h := got["process:chromium"]; h.Count != 2 || h.RSS != 400000*uint64(os.Getpagesize()) {
		t.Errorf("chromium = %+v", h)
	}
	if _, ok := got["process:tiny"]; ok {
		t.Error("tiny process listed")
	}
	if st.ServicesRSS == 0 || len(st.CPUHistory) != 1 || len(st.MemHistory) != 1 || st.MemHistory[0] != 50 {
		t.Errorf("services RSS %d, history %v %v", st.ServicesRSS, st.CPUHistory, st.MemHistory)
	}
	// Panes come before containers, containers before other processes.
	last := -1
	rank := map[string]int{KindAgent: 0, KindPane: 1, KindContainer: 2, KindProcess: 3}
	for _, h := range st.Hot {
		if rank[h.Kind] < last {
			t.Fatalf("hot list out of order: %+v", st.Hot)
		}
		last = rank[h.Kind]
	}
	for _, r := range st.Agents {
		if r.Group != GroupOf(r) {
			t.Errorf("%s: group %q, want %q on first sight", r.Label(), r.Group, GroupOf(r))
		}
	}
}

func TestCollectHerdrDown(t *testing.T) {
	src := &fakeSource{err: errors.New("herdr api: server not running")}
	now := t0
	st := newTestCollector(t, src, &now).Collect(context.Background())
	if st.Err == "" || len(st.Attention) == 0 || st.Attention[0].Kind != AttnError {
		t.Errorf("state = %+v", st)
	}
}

func TestShortCommandAndFormat(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/node /home/dev/app/node_modules/.bin/vite dev --port 5174": "vite dev --port 5174",
		"/home/dev/.local/bin/be dev":                                        "be dev",
		"python3 -m http.server":                                             "python3 -m http.server",
		"sh /home/dev/.herdr/worktrees/be/x/cli/bin/be dev":                  "be dev",
	} {
		if got := ShortCommand(in); got != want {
			t.Errorf("ShortCommand(%q) = %q", in, got)
		}
	}
	for d, want := range map[time.Duration]string{
		42 * time.Second: "42s", 7 * time.Minute: "7m", 3*time.Hour + 12*time.Minute: "3h12m",
		20 * time.Hour: "20h", 52 * time.Hour: "2d4h", -time.Second: "0s",
	} {
		if got := Dur(d); got != want {
			t.Errorf("Dur(%v) = %q, want %q", d, got, want)
		}
	}
	if Bytes(812<<20) != "812M" || Bytes(3500<<20) != "3.4G" || Bytes(12<<30) != "12G" {
		t.Errorf("Bytes: %s %s %s", Bytes(812<<20), Bytes(3500<<20), Bytes(12<<30))
	}
}

func TestDemoFrame(t *testing.T) {
	d := &Demo{Cfg: DefaultConfig()}
	st := d.Frame(1)
	c := st.Counts()
	if c["blocked"] != 1 || c["stalled"] != 1 || len(st.Panes) != 2 {
		t.Errorf("demo counts = %v panes = %d", c, len(st.Panes))
	}
	kinds := map[string]bool{}
	for _, a := range st.Attention {
		kinds[a.Kind] = true
	}
	for _, k := range []string{AttnBlocked, AttnStalled, AttnOffer, AttnRunaway} {
		if !kinds[k] {
			t.Errorf("demo strip has no %s", k)
		}
	}
}
