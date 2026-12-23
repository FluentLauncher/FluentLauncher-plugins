//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type monitorHandler struct {
	mu           sync.Mutex
	host         pluginsdk.Host
	cfg          Config
	lang         langCode
	collector    *Collector
	desktop      *desktopUI
	views        *viewManager
	lastAlerts   map[string]time.Time
	driverBusy   atomic.Bool

	saveMu       sync.Mutex
	pendingSaves map[string]any
	saveTimer    *time.Timer
	saveRunning  bool
	saveDone     chan struct{}
	selfEchoes   int
	lastSelfSave time.Time
}

func newMonitorHandler() *monitorHandler {
	h := &monitorHandler{
		cfg:        DefaultConfig(),
		lang:       defaultSystemLang(),
		collector:  NewCollector(""),
		lastAlerts: make(map[string]time.Time),
	}
	h.views = newViewManager(h)
	h.desktop = newDesktopUI(h.collector, desktopCallbacks{
		onSettingToggle: h.persistSetting,
		onSettingsBatch: h.persistSettingsBatch,
		onOpenView:      h.openViewFromDesktop,
		onOpenTaskMgr: func() {
			if err := openTaskManager(); err != nil {
				h.notifyHost("error", getStrings(h.getLang()).MenuTaskMgr, err.Error(), "monitor-taskmgr")
			}
		},
		onSampleTick: h.onSampleTick,
	})
	return h
}

func openTaskManager() error {
	cmd := exec.Command("taskmgr.exe")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (h *monitorHandler) openViewFromDesktop(hwnd uintptr, viewID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	host := h.getHost()
	str := getStrings(h.getLang())
	if host != nil && host.Supports("view.open", 1) {
		err := pluginsdk.OpenDesktopView(ctx, host, viewID, hwnd)
		if err == nil {
			return
		}
		log.Printf("open monitor %s from desktop: %v", viewID, err)
	}
	title := str.MenuDashboard
	if viewID == viewIDSettings {
		title = str.MenuSettings
	}
	h.notifyHost("error", title, str.MenuViewFailed, "monitor-view-"+viewID)
}

func (h *monitorHandler) Close() {
	h.flushPendingSaves()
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

func (h *monitorHandler) getLang() langCode {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lang
}

func (h *monitorHandler) SetHost(host pluginsdk.Host) {
	if host == nil {
		return
	}
	hostCfg := host.Configuration()
	lang := parseLocale(hostCfg.Locale)
	h.mu.Lock()
	h.host = host
	h.lang = lang
	h.mu.Unlock()

	h.desktop.SetLang(lang)
	h.collector.SetDataDir(hostCfg.DataDir)
	h.desktop.SetDataDir(hostCfg.DataDir)
	go h.reloadSettings()
}

// LocaleChanged implements pluginsdk.LocaleHandler to refresh widgets and open views immediately.
func (h *monitorHandler) LocaleChanged(_ context.Context, locale string) error {
	lang := parseLocale(locale)
	h.mu.Lock()
	h.lang = lang
	h.mu.Unlock()
	if h.desktop != nil {
		h.desktop.SetLang(lang)
	}
	if h.views != nil {
		h.views.pushAll()
	}
	return nil
}

func (h *monitorHandler) SettingsChanged(ctx context.Context) error {
	if h.consumeSelfSettingsEcho() {
		return nil
	}
	go h.reloadSettings()
	return nil
}

func (h *monitorHandler) consumeSelfSettingsEcho() bool {
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	if h.selfEchoes > 0 && time.Since(h.lastSelfSave) > 3*time.Second {
		h.selfEchoes = 0
	}
	if len(h.pendingSaves) > 0 || h.saveRunning {
		if h.selfEchoes > 0 {
			h.selfEchoes--
		}
		return true
	}
	if h.selfEchoes > 0 {
		h.selfEchoes--
		return true
	}
	return false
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
	// If newer local edits queued while settings.get was in flight, do not clobber them.
	h.saveMu.Lock()
	hasLocalEdits := len(h.pendingSaves) > 0 || h.saveRunning
	h.saveMu.Unlock()
	if hasLocalEdits {
		return
	}
	cfg := ParseConfig(res.Values)
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
}

func (h *monitorHandler) applyLocalSettingValueLocked(key string, value any) {
	switch key {
	case "showFloat":
		if b, ok := value.(bool); ok {
			h.cfg.ShowFloat = b
		}
	case "showTaskbar":
		if b, ok := value.(bool); ok {
			h.cfg.ShowTaskbar = b
		}
	case "taskbarHoverFlyout":
		if b, ok := value.(bool); ok {
			h.cfg.TaskbarHoverFlyout = b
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
}

func (h *monitorHandler) persistSetting(key string, value any) {
	h.persistSettingsBatch(map[string]any{key: value})
}

func (h *monitorHandler) persistSettingsBatch(updates map[string]any) {
	if len(updates) == 0 {
		return
	}
	h.mu.Lock()
	for k, v := range updates {
		h.applyLocalSettingValueLocked(k, v)
	}
	h.mu.Unlock()
	h.enqueueSettingsSave(updates, 0)
}

func (h *monitorHandler) applyConfigUpdates(cfg Config, updates map[string]any) {
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
	if len(updates) > 0 {
		h.enqueueSettingsSave(updates, 120*time.Millisecond)
	}
}

// enqueueSettingsSave coalesces rapid setting edits (such as dragging a slider)
// into serialized host.settings.set calls and suppresses self-triggered
// settingsChanged echoes so stale disk snapshots never overwrite live edits.
func (h *monitorHandler) enqueueSettingsSave(updates map[string]any, delay time.Duration) {
	if len(updates) == 0 {
		return
	}
	host := h.getHost()
	if host == nil || !host.Supports("settings.set", 1) {
		return
	}
	h.saveMu.Lock()
	if h.pendingSaves == nil {
		h.pendingSaves = make(map[string]any, len(updates))
	}
	for k, v := range updates {
		h.pendingSaves[k] = v
	}
	if h.saveRunning {
		h.saveMu.Unlock()
		return
	}
	if delay <= 0 {
		if h.saveTimer != nil {
			h.saveTimer.Stop()
			h.saveTimer = nil
		}
		h.startSaveWorkerLocked()
		h.saveMu.Unlock()
		return
	}
	if h.saveTimer != nil {
		h.saveTimer.Reset(delay)
	} else {
		h.saveTimer = time.AfterFunc(delay, func() {
			h.saveMu.Lock()
			h.saveTimer = nil
			if !h.saveRunning && len(h.pendingSaves) > 0 {
				h.startSaveWorkerLocked()
			}
			h.saveMu.Unlock()
		})
	}
	h.saveMu.Unlock()
}

func (h *monitorHandler) startSaveWorkerLocked() {
	h.saveRunning = true
	done := make(chan struct{})
	h.saveDone = done
	go func() {
		defer func() {
			h.saveMu.Lock()
			h.saveRunning = false
			close(done)
			h.saveMu.Unlock()
		}()
		for {
			h.saveMu.Lock()
			if len(h.pendingSaves) == 0 {
				h.saveMu.Unlock()
				return
			}
			batch := h.pendingSaves
			h.pendingSaves = nil
			h.saveMu.Unlock()

			host := h.getHost()
			if host == nil || !host.Supports("settings.set", 1) {
				return
			}
			for k, val := range batch {
				h.saveMu.Lock()
				h.selfEchoes++
				h.lastSelfSave = time.Now()
				h.saveMu.Unlock()

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				err := host.Call(ctx, "settings.set", map[string]any{"key": k, "value": val}, nil)
				cancel()
				if err != nil {
					h.saveMu.Lock()
					if h.selfEchoes > 0 {
						h.selfEchoes--
					}
					h.saveMu.Unlock()
				}
			}
		}
	}()
}

func (h *monitorHandler) flushPendingSaves() {
	h.saveMu.Lock()
	if h.saveTimer != nil {
		h.saveTimer.Stop()
		h.saveTimer = nil
	}
	if !h.saveRunning && len(h.pendingSaves) > 0 {
		h.startSaveWorkerLocked()
	}
	done := h.saveDone
	running := h.saveRunning
	h.saveMu.Unlock()
	if running && done != nil {
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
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
	case "taskbarHoverFlyout":
		next = !cfg.TaskbarHoverFlyout
		cfg.TaskbarHoverFlyout = next
	default:
		return false
	}
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
	h.enqueueSettingsSave(map[string]any{key: next}, 0)
	return next
}

func (h *monitorHandler) cycleFloatStyle() string {
	cfg := h.getConfig()
	next := NextStyle(cfg.FloatStyle)
	cfg.FloatStyle = next
	updates := map[string]any{"floatStyle": next}
	if !cfg.ShowFloat {
		cfg.ShowFloat = true
		updates["showFloat"] = true
	}
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)
	h.enqueueSettingsSave(updates, 0)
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
	str := getStrings(h.getLang())
	if !h.driverBusy.CompareAndSwap(false, true) {
		h.notifyHost("info", str.DriverBusyTitle, "", "monitor-driver")
		return
	}
	go func() {
		defer h.driverBusy.Store(false)
		err := launchElevatedSelf("--install-pawnio")
		str := getStrings(h.getLang())
		if err != nil {
			if err == errUACCancelled {
				h.notifyHost("info", str.DriverCancelTitle, "", "monitor-driver")
				return
			}
			h.notifyHost("error", str.DriverFailTitle, err.Error(), "monitor-driver")
			return
		}
		h.collector.ResetPawnIO()
		time.Sleep(1200 * time.Millisecond)
		cfg := h.getConfig()
		snap, _ := h.collector.Sample(cfg, h.views.hasSessions())
		h.views.pushUpdates(snap)
		h.desktop.ApplyConfig(cfg)
		msg := str.DriverReadyMsg
		if snap.Temp.HasCPUTemp {
			msg = fmt.Sprintf("CPU %.0f°C (PawnIO)", snap.Temp.CPUTempC)
		}
		h.notifyHost("success", str.DriverReadyTitle, msg, "monitor-driver")
	}()
}

func (h *monitorHandler) startUninstallPawnIO() {
	str := getStrings(h.getLang())
	if !h.driverBusy.CompareAndSwap(false, true) {
		h.notifyHost("info", str.DriverBusyTitle, "", "monitor-driver")
		return
	}
	go func() {
		defer h.driverBusy.Store(false)
		err := launchElevatedSelf("--uninstall-pawnio")
		str := getStrings(h.getLang())
		if err != nil {
			if err == errUACCancelled {
				h.notifyHost("info", str.DriverCancelUninst, "", "monitor-driver")
				return
			}
			h.notifyHost("error", str.DriverUninstallFail, err.Error(), "monitor-driver")
			return
		}
		h.collector.ResetPawnIO()
		cfg := h.getConfig()
		snap, _ := h.collector.Sample(cfg, h.views.hasSessions())
		h.views.pushUpdates(snap)
		h.desktop.ApplyConfig(cfg)
		h.notifyHost("success", str.DriverUninstallDone, "", "monitor-driver")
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
		h.notifyHost("info", title, msg, "monitor-alert-"+kind)
	}

	str := getStrings(h.getLang())
	if snap.CPU.UsagePercent >= cfg.CPUAlertThreshold {
		fire("cpu", fmt.Sprintf("%s %.0f%%", str.CPU, snap.CPU.UsagePercent), "")
	} else if snap.Mem.UsagePercent >= cfg.MemAlertThreshold {
		fire("mem", fmt.Sprintf("%s %.0f%%", str.Mem, snap.Mem.UsagePercent),
			fmt.Sprintf("%s / %s", FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes)))
	} else if snap.Temp.HasGPUTemp && snap.Temp.GPUTempC >= cfg.TempAlertThreshold {
		fire("temp", fmt.Sprintf("GPU %.0f°C", snap.Temp.GPUTempC), snap.GPU.Primary.Name)
	} else if snap.Temp.HasCPUTemp && snap.Temp.CPUTempC >= cfg.TempAlertThreshold {
		fire("temp", fmt.Sprintf("CPU %.0f°C", snap.Temp.CPUTempC), snap.Temp.CPUTempSource)
	}
}

func (h *monitorHandler) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := h.getConfig()
	lang := h.getLang()
	str := getStrings(lang)
	snap, _, _, _ := h.collector.Latest(cfg, false)
	summary := formatSnapshotSummary(snap, cfg, str)

	openViewVal, _ := json.Marshal(pluginsdk.OpenViewAction{ViewID: viewIDDashboard, Detached: true})
	openProcVal, _ := json.Marshal(pluginsdk.OpenViewAction{ViewID: viewIDDashboard, Params: map[string]string{"tab": tabProcesses}, Detached: true})

	floatActionTitle := str.BtnShowFloat
	if cfg.ShowFloat {
		floatActionTitle = str.BtnHideFloat
	}
	taskbarActionTitle := str.BtnShowTaskbar
	if cfg.ShowTaskbar {
		taskbarActionTitle = str.BtnHideTaskbar
	}

	overviewSub := fmt.Sprintf("CPU %.0f%% · %s %.0f%% (%s/%s)",
		snap.CPU.UsagePercent, str.Mem, snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
	if snap.GPU.Available {
		overviewSub += fmt.Sprintf(" · GPU %.0f%%", snap.GPU.Primary.UsagePercent)
		if snap.GPU.Primary.HasTemp {
			overviewSub += fmt.Sprintf(" %.0f°C", snap.GPU.Primary.TempC)
		}
	}
	overviewSub += fmt.Sprintf(" · ↓%s ↑%s", FormatRate(snap.Net.DownBps, cfg.NetUnit), FormatRate(snap.Net.UpBps, cfg.NetUnit))

	results := []pluginsdk.Result{
		{
			ID:          "dashboard",
			Title:       str.SearchOverviewTitle,
			Subtitle:    overviewSub,
			PreviewText: summary,
			Actions: []pluginsdk.Action{
				{ID: "open-view", Title: str.SearchOpenDash, Kind: pluginsdk.KindOpenView, Value: string(openViewVal)},
				{ID: "toggle-float", Title: floatActionTitle, Kind: pluginsdk.KindInvoke},
				{ID: "toggle-taskbar", Title: taskbarActionTitle, Kind: pluginsdk.KindInvoke},
				{ID: "copy", Title: str.SearchCopySummary, Kind: pluginsdk.KindCopyText, Value: summary},
			},
		},
		{
			ID:       "toggle-float",
			Title:    floatActionTitle,
			Subtitle: fmt.Sprintf("%s · %s: %v · %s: %v", StyleLabelLang(cfg.FloatStyle, lang), str.LockedBadge, cfg.LockPosition, str.ClickThroughBadge, cfg.ClickThrough),
			Actions: []pluginsdk.Action{
				{ID: "toggle-float", Title: floatActionTitle, Kind: pluginsdk.KindInvoke},
				{ID: "cycle-style", Title: str.SearchCycleStyle, Kind: pluginsdk.KindInvoke},
				{ID: "toggle-clickthrough", Title: str.SearchClickThrough, Kind: pluginsdk.KindInvoke},
			},
		},
		{
			ID:       "toggle-taskbar",
			Title:    taskbarActionTitle,
			Subtitle: str.SearchTaskbarSub,
			Actions: []pluginsdk.Action{
				{ID: "toggle-taskbar", Title: taskbarActionTitle, Kind: pluginsdk.KindInvoke},
			},
		},
		{
			ID:       "processes",
			Title:    str.SearchProcsTitle,
			Subtitle: fmt.Sprintf("%d Processes · %d Threads", snap.CPU.ProcessCount, snap.CPU.ThreadCount),
			Actions: []pluginsdk.Action{
				{ID: "open-procs", Title: str.SearchOpenProcs, Kind: pluginsdk.KindOpenView, Value: string(openProcVal)},
				{ID: "open-taskmgr", Title: str.SearchOpenTaskMgr, Kind: pluginsdk.KindInvoke},
			},
		},
	}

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
		return openTaskManager()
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
	lang := h.getLang()
	str := getStrings(lang)
	switch req.CommandID {
	case "toggle-float":
		h.toggleBoolSetting("showFloat")
	case "toggle-taskbar":
		h.toggleBoolSetting("showTaskbar")
	case "toggle-clickthrough":
		next := h.toggleBoolSetting("clickThrough")
		msg := str.ClickThroughOff
		if next {
			msg = str.ClickThroughOn
		}
		h.notifyHost("info", msg, "", "monitor-click")
	case "cycle-style":
		next := h.cycleFloatStyle()
		h.notifyHost("info", str.StyleSwitched+StyleLabelLang(next, lang), "", "monitor-style")
	case "open-dashboard":
		if host := h.getHost(); host != nil && host.Supports("view.open", 1) {
			return pluginsdk.OpenHostView(ctx, host, viewIDDashboard, nil, true)
		}
		return errors.New(str.MenuViewFailed)
	default:
		return fmt.Errorf("unknown command %q", req.CommandID)
	}
	return nil
}

func formatSnapshotSummary(snap Snapshot, cfg Config, str uiStrings) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CPU: %.1f%%", snap.CPU.UsagePercent)
	if snap.CPU.CurrentMHz > 0 {
		fmt.Fprintf(&b, " (%s)", FormatGHz(snap.CPU.CurrentMHz))
	}
	if snap.Temp.HasCPUTemp {
		fmt.Fprintf(&b, " %.0f°C", snap.Temp.CPUTempC)
	}
	if snap.Temp.HasCPUPower && snap.Temp.CPUPowerW >= 1 {
		fmt.Fprintf(&b, " %.1fW", snap.Temp.CPUPowerW)
	}
	fmt.Fprintf(&b, "\n%s: %.1f%% (%s / %s)", str.Mem, snap.Mem.UsagePercent, FormatBytes(snap.Mem.UsedBytes), FormatBytes(snap.Mem.TotalBytes))
	if snap.GPU.Available {
		g := snap.GPU.Primary
		fmt.Fprintf(&b, "\nGPU (%s): %.0f%%", g.Name, g.UsagePercent)
		if g.VRAMTotal > 0 {
			fmt.Fprintf(&b, " · VRAM %s / %s", FormatBytes(g.VRAMUsed), FormatBytes(g.VRAMTotal))
		}
		if g.HasTemp {
			fmt.Fprintf(&b, " · %.0f°C", g.TempC)
		}
		if g.HasPower && g.PowerW > 0 {
			fmt.Fprintf(&b, " · %.1fW", g.PowerW)
		}
	}
	fmt.Fprintf(&b, "\n%s: ↓ %s  ↑ %s (%s ↓%s ↑%s)",
		str.Net,
		FormatRate(snap.Net.DownBps, cfg.NetUnit),
		FormatRate(snap.Net.UpBps, cfg.NetUnit),
		str.Today,
		FormatBytes(snap.Net.TodayDownBytes),
		FormatBytes(snap.Net.TodayUpBytes),
	)
	fmt.Fprintf(&b, "\n%s: %s %s  %s %s (%.0f%%)",
		str.Disk,
		str.ReadShort, FormatRate(snap.Disk.ReadBps, NetUnitAuto),
		str.WriteShort, FormatRate(snap.Disk.WriteBps, NetUnitAuto),
		snap.Disk.ActivePct,
	)
	if snap.Power.HasBattery {
		fmt.Fprintf(&b, "\n%s: %s", str.Battery, batteryStatusLabel(snap.Power, str))
	}
	return b.String()
}
