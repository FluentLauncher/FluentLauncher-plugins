//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type monitorHandler struct {
	mu          sync.Mutex
	host        pluginsdk.Host
	cfg         Config
	collector   *Collector
	desktop     *desktopUI
	views       *viewManager
	lastAlerts  map[string]time.Time
	driverBusy  atomic.Bool
}

func newMonitorHandler() *monitorHandler {
	h := &monitorHandler{
		cfg:        DefaultConfig(),
		collector:  NewCollector(""),
		lastAlerts: make(map[string]time.Time),
	}
	h.views = newViewManager(h)
	h.desktop = newDesktopUI(h.collector, desktopCallbacks{
		onSettingToggle: h.persistSetting,
		onOpenDashboard: func() {
			_ = exec.Command("taskmgr.exe").Start()
		},
		onSampleTick:      h.onSampleTick,
		onInstallDriver:   h.startInstallPawnIO,
		onUninstallDriver: h.startUninstallPawnIO,
	})
	return h
}

func (h *monitorHandler) Close() {
	if h.desktop != nil {
		h.desktop.Close()
	}
	if h.collector != nil {
		h.collector.Close()
	}
}

func (h *monitorHandler) getHost() pluginsdk.Host {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.host
}

func (h *monitorHandler) getConfig() Config {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

func (h *monitorHandler) SetHost(host pluginsdk.Host) {
	h.mu.Lock()
	h.host = host
	h.mu.Unlock()
	if host == nil {
		return
	}
	dataDir := host.Configuration().DataDir
	h.collector.SetDataDir(dataDir)
	h.desktop.SetDataDir(dataDir)
	go h.reloadSettings()
}

func (h *monitorHandler) SettingsChanged(ctx context.Context) error {
	go h.reloadSettings()
	return nil
}

func (h *monitorHandler) reloadSettings() {
	host := h.getHost()
	if host == nil || !host.Supports("settings.get", 1) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var res struct {
		Values map[string]any `json:"values"`
	}
	if err := host.Call(ctx, "settings.get", nil, &res); err != nil {
		return
	}
	cfg := ParseConfig(res.Values)
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
}

func (h *monitorHandler) persistSetting(key string, value any) {
	h.mu.Lock()
	switch key {
	case "showFloat":
		if b, ok := value.(bool); ok {
			h.cfg.ShowFloat = b
		}
	case "showTaskbar":
		if b, ok := value.(bool); ok {
			h.cfg.ShowTaskbar = b
		}
	case "floatStyle":
		if s, ok := value.(string); ok {
			h.cfg.FloatStyle = s
		}
	case "lockPosition":
		if b, ok := value.(bool); ok {
			h.cfg.LockPosition = b
		}
	case "clickThrough":
		if b, ok := value.(bool); ok {
			h.cfg.ClickThrough = b
		}
	case "hideOnFullscreen":
		if b, ok := value.(bool); ok {
			h.cfg.HideOnFullscreen = b
		}
	}
	host := h.host
	h.mu.Unlock()

	if host != nil && host.Supports("settings.set", 1) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = host.Call(ctx, "settings.set", map[string]any{"key": key, "value": value}, nil)
	}
}

func (h *monitorHandler) toggleBoolSetting(key string) bool {
	cfg := h.getConfig()
	var next bool
	switch key {
	case "showFloat":
		next = !cfg.ShowFloat
		cfg.ShowFloat = next
	case "showTaskbar":
		next = !cfg.ShowTaskbar
		cfg.ShowTaskbar = next
	case "clickThrough":
		next = !cfg.ClickThrough
		cfg.ClickThrough = next
	case "lockPosition":
		next = !cfg.LockPosition
		cfg.LockPosition = next
	default:
		return false
	}
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
	go h.persistSetting(key, next)
	return next
}

func (h *monitorHandler) cycleFloatStyle() string {
	cfg := h.getConfig()
	next := NextStyle(cfg.FloatStyle)
	cfg.FloatStyle = next
	if !cfg.ShowFloat {
		cfg.ShowFloat = true
		go h.persistSetting("showFloat", true)
	}
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
	go h.persistSetting("floatStyle", next)
	return next
}

func (h *monitorHandler) SetTheme(ctx context.Context, theme pluginsdk.Theme) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.desktop.ApplyTheme(theme)
	return nil
}

func (h *monitorHandler) HasActivity(ctx context.Context) (bool, error) {
	return h.desktop.HasActivity() || h.views.hasSessions(), nil
}

func (h *monitorHandler) OpenView(ctx context.Context, req pluginsdk.ViewOpenRequest) (pluginsdk.ViewModel, error) {
	return h.views.open(req), nil
}

func (h *monitorHandler) HandleViewEvent(ctx context.Context, event pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	return h.views.handleEvent(ctx, event)
}

func (h *monitorHandler) CloseView(ctx context.Context, req pluginsdk.ViewCloseRequest) error {
	h.views.close(req.SessionID)
	return nil
}

func (h *monitorHandler) notifyHost(kind, title, msg, replaceID string) {
	host := h.getHost()
	if host == nil || !host.Supports("ui.notify", 1) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{
			Kind:      kind,
			Title:     title,
			Message:   msg,
			ReplaceID: replaceID,
		})
	}()
}

func (h *monitorHandler) startInstallPawnIO() {
	if !h.driverBusy.CompareAndSwap(false, true) {
		h.notifyHost("info", "正在执行 CPU 温度驱动操作，请稍候", "", "monitor-driver")
		return
	}
	go func() {
		defer h.driverBusy.Store(false)
		err := launchElevatedSelf("--install-pawnio")
		if err != nil {
			if err == errUACCancelled {
				h.notifyHost("info", "已取消安装 CPU 温度驱动", "", "monitor-driver")
				return
			}
			h.notifyHost("error", "安装 CPU 温度驱动失败", err.Error(), "monitor-driver")
			return
		}
		h.collector.ResetPawnIO()
		// Wait briefly for the newly started sensor service to publish its first reading.
		time.Sleep(1200 * time.Millisecond)
		cfg := h.getConfig()
		snap, _ := h.collector.Sample(cfg, h.views.hasSessions())
		h.views.pushUpdates(snap)
		h.desktop.ApplyConfig(cfg)
		msg := "已注册本地只读采集服务，后续开机免 UAC 自动生效"
		if snap.Temp.HasCPUTemp {
			msg = fmt.Sprintf("当前 CPU 温度 %.0f°C（PawnIO）", snap.Temp.CPUTempC)
		}
		h.notifyHost("success", "CPU 温度驱动已就绪", msg, "monitor-driver")
	}()
}

func (h *monitorHandler) startUninstallPawnIO() {
	if !h.driverBusy.CompareAndSwap(false, true) {
		h.notifyHost("info", "正在执行 CPU 温度驱动操作，请稍候", "", "monitor-driver")
		return
	}
	go func() {
		defer h.driverBusy.Store(false)
		err := launchElevatedSelf("--uninstall-pawnio")
		if err != nil {
			if err == errUACCancelled {
				h.notifyHost("info", "已取消卸载 CPU 温度驱动", "", "monitor-driver")
				return
			}
			h.notifyHost("error", "卸载 CPU 温度驱动失败", err.Error(), "monitor-driver")
			return
		}
		h.collector.ResetPawnIO()
		cfg := h.getConfig()
		snap, _ := h.collector.Sample(cfg, h.views.hasSessions())
		h.views.pushUpdates(snap)
		h.desktop.ApplyConfig(cfg)
		h.notifyHost("success", "已卸载 CPU 温度驱动与采集服务", "", "monitor-driver")
	}()
}

func (h *monitorHandler) onSampleTick(snap Snapshot) {
	h.views.pushUpdates(snap)
	h.checkAlerts(snap)
}

func (h *monitorHandler) checkAlerts(snap Snapshot) {
	cfg := h.getConfig()
	if !cfg.AlertEnabled {
		return
	}
	host := h.getHost()
	if host == nil || !host.Supports("ui.notify", 1) {
		return
	}
	now := time.Now()
	fire := func(kind, title, msg string) {
		h.mu.Lock()
		last := h.lastAlerts[kind]
		if now.Sub(last) < 60*time.Second {
			h.mu.Unlock()
			return
		}
		h.lastAlerts[kind] = now
		h.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{
				Kind:      "info",
				Title:     title,
				Message:   msg,
				ReplaceID: "monitor-alert-" + kind,
			})
		}()
	}

	if snap.CPU.UsagePercent >= cfg.CPUAlertThreshold {
		fire("cpu", fmt.Sprintf("CPU 占用过高：%.0f%%", snap.CPU.UsagePercent), "可在监控面板查看进程排行")
	} else if snap.Mem.UsagePercent >= cfg.MemAlertThreshold {
		fire("mem", fmt.Sprintf("内存占用过高：%.0f%%", snap.Mem.UsagePercent),
			fmt.Sprintf("已用 %s / %s", FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes)))
	} else if snap.Temp.HasGPUTemp && snap.Temp.GPUTempC >= cfg.TempAlertThreshold {
		fire("temp", fmt.Sprintf("GPU 温度偏高：%.0f°C", snap.Temp.GPUTempC), snap.GPU.Primary.Name)
	} else if snap.Temp.HasCPUTemp && snap.Temp.CPUTempC >= cfg.TempAlertThreshold {
		fire("temp", fmt.Sprintf("CPU 温度偏高：%.0f°C", snap.Temp.CPUTempC), "来源："+snap.Temp.CPUTempSource)
	}
}

func (h *monitorHandler) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := h.getConfig()
	snap, _, _, _ := h.collector.Latest(cfg, false)
	summary := formatSnapshotSummary(snap, cfg)

	openViewVal, _ := json.Marshal(pluginsdk.OpenViewAction{ViewID: viewIDDashboard, Detached: true})
	openProcVal, _ := json.Marshal(pluginsdk.OpenViewAction{ViewID: viewIDDashboard, Params: map[string]string{"tab": tabProcesses}, Detached: true})

	floatActionTitle := "显示桌面悬浮窗"
	if cfg.ShowFloat {
		floatActionTitle = "隐藏桌面悬浮窗"
	}
	taskbarActionTitle := "开启任务栏内嵌监控"
	if cfg.ShowTaskbar {
		taskbarActionTitle = "关闭任务栏内嵌监控"
	}

	overviewSub := fmt.Sprintf("CPU %.0f%% · 内存 %.0f%% (%s/%s)",
		snap.CPU.UsagePercent, snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
	if snap.GPU.Available {
		overviewSub += fmt.Sprintf(" · GPU %.0f%%", snap.GPU.Primary.UsagePercent)
		if snap.GPU.Primary.HasTemp {
			overviewSub += fmt.Sprintf(" %.0f°C", snap.GPU.Primary.TempC)
		}
	}
	overviewSub += fmt.Sprintf(" · ↓%s ↑%s", FormatRate(snap.Net.DownBps, cfg.NetUnit), FormatRate(snap.Net.UpBps, cfg.NetUnit))

	results := []pluginsdk.Result{
		{
			ID:       "dashboard",
			Title:    "系统监控实时概览",
			Subtitle: overviewSub,
			PreviewText: summary,
			Actions: []pluginsdk.Action{
				{ID: "open-view", Title: "打开详细监控面板", Kind: pluginsdk.KindOpenView, Value: string(openViewVal)},
				{ID: "toggle-float", Title: floatActionTitle, Kind: pluginsdk.KindInvoke},
				{ID: "toggle-taskbar", Title: taskbarActionTitle, Kind: pluginsdk.KindInvoke},
				{ID: "copy", Title: "复制监控摘要", Kind: pluginsdk.KindCopyText, Value: summary},
			},
		},
		{
			ID:       "toggle-float",
			Title:    floatActionTitle,
			Subtitle: fmt.Sprintf("当前风格：%s · 锁定：%v · 鼠标穿透：%v", StyleLabel(cfg.FloatStyle), cfg.LockPosition, cfg.ClickThrough),
			Actions: []pluginsdk.Action{
				{ID: "toggle-float", Title: floatActionTitle, Kind: pluginsdk.KindInvoke},
				{ID: "cycle-style", Title: "切换风格（卡片 / 胶囊 / 折线）", Kind: pluginsdk.KindInvoke},
				{ID: "toggle-clickthrough", Title: "切换鼠标穿透", Kind: pluginsdk.KindInvoke},
			},
		},
		{
			ID:       "toggle-taskbar",
			Title:    taskbarActionTitle,
			Subtitle: "在 Windows 11 任务栏空白区显示紧凑双行监控",
			Actions: []pluginsdk.Action{
				{ID: "toggle-taskbar", Title: taskbarActionTitle, Kind: pluginsdk.KindInvoke},
			},
		},
		{
			ID:       "processes",
			Title:    "查看高占用进程排行",
			Subtitle: fmt.Sprintf("当前系统 %d 进程 · %d 线程", snap.CPU.ProcessCount, snap.CPU.ThreadCount),
			Actions: []pluginsdk.Action{
				{ID: "open-procs", Title: "打开进程排行面板", Kind: pluginsdk.KindOpenView, Value: string(openProcVal)},
				{ID: "open-taskmgr", Title: "打开 Windows 任务管理器", Kind: pluginsdk.KindInvoke},
			},
		},
	}

	if !snap.Temp.PawnIOActive {
		results = append(results, pluginsdk.Result{
			ID:       "install-driver",
			Title:    "一键安装 CPU 温度驱动 (PawnIO)",
			Subtitle: "内嵌官方 WHQL 签名驱动，确认 UAC 后自动开启 CPU 封装温度与功耗监测",
			Actions: []pluginsdk.Action{
				{ID: "install-driver", Title: "安装 CPU 温度驱动", Kind: pluginsdk.KindInvoke},
			},
		})
	}

	// Filter lightly when user enters sub-query text after keyword.
	filter := strings.ToLower(strings.TrimSpace(q.Text))
	if filter != "" {
		filtered := make([]pluginsdk.Result, 0, len(results))
		for _, r := range results {
			if strings.Contains(strings.ToLower(r.Title+r.Subtitle+r.ID), filter) {
				filtered = append(filtered, r)
			}
		}
		if len(filtered) > 0 {
			results = filtered
		}
	}
	if q.MaxResults > 0 && len(results) > q.MaxResults {
		results = results[:q.MaxResults]
	}
	return results, nil
}

func (h *monitorHandler) Execute(ctx context.Context, req pluginsdk.ExecuteRequest) error {
	switch req.ActionID {
	case "toggle-float":
		h.toggleBoolSetting("showFloat")
	case "toggle-taskbar":
		h.toggleBoolSetting("showTaskbar")
	case "toggle-clickthrough":
		h.toggleBoolSetting("clickThrough")
	case "cycle-style":
		h.cycleFloatStyle()
	case "open-taskmgr":
		return exec.Command("taskmgr.exe").Start()
	case "install-driver":
		h.startInstallPawnIO()
	case "uninstall-driver":
		h.startUninstallPawnIO()
	default:
		return fmt.Errorf("unknown action %q", req.ActionID)
	}
	return nil
}

func (h *monitorHandler) ExecuteCommand(ctx context.Context, req pluginsdk.ExecuteCommandRequest) error {
	switch req.CommandID {
	case "toggle-float":
		h.toggleBoolSetting("showFloat")
	case "toggle-taskbar":
		h.toggleBoolSetting("showTaskbar")
	case "toggle-clickthrough":
		next := h.toggleBoolSetting("clickThrough")
		if host := h.getHost(); host != nil && host.Supports("ui.notify", 1) {
			msg := "已关闭悬浮窗鼠标穿透"
			if next {
				msg = "已开启悬浮窗鼠标穿透（再次按快捷键或右键任务栏恢复）"
			}
			_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{Kind: "info", Title: msg, ReplaceID: "monitor-click"})
		}
	case "cycle-style":
		next := h.cycleFloatStyle()
		if host := h.getHost(); host != nil && host.Supports("ui.notify", 1) {
			_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{Kind: "info", Title: "悬浮窗已切换为：" + StyleLabel(next), ReplaceID: "monitor-style"})
		}
	case "open-dashboard":
		if host := h.getHost(); host != nil && host.Supports("view.open", 1) {
			return pluginsdk.OpenHostView(ctx, host, viewIDDashboard, nil, true)
		}
		return exec.Command("taskmgr.exe").Start()
	case "install-cpu-driver":
		h.startInstallPawnIO()
	default:
		return fmt.Errorf("unknown command %q", req.CommandID)
	}
	return nil
}

func formatSnapshotSummary(snap Snapshot, cfg Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CPU: %.1f%%", snap.CPU.UsagePercent)
	if snap.CPU.CurrentMHz > 0 {
		fmt.Fprintf(&b, " (%s)", FormatGHz(snap.CPU.CurrentMHz))
	}
	if snap.Temp.HasCPUTemp {
		fmt.Fprintf(&b, " %.0f°C", snap.Temp.CPUTempC)
	}
	fmt.Fprintf(&b, "\n内存: %.1f%% (%s / %s)", snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
	if snap.GPU.Available {
		g := snap.GPU.Primary
		fmt.Fprintf(&b, "\nGPU (%s): %.0f%%", g.Name, g.UsagePercent)
		if g.VRAMTotal > 0 {
			fmt.Fprintf(&b, " · 显存 %s / %s", FormatBytes(g.VRAMUsed), FormatBytes(g.VRAMTotal))
		}
		if g.HasTemp {
			fmt.Fprintf(&b, " · %.0f°C", g.TempC)
		}
		if g.HasPower && g.PowerW > 0 {
			fmt.Fprintf(&b, " · %.1fW", g.PowerW)
		}
	}
	fmt.Fprintf(&b, "\n网络: ↓ %s  ↑ %s（今日 ↓%s ↑%s）",
		FormatRate(snap.Net.DownBps, cfg.NetUnit),
		FormatRate(snap.Net.UpBps, cfg.NetUnit),
		FormatBytes(snap.Net.TodayDownBytes),
		FormatBytes(snap.Net.TodayUpBytes),
	)
	fmt.Fprintf(&b, "\n磁盘: 读 %s  写 %s（活动 %.0f%%）",
		FormatRate(snap.Disk.ReadBps, NetUnitAuto),
		FormatRate(snap.Disk.WriteBps, NetUnitAuto),
		snap.Disk.ActivePct,
	)
	if snap.Power.HasBattery {
		fmt.Fprintf(&b, "\n电池: %d%%", snap.Power.Percent)
	}
	return b.String()
}
