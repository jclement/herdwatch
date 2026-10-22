// Package transcript summarises the tail of an agent's own session log:
// Claude Code's ~/.claude/projects/<dir>/<session>.jsonl and Codex's
// ~/.codex/sessions/YYYY/MM/DD/rollout-*-<session>.jsonl. Only the last
// tailBytes of a file are read, and only when its mtime has moved.
package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Logs are read from the end in growing windows until an assistant event
// turns up: some sessions end in large attachment or tool-result lines.
var windows = []int64{256 << 10, 2 << 20, 8 << 20}

// Summary is what the dashboard shows about a session.
type Summary struct {
	Path     string
	ModTime  time.Time // last write to the log: the agent's last activity
	LastText string    // last assistant text, one line
	LastTool string    // last tool the agent called, with a short argument
	LastAt   time.Time // timestamp of the last assistant event
	Offer    bool      // the last assistant message asks the user something
}

// ClaudeDir maps a working directory to Claude Code's project directory name.
func ClaudeDir(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// Reader finds and summarises session logs, caching by path and mtime.
type Reader struct {
	Home string

	mu    sync.Mutex
	cache map[string]Summary
	codex map[string]string // session id -> rollout path
}

func NewReader(home string) *Reader {
	return &Reader{Home: home, cache: map[string]Summary{}, codex: map[string]string{}}
}

// Claude summarises a Claude Code session. cwd is the directory the
// session was started in; if the file is not found there, every project
// directory is searched once for the session id.
func (r *Reader) Claude(cwd, session string) (Summary, bool) {
	if session == "" {
		return Summary{}, false
	}
	p := filepath.Join(r.Home, ".claude", "projects", ClaudeDir(cwd), session+".jsonl")
	if _, err := os.Stat(p); err != nil {
		m, _ := filepath.Glob(filepath.Join(r.Home, ".claude", "projects", "*", session+".jsonl"))
		if len(m) == 0 {
			return Summary{}, false
		}
		p = m[0]
	}
	return r.summarise(p, parseClaude)
}

// Codex summarises a Codex session by id.
func (r *Reader) Codex(session string) (Summary, bool) {
	if session == "" {
		return Summary{}, false
	}
	r.mu.Lock()
	p, ok := r.codex[session]
	r.mu.Unlock()
	if !ok {
		// Rollouts are filed by start date; look at the most recent days first.
		base := filepath.Join(r.Home, ".codex", "sessions")
		for d := 0; d < 14 && p == ""; d++ {
			day := time.Now().AddDate(0, 0, -d).Format("2006/01/02")
			m, _ := filepath.Glob(filepath.Join(base, day, "rollout-*"+session+".jsonl"))
			if len(m) > 0 {
				p = m[0]
			}
		}
		if p == "" {
			return Summary{}, false
		}
		r.mu.Lock()
		r.codex[session] = p
		r.mu.Unlock()
	}
	return r.summarise(p, parseCodex)
}

func (r *Reader) summarise(path string, parse func(io.Reader) Summary) (Summary, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return Summary{}, false
	}
	r.mu.Lock()
	c, ok := r.cache[path]
	r.mu.Unlock()
	if ok && c.ModTime.Equal(st.ModTime()) {
		return c, true
	}
	f, err := os.Open(path)
	if err != nil {
		return Summary{}, false
	}
	defer func() { _ = f.Close() }()
	var s Summary
	for _, w := range windows {
		off := max(0, st.Size()-w)
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return Summary{}, false
		}
		s = parse(f)
		if !s.LastAt.IsZero() || off == 0 {
			break
		}
	}
	s.Path = path
	s.ModTime = st.ModTime()
	r.mu.Lock()
	r.cache[path] = s
	r.mu.Unlock()
	return s, true
}

func lines(rd io.Reader, fn func([]byte)) {
	sc := bufio.NewScanner(rd)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	first := true
	for sc.Scan() {
		b := sc.Bytes()
		if first {
			// The first line after a seek is usually a fragment.
			first = false
			if len(b) == 0 || b[0] != '{' {
				continue
			}
		}
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		fn(b)
	}
}

type claudeLine struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Message   struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// ParseClaude summarises Claude Code JSONL read from rd.
func ParseClaude(rd io.Reader) Summary { return parseClaude(rd) }

func parseClaude(rd io.Reader) Summary {
	var s Summary
	lines(rd, func(b []byte) {
		var l claudeLine
		if json.Unmarshal(b, &l) != nil || l.Type != "assistant" {
			return
		}
		var blocks []claudeBlock
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return
		}
		for _, bl := range blocks {
			switch bl.Type {
			case "text":
				if t := strings.TrimSpace(bl.Text); t != "" {
					s.LastText = t
					s.LastAt = l.Timestamp
					s.LastTool = ""
				}
			case "tool_use":
				s.LastTool = bl.Name + toolArg(bl.Input)
				s.LastAt = l.Timestamp
			}
		}
	})
	s.Offer = IsOffer(s.LastText)
	s.LastText = OneLine(s.LastText)
	return s
}

type codexLine struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Payload   struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Name    string `json:"name"`
		Input   string `json:"input"`
		Args    string `json:"arguments"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"payload"`
}

// ParseCodex summarises a Codex rollout JSONL read from rd.
func ParseCodex(rd io.Reader) Summary { return parseCodex(rd) }

func parseCodex(rd io.Reader) Summary {
	var s Summary
	lines(rd, func(b []byte) {
		var l codexLine
		if json.Unmarshal(b, &l) != nil || l.Type != "response_item" {
			return
		}
		p := l.Payload
		switch p.Type {
		case "message":
			if p.Role != "assistant" {
				return
			}
			var parts []string
			for _, c := range p.Content {
				parts = append(parts, c.Text)
			}
			if t := strings.TrimSpace(strings.Join(parts, " ")); t != "" {
				s.LastText = t
				s.LastAt = l.Timestamp
				s.LastTool = ""
			}
		case "function_call", "custom_tool_call":
			arg := p.Input
			if arg == "" {
				arg = p.Args
			}
			s.LastTool = p.Name + shortArg(arg)
			s.LastAt = l.Timestamp
		}
	})
	s.Offer = IsOffer(s.LastText)
	s.LastText = OneLine(s.LastText)
	return s
}

// toolArg picks the most telling field of a Claude tool input.
func toolArg(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"description", "command", "file_path", "pattern", "url", "prompt", "query", "skill"} {
		if v, ok := m[k].(string); ok && v != "" {
			if k == "file_path" {
				v = filepath.Base(v)
			}
			return shortArg(v)
		}
	}
	return ""
}

func shortArg(s string) string {
	s = OneLine(s)
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > 60 {
		s = string(r[:59]) + "…"
	}
	return ": " + s
}

// OneLine collapses whitespace and strips markdown emphasis so text fits a cell.
func OneLine(s string) string {
	s = strings.NewReplacer("**", "", "`", "", "\r", " ", "\n", " ", "\t", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

var offerPhrases = []string{
	"want me to", "shall i", "should i", "would you like", "do you want",
	"let me know if", "let me know whether", "say the word", "happy to", "if you'd like",
	"if you want", "ready to proceed", "okay to proceed", "ok to proceed",
}

// IsOffer reports whether a final assistant message ends by asking the user
// for something: a question, or an offer to do more.
func IsOffer(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	paras := strings.Split(t, "\n\n")
	last := strings.ToLower(strings.TrimSpace(paras[len(paras)-1]))
	if strings.HasSuffix(strings.TrimRight(last, "*_` )"), "?") {
		return true
	}
	for _, p := range offerPhrases {
		if strings.Contains(last, p) {
			return true
		}
	}
	return false
}
