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

	NetOrderUpTop   = "up_top"
	NetOrderDownTop = "down_top"
)

type Config struct {
	ShowFloat          bool
	ShowTaskbar        bool
	FloatStyle         string
	RefreshMs          int
	FollowHostTheme    bool
	Opacity            float64
	FloatFontScale     float64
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

	// Advanced Taskbar Customization
	TaskbarShowCPU     bool
	TaskbarShowMem     bool
	TaskbarShowGPU     bool
	TaskbarShowNet     bool
	TaskbarShowTemp    bool
	TaskbarHoverFlyout bool
	TaskbarItemGap     int
	TaskbarFontSize    int
	TaskbarNetOrder    string
	TaskbarOffsetX     int

	// Taskbar Hover Flyout Customization
	FlyoutShowCPU     bool
	FlyoutShowMem     bool
	FlyoutShowGPU     bool
	FlyoutShowDisk    bool
	FlyoutShowBattery bool
	FlyoutShowNet     bool
	FlyoutShowTemp    bool
	FlyoutShowProcs   bool

	// Custom Hex Colors (#RRGGBB, empty = auto/theme)
	ColorNetDown     string
	ColorNetUp       string
	ColorCPU         string
	ColorMem         string
	ColorGPU         string
	ColorTaskbarText string

	// Thresholds & Alerts
	WarnThreshold      float64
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
		FloatFontScale:     1.0,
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
		TaskbarShowCPU:     true,
		TaskbarShowMem:     true,
		TaskbarShowGPU:     false,
		TaskbarShowNet:     true,
		TaskbarShowTemp:    false,
		TaskbarHoverFlyout: true,
		TaskbarItemGap:     8,
		TaskbarFontSize:    11,
		TaskbarNetOrder:    NetOrderUpTop,
		TaskbarOffsetX:     0,
		FlyoutShowCPU:      true,
		FlyoutShowMem:      true,
		FlyoutShowGPU:      true,
		FlyoutShowDisk:     true,
		FlyoutShowBattery:  true,
		FlyoutShowNet:      true,
		FlyoutShowTemp:     true,
		FlyoutShowProcs:    true,
		WarnThreshold:      65,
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
	cfg.FloatFontScale = clampFloat(getFloat("floatFontScale", cfg.FloatFontScale), 0.8, 1.4)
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

	cfg.TaskbarShowCPU = getBool("taskbarShowCPU", cfg.TaskbarShowCPU)
	cfg.TaskbarShowMem = getBool("taskbarShowMem", cfg.TaskbarShowMem)
	cfg.TaskbarShowGPU = getBool("taskbarShowGPU", cfg.TaskbarShowGPU)
	cfg.TaskbarShowNet = getBool("taskbarShowNet", cfg.TaskbarShowNet)
	cfg.TaskbarShowTemp = getBool("taskbarShowTemp", cfg.TaskbarShowTemp)
	cfg.TaskbarHoverFlyout = getBool("taskbarHoverFlyout", cfg.TaskbarHoverFlyout)
	cfg.TaskbarItemGap = int(clampFloat(getFloat("taskbarItemGap", float64(cfg.TaskbarItemGap)), 2, 40))
	cfg.TaskbarFontSize = int(clampFloat(getFloat("taskbarFontSize", float64(cfg.TaskbarFontSize)), 9, 16))
	switch ord := getString("taskbarNetOrder", cfg.TaskbarNetOrder); ord {
	case NetOrderUpTop, NetOrderDownTop:
		cfg.TaskbarNetOrder = ord
	}
	cfg.TaskbarOffsetX = int(clampFloat(getFloat("taskbarOffsetX", float64(cfg.TaskbarOffsetX)), -800, 800))

	cfg.FlyoutShowCPU = getBool("flyoutShowCPU", cfg.FlyoutShowCPU)
	cfg.FlyoutShowMem = getBool("flyoutShowMem", cfg.FlyoutShowMem)
	cfg.FlyoutShowGPU = getBool("flyoutShowGPU", cfg.FlyoutShowGPU)
	cfg.FlyoutShowDisk = getBool("flyoutShowDisk", cfg.FlyoutShowDisk)
	cfg.FlyoutShowBattery = getBool("flyoutShowBattery", cfg.FlyoutShowBattery)
	cfg.FlyoutShowNet = getBool("flyoutShowNet", cfg.FlyoutShowNet)
	cfg.FlyoutShowTemp = getBool("flyoutShowTemp", cfg.FlyoutShowTemp)
	cfg.FlyoutShowProcs = getBool("flyoutShowProcs", cfg.FlyoutShowProcs)

	cfg.ColorNetDown = strings.TrimSpace(getString("colorNetDown", cfg.ColorNetDown))
	cfg.ColorNetUp = strings.TrimSpace(getString("colorNetUp", cfg.ColorNetUp))
	cfg.ColorCPU = strings.TrimSpace(getString("colorCPU", cfg.ColorCPU))
	cfg.ColorMem = strings.TrimSpace(getString("colorMem", cfg.ColorMem))
	cfg.ColorGPU = strings.TrimSpace(getString("colorGPU", cfg.ColorGPU))
	cfg.ColorTaskbarText = strings.TrimSpace(getString("colorTaskbarText", cfg.ColorTaskbarText))

	cfg.WarnThreshold = clampFloat(getFloat("warnThreshold", cfg.WarnThreshold), 40, 95)
	cfg.AlertEnabled = getBool("alertEnabled", cfg.AlertEnabled)
	cfg.CPUAlertThreshold = clampFloat(getFloat("cpuAlertThreshold", cfg.CPUAlertThreshold), 50, 100)
	cfg.MemAlertThreshold = clampFloat(getFloat("memAlertThreshold", cfg.MemAlertThreshold), 50, 100)
	cfg.TempAlertThreshold = clampFloat(getFloat("tempAlertThreshold", cfg.TempAlertThreshold), 50, 105)
	return cfg
}

// ParseHexColor parses "#RRGGBB" or "RRGGBB" (or "#RGB") into 0xRRGGBB.
func ParseHexColor(s string) (uint32, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func resolveColor(custom string, fallback uint32) uint32 {
	if c, ok := ParseHexColor(custom); ok {
		return c
	}
	return fallback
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
	return StyleLabelLang(style, langZhHans)
}

func StyleLabelLang(style string, lang langCode) string {
	str := getStrings(lang)
	switch style {
	case StyleCompact:
		return str.StyleCompactLabel
	case StyleGraph:
		return str.StyleGraphLabel
	default:
		return str.StyleCardLabel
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

// WindowPlacementState persists the floating widget position and one-time setup flags.
type WindowPlacementState struct {
	HasPosition    bool `json:"hasPosition"`
	X              int  `json:"x"`
	Y              int  `json:"y"`
	DriverPrompted bool `json:"driverPrompted,omitempty"`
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
