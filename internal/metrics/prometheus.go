package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Sample represents a single host telemetry snapshot for Prometheus exposition.
type Sample struct {
	CollectedAt       time.Time
	CPUUsagePct       float64
	MemoryUsedPct     float64
	MemoryUsedBytes   int64
	SwapUsedPct       float64
	DiskUsedPct       float64
	DiskReadBytesSec  float64
	DiskWriteBytesSec float64
	NetRxBytesSec     float64
	NetTxBytesSec     float64
	UptimeSeconds     int64
	ProcessCount      int
	BufferDepth       int
	DroppedSamples    int64
}

// Collector manages PulseOps Prometheus metrics for monitored hosts with freshness guards.
type Collector struct {
	registry       *prometheus.Registry
	mu             sync.RWMutex
	lastRecordedAt map[string]time.Time

	cpuUsage       *prometheus.GaugeVec
	memUsagePct    *prometheus.GaugeVec
	memUsedBytes   *prometheus.GaugeVec
	swapUsagePct   *prometheus.GaugeVec
	diskUsagePct   *prometheus.GaugeVec
	diskReadBps    *prometheus.GaugeVec
	diskWriteBps   *prometheus.GaugeVec
	netRxBps       *prometheus.GaugeVec
	netTxBps       *prometheus.GaugeVec
	uptimeSeconds  *prometheus.GaugeVec
	processCount   *prometheus.GaugeVec
	bufferDepth    *prometheus.GaugeVec
	droppedSamples *prometheus.GaugeVec
}

// NewCollector creates and registers all PulseOps host Prometheus gauges on a dedicated registry.
func NewCollector() *Collector {
	reg := prometheus.NewRegistry()
	labels := []string{"organization_id", "workspace_id", "host_id", "hostname"}

	c := &Collector{
		registry:       reg,
		lastRecordedAt: make(map[string]time.Time),
		cpuUsage: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_cpu_usage_percent",
			Help: "Current CPU utilization percentage of monitored host",
		}, labels),
		memUsagePct: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_memory_usage_percent",
			Help: "Current RAM utilization percentage of monitored host",
		}, labels),
		memUsedBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_memory_used_bytes",
			Help: "Current RAM used in bytes on monitored host",
		}, labels),
		swapUsagePct: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_swap_usage_percent",
			Help: "Current swap utilization percentage of monitored host",
		}, labels),
		diskUsagePct: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_disk_usage_percent",
			Help: "Current root disk utilization percentage of monitored host",
		}, labels),
		diskReadBps: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_disk_read_bytes_per_sec",
			Help: "Disk read throughput in bytes/sec",
		}, labels),
		diskWriteBps: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_disk_write_bytes_per_sec",
			Help: "Disk write throughput in bytes/sec",
		}, labels),
		netRxBps: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_network_rx_bytes_per_sec",
			Help: "Network receive throughput in bytes/sec",
		}, labels),
		netTxBps: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_network_tx_bytes_per_sec",
			Help: "Network transmit throughput in bytes/sec",
		}, labels),
		uptimeSeconds: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_uptime_seconds",
			Help: "Host uptime in seconds",
		}, labels),
		processCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_host_process_count",
			Help: "Number of running processes on monitored host",
		}, labels),
		bufferDepth: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_agent_buffer_depth",
			Help: "Current number of samples buffered on the agent",
		}, labels),
		droppedSamples: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulseops_agent_dropped_samples_total",
			Help: "Total samples dropped by agent due to buffer overflow",
		}, labels),
	}

	reg.MustRegister(
		c.cpuUsage,
		c.memUsagePct,
		c.memUsedBytes,
		c.swapUsagePct,
		c.diskUsagePct,
		c.diskReadBps,
		c.diskWriteBps,
		c.netRxBps,
		c.netTxBps,
		c.uptimeSeconds,
		c.processCount,
		c.bufferDepth,
		c.droppedSamples,
	)
	return c
}

// RecordHostSample updates Prometheus gauges only if s.CollectedAt is newer than the last recorded sample for hostID.
func (c *Collector) RecordHostSample(orgID, workspaceID, hostID, hostname string, s Sample) {
	if c == nil {
		return
	}

	c.mu.Lock()
	if prev, ok := c.lastRecordedAt[hostID]; ok && !s.CollectedAt.IsZero() && s.CollectedAt.Before(prev) {
		c.mu.Unlock()
		return
	}
	if !s.CollectedAt.IsZero() {
		c.lastRecordedAt[hostID] = s.CollectedAt
	}
	c.mu.Unlock()

	l := prometheus.Labels{
		"organization_id": orgID,
		"workspace_id":    workspaceID,
		"host_id":         hostID,
		"hostname":        hostname,
	}
	c.cpuUsage.With(l).Set(s.CPUUsagePct)
	c.memUsagePct.With(l).Set(s.MemoryUsedPct)
	c.memUsedBytes.With(l).Set(float64(s.MemoryUsedBytes))
	c.swapUsagePct.With(l).Set(s.SwapUsedPct)
	c.diskUsagePct.With(l).Set(s.DiskUsedPct)
	c.diskReadBps.With(l).Set(s.DiskReadBytesSec)
	c.diskWriteBps.With(l).Set(s.DiskWriteBytesSec)
	c.netRxBps.With(l).Set(s.NetRxBytesSec)
	c.netTxBps.With(l).Set(s.NetTxBytesSec)
	c.uptimeSeconds.With(l).Set(float64(s.UptimeSeconds))
	c.processCount.With(l).Set(float64(s.ProcessCount))
	c.bufferDepth.With(l).Set(float64(s.BufferDepth))
	c.droppedSamples.With(l).Set(float64(s.DroppedSamples))
}

// RemoveHostSeries prunes obsolete gauge series for a decommissioned or offline host.
func (c *Collector) RemoveHostSeries(orgID, workspaceID, hostID, hostname string) {
	if c == nil {
		return
	}
	l := prometheus.Labels{
		"organization_id": orgID,
		"workspace_id":    workspaceID,
		"host_id":         hostID,
		"hostname":        hostname,
	}
	for _, gv := range []*prometheus.GaugeVec{
		c.cpuUsage, c.memUsagePct, c.memUsedBytes, c.swapUsagePct,
		c.diskUsagePct, c.diskReadBps, c.diskWriteBps,
		c.netRxBps, c.netTxBps, c.uptimeSeconds, c.processCount,
		c.bufferDepth, c.droppedSamples,
	} {
		gv.Delete(l)
	}
	c.mu.Lock()
	delete(c.lastRecordedAt, hostID)
	c.mu.Unlock()
}

// Handler returns a Gin handler that serves Prometheus scrape metrics.
func (c *Collector) Handler() gin.HandlerFunc {
	h := promhttp.HandlerFor(c.registry, promhttp.HandlerOpts{})
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet {
			c.AbortWithStatus(http.StatusMethodNotAllowed)
			return
		}
		h.ServeHTTP(c.Writer, c.Request)
	}
}

// PromQLRangePoint represents a single timestamp/value pair from Prometheus query_range.
type PromQLRangePoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     string    `json:"value"`
}

// QueryPromQLRange queries Prometheus /api/v1/query_range for a tenant-scoped PromQL expression.
func QueryPromQLRange(ctx context.Context, promURL, query string, start, end time.Time, step string) ([]PromQLRangePoint, error) {
	u, err := url.Parse(promURL + "/api/v1/query_range")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("start", fmt.Sprintf("%d", start.Unix()))
	q.Set("end", fmt.Sprintf("%d", end.Unix()))
	q.Set("step", step)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Values [][]any `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.Status != "success" || len(payload.Data.Result) == 0 {
		return []PromQLRangePoint{}, nil
	}

	out := make([]PromQLRangePoint, 0, len(payload.Data.Result[0].Values))
	for _, pair := range payload.Data.Result[0].Values {
		if len(pair) != 2 {
			continue
		}
		tsFloat, _ := pair[0].(float64)
		valStr, _ := pair[1].(string)
		out = append(out, PromQLRangePoint{
			Timestamp: time.Unix(int64(tsFloat), 0).UTC(),
			Value:     valStr,
		})
	}
	return out, nil
}
