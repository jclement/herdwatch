package watch

import (
	"os"
	"path/filepath"
	"strings"
)

// GitInfo finds the repository and branch for dir by reading .git files
// directly: no git process is started. Herdr worktrees live at
// ~/.herdr/worktrees/<repo>/<slug>, and are named after <repo>.
func GitInfo(dir string) (repo, branch string) {
	if dir == "" {
		return "", ""
	}
	d := filepath.Clean(dir)
	for {
		g := filepath.Join(d, ".git")
		st, err := os.Stat(g)
		if err == nil {
			gitdir := g
			repo = filepath.Base(d)
			if !st.IsDir() {
				b, err := os.ReadFile(g)
				if err != nil {
					return repo, ""
				}
				p := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
				if !filepath.IsAbs(p) {
					p = filepath.Join(d, p)
				}
				gitdir = p
				// <main>/.git/worktrees/<name>: the repo is <main>.
				if i := strings.Index(p, string(filepath.Separator)+".git"+string(filepath.Separator)+"worktrees"); i > 0 {
					repo = filepath.Base(p[:i])
				}
			}
			return repo, readHead(gitdir)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", ""
		}
		d = parent
	}
}

func readHead(gitdir string) string {
	b, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return ""
	}
	h := strings.TrimSpace(string(b))
	if ref, ok := strings.CutPrefix(h, "ref: "); ok {
		return strings.TrimPrefix(ref, "refs/heads/")
	}
	if len(h) > 8 {
		return h[:8]
	}
	return h
}
