package procs

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseStat(t *testing.T) {
	// comm can contain spaces and parentheses.
	line := "4242 (Web Content (x)) S 4200 4242 4242 0 -1 4194560 100 0 0 0 250 50 0 0 20 0 30 0 12345 999999 1000 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0"
	p, ok := ParseStat([]byte(line), 4096)
	if !ok {
		t.Fatal("not parsed")
	}
	if p.Comm != "Web Content (x)" || p.PPID != 4200 || p.Ticks != 300 || p.RSS != 1000*4096 {
		t.Errorf("got %+v", p)
	}
	if _, ok := ParseStat([]byte("garbage"), 4096); ok {
		t.Error("garbage parsed")
	}
}

func TestParseCPUAndMeminfo(t *testing.T) {
	total, idle, cpus := ParseCPU([]byte("cpu  100 0 50 800 50 0 0 0 7 7\ncpu0 50 0 25 400 25 0 0 0 0 0\ncpu1 50 0 25 400 25 0 0 0 0 0\nintr 1\n"))
	if total != 1000 || idle != 850 || cpus != 2 {
		t.Errorf("ParseCPU = %d %d %d", total, idle, cpus)
	}
	m := ParseMeminfo([]byte("MemTotal:       32000000 kB\nMemAvailable:   12000000 kB\nHugePages_Total:       0\n"))
	if m["MemTotal"] != 32000000*1024 || m["MemAvailable"] != 12000000*1024 || m["HugePages_Total"] != 0 {
		t.Errorf("ParseMeminfo = %v", m)
	}
}

// fakeProc writes a minimal /proc tree.
type fakeProc struct{ root string }

func (f fakeProc) proc(t *testing.T, pid, ppid int, comm string, ticks, rssPages int) {
	t.Helper()
	d := filepath.Join(f.root, fmt.Sprint(pid))
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (%s) S %d 0 0 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 0 0 %d 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0", pid, comm, ppid, ticks, rssPages)
	if err := os.WriteFile(filepath.Join(d, "stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "cmdline"), []byte(comm+"\x00--flag\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f fakeProc) file(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSamplerTreeAndRates(t *testing.T) {
	f := fakeProc{t.TempDir()}
	f.file(t, "meminfo", "MemTotal: 1000 kB\nMemAvailable: 400 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n")
	f.file(t, "loadavg", "1.50 1.00 0.50 2/300 999\n")
	f.file(t, "uptime", "3600.5 100.0\n")
	f.file(t, "stat", "cpu  0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0\n")
	f.proc(t, 10, 1, "bash", 0, 100)
	f.proc(t, 11, 10, "claude", 0, 1000)
	f.proc(t, 12, 11, "node", 0, 500)
	f.proc(t, 20, 1, "other", 0, 1)

	s := &Sampler{Root: f.root}
	first := s.Sample()
	if first.Machine.MemUsed != 600*1024 || first.Machine.Load1 != 1.5 || first.Machine.Uptime != time.Hour {
		t.Errorf("machine = %+v", first.Machine)
	}
	if tr := first.Tree(10); tr.CPU != 0 || tr.Count != 3 {
		t.Errorf("first tree = %+v", tr)
	}

	// One second later node has used 50 ticks: half a CPU.
	s.prev.At = s.prev.At.Add(-time.Second)
	f.proc(t, 12, 11, "node", 50, 500)
	f.file(t, "stat", "cpu  50 0 0 50 0 0 0 0\ncpu0 50 0 0 50 0 0 0 0\n")
	second := s.Sample()
	tr := second.Tree(10)
	if math.Abs(tr.CPU-50) > 2 {
		t.Errorf("tree CPU = %.1f, want ~50", tr.CPU)
	}
	if tr.RSS != uint64(1600*os.Getpagesize()) || tr.Top == nil || tr.Top.Comm != "node" {
		t.Errorf("tree = %+v top=%+v", tr, tr.Top)
	}
	if math.Abs(second.Machine.CPU-50) > 0.01 || second.Machine.CPUs != 1 {
		t.Errorf("machine CPU = %.1f over %d", second.Machine.CPU, second.Machine.CPUs)
	}
	if d := second.Descendants(10); len(d) != 2 || d[0].PID != 11 || d[1].PID != 12 {
		t.Errorf("descendants = %v", d)
	}
	if got := s.Cmdline(12); got != "node --flag" {
		t.Errorf("cmdline = %q", got)
	}
	if tr := second.Tree(999); tr.Count != 0 {
		t.Errorf("missing pid tree = %+v", tr)
	}
}

// tcp is a /proc/net/tcp with one listener on 5174 (inode 777) and one
// established connection (inode 778).
const tcp = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:1436 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 777 1 0 100 0 0 10 0
   1: 0100007F:1436 0100007F:D2F0 01 00000000:00000000 00:00000000 00000000  1000        0 778 1 0 20 4 30 10 -1
`

func TestParseListen(t *testing.T) {
	got := ParseListen([]byte(tcp))
	if len(got) != 1 || got[777] != 5174 {
		t.Errorf("ParseListen = %v", got)
	}
}

func TestPorts(t *testing.T) {
	f := fakeProc{t.TempDir()}
	if err := os.MkdirAll(filepath.Join(f.root, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.file(t, "net/tcp", tcp)
	f.proc(t, 10, 1, "node", 0, 1)
	fd := filepath.Join(f.root, "10", "fd")
	if err := os.MkdirAll(fd, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"3": "socket:[777]", "4": "socket:[778]", "5": "/dev/null"} {
		if err := os.Symlink(target, filepath.Join(fd, name)); err != nil {
			t.Fatal(err)
		}
	}
	s := &Sampler{Root: f.root}
	if got := s.Ports([]int{10, 11}, s.ListenPorts()); len(got) != 1 || got[0] != 5174 {
		t.Errorf("Ports = %v", got)
	}
	// A container's own namespace, read through one of its processes.
	if err := os.MkdirAll(filepath.Join(f.root, "10", "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.file(t, "10/net/tcp", tcp)
	if got := s.NetnsPorts(10); len(got) != 1 || got[0] != 5174 {
		t.Errorf("NetnsPorts = %v", got)
	}
	if got := s.NetnsPorts(99); got != nil {
		t.Errorf("NetnsPorts(missing) = %v", got)
	}
}
