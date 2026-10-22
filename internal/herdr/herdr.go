// Package herdr reads herdr's state through its CLI. It only ever calls
// read-only subcommands: `api snapshot`, `pane process-info` and `pane read`.
package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Agent lifecycle states as herdr reports them.
const (
	StatusWorking = "working"
	StatusIdle    = "idle"
	StatusBlocked = "blocked"
	StatusDone    = "done"
	StatusUnknown = "unknown"
)

// Session identifies the agent's own session (a Claude or Codex session id).
type Session struct {
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Value  string `json:"value"`
}

// Pane is one terminal pane. Agent is empty when no agent was detected.
type Pane struct {
	PaneID        string   `json:"pane_id"`
	TabID         string   `json:"tab_id"`
	WorkspaceID   string   `json:"workspace_id"`
	TerminalID    string   `json:"terminal_id"`
	Agent         string   `json:"agent"`
	AgentStatus   string   `json:"agent_status"`
	AgentSession  *Session `json:"agent_session"`
	Name          string   `json:"name"`
	Cwd           string   `json:"cwd"`
	ForegroundCwd string   `json:"foreground_cwd"`
	Focused       bool     `json:"focused"`
	Title         string   `json:"terminal_title"`
	TitleStripped string   `json:"terminal_title_stripped"`
	Revision      int      `json:"revision"`
}

// Tab groups panes inside a workspace.
type Tab struct {
	TabID       string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	AgentStatus string `json:"agent_status"`
	PaneCount   int    `json:"pane_count"`
}

// Workspace is herdr's top-level grouping.
type Workspace struct {
	WorkspaceID string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	AgentStatus string `json:"agent_status"`
	TabCount    int    `json:"tab_count"`
	PaneCount   int    `json:"pane_count"`
	Focused     bool   `json:"focused"`
}

// Snapshot is the subset of `herdr api snapshot` that herdwatch uses.
type Snapshot struct {
	Version    string      `json:"version"`
	Protocol   int         `json:"protocol"`
	Workspaces []Workspace `json:"workspaces"`
	Tabs       []Tab       `json:"tabs"`
	Panes      []Pane      `json:"panes"`
	Agents     []Pane      `json:"agents"`
}

// ProcessInfo is the answer to `herdr pane process-info`.
type ProcessInfo struct {
	PaneID   string `json:"pane_id"`
	ShellPID int    `json:"shell_pid"`
	Fg       []struct {
		PID     int    `json:"pid"`
		Name    string `json:"name"`
		Cmdline string `json:"cmdline"`
	} `json:"foreground_processes"`
}

type envelope struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func unwrap(data []byte) (json.RawMessage, error) {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("herdr: bad JSON: %w", err)
	}
	if env.Error != nil {
		return nil, fmt.Errorf("herdr: %s: %s", env.Error.Code, env.Error.Message)
	}
	if env.Result == nil {
		return nil, fmt.Errorf("herdr: response has no result")
	}
	return env.Result, nil
}

// ParseSnapshot decodes `herdr api snapshot` output.
func ParseSnapshot(data []byte) (*Snapshot, error) {
	res, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Snapshot *Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(res, &wrap); err != nil {
		return nil, fmt.Errorf("herdr: bad snapshot: %w", err)
	}
	if wrap.Snapshot == nil {
		return nil, fmt.Errorf("herdr: response has no snapshot")
	}
	return wrap.Snapshot, nil
}

// ParseProcessInfo decodes `herdr pane process-info` output.
func ParseProcessInfo(data []byte) (*ProcessInfo, error) {
	res, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var wrap struct {
		ProcessInfo *ProcessInfo `json:"process_info"`
	}
	if err := json.Unmarshal(res, &wrap); err != nil {
		return nil, fmt.Errorf("herdr: bad process info: %w", err)
	}
	if wrap.ProcessInfo == nil {
		return nil, fmt.Errorf("herdr: response has no process_info")
	}
	return wrap.ProcessInfo, nil
}

// Client runs the herdr binary. It never passes --session, so it talks to
// the default session, the same one Jeff's agents live in.
type Client struct {
	Bin     string
	Timeout time.Duration
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	bin := c.Bin
	if bin == "" {
		bin = "herdr"
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("herdr %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("herdr %s: %w", args[0], err)
	}
	return out, nil
}

// Snapshot fetches the whole session state in one call.
func (c *Client) Snapshot(ctx context.Context) (*Snapshot, error) {
	out, err := c.run(ctx, "api", "snapshot")
	if err != nil {
		return nil, err
	}
	return ParseSnapshot(out)
}

// ProcessInfo returns the pane's shell pid and foreground processes.
func (c *Client) ProcessInfo(ctx context.Context, paneID string) (*ProcessInfo, error) {
	out, err := c.run(ctx, "pane", "process-info", "--pane", paneID)
	if err != nil {
		return nil, err
	}
	return ParseProcessInfo(out)
}

// ReadTail returns the last n lines of the pane's recent output as plain text.
func (c *Client) ReadTail(ctx context.Context, paneID string, n int) (string, error) {
	out, err := c.run(ctx, "pane", "read", paneID, "--source", "recent", "--lines", fmt.Sprint(n), "--format", "text")
	if err != nil {
		return "", err
	}
	return string(out), nil
}
