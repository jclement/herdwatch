// Package procs samples /proc: every process's CPU time and resident memory,
// the parent/child tree, and machine totals. CPU percentages come from the
// difference between two samples, so the first sample reports zero.
package procs

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// clockTicks is USER_HZ, which is 100 on every Linux architecture Go targets.
const clockTicks = 100

// Proc is one process in a sample.
type Proc struct {
	PID   int
	PPID  int
	Comm  string
	Ticks uint64 // utime + stime
	RSS   uint64 // bytes
	CPU   float64
}

// Machine holds whole-machine figures.
type Machine struct {
	CPUs       int
	CPU        float64 // percent of all CPUs, 0-100
	Load1      float64
	MemTotal   uint64
	MemUsed    uint64 // total - available
	SwapTotal  uint64
	SwapUsed   uint64
	Uptime     time.Duration
	ProcsCount int
}

// Sample is one pass over /proc.
type Sample struct {
	At       time.Time
	Procs    map[int]*Proc
	Children map[int][]int
	Machine  Machine

	cpuTotal, cpuIdle uint64
}

// Sampler keeps the previous sample so it can compute rates.
type Sampler struct {
	Root string // normally "/proc"
	prev *Sample
}

func NewSampler() *Sampler { return &Sampler{Root: "/proc"} }

// Sample reads /proc now.
func (s *Sampler) Sample() *Sample {
	root := s.Root
	if root == "" {
		root = "/proc"
	}
	now := time.Now()
	cur := &Sample{At: now, Procs: map[int]*Proc{}, Children: map[int][]int{}}
	pageSize := uint64(os.Getpagesize())

	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, e.Name(), "stat"))
		if err != nil {
			continue
		}
		p, ok := ParseStat(b, pageSize)
		if !ok {
			continue
		}
		p.PID = pid
		cur.Procs[pid] = p
	}
	for pid, p := range cur.Procs {
		cur.Children[p.PPID] = append(cur.Children[p.PPID], pid)
	}
	for _, c := range cur.Children {
		sort.Ints(c)
	}

	m := &cur.Machine
	m.ProcsCount = len(cur.Procs)
	if b, err := os.ReadFile(filepath.Join(root, "stat")); err == nil {
		cur.cpuTotal, cur.cpuIdle, m.CPUs = ParseCPU(b)
	}
	if b, err := os.ReadFile(filepath.Join(root, "meminfo")); err == nil {
		mi := ParseMeminfo(b)
		m.MemTotal = mi["MemTotal"]
		m.MemUsed = mi["MemTotal"] - mi["MemAvailable"]
		m.SwapTotal = mi["SwapTotal"]
		m.SwapUsed = mi["SwapTotal"] - mi["SwapFree"]
	}
	if b, err := os.ReadFile(filepath.Join(root, "loadavg")); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			m.Load1, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "uptime")); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			sec, _ := strconv.ParseFloat(f[0], 64)
			m.Uptime = time.Duration(sec) * time.Second
		}
	}

	if prev := s.prev; prev != nil {
		dt := now.Sub(prev.At).Seconds()
		if dt > 0 {
			for pid, p := range cur.Procs {
				if q, ok := prev.Procs[pid]; ok && p.Ticks >= q.Ticks {
					p.CPU = float64(p.Ticks-q.Ticks) / clockTicks / dt * 100
				}
			}
		}
		if dTotal := cur.cpuTotal - prev.cpuTotal; cur.cpuTotal > prev.cpuTotal {
			m.CPU = 100 * float64(dTotal-(cur.cpuIdle-prev.cpuIdle)) / float64(dTotal)
		}
	}
	s.prev = cur
	return cur
}

// ParseStat parses /proc/<pid>/stat. comm may contain spaces and parentheses,
// so fields are counted from the last ')'.
func ParseStat(b []byte, pageSize uint64) (*Proc, bool) {
	l := bytes.IndexByte(b, '(')
	r := bytes.LastIndexByte(b, ')')
	if l < 0 || r < l {
		return nil, false
	}
	f := strings.Fields(string(b[r+1:]))
	// f[0] is state (field 3); utime is field 14, stime 15, rss 24.
	if len(f) < 22 {
		return nil, false
	}
	ppid, _ := strconv.Atoi(f[1])
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	rss, _ := strconv.ParseInt(f[21], 10, 64)
	if rss < 0 {
		rss = 0
	}
	return &Proc{PPID: ppid, Comm: string(b[l+1 : r]), Ticks: ut + st, RSS: uint64(rss) * pageSize}, true
}

// ParseCPU returns total and idle (idle+iowait) jiffies from /proc/stat, and the CPU count.
func ParseCPU(b []byte) (total, idle uint64, cpus int) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		f := strings.Fields(line)
		if f[0] != "cpu" {
			cpus++
			continue
		}
		for i, v := range f[1:] {
			n, _ := strconv.ParseUint(v, 10, 64)
			// guest and guest_nice are already counted in user and nice.
			if i >= 8 {
				break
			}
			total += n
			if i == 3 || i == 4 {
				idle += n
			}
		}
	}
	return total, idle, cpus
}

// ParseMeminfo returns /proc/meminfo values in bytes.
func ParseMeminfo(b []byte) map[string]uint64 {
	m := map[string]uint64{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		if len(f) > 1 && f[1] == "kB" {
			n *= 1024
		}
		m[k] = n
	}
	return m
}

// Tree is the aggregate of a process and all its descendants.
type Tree struct {
	Root  int
	CPU   float64
	RSS   uint64
	Count int
	Top   *Proc // the descendant using the most CPU (or memory, if none uses CPU)
}

// Tree sums the subtree rooted at pid.
func (s *Sample) Tree(pid int) Tree {
	t := Tree{Root: pid}
	if _, ok := s.Procs[pid]; !ok {
		return t
	}
	stack := []int{pid}
	seen := map[int]bool{}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[p] {
			continue
		}
		seen[p] = true
		pr, ok := s.Procs[p]
		if !ok {
			continue
		}
		t.CPU += pr.CPU
		t.RSS += pr.RSS
		t.Count++
		if t.Top == nil || pr.CPU > t.Top.CPU || (pr.CPU == t.Top.CPU && pr.RSS > t.Top.RSS) {
			t.Top = pr
		}
		stack = append(stack, s.Children[p]...)
	}
	return t
}

// Descendants lists pid's descendants, breadth first.
func (s *Sample) Descendants(pid int) []*Proc {
	var out []*Proc
	q := append([]int(nil), s.Children[pid]...)
	for len(q) > 0 {
		p := q[0]
		q = q[1:]
		if pr, ok := s.Procs[p]; ok {
			out = append(out, pr)
		}
		q = append(q, s.Children[p]...)
	}
	return out
}

// Cmdline reads a process's command line, joined with spaces.
func (s *Sampler) Cmdline(pid int) string {
	root := s.Root
	if root == "" {
		root = "/proc"
	}
	b, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
}

// ListenPorts maps the socket inode of every listening TCP socket in the
// host's network namespace to its port, from /proc/net/tcp and tcp6.
func (s *Sampler) ListenPorts() map[uint64]int {
	root := s.Root
	if root == "" {
		root = "/proc"
	}
	out := map[uint64]int{}
	for _, f := range []string{"net/tcp", "net/tcp6"} {
		if b, err := os.ReadFile(filepath.Join(root, f)); err == nil {
			for ino, port := range ParseListen(b) {
				out[ino] = port
			}
		}
	}
	return out
}

// NetnsPorts lists the TCP ports listening inside pid's network namespace.
// For a container's process these are the container's own ports, which
// are readable even when its file descriptors are not.
func (s *Sampler) NetnsPorts(pid int) []int {
	root := s.Root
	if root == "" {
		root = "/proc"
	}
	set := map[int]bool{}
	for _, f := range []string{"net/tcp", "net/tcp6"} {
		if b, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), f)); err == nil {
			for _, port := range ParseListen(b) {
				set[port] = true
			}
		}
	}
	return sortedPorts(set)
}

// ParseListen reads /proc/net/tcp{,6} and returns inode -> port for sockets
// in the LISTEN state.
func ParseListen(b []byte) map[uint64]int {
	out := map[uint64]int{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		// sl local_address rem_address st tx:rx tr:when retrnsmt uid timeout inode
		if len(f) < 10 || f[3] != "0A" {
			continue
		}
		_, hexPort, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(hexPort, 16, 16)
		ino, err2 := strconv.ParseUint(f[9], 10, 64)
		if err != nil || err2 != nil || ino == 0 {
			continue
		}
		out[ino] = int(port)
	}
	return out
}

// Ports lists the ports that pids listen on, given ListenPorts' map. Processes
// whose file descriptors cannot be read are skipped.
func (s *Sampler) Ports(pids []int, listen map[uint64]int) []int {
	if len(listen) == 0 {
		return nil
	}
	root := s.Root
	if root == "" {
		root = "/proc"
	}
	set := map[int]bool{}
	for _, pid := range pids {
		dir := filepath.Join(root, strconv.Itoa(pid), "fd")
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			l, err := os.Readlink(filepath.Join(dir, e.Name()))
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]"), 10, 64)
			if err != nil {
				continue
			}
			if port, ok := listen[ino]; ok {
				set[port] = true
			}
		}
	}
	return sortedPorts(set)
}

func sortedPorts(set map[int]bool) []int {
	if len(set) == 0 {
		return nil
	}
	out := make([]int, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}
