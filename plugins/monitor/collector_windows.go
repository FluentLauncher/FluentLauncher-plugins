//go:build windows

package main

import (
	"sync"
	"time"
)

// Collector owns all platform metric probes and keeps sampling fast and lock-safe.
type Collector struct {
	mu      sync.Mutex
	cpu     cpuCollector
	net     *netCollector
	pdh     *pdhCollector
	gpu     *gpuCollector
	drives  driveSpaceCache
	temp    tempCollector
	procs   *processCollector
	traffic *TrafficStore
	history *MetricHistories
	latest  Snapshot
	hasSnap bool
}

func NewCollector(dataDir string) *Collector {
	now := time.Now()
	traffic := NewTrafficStore(dataDir, now)
	return &Collector{
		net:     newNetCollector(traffic),
		pdh:     newPDHCollector(),
		gpu:     newGPUCollector(),
		procs:   newProcessCollector(),
		traffic: traffic,
		history: NewMetricHistories(),
	}
}

func (c *Collector) SetDataDir(dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.traffic != nil {
		c.traffic.SetDir(dir, time.Now())
	}
}

func (c *Collector) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.traffic != nil {
		c.traffic.Flush()
	}
	if c.pdh != nil {
		c.pdh.close()
	}
	if c.gpu != nil {
		c.gpu.close()
	}
	c.temp.close()
}

func (c *Collector) ResetPawnIO() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.temp.resetPawnIO()
}

func (c *Collector) Sample(cfg Config, includeProcesses bool) (Snapshot, *MetricHistories) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	cpu := c.cpu.sample()
	mem, procCount, threadCount := sampleMemory()
	cpu.ProcessCount = procCount
	cpu.ThreadCount = threadCount

	pdhData := c.pdh.sample()
	gpu := c.gpu.sample(pdhData)
	net := c.net.sample(now, cfg.NetAdapter)
	disk := DiskMetrics{
		ReadBps:   pdhData.diskReadBps,
		WriteBps:  pdhData.diskWriteBps,
		ActivePct: pdhData.diskActive,
		Drives:    c.drives.sample(now),
	}
	power := samplePower()
	temp := c.temp.sample(now, gpu, pdhData)

	snap := Snapshot{
		Timestamp: now,
		Uptime:    systemUptime(),
		CPU:       cpu,
		Mem:       mem,
		GPU:       gpu,
		Net:       net,
		Disk:      disk,
		Power:     power,
		Temp:      temp,
	}
	if includeProcesses {
		snap.TopCPU, snap.TopMem = c.procs.sampleTop(now, 8)
	}
	c.history.Record(snap)
	c.latest = snap
	c.hasSnap = true
	return snap, c.history
}

func (c *Collector) Latest(cfg Config, includeProcesses bool) (Snapshot, []float64, []float64, []float64) {
	c.mu.Lock()
	stale := !c.hasSnap || time.Since(c.latest.Timestamp) > 1500*time.Millisecond || (includeProcesses && len(c.latest.TopCPU) == 0)
	c.mu.Unlock()
	if stale {
		c.Sample(cfg, includeProcesses)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest, c.history.CPU.Slice(), c.history.GPU.Slice(), c.history.NetDown.Slice()
}
