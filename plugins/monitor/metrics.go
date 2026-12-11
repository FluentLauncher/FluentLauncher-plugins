package main

import (
	"fmt"
	"math"
	"time"
)

const HistoryCapacity = 60

type CPUMetrics struct {
	UsagePercent float64
	CoreUsages   []float64
	CurrentMHz   uint32
	MaxMHz       uint32
	LogicalCores int
	ProcessCount uint32
	ThreadCount  uint32
}

type MemMetrics struct {
	UsagePercent float64
	UsedBytes    uint64
	TotalBytes   uint64
	AvailBytes   uint64
	CommitUsed   uint64
	CommitLimit  uint64
}

type GPUAdapter struct {
	Name          string
	Vendor        string // NVIDIA, AMD, Intel, Generic
	UsagePercent  float64
	VRAMUsed      uint64
	VRAMTotal     uint64
	SharedUsed    uint64
	TempC         float64
	PowerW        float64
	FanPercent    float64
	CoreClockMHz  uint32
	MemClockMHz   uint32
	HasTemp       bool
	HasPower      bool
	HasFan        bool
	HasUsage      bool
}

type GPUMetrics struct {
	Available bool
	Primary   GPUAdapter
	Adapters  []GPUAdapter
}

type NetAdapterInfo struct {
	Name        string
	Description string
	DownBps     float64
	UpBps       float64
	LinkMbps    uint64
	Active      bool
}

type NetMetrics struct {
	DownBps         float64
	UpBps           float64
	ActiveAdapter   string
	Adapters        []NetAdapterInfo
	TodayDownBytes  uint64
	TodayUpBytes    uint64
	SessionDown     uint64
	SessionUp       uint64
}

type DriveSpace struct {
	Letter    string
	Label     string
	FreeBytes uint64
	Total     uint64
	UsedPct   float64
}

type DiskMetrics struct {
	ReadBps    float64
	WriteBps   float64
	ActivePct  float64
	Drives     []DriveSpace
}

type PowerMetrics struct {
	HasBattery    bool
	ACOnline      bool
	Charging      bool
	Percent       int
	RemainingSec  int // -1 if unknown
}

type TempMetrics struct {
	CPUTempC       float64
	HasCPUTemp     bool
	CPUTempSource  string
	GPUTempC       float64
	HasGPUTemp     bool
	GPUTempSource  string
	NVMeTempC      float64
	HasNVMeTemp    bool
	NVMeName       string
	CPUFanRPM      float64
	HasCPUFan      bool
	CPUPowerW      float64
	HasCPUPower    bool
	HWiNFOActive   bool
	PawnIODetected bool
	PawnIOActive   bool
}

type ProcessEntry struct {
	PID        uint32
	Name       string
	CPUPercent float64
	MemBytes   uint64
}

type Snapshot struct {
	Timestamp time.Time
	Uptime    time.Duration
	CPU       CPUMetrics
	Mem       MemMetrics
	GPU       GPUMetrics
	Net       NetMetrics
	Disk      DiskMetrics
	Power     PowerMetrics
	Temp      TempMetrics
	TopCPU    []ProcessEntry
	TopMem    []ProcessEntry
}

// RingHistory stores a fixed-size time series for sparkline rendering.
type RingHistory struct {
	values []float64
	head   int
	count  int
}

func NewRingHistory(capacity int) *RingHistory {
	if capacity <= 0 {
		capacity = HistoryCapacity
	}
	return &RingHistory{values: make([]float64, capacity)}
}

func (r *RingHistory) Push(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	if len(r.values) == 0 {
		return
	}
	r.values[r.head] = v
	r.head = (r.head + 1) % len(r.values)
	if r.count < len(r.values) {
		r.count++
	}
}

func (r *RingHistory) Slice() []float64 {
	if r == nil || r.count == 0 {
		return nil
	}
	out := make([]float64, r.count)
	start := (r.head - r.count + len(r.values)) % len(r.values)
	for i := range r.count {
		out[i] = r.values[(start+i)%len(r.values)]
	}
	return out
}

type MetricHistories struct {
	CPU     *RingHistory
	Mem     *RingHistory
	GPU     *RingHistory
	NetDown *RingHistory
	NetUp   *RingHistory
}

func NewMetricHistories() *MetricHistories {
	return &MetricHistories{
		CPU:     NewRingHistory(HistoryCapacity),
		Mem:     NewRingHistory(HistoryCapacity),
		GPU:     NewRingHistory(HistoryCapacity),
		NetDown: NewRingHistory(HistoryCapacity),
		NetUp:   NewRingHistory(HistoryCapacity),
	}
}

func (h *MetricHistories) Record(s Snapshot) {
	h.CPU.Push(clampFloat(s.CPU.UsagePercent, 0, 100))
	h.Mem.Push(clampFloat(s.Mem.UsagePercent, 0, 100))
	if s.GPU.Available {
		h.GPU.Push(clampFloat(s.GPU.Primary.UsagePercent, 0, 100))
	} else {
		h.GPU.Push(0)
	}
	h.NetDown.Push(math.Max(0, s.Net.DownBps))
	h.NetUp.Push(math.Max(0, s.Net.UpBps))
}

// FormatRate formats bytes/second in the user's selected unit.
func FormatRate(bytesPerSec float64, unit string) string {
	if bytesPerSec < 0 || math.IsNaN(bytesPerSec) || math.IsInf(bytesPerSec, 0) {
		bytesPerSec = 0
	}
	switch unit {
	case NetUnitMbps:
		mbps := bytesPerSec * 8 / 1_000_000
		if mbps < 0.01 {
			return "0.00 Mbps"
		}
		if mbps < 10 {
			return fmt.Sprintf("%.2f Mbps", mbps)
		}
		if mbps < 100 {
			return fmt.Sprintf("%.1f Mbps", mbps)
		}
		return fmt.Sprintf("%.0f Mbps", mbps)
	case NetUnitKBps:
		kbps := bytesPerSec / 1024
		if kbps < 100 {
			return fmt.Sprintf("%.1f KB/s", kbps)
		}
		return fmt.Sprintf("%.0f KB/s", kbps)
	default:
		switch {
		case bytesPerSec >= 1024*1024*1024:
			return fmt.Sprintf("%.2f GB/s", bytesPerSec/(1024*1024*1024))
		case bytesPerSec >= 1024*1024:
			v := bytesPerSec / (1024 * 1024)
			if v >= 100 {
				return fmt.Sprintf("%.0f MB/s", v)
			}
			return fmt.Sprintf("%.1f MB/s", v)
		case bytesPerSec >= 1024:
			v := bytesPerSec / 1024
			if v >= 100 {
				return fmt.Sprintf("%.0f KB/s", v)
			}
			return fmt.Sprintf("%.1f KB/s", v)
		default:
			return fmt.Sprintf("%.0f B/s", bytesPerSec)
		}
	}
}

// FormatRateCompact formats bytes/sec into short fixed-friendly text for compact pills & taskbar.
func FormatRateCompact(bytesPerSec float64, unit string) string {
	if bytesPerSec < 0 || math.IsNaN(bytesPerSec) || math.IsInf(bytesPerSec, 0) {
		bytesPerSec = 0
	}
	switch unit {
	case NetUnitMbps:
		mbps := bytesPerSec * 8 / 1_000_000
		if mbps < 10 {
			return fmt.Sprintf("%.1fMb", mbps)
		}
		return fmt.Sprintf("%.0fMb", mbps)
	case NetUnitKBps:
		return fmt.Sprintf("%.0fK", bytesPerSec/1024)
	default:
		switch {
		case bytesPerSec >= 1024*1024*1024:
			return fmt.Sprintf("%.1fG", bytesPerSec/(1024*1024*1024))
		case bytesPerSec >= 1024*1024:
			v := bytesPerSec / (1024 * 1024)
			if v >= 100 {
				return fmt.Sprintf("%.0fM", v)
			}
			return fmt.Sprintf("%.1fM", v)
		case bytesPerSec >= 1024:
			v := bytesPerSec / 1024
			if v >= 100 {
				return fmt.Sprintf("%.0fK", v)
			}
			return fmt.Sprintf("%.1fK", v)
		default:
			return fmt.Sprintf("%.0fB", bytesPerSec)
		}
	}
}

func FormatBytes(bytes uint64) string {
	const (
		kb = 1024.0
		mb = 1024.0 * kb
		gb = 1024.0 * mb
		tb = 1024.0 * gb
	)
	v := float64(bytes)
	switch {
	case v >= tb:
		return fmt.Sprintf("%.2f TB", v/tb)
	case v >= gb:
		return fmt.Sprintf("%.1f GB", v/gb)
	case v >= mb:
		return fmt.Sprintf("%.0f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.0f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func FormatGHz(mhz uint32) string {
	if mhz == 0 {
		return ""
	}
	return fmt.Sprintf("%.2f GHz", float64(mhz)/1000.0)
}

func FormatUptime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMinutes := int(d.Minutes())
	days := totalMinutes / (60 * 24)
	hours := (totalMinutes % (60 * 24)) / 60
	minutes := totalMinutes % 60
	if days > 0 {
		return fmt.Sprintf("%d天 %d小时 %d分", days, hours, minutes)
	}
	if hours > 0 {
		return fmt.Sprintf("%d小时 %d分", hours, minutes)
	}
	return fmt.Sprintf("%d分钟", minutes)
}
