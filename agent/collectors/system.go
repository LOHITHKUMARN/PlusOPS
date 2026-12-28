package collectors

import (
	"context"
	"net"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	psnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Options toggles optional, higher-overhead collectors.
type Options struct {
	PerCoreCPU  bool
	PerDisk     bool
	PerNet      bool
	TopProcsNum int
}

// HostMetadata describes static hardware and OS attributes of the monitored machine.
type HostMetadata struct {
	Hostname         string `json:"hostname"`
	OS               string `json:"os"`
	Platform         string `json:"platform"`
	Arch             string `json:"arch"`
	IPAddress        string `json:"ip_address"`
	CPUCores         int    `json:"cpu_cores"`
	PhysicalCores    int    `json:"physical_cores"`
	TotalMemoryBytes int64  `json:"total_memory_bytes"`
	SwapTotalBytes   int64  `json:"swap_total_bytes"`
}

// MetricSample holds a single point-in-time telemetry snapshot with an idempotency SampleID.
type MetricSample struct {
	SampleID          uuid.UUID      `json:"sample_id"`
	CollectedAt       time.Time      `json:"collected_at"`
	CPUUsagePct       float64        `json:"cpu_usage_pct"`
	MemoryUsedPct     float64        `json:"memory_used_pct"`
	MemoryUsedBytes   int64          `json:"memory_used_bytes"`
	SwapUsedPct       float64        `json:"swap_used_pct"`
	SwapUsedBytes     int64          `json:"swap_used_bytes"`
	DiskUsedPct       float64        `json:"disk_used_pct"`
	DiskReadBytesSec  float64        `json:"disk_read_bytes_sec"`
	DiskWriteBytesSec float64        `json:"disk_write_bytes_sec"`
	NetRxBytesSec     float64        `json:"net_rx_bytes_sec"`
	NetTxBytesSec     float64        `json:"net_tx_bytes_sec"`
	UptimeSeconds     int64          `json:"uptime_seconds"`
	ProcessCount      int            `json:"process_count"`
	ExtraMetrics      map[string]any `json:"extra_metrics,omitempty"`
}

// SystemCollector gathers cross-platform system metrics using gopsutil.
type SystemCollector struct {
	opts          Options
	mu            sync.Mutex
	lastSampleAt  time.Time
	lastDiskRead  uint64
	lastDiskWrite uint64
	lastNetRx     uint64
	lastNetTx     uint64
	selfProc      *process.Process
}

// NewSystemCollector initializes a SystemCollector with baseline I/O counters.
func NewSystemCollector(opts Options) *SystemCollector {
	p, _ := process.NewProcess(int32(os.Getpid()))
	return &SystemCollector{opts: opts, selfProc: p}
}

// HostInfo collects static host metadata (hostname, OS, logical/physical CPU cores, RAM, swap, IP).
func (c *SystemCollector) HostInfo(ctx context.Context) HostMetadata {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "unknown"
	}

	logicalCores, _ := cpu.CountsWithContext(ctx, true)
	if logicalCores == 0 {
		logicalCores = runtime.NumCPU()
	}
	physicalCores, _ := cpu.CountsWithContext(ctx, false)

	meta := HostMetadata{
		Hostname:      hostname,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUCores:      logicalCores,
		PhysicalCores: physicalCores,
		IPAddress:     primaryIPv4(),
	}

	if info, err := host.InfoWithContext(ctx); err == nil {
		if info.Hostname != "" {
			meta.Hostname = info.Hostname
		}
		meta.Platform = info.Platform
		if info.PlatformVersion != "" {
			meta.Platform = info.Platform + " " + info.PlatformVersion
		}
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		meta.TotalMemoryBytes = int64(vm.Total)
	}
	if sm, err := mem.SwapMemoryWithContext(ctx); err == nil {
		meta.SwapTotalBytes = int64(sm.Total)
	}
	return meta
}

// Collect gathers a real-time MetricSample from the host OS with a unique SampleID.
func (c *SystemCollector) Collect(ctx context.Context) (MetricSample, error) {
	now := time.Now().UTC()
	sample := MetricSample{
		SampleID:     uuid.New(),
		CollectedAt:  now,
		ExtraMetrics: make(map[string]any),
	}

	if pcts, err := cpu.PercentWithContext(ctx, 250*time.Millisecond, false); err == nil && len(pcts) > 0 {
		sample.CPUUsagePct = clampPct(pcts[0])
	}

	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		sample.MemoryUsedPct = clampPct(vm.UsedPercent)
		sample.MemoryUsedBytes = int64(vm.Used)
	}

	if sm, err := mem.SwapMemoryWithContext(ctx); err == nil {
		sample.SwapUsedPct = clampPct(sm.UsedPercent)
		sample.SwapUsedBytes = int64(sm.Used)
	}

	rootPath := "/"
	if runtime.GOOS == "windows" {
		rootPath = "C:\\"
	}
	if du, err := disk.UsageWithContext(ctx, rootPath); err == nil {
		sample.DiskUsedPct = clampPct(du.UsedPercent)
	}

	if info, err := host.InfoWithContext(ctx); err == nil {
		sample.UptimeSeconds = int64(info.Uptime)
	}

	if pids, err := process.PidsWithContext(ctx); err == nil {
		sample.ProcessCount = len(pids)
	}

	var curDiskRead, curDiskWrite uint64
	if ioMap, err := disk.IOCountersWithContext(ctx); err == nil {
		for _, stat := range ioMap {
			curDiskRead += stat.ReadBytes
			curDiskWrite += stat.WriteBytes
		}
	}

	var curNetRx, curNetTx uint64
	if netStats, err := psnet.IOCountersWithContext(ctx, false); err == nil && len(netStats) > 0 {
		curNetRx = netStats[0].BytesRecv
		curNetTx = netStats[0].BytesSent
	}

	c.mu.Lock()
	if !c.lastSampleAt.IsZero() {
		elapsed := now.Sub(c.lastSampleAt).Seconds()
		if elapsed > 0 {
			// Guard against counter wraps/resets by only dividing when current >= previous.
			if curDiskRead >= c.lastDiskRead {
				sample.DiskReadBytesSec = float64(curDiskRead-c.lastDiskRead) / elapsed
			}
			if curDiskWrite >= c.lastDiskWrite {
				sample.DiskWriteBytesSec = float64(curDiskWrite-c.lastDiskWrite) / elapsed
			}
			if curNetRx >= c.lastNetRx {
				sample.NetRxBytesSec = float64(curNetRx-c.lastNetRx) / elapsed
			}
			if curNetTx >= c.lastNetTx {
				sample.NetTxBytesSec = float64(curNetTx-c.lastNetTx) / elapsed
			}
		}
	}
	c.lastSampleAt = now
	c.lastDiskRead = curDiskRead
	c.lastDiskWrite = curDiskWrite
	c.lastNetRx = curNetRx
	c.lastNetTx = curNetTx
	c.mu.Unlock()

	// Agent self-observability metrics
	if c.selfProc != nil {
		if selfCPU, err := c.selfProc.CPUPercentWithContext(ctx); err == nil {
			sample.ExtraMetrics["agent_cpu_pct"] = selfCPU
		}
		if selfMem, err := c.selfProc.MemoryInfoWithContext(ctx); err == nil && selfMem != nil {
			sample.ExtraMetrics["agent_rss_bytes"] = selfMem.RSS
		}
	}

	if c.opts.PerCoreCPU {
		if perCore, err := cpu.PercentWithContext(ctx, 0, true); err == nil && len(perCore) > 0 {
			sample.ExtraMetrics["per_core_cpu_pct"] = perCore
		}
	}

	if c.opts.PerDisk {
		if parts, err := disk.PartitionsWithContext(ctx, false); err == nil {
			vols := make([]map[string]any, 0, len(parts))
			for _, p := range parts {
				if du, err := disk.UsageWithContext(ctx, p.Mountpoint); err == nil && du.Total > 0 {
					vols = append(vols, map[string]any{
						"mount":    p.Mountpoint,
						"used_pct": clampPct(du.UsedPercent),
						"total":    du.Total,
					})
				}
			}
			if len(vols) > 0 {
				sample.ExtraMetrics["volumes"] = vols
			}
		}
	}

	if c.opts.PerNet {
		if ifaces, err := psnet.IOCountersWithContext(ctx, true); err == nil && len(ifaces) > 0 {
			nics := make([]map[string]any, 0, len(ifaces))
			for _, nic := range ifaces {
				if nic.BytesRecv == 0 && nic.BytesSent == 0 {
					continue
				}
				nics = append(nics, map[string]any{
					"name":     nic.Name,
					"rx_bytes": nic.BytesRecv,
					"tx_bytes": nic.BytesSent,
				})
			}
			if len(nics) > 0 {
				sample.ExtraMetrics["interfaces"] = nics
			}
		}
	}

	if c.opts.TopProcsNum > 0 {
		if top := collectTopProcesses(ctx, c.opts.TopProcsNum); len(top) > 0 {
			sample.ExtraMetrics["top_processes"] = top
		}
	}

	return sample, nil
}

func collectTopProcesses(ctx context.Context, limit int) []map[string]any {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil
	}
	type procStat struct {
		pid  int32
		name string
		cpu  float64
		rss  uint64
	}
	stats := make([]procStat, 0, len(procs))
	for _, p := range procs {
		name, err := p.NameWithContext(ctx)
		if err != nil {
			continue
		}
		cpuPct, _ := p.CPUPercentWithContext(ctx)
		memInfo, _ := p.MemoryInfoWithContext(ctx)
		var rss uint64
		if memInfo != nil {
			rss = memInfo.RSS
		}
		stats = append(stats, procStat{pid: p.Pid, name: name, cpu: cpuPct, rss: rss})
	}
	sort.Slice(stats, func(i, j int) bool {
		return stats[i].cpu > stats[j].cpu
	})
	if len(stats) > limit {
		stats = stats[:limit]
	}
	out := make([]map[string]any, 0, len(stats))
	for _, s := range stats {
		out = append(out, map[string]any{
			"pid":     s.pid,
			"name":    s.name,
			"cpu_pct": s.cpu,
			"rss":     s.rss,
		})
	}
	return out
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func primaryIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil {
				return ipNet.IP.String()
			}
		}
	}
	return "127.0.0.1"
}
