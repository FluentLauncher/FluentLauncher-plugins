//go:build windows

package main

import (
	"context"
	"image"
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

