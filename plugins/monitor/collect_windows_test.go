//go:build windows

package main

import (
	"context"
	"encoding/json"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func TestMibIfRow2LayoutSize(t *testing.T) {
	if got := unsafe.Sizeof(mibIfRow2{}); got != 1352 {
		t.Fatalf("MIB_IF_ROW2 size mismatch on amd64: got %d, want 1352", got)
	}
}

func TestParseGPUEngineInstance(t *testing.T) {
	luid, eng := parseGPUEngineInstance("pid_4212_luid_0x00000000_0x00010ab2_phys_0_eng_0_engtype_3d")
	if luid != "0x00000000_0x00010ab2" || eng != "3d" {
		t.Fatalf("got luid=%q eng=%q", luid, eng)
	}
}

func TestCollectorRealWindowsSmoke(t *testing.T) {
	c := NewCollector(t.TempDir())
	defer c.Close()

	cfg := DefaultConfig()
	// First tick warms up delta counters; second tick yields live rates.
	c.Sample(cfg, true)
	time.Sleep(150 * time.Millisecond)
	snap, hist := c.Sample(cfg, true)

	if snap.CPU.LogicalCores <= 0 {
		t.Fatalf("expected positive logical cores, got %d", snap.CPU.LogicalCores)
	}
	if snap.Mem.TotalBytes == 0 || snap.Mem.UsagePercent <= 0 || snap.Mem.UsagePercent > 100 {
		t.Fatalf("unexpected memory sample: %+v", snap.Mem)
	}
	if snap.Uptime <= 0 {
		t.Fatalf("expected positive uptime, got %v", snap.Uptime)
	}
	if len(snap.Disk.Drives) == 0 {
		t.Fatal("expected at least one fixed drive")
	}
	if len(hist.CPU.Slice()) != 2 {
		t.Fatalf("expected 2 history samples, got %d", len(hist.CPU.Slice()))
	}
}

func TestHandlerQueryAndViews(t *testing.T) {
	h := newMonitorHandler()
	defer h.Close()

	// Turn off visible GUI windows during unit test to avoid leaving desktop overlays during test runs.
	cfg := DefaultConfig()
	cfg.ShowFloat = false
	cfg.ShowTaskbar = false
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)

	results, err := h.Query(context.Background(), pluginsdk.Query{Text: "", Keyword: "mon", MaxResults: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) < 3 {
		t.Fatalf("expected >= 3 results, got %d", len(results))
	}

	vm, err := h.OpenView(context.Background(), pluginsdk.ViewOpenRequest{SessionID: "s1", ViewID: viewIDDashboard})
	if err != nil {
		t.Fatal(err)
	}
	if vm.ViewID != viewIDDashboard || len(vm.Tabs) != 4 || len(vm.Blocks) == 0 {
		t.Fatalf("unexpected view model: %+v", vm)
	}
	active, err := h.HasActivity(context.Background())
	if err != nil || !active {
		t.Fatalf("expected active=true while view is open, got %v err=%v", active, err)
	}

	evRes, err := h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s1", ViewID: viewIDDashboard, Type: pluginsdk.ViewEventTab, TargetID: tabSensors,
	})
	if err != nil || evRes.View == nil || evRes.View.ActiveTab != tabSensors {
		t.Fatalf("tab switch failed: %+v err=%v", evRes, err)
	}

	if err := h.CloseView(context.Background(), pluginsdk.ViewCloseRequest{SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedPawnIOAssetsAndShmCodec(t *testing.T) {
	if err := verifyEmbeddedPawnIOSetup(); err != nil {
		t.Fatalf("embedded PawnIO_setup.exe verification failed: %v", err)
	}
	if len(embeddedIntelMSR) < 1000 || len(embeddedAMDFamily17) < 1000 {
		t.Fatalf("unexpected embedded module sizes: intel=%d amd=%d", len(embeddedIntelMSR), len(embeddedAMDFamily17))
	}

	buf := make([]byte, sensorShmSize)
	now := time.Now()
	encodeSensorShm(buf, now, 62.5, true, 48.2, true, cpuVendorIntel)
	got := decodeSensorShm(buf, now.Add(500*time.Millisecond))
	if !got.Fresh || !got.HasTemp || got.CPUTempC != 62.5 || !got.HasPower || got.CPUPowerW != 48.2 || got.IsAMD {
		t.Fatalf("unexpected decoded shm: %+v", got)
	}
	stale := decodeSensorShm(buf, now.Add(15*time.Second))
	if stale.Fresh {
		t.Fatal("expected stale shm sample to be rejected")
	}
}

func TestProgressAndBatteryTrafficLightColors(t *testing.T) {
	th := defaultPluginTheme()
	if got := batteryColor(80, th); got != colorGoodGreen {
		t.Fatalf("battery 80%% = %#x, want green", got)
	}
	if got := batteryColor(35, th); got != colorWarnAmber {
		t.Fatalf("battery 35%% = %#x, want amber", got)
	}
	if got := batteryColor(15, th); got != th.Danger {
		t.Fatalf("battery 15%% = %#x, want danger", got)
	}
	if got := loadColor(40, 65, 90, th, colorGoodGreen); got != colorGoodGreen {
		t.Fatalf("load 40%% = %#x, want base", got)
	}
	if got := loadColor(70, 65, 90, th, colorGoodGreen); got != colorWarnAmber {
		t.Fatalf("load 70%% = %#x, want amber", got)
	}
	if got := loadColor(92, 65, 90, th, colorGoodGreen); got != th.Danger {
		t.Fatalf("load 92%% = %#x, want danger", got)
	}
}

func TestTaskbarCustomColumnsGapAndColors(t *testing.T) {
	tb := taskbarLayout{barRect: image.Rect(0, 1032, 1920, 1080), scale: 1.0, dark: true, valid: true}
	snap := Snapshot{
		CPU: CPUMetrics{UsagePercent: 22},
		Mem: MemMetrics{UsagePercent: 48},
		Net: NetMetrics{DownBps: 1500_000, UpBps: 250_000},
	}

	// Net-only mode renders exactly 1 column with custom colors & down-top order.
	cfg := DefaultConfig()
	cfg.TaskbarShowCPU = false
	cfg.TaskbarShowMem = false
	cfg.TaskbarShowGPU = false
	cfg.TaskbarShowNet = true
	cfg.TaskbarNetOrder = NetOrderDownTop
	cfg.ColorNetDown = "#00FF88"
	cfg.ColorNetUp = "#FF00AA"
	cols := buildTaskbarColumns(cfg, tb, snap)
	if len(cols) != 1 {
		t.Fatalf("expected 1 net-only column, got %d", len(cols))
	}
	if cols[0].topColor != 0x00FF88 || cols[0].botColor != 0xFF00AA {
		t.Fatalf("custom net colors mismatch: top=%#x bot=%#x", cols[0].topColor, cols[0].botColor)
	}

	// Item gap setting directly adjusts total taskbar widget width.
	cfg2 := DefaultConfig()
	cfg2.TaskbarItemGap = 4
	wSmall, _ := measureTaskbarSize(cfg2, tb, snap)
	cfg2.TaskbarItemGap = 24
	wLarge, _ := measureTaskbarSize(cfg2, tb, snap)
	if wLarge-wSmall != 20 {
		t.Fatalf("expected width delta 20 for gap +20, got %d (%d -> %d)", wLarge-wSmall, wSmall, wLarge)
	}

	// GPU and Temperature toggles must render independent columns so CPU temp is never hidden when GPU is enabled.
	snapBoth := snap
	snapBoth.GPU = GPUMetrics{
		Available: true,
		Primary:   GPUAdapter{UsagePercent: 47, VRAMUsed: 3600 * 1024 * 1024, VRAMTotal: 8192 * 1024 * 1024},
	}
	snapBoth.Temp = TempMetrics{HasCPUTemp: true, CPUTempC: 65, HasGPUTemp: true, GPUTempC: 50}

	cfgGPUAndTemp := DefaultConfig()
	cfgGPUAndTemp.TaskbarShowCPU = false
	cfgGPUAndTemp.TaskbarShowMem = false
	cfgGPUAndTemp.TaskbarShowGPU = true
	cfgGPUAndTemp.TaskbarShowTemp = true
	cfgGPUAndTemp.TaskbarShowNet = true
	colsBoth := buildTaskbarColumns(cfgGPUAndTemp, tb, snapBoth)
	if len(colsBoth) != 3 {
		t.Fatalf("expected 3 independent columns (GPU + Temp + Net), got %d: %+v", len(colsBoth), colsBoth)
	}
	if colsBoth[0].topText != "GPU 47%" {
		t.Fatalf("unexpected GPU column: %+v", colsBoth[0])
	}
	if colsBoth[1].topText != "C 65°C" || colsBoth[1].botText != "G 50°C" || colsBoth[1].singleRow {
		t.Fatalf("expected both CPU & GPU temps when GPU is enabled, got: %+v", colsBoth[1])
	}

	// GPU enabled with temperature disabled must not leak temperature text.
	cfgGPUOnly := cfgGPUAndTemp
	cfgGPUOnly.TaskbarShowTemp = false
	colsGPUOnly := buildTaskbarColumns(cfgGPUOnly, tb, snapBoth)
	if len(colsGPUOnly) != 2 || colsGPUOnly[0].topText != "GPU 47%" || colsGPUOnly[0].botText == "50°C" {
		t.Fatalf("unexpected GPU-only columns: %+v", colsGPUOnly)
	}
}

func TestParseLocaleAndHexColor(t *testing.T) {
	if parseLocale("en-US") != langEn || parseLocale("zh-Hant") != langZhHant || parseLocale("zh-Hans") != langZhHans {
		t.Fatal("unexpected parseLocale mapping")
	}
	if c, ok := ParseHexColor("#4CC2FF"); !ok || c != 0x4CC2FF {
		t.Fatalf("ParseHexColor #4CC2FF failed: %#x %v", c, ok)
	}
	if c, ok := ParseHexColor("f80"); !ok || c != 0xFF8800 {
		t.Fatalf("ParseHexColor shorthand failed: %#x %v", c, ok)
	}
}

func TestDynamicSettingsViewTabsConditionalAndEvents(t *testing.T) {
	h := newMonitorHandler()
	defer h.Close()

	// Start with widgets hidden during unit test; switch language to English to verify i18n.
	cfg := DefaultConfig()
	cfg.ShowFloat = false
	cfg.ShowTaskbar = false
	h.mu.Lock()
	h.cfg = cfg
	h.lang = langEn
	h.mu.Unlock()
	h.desktop.ApplyConfig(cfg)

	vm, err := h.OpenView(context.Background(), pluginsdk.ViewOpenRequest{SessionID: "sv1", ViewID: viewIDSettings})
	if err != nil {
		t.Fatal(err)
	}
	if vm.ViewID != viewIDSettings || len(vm.Tabs) != 4 || vm.Tabs[0].Title != "Floating" {
		t.Fatalf("unexpected settings view: id=%q tabs=%+v", vm.ViewID, vm.Tabs)
	}
	// Conditional visibility: when showFloat is false, only the master switch is rendered.
	if len(vm.Blocks) != 1 {
		t.Fatalf("expected 1 block when showFloat=false, got %d", len(vm.Blocks))
	}

	// Switch to Taskbar tab and enable taskbar -> reveals grid with chips & sliders.
	res, err := h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabTaskbar,
	})
	if err != nil || res.View == nil || len(res.View.Blocks) != 1 {
		t.Fatalf("expected collapsed taskbar tab before enabling, got %+v err=%v", res, err)
	}
	res, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "showTaskbar", Value: "true",
	})
	if err != nil || res.View == nil || len(res.View.Blocks) != 3 {
		t.Fatalf("expected expanded taskbar & flyout grids after enabling, got %+v err=%v", res, err)
	}
	if len(res.View.Blocks[2].Children) != 2 {
		t.Fatalf("expected flyout switch + items chips when taskbarHoverFlyout=true, got %d", len(res.View.Blocks[2].Children))
	}

	// Hide battery, disk, gpu, temp, and processes from hover flyout.
	_, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "flyoutItems", Value: `["cpu","mem","net"]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotFly := h.getConfig()
	if !gotFly.FlyoutShowCPU || !gotFly.FlyoutShowMem || !gotFly.FlyoutShowNet ||
		gotFly.FlyoutShowGPU || gotFly.FlyoutShowDisk || gotFly.FlyoutShowBattery || gotFly.FlyoutShowTemp || gotFly.FlyoutShowProcs {
		t.Fatalf("unexpected flyout item toggles: %+v", gotFly)
	}

	// Disabling hover flyout collapses its item chips.
	res, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "taskbarHoverFlyout", Value: "false",
	})
	if err != nil || res.View == nil || len(res.View.Blocks[2].Children) != 1 {
		t.Fatalf("expected collapsed flyout grid when taskbarHoverFlyout=false, got %+v err=%v", res, err)
	}

	// Change taskbar items via chips to net-only, and adjust gap slider to 18.
	_, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "taskbarItems", Value: `["net"]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "taskbarItemGap", Value: "18",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "colorNetDown", Value: "#00FFAA",
	})
	if err != nil {
		t.Fatal(err)
	}

	got := h.getConfig()
	if got.TaskbarShowCPU || got.TaskbarShowMem || !got.TaskbarShowNet || got.TaskbarItemGap != 18 || got.ColorNetDown != "#00FFAA" {
		t.Fatalf("unexpected updated config: %+v", got)
	}

	// Reset colors action clears custom color.
	_, err = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "reset-colors",
	})
	if err != nil {
		t.Fatal(err)
	}
	if h.getConfig().ColorNetDown != "" {
		t.Fatalf("expected cleared colorNetDown after reset-colors, got %q", h.getConfig().ColorNetDown)
	}

	// Clean up test widgets & close session.
	_, _ = h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "sv1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "showTaskbar", Value: "false",
	})
	_ = h.CloseView(context.Background(), pluginsdk.ViewCloseRequest{SessionID: "sv1"})
}

type fakeMonitorHost struct {
	mu          sync.Mutex
	values      map[string]any
	setCalls    atomic.Int32
	getCalls    atomic.Int32
	onSetNotify func()
}

func (f *fakeMonitorHost) Supports(service string, version int) bool {
	return service == "settings.get" || service == "settings.set"
}

func (f *fakeMonitorHost) Configuration() pluginsdk.HostConfiguration {
	return pluginsdk.HostConfiguration{APIVersion: 1, Locale: "zh-CN"}
}

func (f *fakeMonitorHost) Call(ctx context.Context, method string, params any, result any) error {
	switch method {
	case "settings.set":
		f.setCalls.Add(1)
		if m, ok := params.(map[string]any); ok {
			f.mu.Lock()
			if f.values == nil {
				f.values = map[string]any{}
			}
			if key, ok := m["key"].(string); ok {
				f.values[key] = m["value"]
			}
			f.mu.Unlock()
		}
		if f.onSetNotify != nil {
			go f.onSetNotify()
		}
	case "settings.get":
		f.getCalls.Add(1)
		f.mu.Lock()
		cp := make(map[string]any, len(f.values))
		for k, v := range f.values {
			cp[k] = v
		}
		f.mu.Unlock()
		if result != nil {
			raw, _ := json.Marshal(map[string]any{"values": cp})
			return json.Unmarshal(raw, result)
		}
	}
	return nil
}

func TestSettingsSaveCoalesceAndEchoSuppression(t *testing.T) {
	h := newMonitorHandler()
	defer h.Close()

	host := &fakeMonitorHost{
		values: map[string]any{
			"showFloat":      false,
			"showTaskbar":    false,
			"taskbarOffsetX": 0,
		},
	}
	host.onSetNotify = func() {
		_ = h.SettingsChanged(context.Background())
	}
	h.mu.Lock()
	h.host = host
	h.cfg.ShowFloat = false
	h.cfg.ShowTaskbar = false
	h.mu.Unlock()

	// Simulate rapid slider drag: 40 updates in quick succession.
	for i := 1; i <= 40; i++ {
		cfg := h.getConfig()
		cfg.TaskbarOffsetX = i * 4
		h.applyConfigUpdates(cfg, map[string]any{"taskbarOffsetX": cfg.TaskbarOffsetX})
	}
	h.flushPendingSaves()
	time.Sleep(50 * time.Millisecond)

	if got := h.getConfig().TaskbarOffsetX; got != 160 {
		t.Fatalf("expected final taskbarOffsetX=160, got %d", got)
	}
	if calls := host.setCalls.Load(); calls > 4 {
		t.Fatalf("expected coalesced settings.set calls <= 4, got %d", calls)
	}
	if gets := host.getCalls.Load(); gets != 0 {
		t.Fatalf("expected self settingsChanged echoes suppressed (0 settings.get), got %d", gets)
	}

	// External host edit (not initiated by plugin) must still trigger reloadSettings.
	host.mu.Lock()
	host.values["taskbarOffsetX"] = -120
	host.mu.Unlock()
	if err := h.SettingsChanged(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if h.getConfig().TaskbarOffsetX == -120 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := h.getConfig().TaskbarOffsetX; got != -120 {
		t.Fatalf("expected external SettingsChanged to reload taskbarOffsetX=-120, got %d", got)
	}
}

func TestHideTaskbarDestroysAndRecreatesWindow(t *testing.T) {
	h := newMonitorHandler()
	defer h.Close()

	done := make(chan struct{})
	var firstHwnd, secondHwnd uintptr
	var firstValidAfterHide bool
	h.desktop.post(func() {
		defer close(done)
		firstHwnd = h.desktop.createTaskbarWindow()
		h.desktop.hideTaskbar()
		firstValidAfterHide = isWindow(firstHwnd)
		if h.desktop.taskbarHwnd != 0 || h.desktop.attachedTrayHwnd != 0 || h.desktop.taskbarSurf != nil {
			t.Errorf("expected taskbar state cleared after hideTaskbar: hwnd=%#x tray=%#x surf=%v",
				h.desktop.taskbarHwnd, h.desktop.attachedTrayHwnd, h.desktop.taskbarSurf)
		}
		secondHwnd = h.desktop.createTaskbarWindow()
		h.desktop.hideTaskbar()
	})
	<-done

	if firstHwnd == 0 || secondHwnd == 0 {
		t.Fatalf("expected non-zero taskbar windows: first=%#x second=%#x", firstHwnd, secondHwnd)
	}
	if firstValidAfterHide {
		t.Fatalf("expected first taskbar HWND %#x destroyed on hideTaskbar", firstHwnd)
	}
}

func TestFlyoutLayoutConfigurableVisibility(t *testing.T) {
	str := getStrings(langZhHans)
	snap := Snapshot{
		GPU: GPUMetrics{
			Available: true,
			Primary:   GPUAdapter{Name: "RTX 3070", UsagePercent: 25},
		},
		Power: PowerMetrics{HasBattery: true, Percent: 85},
		Temp:  TempMetrics{HasCPUTemp: true, CPUTempC: 55, HasNVMeTemp: true, NVMeTempC: 42},
		TopCPU: []ProcessEntry{
			{Name: "a.exe", CPUPercent: 10},
			{Name: "b.exe", CPUPercent: 5},
			{Name: "c.exe", CPUPercent: 2},
		},
	}

	fullCfg := DefaultConfig()
	full := computeFlyoutLayout(fullCfg, snap, str)
	if full.barCount != 5 || !full.showNet || !full.showInfo || !full.showProcs || full.div1Dip < 0 || full.div2Dip < 0 {
		t.Fatalf("unexpected full flyout layout: %+v", full)
	}

	// Hide battery -> shrinks by exactly 30 DIP.
	noBatCfg := fullCfg
	noBatCfg.FlyoutShowBattery = false
	noBat := computeFlyoutLayout(noBatCfg, snap, str)
	if noBat.barCount != 4 || full.totalDip-noBat.totalDip != 30 {
		t.Fatalf("expected hiding battery to reduce height by 30 dip: full=%d noBat=%d bars=%d",
			full.totalDip, noBat.totalDip, noBat.barCount)
	}

	// Net-only flyout -> no bars, no info line, no procs, no dividers.
	netOnly := ParseConfig(map[string]any{
		"flyoutShowCPU":     false,
		"flyoutShowMem":     false,
		"flyoutShowGPU":     false,
		"flyoutShowDisk":    false,
		"flyoutShowBattery": false,
		"flyoutShowNet":     true,
		"flyoutShowTemp":    false,
		"flyoutShowProcs":   false,
	})
	netLy := computeFlyoutLayout(netOnly, snap, str)
	if netLy.barCount != 0 || !netLy.showNet || netLy.showInfo || netLy.showProcs || netLy.div1Dip >= 0 || netLy.div2Dip >= 0 {
		t.Fatalf("unexpected net-only flyout layout: %+v", netLy)
	}
	szFull := measureFlyoutSize(fullCfg, snap, 1.0, str)
	szNet := measureFlyoutSize(netOnly, snap, 1.0, str)
	if szNet.h >= szFull.h || szNet.h <= 40 {
		t.Fatalf("unexpected measured flyout heights: full=%d netOnly=%d", szFull.h, szNet.h)
	}
}

