package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	StyleCard    = "card"
	StyleCompact = "compact"
	StyleGraph   = "graph"

	NetUnitAuto = "auto"
	NetUnitKBps = "kbps"
	NetUnitMbps = "mbps"

	TaskbarNetCPUMem = "net_cpu_mem"
	TaskbarAll       = "all"
	TaskbarNetOnly   = "net_only"
	TaskbarCPUMemGPU = "cpu_mem_gpu"
)

type Config struct {
	ShowFloat          bool
	ShowTaskbar        bool
	FloatStyle         string
	RefreshMs          int
	FollowHostTheme    bool
	Opacity            float64
	LockPosition       bool
	ClickThrough       bool
	HideOnFullscreen   bool
	ShowCPU            bool
	ShowMem            bool
	ShowGPU            bool
	ShowNet            bool
	ShowDisk           bool
	ShowTemp           bool
	ShowBattery        bool
	NetUnit            string
	NetAdapter         string
	TaskbarMetrics     string
	TaskbarOffsetX     int
	AlertEnabled       bool
	CPUAlertThreshold  float64
	MemAlertThreshold  float64
	TempAlertThreshold float64
}

func DefaultConfig() Config {
	return Config{
		ShowFloat:          true,
		ShowTaskbar:        false,
		FloatStyle:         StyleCard,
		RefreshMs:          1000,
		FollowHostTheme:    true,
		Opacity:            0.72,
		LockPosition:       false,
		ClickThrough:       false,
		HideOnFullscreen:   true,
		ShowCPU:            true,
		ShowMem:            true,
		ShowGPU:            true,
		ShowNet:            true,
		ShowDisk:           false,
		ShowTemp:           true,
		ShowBattery:        true,
		NetUnit:            NetUnitAuto,
		NetAdapter:         "",
		TaskbarMetrics:     TaskbarNetCPUMem,
		TaskbarOffsetX:     0,
		AlertEnabled:       false,
		CPUAlertThreshold:  90,
		MemAlertThreshold:  90,
		TempAlertThreshold: 85,
	}
}

func ParseConfig(values map[string]any) Config {
	cfg := DefaultConfig()
	if len(values) == 0 {
		return cfg
	}
	getBool := func(key string, cur bool) bool {
		if v, ok := values[key].(bool); ok {
			return v
		}
		return cur
	}
	getString := func(key string, cur string) string {
		if v, ok := values[key].(string); ok {
			return v
		}
		return cur
	}
	getFloat := func(key string, cur float64) float64 {
		switch v := values[key].(type) {
		case float64:
			return v
		case int:
			return float64(v)
		case json.Number:
			if f, err := v.Float64(); err == nil {
				return f
			}
		}
		return cur
	}

	cfg.ShowFloat = getBool("showFloat", cfg.ShowFloat)
	cfg.ShowTaskbar = getBool("showTaskbar", cfg.ShowTaskbar)
	switch style := getString("floatStyle", cfg.FloatStyle); style {
	case StyleCard, StyleCompact, StyleGraph:
		cfg.FloatStyle = style
	}
	if msStr := getString("refreshMs", ""); msStr != "" {
		if n, err := strconv.Atoi(msStr); err == nil && (n == 500 || n == 1000 || n == 2000) {
			cfg.RefreshMs = n
		}
	}
	cfg.FollowHostTheme = getBool("followHostTheme", cfg.FollowHostTheme)
	cfg.Opacity = clampFloat(getFloat("opacity", cfg.Opacity), 0.15, 1.0)
	cfg.LockPosition = getBool("lockPosition", cfg.LockPosition)
	cfg.ClickThrough = getBool("clickThrough", cfg.ClickThrough)
	cfg.HideOnFullscreen = getBool("hideOnFullscreen", cfg.HideOnFullscreen)
	cfg.ShowCPU = getBool("showCPU", cfg.ShowCPU)
	cfg.ShowMem = getBool("showMem", cfg.ShowMem)
	cfg.ShowGPU = getBool("showGPU", cfg.ShowGPU)
	cfg.ShowNet = getBool("showNet", cfg.ShowNet)
	cfg.ShowDisk = getBool("showDisk", cfg.ShowDisk)
	cfg.ShowTemp = getBool("showTemp", cfg.ShowTemp)
	cfg.ShowBattery = getBool("showBattery", cfg.ShowBattery)
	switch unit := getString("netUnit", cfg.NetUnit); unit {
	case NetUnitAuto, NetUnitKBps, NetUnitMbps:
		cfg.NetUnit = unit
	}
	cfg.NetAdapter = strings.TrimSpace(getString("netAdapter", cfg.NetAdapter))
	switch tm := getString("taskbarMetrics", cfg.TaskbarMetrics); tm {
	case TaskbarNetCPUMem, TaskbarAll, TaskbarNetOnly, TaskbarCPUMemGPU:
		cfg.TaskbarMetrics = tm
	}
	cfg.TaskbarOffsetX = int(clampFloat(getFloat("taskbarOffsetX", float64(cfg.TaskbarOffsetX)), -800, 800))
	cfg.AlertEnabled = getBool("alertEnabled", cfg.AlertEnabled)
	cfg.CPUAlertThreshold = clampFloat(getFloat("cpuAlertThreshold", cfg.CPUAlertThreshold), 50, 100)
	cfg.MemAlertThreshold = clampFloat(getFloat("memAlertThreshold", cfg.MemAlertThreshold), 50, 100)
	cfg.TempAlertThreshold = clampFloat(getFloat("tempAlertThreshold", cfg.TempAlertThreshold), 50, 105)
	return cfg
}

func NextStyle(current string) string {
	switch current {
	case StyleCard:
		return StyleCompact
	case StyleCompact:
		return StyleGraph
	default:
		return StyleCard
	}
}

func StyleLabel(style string) string {
	switch style {
	case StyleCompact:
		return "极简胶囊"
	case StyleGraph:
		return "折线仪表"
	default:
		return "现代卡片"
	}
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// WindowPlacementState persists the floating widget's user-dragged position.
type WindowPlacementState struct {
	HasPosition bool `json:"hasPosition"`
	X           int  `json:"x"`
	Y           int  `json:"y"`
}

func loadPlacementState(dataDir string) WindowPlacementState {
	if dataDir == "" {
		return WindowPlacementState{}
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "window-state.json"))
	if err != nil {
		return WindowPlacementState{}
	}
	var st WindowPlacementState
	if err := json.Unmarshal(data, &st); err != nil {
		return WindowPlacementState{}
	}
	return st
}

func savePlacementState(dataDir string, st WindowPlacementState) {
	if dataDir == "" {
		return
	}
	_ = os.MkdirAll(dataDir, 0755)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := filepath.Join(dataDir, "window-state.json.tmp")
	dst := filepath.Join(dataDir, "window-state.json")
	if err := os.WriteFile(tmp, data, 0600); err == nil {
		_ = os.Rename(tmp, dst)
	}
}
