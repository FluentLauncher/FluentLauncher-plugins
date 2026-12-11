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

func (v *viewManager) open(req pluginsdk.ViewOpenRequest) pluginsdk.ViewModel {
	tab := req.Params["tab"]
	if tab == "" {
		tab = tabOverview
	}
	sess := &viewSession{
		sessionID: req.SessionID,
		activeTab: tab,
		sortBy:    "cpu",
	}
	v.mu.Lock()
	v.sessions[req.SessionID] = sess
	v.mu.Unlock()
	v.handler.desktop.SetHasViews(true)

	cfg := v.handler.getConfig()
	snap, _, _, _ := v.handler.collector.Latest(cfg, true)
	return v.buildModel(sess, cfg, snap)
}

func (v *viewManager) close(sessionID string) {
	v.mu.Lock()
	delete(v.sessions, sessionID)
	remaining := len(v.sessions)
	v.mu.Unlock()
	v.handler.desktop.SetHasViews(remaining > 0)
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
	case pluginsdk.ViewEventAction:
		switch event.TargetID {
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
			snap, _, _, _ := v.handler.collector.Latest(cfg, false)
			summary := formatSnapshotSummary(snap, cfg)
			v.mu.Unlock()
			if host := v.handler.getHost(); host != nil {
				_ = pluginsdk.WriteClipboardText(ctx, host, summary)
				_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{
					Kind:      "success",
					Title:     "已复制系统监控摘要",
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
		vm := v.buildModel(&list[i], cfg, snap)
		go func(sid string, model pluginsdk.ViewModel) {
			ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
			defer cancel()
			if err := pluginsdk.UpdateHostView(ctx, host, sid, model); err != nil {
				// If view session is gone on host, drop it locally.
				if strings.Contains(strings.ToLower(err.Error()), "session") {
					v.close(sid)
				}
			}
		}(list[i].sessionID, vm)
	}
}

func (v *viewManager) buildModel(sess *viewSession, cfg Config, snap Snapshot) pluginsdk.ViewModel {
	floatLabel := "显示悬浮窗"
	if cfg.ShowFloat {
		floatLabel = "隐藏悬浮窗"
	}
	tbLabel := "开启任务栏"
	if cfg.ShowTaskbar {
		tbLabel = "关闭任务栏"
	}

	vm := pluginsdk.ViewModel{
		ViewID:     viewIDDashboard,
		Title:      "系统监控仪表盘",
		Subtitle:   fmt.Sprintf("已运行 %s · 风格：%s", FormatUptime(snap.Uptime), StyleLabel(cfg.FloatStyle)),
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		StatusText: fmt.Sprintf("每 %dms 自动刷新 · %s", cfg.RefreshMs, snap.Timestamp.Format("15:04:05")),
		Tabs: []pluginsdk.ViewTab{
			{ID: tabOverview, Title: "概览"},
			{ID: tabProcesses, Title: "进程排行"},
			{ID: tabNetwork, Title: "网络与磁盘"},
			{ID: tabSensors, Title: "硬件与传感器"},
		},
		ActiveTab: sess.activeTab,
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "toggle-float", Title: floatLabel},
			{ID: "toggle-taskbar", Title: tbLabel},
			{ID: "cycle-style", Title: "切换风格"},
		},
		FooterActions: []pluginsdk.ViewButton{
			{ID: "copy-summary", Title: "复制摘要"},
			{ID: "open-taskmgr", Title: "任务管理器"},
			{ID: "open-resmon", Title: "资源监视器"},
			{ID: "refresh", Title: "立即刷新"},
		},
	}

	switch sess.activeTab {
	case tabProcesses:
		vm.Blocks = buildProcessBlocks(sess, snap)
	case tabNetwork:
		vm.Blocks = buildNetworkDiskBlocks(cfg, snap)
	case tabSensors:
		vm.Blocks = buildSensorBlocks(snap)
	default:
		vm.Blocks = buildOverviewBlocks(cfg, snap)
	}
	return vm
}

func buildOverviewBlocks(cfg Config, snap Snapshot) []pluginsdk.ViewBlock {
	badges := []string{
		fmt.Sprintf("CPU %.1f%%", snap.CPU.UsagePercent),
		fmt.Sprintf("内存 %.1f%%", snap.Mem.UsagePercent),
	}
	if snap.GPU.Available {
		badges = append(badges, fmt.Sprintf("GPU %.0f%%", snap.GPU.Primary.UsagePercent))
	}
	badges = append(badges,
		"↓ "+FormatRate(snap.Net.DownBps, cfg.NetUnit),
		"↑ "+FormatRate(snap.Net.UpBps, cfg.NetUnit),
	)

	cpuDetail := fmt.Sprintf("总占用 %.1f%% · %d 逻辑核心 · %d 进程 / %d 线程",
		snap.CPU.UsagePercent, snap.CPU.LogicalCores, snap.CPU.ProcessCount, snap.CPU.ThreadCount)
	if snap.CPU.CurrentMHz > 0 {
		cpuDetail += fmt.Sprintf("\n当前频率：%s（基准 %s）", FormatGHz(snap.CPU.CurrentMHz), FormatGHz(snap.CPU.MaxMHz))
	}
	if snap.Temp.HasCPUTemp {
		cpuDetail += fmt.Sprintf(" · 温度：%.1f°C（%s）", snap.Temp.CPUTempC, snap.Temp.CPUTempSource)
	}

	memDetail := fmt.Sprintf("物理内存：%s / %s（%.1f%%），可用 %s\n已提交（含虚拟内存）：%s / %s",
		FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes), snap.Mem.UsagePercent,
		FormatBytes(snap.Mem.AvailBytes), FormatBytes(snap.Mem.CommitUsed), FormatBytes(snap.Mem.CommitLimit))

	blocks := []pluginsdk.ViewBlock{
		{Kind: "badges", Badges: badges},
		{Kind: "section", Title: "处理器 (CPU)", Text: cpuDetail, Selectable: true},
		{Kind: "section", Title: "内存 (RAM)", Text: memDetail, Selectable: true},
	}

	if snap.GPU.Available {
		var lines []string
		for _, g := range snap.GPU.Adapters {
			line := fmt.Sprintf("%s：占用 %.0f%%", g.Name, g.UsagePercent)
			if g.VRAMTotal > 0 {
				line += fmt.Sprintf(" · 显存 %s / %s", FormatBytes(g.VRAMUsed), FormatBytes(g.VRAMTotal))
			}
			if g.HasTemp {
				line += fmt.Sprintf(" · %.0f°C", g.TempC)
			}
			if g.HasPower && g.PowerW > 0 {
				line += fmt.Sprintf(" · %.1fW", g.PowerW)
			}
			if g.HasFan {
				line += fmt.Sprintf(" · 风扇 %.0f%%", g.FanPercent)
			}
			lines = append(lines, line)
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:       "section",
			Title:      "图形处理器 (GPU)",
			Text:       strings.Join(lines, "\n"),
			Selectable: true,
		})
	}

	netDetail := fmt.Sprintf("当前速度：下行 %s · 上行 %s\n今日累计：下载 %s · 上传 %s\n本次会话：下载 %s · 上传 %s",
		FormatRate(snap.Net.DownBps, cfg.NetUnit), FormatRate(snap.Net.UpBps, cfg.NetUnit),
		FormatBytes(snap.Net.TodayDownBytes), FormatBytes(snap.Net.TodayUpBytes),
		FormatBytes(snap.Net.SessionDown), FormatBytes(snap.Net.SessionUp))
	if snap.Net.ActiveAdapter != "" {
		netDetail += "\n主力网卡：" + snap.Net.ActiveAdapter
	}
	blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "网络流量", Text: netDetail, Selectable: true})

	if snap.Power.HasBattery {
		state := "使用电池"
		if snap.Power.Charging {
			state = "正在充电"
		} else if snap.Power.ACOnline {
			state = "已接通电源"
		}
		pText := fmt.Sprintf("电量 %d%%（%s）", snap.Power.Percent, state)
		if snap.Power.RemainingSec > 0 {
			pText += fmt.Sprintf(" · 预估剩余 %s", FormatUptime(time.Duration(snap.Power.RemainingSec)*time.Second))
		}
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "电池与电源", Text: pText})
	}
	return blocks
}

func buildProcessBlocks(sess *viewSession, snap Snapshot) []pluginsdk.ViewBlock {
	list := snap.TopCPU
	title := "CPU 占用 Top 8 进程"
	if sess.sortBy == "mem" {
		list = snap.TopMem
		title = "内存占用 Top 8 进程"
	}
	var lines []string
	for i, p := range list {
		lines = append(lines, fmt.Sprintf("%d. %-24s  PID %-6d  CPU %5.1f%%  内存 %s",
			i+1, p.Name, p.PID, p.CPUPercent, FormatBytes(p.MemBytes)))
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = "正在采集进程采样差值，请等待 1 秒..."
	}
	return []pluginsdk.ViewBlock{
		{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "sort-cpu", Title: "按 CPU 排序"},
				{ID: "sort-mem", Title: "按内存排序"},
			},
		},
		{Kind: "section", Title: title, Text: body, Selectable: true},
	}
}

func buildNetworkDiskBlocks(cfg Config, snap Snapshot) []pluginsdk.ViewBlock {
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
		nicLines = append(nicLines, "未检测到已连接的物理网卡")
	}

	diskHeader := fmt.Sprintf("总读取 %s · 总写入 %s · 活动时间 %.0f%%",
		FormatRate(snap.Disk.ReadBps, NetUnitAuto),
		FormatRate(snap.Disk.WriteBps, NetUnitAuto),
		snap.Disk.ActivePct)
	var driveLines []string
	for _, d := range snap.Disk.Drives {
		name := d.Letter
		if d.Label != "" {
			name += " (" + d.Label + ")"
		}
		driveLines = append(driveLines, fmt.Sprintf("%-18s 已用 %.0f%% · 剩余 %s / 共 %s",
			name, d.UsedPct, FormatBytes(d.FreeBytes), FormatBytes(d.Total)))
	}

	return []pluginsdk.ViewBlock{
		{Kind: "section", Title: "活跃网络适配器", Text: strings.Join(nicLines, "\n"), Selectable: true},
		{Kind: "section", Title: "磁盘吞吐与卷空间", Text: diskHeader + "\n\n" + strings.Join(driveLines, "\n"), Selectable: true},
	}
}

func buildSensorBlocks(snap Snapshot) []pluginsdk.ViewBlock {
	var lines []string
	if snap.Temp.HasGPUTemp {
		lines = append(lines, fmt.Sprintf("GPU 温度：%.1f°C（来源：%s）", snap.Temp.GPUTempC, snap.Temp.GPUTempSource))
	} else {
		lines = append(lines, "GPU 温度：当前显卡驱动未提供免驱温度接口")
	}
	if snap.Temp.HasCPUTemp {
		lines = append(lines, fmt.Sprintf("CPU 温度：%.1f°C（来源：%s）", snap.Temp.CPUTempC, snap.Temp.CPUTempSource))
	} else {
		lines = append(lines, "CPU 温度：未检测到免驱传感器或 HWiNFO64 共享内存")
	}
	if snap.Temp.HasNVMeTemp {
		lines = append(lines, fmt.Sprintf("固态硬盘温度：%.0f°C（%s）", snap.Temp.NVMeTempC, snap.Temp.NVMeName))
	}
	if snap.Temp.HasCPUFan {
		lines = append(lines, fmt.Sprintf("CPU 风扇：%.0f RPM（HWiNFO64）", snap.Temp.CPUFanRPM))
	}
	if snap.Temp.HasCPUPower {
		lines = append(lines, fmt.Sprintf("CPU 封装功耗：%.1f W（HWiNFO64）", snap.Temp.CPUPowerW))
	}

	bridgeStatus := "HWiNFO64 共享内存：未运行"
	if snap.Temp.HWiNFOActive {
		bridgeStatus = "HWiNFO64 共享内存：已连接"
	}
	pawnStatus := "PawnIO 轻量签名驱动：未安装"
	if snap.Temp.PawnIODetected {
		pawnStatus = "PawnIO 轻量签名驱动：已检测到（\\.\u005cPawnIO）"
	}

	return []pluginsdk.ViewBlock{
		{Kind: "section", Title: "实时温度与功耗传感器", Text: strings.Join(lines, "\n"), Selectable: true},
		{
			Kind:  "callout",
			Tone:  "info",
			Title: "传感器来源说明（零内核驱动默认策略）",
			Text:  bridgeStatus + "\n" + pawnStatus + "\n\nGPU（NVIDIA NVML）、NVMe 硬盘与 Windows ACPI 热区均无需管理员权限直接读取。若台式机主板未开放 ACPI CPU 温度，可开启 HWiNFO64 的「共享内存支持」，插件会自动无缝接管 CPU 温度、封装功耗与风扇转速。",
		},
	}
}
