//go:build windows

package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	viewIDDashboard = "dashboard"
	tabOverview     = "overview"
	tabProcesses    = "processes"
	tabNetwork      = "network"
	tabSensors      = "sensors"
)

type viewSession struct {
	sessionID string
	viewID    string
	activeTab string
	sortBy    string // "cpu" or "mem"
}

type viewManager struct {
	mu       sync.Mutex
	sessions map[string]*viewSession
	handler  *monitorHandler
}

func newViewManager(h *monitorHandler) *viewManager {
	return &viewManager{
		sessions: make(map[string]*viewSession),
		handler:  h,
	}
}

func (v *viewManager) hasSessions() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.sessions) > 0
}

func (v *viewManager) syncDesktopViewFlagsLocked() {
	hasViews := len(v.sessions) > 0
	wantsProcs := false
	for _, s := range v.sessions {
		if s.viewID == viewIDDashboard && s.activeTab == tabProcesses {
			wantsProcs = true
			break
		}
	}
	v.handler.desktop.SetHasViews(hasViews)
	v.handler.desktop.SetWantsProcs(wantsProcs)
}

func (v *viewManager) open(req pluginsdk.ViewOpenRequest) pluginsdk.ViewModel {
	viewID := req.ViewID
	if viewID == "" {
		viewID = viewIDDashboard
	}
	tab := req.Params["tab"]
	if tab == "" {
		if viewID == viewIDSettings {
			tab = stabFloat
		} else {
			tab = tabOverview
		}
	}
	sess := &viewSession{
		sessionID: req.SessionID,
		viewID:    viewID,
		activeTab: tab,
		sortBy:    "cpu",
	}
	v.mu.Lock()
	v.sessions[req.SessionID] = sess
	v.syncDesktopViewFlagsLocked()
	v.mu.Unlock()

	cfg := v.handler.getConfig()
	snap, _, _, _ := v.handler.collector.Latest(cfg, viewID == viewIDDashboard && tab == tabProcesses)
	return v.buildModel(sess, cfg, snap)
}

func (v *viewManager) close(sessionID string) {
	v.mu.Lock()
	delete(v.sessions, sessionID)
	v.syncDesktopViewFlagsLocked()
	v.mu.Unlock()
}

func (v *viewManager) handleEvent(ctx context.Context, event pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	v.mu.Lock()
	sess, ok := v.sessions[event.SessionID]
	if !ok {
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{Close: true}, nil
	}
	switch event.Type {
	case pluginsdk.ViewEventTab:
		sess.activeTab = event.TargetID
		v.syncDesktopViewFlagsLocked()
	case pluginsdk.ViewEventChange:
		v.mu.Unlock()
		v.handleSettingsChange(ctx, event.TargetID, event.Value)
		return v.renderSession(event.SessionID), nil
	case pluginsdk.ViewEventAction:
		switch event.TargetID {
		case "reset-colors":
			v.mu.Unlock()
			v.resetColors()
			return v.renderSession(event.SessionID), nil
		case "reset-all":
			v.mu.Unlock()
			v.resetAllDefaults()
			return v.renderSession(event.SessionID), nil
		case "sort-cpu":
			sess.sortBy = "cpu"
		case "sort-mem":
			sess.sortBy = "mem"
		case "toggle-float":
			v.mu.Unlock()
			v.handler.toggleBoolSetting("showFloat")
			return v.renderSession(event.SessionID), nil
		case "toggle-taskbar":
			v.mu.Unlock()
			v.handler.toggleBoolSetting("showTaskbar")
			return v.renderSession(event.SessionID), nil
		case "cycle-style":
			v.mu.Unlock()
			v.handler.cycleFloatStyle()
			return v.renderSession(event.SessionID), nil
		case "copy-summary":
			cfg := v.handler.getConfig()
			str := getStrings(v.handler.getLang())
			snap, _, _, _ := v.handler.collector.Latest(cfg, false)
			summary := formatSnapshotSummary(snap, cfg, str)
			v.mu.Unlock()
			if host := v.handler.getHost(); host != nil {
				_ = pluginsdk.WriteClipboardText(ctx, host, summary)
				_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{
					Kind:      "success",
					Title:     str.CopiedSummary,
					ReplaceID: "monitor-copy",
				})
			}
			return v.renderSession(event.SessionID), nil
		case "open-taskmgr":
			v.mu.Unlock()
			_ = exec.Command("taskmgr.exe").Start()
			return pluginsdk.ViewEventResult{}, nil
		case "open-resmon":
			v.mu.Unlock()
			_ = exec.Command("perfmon.exe", "/res").Start()
			return pluginsdk.ViewEventResult{}, nil
		case "install-driver":
			v.mu.Unlock()
			v.handler.startInstallPawnIO()
			return v.renderSession(event.SessionID), nil
		case "uninstall-driver":
			v.mu.Unlock()
			v.handler.startUninstallPawnIO()
			return v.renderSession(event.SessionID), nil
		case "refresh":
			v.mu.Unlock()
			cfg := v.handler.getConfig()
			v.handler.collector.Sample(cfg, true)
			return v.renderSession(event.SessionID), nil
		}
	}
	snapCopy := *sess
	v.mu.Unlock()

	cfg := v.handler.getConfig()
	snap, _, _, _ := v.handler.collector.Latest(cfg, snapCopy.activeTab == tabProcesses)
	vm := v.buildModel(&snapCopy, cfg, snap)
	return pluginsdk.ViewEventResult{View: &vm}, nil
}

func (v *viewManager) renderSession(sessionID string) pluginsdk.ViewEventResult {
	v.mu.Lock()
	sess, ok := v.sessions[sessionID]
	if !ok {
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{}
	}
	cp := *sess
	v.mu.Unlock()
	cfg := v.handler.getConfig()
	snap, _, _, _ := v.handler.collector.Latest(cfg, cp.activeTab == tabProcesses)
	vm := v.buildModel(&cp, cfg, snap)
	return pluginsdk.ViewEventResult{View: &vm}
}

func (v *viewManager) pushUpdates(snap Snapshot) {
	host := v.handler.getHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	v.mu.Lock()
	if len(v.sessions) == 0 {
		v.mu.Unlock()
		return
	}
	list := make([]viewSession, 0, len(v.sessions))
	for _, s := range v.sessions {
		list = append(list, *s)
	}
	v.mu.Unlock()

	cfg := v.handler.getConfig()
	for i := range list {
		// Only push 1s live updates to the Dashboard (and Hardware tab of settings)
		// so interactive sliders/inputs in settings never get clobbered mid-drag.
		if list[i].viewID == viewIDSettings && list[i].activeTab != stabHardware {
			continue
		}
		vm := v.buildModel(&list[i], cfg, snap)
		go func(sid string, model pluginsdk.ViewModel) {
			ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
			defer cancel()
			if err := pluginsdk.UpdateHostView(ctx, host, sid, model); err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "session") {
					v.close(sid)
				}
			}
		}(list[i].sessionID, vm)
	}
}

// pushAll refreshes every open view (including all settings tabs), used after locale changes.
func (v *viewManager) pushAll() {
	host := v.handler.getHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	v.mu.Lock()
	if len(v.sessions) == 0 {
		v.mu.Unlock()
		return
	}
	list := make([]viewSession, 0, len(v.sessions))
	for _, s := range v.sessions {
		list = append(list, *s)
	}
	v.mu.Unlock()

	cfg := v.handler.getConfig()
	snap, _, _, _ := v.handler.collector.Latest(cfg, false)
	for i := range list {
		vm := v.buildModel(&list[i], cfg, snap)
		go func(sid string, model pluginsdk.ViewModel) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = pluginsdk.UpdateHostView(ctx, host, sid, model)
		}(list[i].sessionID, vm)
	}
}

func (v *viewManager) buildModel(sess *viewSession, cfg Config, snap Snapshot) pluginsdk.ViewModel {
	if sess.viewID == viewIDSettings {
		return v.buildSettingsModel(sess, cfg, snap)
	}
	lang := v.handler.getLang()
	str := getStrings(lang)
	floatLabel := str.BtnShowFloat
	if cfg.ShowFloat {
		floatLabel = str.BtnHideFloat
	}
	tbLabel := str.BtnShowTaskbar
	if cfg.ShowTaskbar {
		tbLabel = str.BtnHideTaskbar
	}

	vm := pluginsdk.ViewModel{
		ViewID:     viewIDDashboard,
		Title:      str.DashTitle,
		Subtitle:   fmt.Sprintf("%s · %s", FormatUptime(snap.Uptime), StyleLabelLang(cfg.FloatStyle, lang)),
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		StatusText: fmt.Sprintf("%dms · %s", cfg.RefreshMs, snap.Timestamp.Format("15:04:05")),
		Tabs: []pluginsdk.ViewTab{
			{ID: tabOverview, Title: str.TabOverview},
			{ID: tabProcesses, Title: str.TabProcesses},
			{ID: tabNetwork, Title: str.TabNetwork},
			{ID: tabSensors, Title: str.TabSensors},
		},
		ActiveTab: sess.activeTab,
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "toggle-float", Title: floatLabel},
			{ID: "toggle-taskbar", Title: tbLabel},
			{ID: "cycle-style", Title: str.BtnCycleStyle},
		},
		FooterActions: []pluginsdk.ViewButton{
			{ID: "copy-summary", Title: str.BtnCopySummary},
			{ID: "open-taskmgr", Title: str.BtnTaskMgr},
			{ID: "open-resmon", Title: str.BtnResMon},
			{ID: "refresh", Title: str.BtnRefresh},
		},
	}

	switch sess.activeTab {
	case tabProcesses:
		vm.Blocks = buildProcessBlocks(sess, snap, str)
	case tabNetwork:
		vm.Blocks = buildNetworkDiskBlocks(cfg, snap, str)
	case tabSensors:
		vm.Blocks = buildSensorBlocks(snap, str)
	default:
		vm.Blocks = buildOverviewBlocks(cfg, snap, str)
	}
	return vm
}

func buildOverviewBlocks(cfg Config, snap Snapshot, str uiStrings) []pluginsdk.ViewBlock {
	badges := []string{
		fmt.Sprintf("CPU %.1f%%", snap.CPU.UsagePercent),
		fmt.Sprintf("%s %.1f%%", str.Mem, snap.Mem.UsagePercent),
	}
	if snap.GPU.Available {
		badges = append(badges, fmt.Sprintf("GPU %.0f%%", snap.GPU.Primary.UsagePercent))
	}
	badges = append(badges,
		"↓ "+FormatRate(snap.Net.DownBps, cfg.NetUnit),
		"↑ "+FormatRate(snap.Net.UpBps, cfg.NetUnit),
	)

	cpuDetail := fmt.Sprintf("%.1f%% · %d Cores · %d Procs / %d Threads",
		snap.CPU.UsagePercent, snap.CPU.LogicalCores, snap.CPU.ProcessCount, snap.CPU.ThreadCount)
	if snap.CPU.CurrentMHz > 0 {
		cpuDetail += fmt.Sprintf("\n%s (Base %s)", FormatGHz(snap.CPU.CurrentMHz), FormatGHz(snap.CPU.MaxMHz))
	}
	if snap.Temp.HasCPUTemp {
		cpuDetail += fmt.Sprintf(" · %.1f°C (%s)", snap.Temp.CPUTempC, snap.Temp.CPUTempSource)
	}
	if snap.Temp.HasCPUPower && snap.Temp.CPUPowerW >= 1 {
		cpuDetail += fmt.Sprintf(" · %.1fW", snap.Temp.CPUPowerW)
	}

	memDetail := fmt.Sprintf("%s / %s (%.1f%%) · Free %s\nCommit: %s / %s",
		FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes), snap.Mem.UsagePercent,
		FormatBytes(snap.Mem.AvailBytes), FormatBytes(snap.Mem.CommitUsed), FormatBytes(snap.Mem.CommitLimit))

	blocks := []pluginsdk.ViewBlock{
		{Kind: "badges", Badges: badges},
		{Kind: "section", Title: str.CPU, Text: cpuDetail, Selectable: true},
		{Kind: "section", Title: str.Mem, Text: memDetail, Selectable: true},
	}

	if snap.GPU.Available {
		var lines []string
		for _, g := range snap.GPU.Adapters {
			line := fmt.Sprintf("%s: %.0f%%", g.Name, g.UsagePercent)
			if g.VRAMTotal > 0 {
				line += fmt.Sprintf(" · VRAM %s / %s", FormatBytes(g.VRAMUsed), FormatBytes(g.VRAMTotal))
			}
			if g.HasTemp {
				line += fmt.Sprintf(" · %.0f°C", g.TempC)
			}
			if g.HasPower && g.PowerW > 0 {
				line += fmt.Sprintf(" · %.1fW", g.PowerW)
			}
			if g.HasFan {
				line += fmt.Sprintf(" · %s %.0f%%", str.Fan, g.FanPercent)
			}
			lines = append(lines, line)
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:       "section",
			Title:      str.GPU,
			Text:       strings.Join(lines, "\n"),
			Selectable: true,
		})
	}

	netDetail := fmt.Sprintf("↓ %s · ↑ %s\n%s: ↓ %s · ↑ %s\nSession: ↓ %s · ↑ %s",
		FormatRate(snap.Net.DownBps, cfg.NetUnit), FormatRate(snap.Net.UpBps, cfg.NetUnit),
		str.Today, FormatBytes(snap.Net.TodayDownBytes), FormatBytes(snap.Net.TodayUpBytes),
		FormatBytes(snap.Net.SessionDown), FormatBytes(snap.Net.SessionUp))
	if snap.Net.ActiveAdapter != "" {
		netDetail += "\nNIC: " + snap.Net.ActiveAdapter
	}
	blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: str.Net, Text: netDetail, Selectable: true})

	if snap.Power.HasBattery {
		pText := batteryStatusLabel(snap.Power, str)
		if snap.Power.RemainingSec > 0 {
			pText += fmt.Sprintf(" · %s", FormatUptime(time.Duration(snap.Power.RemainingSec)*time.Second))
		}
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: str.Battery, Text: pText})
	}
	return blocks
}

func buildProcessBlocks(sess *viewSession, snap Snapshot, str uiStrings) []pluginsdk.ViewBlock {
	list := snap.TopCPU
	title := "Top 8 · CPU"
	if sess.sortBy == "mem" {
		list = snap.TopMem
		title = "Top 8 · " + str.Mem
	}
	var lines []string
	for i, p := range list {
		lines = append(lines, fmt.Sprintf("%d. %-24s  PID %-6d  CPU %5.1f%%  %s %s",
			i+1, p.Name, p.PID, p.CPUPercent, str.Mem, FormatBytes(p.MemBytes)))
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = "..."
	}
	return []pluginsdk.ViewBlock{
		{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "sort-cpu", Title: str.BtnSortCPU},
				{ID: "sort-mem", Title: str.BtnSortMem},
			},
		},
		{Kind: "section", Title: title, Text: body, Selectable: true},
	}
}

func buildNetworkDiskBlocks(cfg Config, snap Snapshot, str uiStrings) []pluginsdk.ViewBlock {
	var nicLines []string
	for _, a := range snap.Net.Adapters {
		mark := " "
		if a.Active {
			mark = "●"
		}
		link := ""
		if a.LinkMbps > 0 {
			link = fmt.Sprintf(" (%d Mbps)", a.LinkMbps)
		}
		nicLines = append(nicLines, fmt.Sprintf("%s %s%s\n   ↓ %s  ↑ %s  · %s",
			mark, a.Name, link,
			FormatRate(a.DownBps, cfg.NetUnit), FormatRate(a.UpBps, cfg.NetUnit),
			a.Description))
	}
	if len(nicLines) == 0 {
		nicLines = append(nicLines, "-")
	}

	diskHeader := fmt.Sprintf("%s %s · %s %s · %.0f%%",
		str.ReadShort, FormatRate(snap.Disk.ReadBps, NetUnitAuto),
		str.WriteShort, FormatRate(snap.Disk.WriteBps, NetUnitAuto),
		snap.Disk.ActivePct)
	var driveLines []string
	for _, d := range snap.Disk.Drives {
		name := d.Letter
		if d.Label != "" {
			name += " (" + d.Label + ")"
		}
		driveLines = append(driveLines, fmt.Sprintf("%-18s %.0f%% · %s %s / %s",
			name, d.UsedPct, str.DiskFreeLabel, FormatBytes(d.FreeBytes), FormatBytes(d.Total)))
	}

	return []pluginsdk.ViewBlock{
		{Kind: "section", Title: str.Net, Text: strings.Join(nicLines, "\n"), Selectable: true},
		{Kind: "section", Title: str.Disk, Text: diskHeader + "\n\n" + strings.Join(driveLines, "\n"), Selectable: true},
	}
}

func buildSensorBlocks(snap Snapshot, str uiStrings) []pluginsdk.ViewBlock {
	var lines []string
	if snap.Temp.HasGPUTemp {
		lines = append(lines, fmt.Sprintf("GPU: %.1f°C (%s)", snap.Temp.GPUTempC, snap.Temp.GPUTempSource))
	}
	if snap.Temp.HasCPUTemp {
		lines = append(lines, fmt.Sprintf("CPU: %.1f°C (%s)", snap.Temp.CPUTempC, snap.Temp.CPUTempSource))
	} else {
		lines = append(lines, "CPU: --")
	}
	if snap.Temp.HasCPUPower {
		src := "PawnIO"
		if snap.Temp.HWiNFOActive && !snap.Temp.PawnIOActive {
			src = "HWiNFO64"
		}
		lines = append(lines, fmt.Sprintf("CPU Power: %.1f W (%s)", snap.Temp.CPUPowerW, src))
	}
	if snap.Temp.HasNVMeTemp {
		lines = append(lines, fmt.Sprintf("SSD: %.0f°C (%s)", snap.Temp.NVMeTempC, snap.Temp.NVMeName))
	}
	if snap.Temp.HasCPUFan {
		lines = append(lines, fmt.Sprintf("%s: %.0f RPM (HWiNFO64)", str.Fan, snap.Temp.CPUFanRPM))
	}

	var driverButtons []pluginsdk.ViewButton
	var statusLine string
	if snap.Temp.PawnIOActive {
		statusLine = "PawnIO: Active"
		driverButtons = []pluginsdk.ViewButton{
			{ID: "uninstall-driver", Title: str.BtnUninstallDriver},
			{ID: "install-driver", Title: str.BtnReinstallDriver},
		}
	} else if snap.Temp.PawnIODetected {
		statusLine = "PawnIO: Installed (service stopped)"
		driverButtons = []pluginsdk.ViewButton{
			{ID: "install-driver", Title: str.BtnStartService},
			{ID: "uninstall-driver", Title: str.BtnUninstallDriver},
		}
	} else {
		statusLine = "PawnIO: Not installed"
		driverButtons = []pluginsdk.ViewButton{
			{ID: "install-driver", Title: str.BtnInstallDriver},
		}
	}
	if snap.Temp.HWiNFOActive {
		statusLine += " · HWiNFO64: Connected"
	}

	return []pluginsdk.ViewBlock{
		{Kind: "section", Title: str.TabSensors, Text: strings.Join(lines, "\n"), Selectable: true},
		{Kind: "buttons", Title: "PawnIO", Buttons: driverButtons},
		{Kind: "callout", Tone: "info", Title: statusLine, Text: str.DriverReadyMsg},
	}
}
