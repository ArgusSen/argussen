package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// In Docker, Status shows the container's own use – not the whole machine's, which is what /proc says in there.
func TestContainerStats(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) { os.WriteFile(dir+"/"+name, []byte(text), 0o644) }
	if containerStats(dir) != nil {
		t.Fatal("numbers without a cgroup")
	}
	write("memory.current", "3000000000\n")
	write("memory.stat", "anon 150000000\nfile 2850000000\nshmem 50000000\nactive_file 100000000\ninactive_file 2700000000\n")
	write("memory.max", "4000000000\n")
	write("cpu.stat", "usage_usec 1000000\nuser_usec 5\n")
	containerMu.Lock()
	containerAt, containerCPU = time.Now().Add(-10*time.Second), 0 // 1 s of CPU in 10 s
	containerMu.Unlock()
	a := containerStats(dir)
	if a == nil || a.MemUsage != 2e8 || a.MemLimit != 4e9 || a.MemPct != 5 {
		t.Fatalf("memory: %+v", a)
	}
	if n := a.CPU * float64(runtime.NumCPU()); n < 9 || n > 11 {
		t.Errorf("CPU %v %% of all cores, want 10 %% of one", a.CPU)
	}
	write("memory.max", "max\n")
	if a = containerStats(dir); a.MemLimit < 1e8 || a.MemPct <= 0 {
		t.Errorf("without a limit: %+v", a)
	}
}

// The same on a NAS whose Docker still has cgroup v1 (numbers as on a small NAS, kernel 5.13).
func TestContainerStatsV1(t *testing.T) {
	dir := t.TempDir()
	if readV1(dir) != nil {
		t.Fatal("numbers without a cgroup")
	}
	write := func(name, text string) {
		os.MkdirAll(filepath.Dir(dir+"/"+name), 0o755)
		os.WriteFile(dir+"/"+name, []byte(text), 0o644)
	}
	write("memory/memory.stat", "cache 103000000\nrss 10000000\ntotal_cache 103000000\ntotal_rss 40000000\ntotal_shmem 10000000\n")
	write("memory/memory.limit_in_bytes", "100000000\n")
	write("cpuacct/cpuacct.usage", "1000000000\n")
	containerMu.Lock()
	containerAt, containerCPU = time.Now().Add(-10*time.Second), 0 // 1 s of CPU in 10 s
	containerMu.Unlock()
	a := readV1(dir)
	if a == nil || a.MemUsage != 5e7 || a.MemLimit != 1e8 || a.MemPct != 50 {
		t.Fatalf("memory: %+v", a)
	}
	if n := a.CPU * float64(runtime.NumCPU()); n < 9 || n > 11 {
		t.Errorf("CPU %v %% of all cores, want 10 %% of one", a.CPU)
	}
	write("memory/memory.limit_in_bytes", "9223372036854771712\n") // no limit
	if a = readV1(dir); a.MemLimit != memTotal() {
		t.Errorf("without a limit: %+v", a)
	}
}

func TestMemTotal(t *testing.T) {
	if n := memTotal(); n < 1e8 || n > 1e14 {
		t.Errorf("memory: %v bytes", n)
	}
}
