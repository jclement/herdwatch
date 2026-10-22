package watch

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
	"unicode"

	"github.com/jclement/herdwatch/internal/transcript"
)

// chrome is agent UI furniture that says nothing about the work.
var chrome = []string{
	"? for shortcuts", "for shortcuts", "ask codex to do anything", "esc to interrupt",
	"bypass permissions", "auto mode", "accept edits", "plan mode", "for agents",
	"ctrl+", "shift+tab", "context left", "tokens left", "to cycle", "tip:",
}

func isChrome(line string) bool {
	l := strings.ToLower(line)
	letters := 0
	for _, r := range line {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters++
		}
	}
	if letters < 3 || strings.Count(line, "─") >= 5 {
		return true
	}
	if strings.HasPrefix(line, "›") || strings.HasPrefix(line, ">") || strings.HasPrefix(line, "❯") {
		return true
	}
	// Status lines: "model · ~/path · title", "Worked for 3m 13s • 10:47 AM".
	if strings.Contains(line, "· ~/") || strings.Contains(line, "· /") || strings.HasPrefix(l, "worked for ") {
		return true
	}
	for _, c := range chrome {
		if strings.Contains(l, c) {
			return true
		}
	}
	return false
}

func tailLines(tail string) []string {
	var out []string
	for _, l := range strings.Split(tail, "\n") {
		l = strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "│┃|"))
		if l != "" && !isChrome(l) {
			out = append(out, l)
		}
	}
	return out
}

// TailSummary returns the last meaningful line of a pane's output.
func TailSummary(tail string) string {
	ls := tailLines(tail)
	if len(ls) == 0 {
		return ""
	}
	return transcript.OneLine(strings.TrimLeft(ls[len(ls)-1], "•●⏺✻✳·* "))
}

// TailQuestion finds the question a blocked agent is showing: the last line
// ending in '?', or failing that the last meaningful line.
func TailQuestion(tail string) string {
	ls := tailLines(tail)
	for i := len(ls) - 1; i >= 0; i-- {
		if strings.HasSuffix(ls[i], "?") {
			return transcript.OneLine(strings.TrimLeft(ls[i], "•●⏺✻✳·* "))
		}
	}
	if len(ls) > 0 {
		return transcript.OneLine(ls[len(ls)-1])
	}
	return ""
}

// Fingerprint hashes pane text with digits and symbols removed, so that
// spinners and elapsed-time counters do not count as new output.
func Fingerprint(tail string) string {
	var b strings.Builder
	for _, r := range tail {
		if unicode.IsLetter(r) || r == '\n' || r == ' ' || r == '.' || r == ',' {
			b.WriteRune(r)
		}
	}
	h := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(h[:8])
}
