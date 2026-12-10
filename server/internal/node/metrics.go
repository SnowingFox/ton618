package node

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MetricsCollector produces periodic resource samples for node.metrics frames. Sample
// returns false when nothing could be measured (e.g. no cgroup v2 / no /proc on this host);
// the daemon then sends nothing.
type MetricsCollector interface {
	Sample() (MetricsPayload, bool)
}

// CgroupMetrics samples the daemon's own cgroup v2 (a machine container): CPU from the
// cpu.stat usage_usec delta, memory.current/max, memory.events oom_kill, pids.current, disk
// via statfs(DiskPath) and network from <ProcRoot>/net/dev.
//
// CPUPercent is relative to the CPUs the cgroup may use (cpu.max quota/period, else all host
// CPUs), so a container pinned at its --cpus limit reads 100.
type CgroupMetrics struct {
	Root     string // cgroup v2 mount, normally /sys/fs/cgroup
	ProcRoot string // normally /proc
	DiskPath string // normally /workspace

	now       func() time.Time
	mu        sync.Mutex
	prevUsage int64
	prevAt    time.Time
}

// NewCgroupMetrics returns a cgroup v2 collector (empty arguments use the standard paths).
func NewCgroupMetrics(root, procRoot, diskPath string) *CgroupMetrics {
	if root == "" {
		root = "/sys/fs/cgroup"
	}
	if procRoot == "" {
		procRoot = "/proc"
	}
	if diskPath == "" {
		diskPath = "/workspace"
	}
	return &CgroupMetrics{Root: root, ProcRoot: procRoot, DiskPath: diskPath, now: time.Now}
}

// Sample implements MetricsCollector.
func (m *CgroupMetrics) Sample() (MetricsPayload, bool) {
	cpuStat, err := os.ReadFile(filepath.Join(m.Root, "cpu.stat"))
	if err != nil {
		return MetricsPayload{}, false
	}
	now := m.now()
	usage := parseKeyedInt(cpuStat, "usage_usec")
	out := MetricsPayload{TS: now.UTC().Format(time.RFC3339Nano)}

	m.mu.Lock()
	if !m.prevAt.IsZero() {
		wallUsec := now.Sub(m.prevAt).Microseconds()
		out.CPUPercent = cpuPercent(usage-m.prevUsage, wallUsec, m.cpuLimit())
	}
	m.prevUsage, m.prevAt = usage, now
	m.mu.Unlock()

	out.MemUsedBytes = readIntFile(filepath.Join(m.Root, "memory.current"))
	out.MemLimitBytes = readIntFile(filepath.Join(m.Root, "memory.max")) // "max" → 0
	if out.MemLimitBytes == 0 {
		out.MemLimitBytes = memTotalBytes(filepath.Join(m.ProcRoot, "meminfo"))
	}
	if ev, err := os.ReadFile(filepath.Join(m.Root, "memory.events")); err == nil {
		out.OOMKills = parseKeyedInt(ev, "oom_kill")
	}
	out.Processes = int(readIntFile(filepath.Join(m.Root, "pids.current")))
	out.DiskUsedBytes, out.DiskTotalBytes = diskUsage(m.DiskPath)
	out.NetRxBytes, out.NetTxBytes = netDevTotals(filepath.Join(m.ProcRoot, "net", "dev"))
	return out, true
}

// cpuLimit is the number of CPUs the cgroup may use (cpu.max), or the host's CPU count.
func (m *CgroupMetrics) cpuLimit() float64 {
	if raw, err := os.ReadFile(filepath.Join(m.Root, "cpu.max")); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) == 2 && fields[0] != "max" {
			quota, qErr := strconv.ParseFloat(fields[0], 64)
			period, pErr := strconv.ParseFloat(fields[1], 64)
			if qErr == nil && pErr == nil && quota > 0 && period > 0 {
				return quota / period
			}
		}
	}
	return float64(runtime.NumCPU())
}

// HostMetrics samples a Linux host from /proc (paired devices, pool nodes, the desktop
// daemon on Linux). On hosts without /proc it reports nothing.
type HostMetrics struct {
	ProcRoot string // normally /proc
	DiskPath string // filesystem to report (normally the home directory)

	mu        sync.Mutex
	prevBusy  int64
	prevTotal int64
	primed    bool
}

// NewHostMetrics returns a /proc host collector (empty arguments use /proc and $HOME).
func NewHostMetrics(procRoot, diskPath string) *HostMetrics {
	if procRoot == "" {
		procRoot = "/proc"
	}
	if diskPath == "" {
		if home, err := os.UserHomeDir(); err == nil {
			diskPath = home
		} else {
			diskPath = "/"
		}
	}
	return &HostMetrics{ProcRoot: procRoot, DiskPath: diskPath}
}

// Sample implements MetricsCollector.
func (h *HostMetrics) Sample() (MetricsPayload, bool) {
	stat, err := os.ReadFile(filepath.Join(h.ProcRoot, "stat"))
	if err != nil {
		return MetricsPayload{}, false
	}
	out := MetricsPayload{TS: time.Now().UTC().Format(time.RFC3339Nano)}

	busy, total, ok := parseProcStatCPU(stat)
	h.mu.Lock()
	if ok {
		if h.primed && total > h.prevTotal {
			out.CPUPercent = clampPercent(float64(busy-h.prevBusy) / float64(total-h.prevTotal) * 100)
		}
		h.prevBusy, h.prevTotal, h.primed = busy, total, true
	}
	h.mu.Unlock()

	if raw, err := os.ReadFile(filepath.Join(h.ProcRoot, "meminfo")); err == nil {
		totalKB := parseKeyedInt(raw, "MemTotal:")
		availKB := parseKeyedInt(raw, "MemAvailable:")
		out.MemLimitBytes = totalKB * 1024
		if totalKB > 0 && availKB > 0 {
			out.MemUsedBytes = (totalKB - availKB) * 1024
		}
	}
	if raw, err := os.ReadFile(filepath.Join(h.ProcRoot, "vmstat")); err == nil {
		out.OOMKills = parseKeyedInt(raw, "oom_kill")
	}
	if entries, err := os.ReadDir(h.ProcRoot); err == nil {
		for _, e := range entries {
			if _, convErr := strconv.Atoi(e.Name()); convErr == nil && e.IsDir() {
				out.Processes++
			}
		}
	}
	out.DiskUsedBytes, out.DiskTotalBytes = diskUsage(h.DiskPath)
	out.NetRxBytes, out.NetTxBytes = netDevTotals(filepath.Join(h.ProcRoot, "net", "dev"))
	return out, true
}

func cpuPercent(deltaUsageUsec, wallUsec int64, cpus float64) float64 {
	if wallUsec <= 0 || deltaUsageUsec < 0 || cpus <= 0 {
		return 0
	}
	return clampPercent(float64(deltaUsageUsec) / (float64(wallUsec) * cpus) * 100)
}

func clampPercent(p float64) float64 {
	switch {
	case p < 0:
		return 0
	case p > 100:
		return 100
	}
	return float64(int64(p*100+0.5)) / 100
}

// parseKeyedInt returns the integer after key in "key value" lines (0 if absent).
func parseKeyedInt(data []byte, key string) int64 {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == key {
			v, _ := strconv.ParseInt(fields[1], 10, 64)
			return v
		}
	}
	return 0
}

// readIntFile reads a single-integer file; "max", missing or malformed files are 0.
func readIntFile(path string) int64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func memTotalBytes(meminfoPath string) int64 {
	raw, err := os.ReadFile(meminfoPath)
	if err != nil {
		return 0
	}
	return parseKeyedInt(raw, "MemTotal:") * 1024
}

// parseProcStatCPU returns busy and total jiffies from the aggregate "cpu" line of /proc/stat.
func parseProcStatCPU(data []byte) (busy, total int64, ok bool) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var idle int64
		for i, f := range fields[1:] {
			v, _ := strconv.ParseInt(f, 10, 64)
			total += v
			if i == 3 || i == 4 { // idle, iowait
				idle += v
			}
		}
		return total - idle, total, true
	}
	return 0, 0, false
}

// netDevTotals sums receive/transmit bytes over all interfaces except loopback.
func netDevTotals(path string) (rx, tx int64) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		iface, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		iface = strings.TrimSpace(iface)
		fields := strings.Fields(rest)
		if iface == "lo" || len(fields) < 9 {
			continue
		}
		r, _ := strconv.ParseInt(fields[0], 10, 64)
		t, _ := strconv.ParseInt(fields[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx
}
