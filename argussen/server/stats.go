package main

import (
	"crypto/subtle"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"
)

func subtleEq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

var startTime = time.Now()

var cpuMu sync.Mutex
var cpuPrev [2]uint64 // busy, total
var cpuPct float64

// cpuSample reads /proc/stat (LXCFS shows the container's own numbers) and updates the usage.
func cpuSample() {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 8 || f[0] != "cpu" {
		return
	}
	var total, idle uint64
	for i, v := range f[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i == 3 || i == 4 { // idle + iowait
			idle += n
		}
	}
	cpuMu.Lock()
	if cpuPrev[1] > 0 && total > cpuPrev[1] {
		busy := (total - idle) - cpuPrev[0]
		cpuPct = 100 * float64(busy) / float64(total-cpuPrev[1])
	}
	cpuPrev = [2]uint64{total - idle, total}
	cpuMu.Unlock()
}

func init() {
	go func() {
		for {
			cpuSample()
			ownUse() // so the first who looks gets a CPU number
			time.Sleep(5 * time.Second)
		}
	}()
}

func memPct() float64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	vals := map[string]float64{}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 {
			n, _ := strconv.ParseFloat(f[1], 64)
			vals[strings.TrimSuffix(f[0], ":")] = n
		}
	}
	if vals["MemTotal"] == 0 {
		return 0
	}
	return 100 * (vals["MemTotal"] - vals["MemAvailable"]) / vals["MemTotal"]
}

func (s *Server) sysStats() map[string]any {
	var st syscall.Statfs_t
	nas := map[string]any{}
	if syscall.Statfs(store.Active(), &st) == nil {
		total := float64(st.Blocks) * float64(st.Bsize)
		free := float64(st.Bavail) * float64(st.Bsize)
		nas = map[string]any{"total_gb": total / 1e9, "free_gb": free / 1e9, "used_pct": 100 * (total - free) / total}
	}
	var today int
	n := time.Now().In(localTZ)
	midnight := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, localTZ)
	s.ev.db.QueryRow(`SELECT COUNT(*) FROM events WHERE start >= ?`, midnight.UnixMilli()).Scan(&today)
	cpuMu.Lock()
	cpu := cpuPct
	cpuMu.Unlock()
	argussen := map[string]any{"used_gb": -1.0, "max_gb": s.ev.settings.MaxGB()}
	if b := usage.Load(); b >= 0 {
		argussen["used_gb"] = math.Round(float64(b)/1e9*10) / 10
	}
	mem := memPct()
	var app map[string]any
	// ArgusSen's own use, not the machine's: as the app's page in Home Assistant shows it, or the Docker container's
	var a *appUse
	if s.cfg.Ingress {
		a = appStats()
	} else if s.cfg.Standalone {
		a = ownUse()
	}
	if a != nil {
		cpu, mem = a.CPU, a.MemPct
		app = map[string]any{"mem_mb": math.Round(a.MemUsage / 1e6), "mem_limit_mb": math.Round(a.MemLimit / 1e6)}
	}
	return map[string]any{"cpu_pct": cpu, "mem_pct": mem, "app": app, "nas": nas, "argussen": argussen, "storage_ok": !s.storagePaused.Load(), "storage_low": s.storageLow.Load(), "ai_note": aiNote(s.cfg), "ai_ok": !s.ev.aiFailed.Load(), "ai_device": aiDevice(s.cfg.AI()), "db_ok": s.dbOK(), "storage_local": store.useLocal.Load(),
		"uptime_s": int64(time.Since(startTime).Seconds()), "events_today": today}
}

// appStats: the app's CPU and memory from the Supervisor (cached for 5 seconds); nil if it cannot be asked.
type appUse struct {
	CPU      float64 `json:"cpu_percent"`
	MemUsage float64 `json:"memory_usage"`
	MemLimit float64 `json:"memory_limit"`
	MemPct   float64 `json:"memory_percent"`
}

var appStatsMu sync.Mutex
var appStatsAt time.Time
var appStatsLast *appUse

func appStats() *appUse {
	appStatsMu.Lock()
	defer appStatsMu.Unlock()
	if time.Since(appStatsAt) < 5*time.Second {
		return appStatsLast
	}
	appStatsAt = time.Now()
	req, _ := http.NewRequest("GET", "http://supervisor/addons/self/stats", nil)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("SUPERVISOR_TOKEN"))
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		appStatsLast = nil
		return nil
	}
	defer resp.Body.Close()
	var r struct {
		Data appUse `json:"data"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&r) != nil {
		appStatsLast = nil
		return nil
	}
	appStatsLast = &r.Data
	return appStatsLast
}

// ownUse: what ArgusSen uses as a service (install.sh), or the Docker container it runs in.
func ownUse() *appUse {
	if a := containerStats("/sys/fs/cgroup" + ownCgroup()); a != nil {
		return a
	}
	if a := containerStats("/sys/fs/cgroup"); a != nil {
		return a
	}
	return containerStatsV1("/sys/fs/cgroup")
}

// ownCgroup: "/system.slice/argussen.service" when ArgusSen runs as a service (install.sh), "/" in Docker.
func ownCgroup() string {
	b, _ := os.ReadFile("/proc/self/cgroup")
	_, p, _ := strings.Cut(strings.TrimSpace(string(b)), "::")
	return p
}

// memTotal: the machine's memory in bytes – in an LXC container what that container has, which only /proc/meminfo knows.
func memTotal() float64 {
	b, _ := os.ReadFile("/proc/meminfo")
	f := strings.Fields(string(b)) // "MemTotal: 1048576 kB"
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.ParseFloat(f[1], 64)
	return n * 1024
}

// containerStats: the same for a Docker container. /proc shows the whole machine in there, so it comes from the container's
// cgroup (dir); nil where there is none (not in a container, or cgroup v1).
func containerStats(dir string) *appUse {
	num := func(file, name string) float64 { return cgroupNum(dir+"/"+file, name) }
	used := num("memory.current", "")
	if used == 0 {
		return nil
	}
	// without files that are only kept because there is room, as Proxmox and free count it (docker stats has half of them in it)
	return newAppUse(used-num("memory.stat", "file ")+num("memory.stat", "shmem "), num("memory.max", ""), num("cpu.stat", "usage_usec "))
}

// containerStatsV1: the same with cgroup v1, which Docker on many NASes still uses. Only in Docker: elsewhere these are the whole machine's.
func containerStatsV1(dir string) *appUse {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return nil
	}
	return readV1(dir)
}

func readV1(dir string) *appUse {
	mem := func(name string) float64 { return cgroupNum(dir+"/memory/memory.stat", name) }
	used := mem("total_rss ") + mem("total_shmem ")
	if used == 0 {
		return nil
	}
	return newAppUse(used, cgroupNum(dir+"/memory/memory.limit_in_bytes", ""), cgroupNum(dir+"/cpuacct/cpuacct.usage", "")/1000)
}

// cgroupNum: the number after name in the file, or the whole file; 0 when there is none ("max").
func cgroupNum(file, name string) float64 {
	b, _ := os.ReadFile(file)
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, name); ok {
			if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return n
			}
		}
	}
	return 0
}

// newAppUse: used and limit in bytes, cpu = µs used since the start.
func newAppUse(used, limit, cpu float64) *appUse {
	a := &appUse{MemUsage: used, MemLimit: limit}
	if t := memTotal(); a.MemLimit == 0 || a.MemLimit > t && t > 0 { // no limit ("max", or a huge number with v1), so all the machine has
		a.MemLimit = t
	}
	if a.MemLimit > 0 {
		a.MemPct = 100 * a.MemUsage / a.MemLimit
	}
	containerMu.Lock()
	defer containerMu.Unlock()
	now := time.Now()
	if d := now.Sub(containerAt); d >= 2*time.Second { // else the last answer: many may be watching
		if !containerAt.IsZero() {
			containerPct = (cpu - containerCPU) / float64(d.Microseconds()) / float64(runtime.NumCPU()) * 100
		}
		containerAt, containerCPU = now, cpu
	}
	a.CPU = containerPct
	return a
}

var (
	containerMu  sync.Mutex
	containerAt  time.Time
	containerCPU float64 // µs used until then
	containerPct float64
)

// aiNote: "experimental" when the built-in AI runs on ARM (e.g. Raspberry Pi) – built, but not tested there yet.
func aiNote(cfg *Config) string {
	if runtime.GOARCH == "arm64" && strings.Contains(cfg.AI(), "127.0.0.1") {
		return "experimental"
	}
	return ""
}
