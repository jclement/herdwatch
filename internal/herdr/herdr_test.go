package herdr

import (
	"os"
	"testing"
)

func TestParseSnapshot(t *testing.T) {
	b, err := os.ReadFile("testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSnapshot(b)
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != "0.9.5" || s.Protocol != 22 {
		t.Errorf("version = %q protocol = %d", s.Version, s.Protocol)
	}
	if len(s.Workspaces) != 13 || len(s.Tabs) != 32 || len(s.Panes) != 32 || len(s.Agents) != 23 {
		t.Fatalf("counts: ws=%d tabs=%d panes=%d agents=%d", len(s.Workspaces), len(s.Tabs), len(s.Panes), len(s.Agents))
	}

	status := map[string]int{}
	kinds := map[string]int{}
	for _, a := range s.Agents {
		status[a.AgentStatus]++
		kinds[a.Agent]++
	}
	if status[StatusWorking] != 12 || status[StatusIdle] != 11 {
		t.Errorf("status counts = %v", status)
	}
	if kinds["claude"] != 19 || kinds["codex"] != 4 {
		t.Errorf("agent kinds = %v", kinds)
	}

	a := s.Agents[0]
	if a.PaneID != "wV:p1" || a.Name != "orchestrator" || a.AgentSession == nil || a.AgentSession.Value == "" {
		t.Errorf("first agent = %+v", a)
	}
	// Some codex panes have no session id; the field must decode as nil.
	nilSessions := 0
	for _, a := range s.Agents {
		if a.AgentSession == nil {
			nilSessions++
		}
	}
	if nilSessions != 3 {
		t.Errorf("agents without session = %d, want 3", nilSessions)
	}
	// Plain shell panes report status unknown and no agent.
	plain := 0
	for _, p := range s.Panes {
		if p.Agent == "" {
			plain++
			if p.AgentStatus != StatusUnknown {
				t.Errorf("plain pane %s status %q", p.PaneID, p.AgentStatus)
			}
		}
	}
	if plain != 9 {
		t.Errorf("plain panes = %d, want 9", plain)
	}
}

func TestParseSnapshotErrors(t *testing.T) {
	for name, in := range map[string]string{
		"not json":    `herdr: socket not found`,
		"error":       `{"id":"x","error":{"code":"server_unavailable","message":"no server"}}`,
		"no result":   `{"id":"x"}`,
		"no snapshot": `{"id":"x","result":{}}`,
	} {
		if _, err := ParseSnapshot([]byte(in)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParseProcessInfo(t *testing.T) {
	b, err := os.ReadFile("testdata/process_info.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseProcessInfo(b)
	if err != nil {
		t.Fatal(err)
	}
	if p.PaneID != "w5Y:p3" || p.ShellPID != 1506321 || len(p.Fg) != 1 || p.Fg[0].Name != "bash" {
		t.Errorf("process info = %+v", p)
	}
}
