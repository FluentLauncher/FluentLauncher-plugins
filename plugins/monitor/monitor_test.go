package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestParseConfigDefaultsAndBounds(t *testing.T) {
	cfg := ParseConfig(map[string]any{
		"showFloat":          false,
		"showTaskbar":        true,
		"floatStyle":         "graph",
		"refreshMs":          "500",
		"opacity":            0.05, // clamped to 0.15
		"taskbarOffsetX":     9999.0,
		"netUnit":            "mbps",
		"cpuAlertThreshold":  120.0,
		"tempAlertThreshold": 40.0,
	})
	if cfg.ShowFloat {
		t.Fatal("expected showFloat=false")
	}
	if !cfg.ShowTaskbar {
		t.Fatal("expected showTaskbar=true")
	}
	if cfg.FloatStyle != StyleGraph {
		t.Fatalf("got style %q", cfg.FloatStyle)
	}
	if cfg.RefreshMs != 500 {
		t.Fatalf("got refreshMs %d", cfg.RefreshMs)
	}
	if cfg.Opacity != 0.15 {
		t.Fatalf("expected clamped opacity 0.15, got %v", cfg.Opacity)
	}
	if cfg.TaskbarOffsetX != 800 {
		t.Fatalf("expected clamped offset 800, got %d", cfg.TaskbarOffsetX)
	}
	if cfg.NetUnit != NetUnitMbps {
		t.Fatalf("got netUnit %q", cfg.NetUnit)
	}
	if cfg.CPUAlertThreshold != 100 || cfg.TempAlertThreshold != 50 {
		t.Fatalf("unexpected thresholds: cpu=%v temp=%v", cfg.CPUAlertThreshold, cfg.TempAlertThreshold)
	}
}

func TestNextStyleCycle(t *testing.T) {
	s := StyleCard
	s = NextStyle(s)
	if s != StyleCompact {
		t.Fatalf("expected compact, got %s", s)
	}
	s = NextStyle(s)
	if s != StyleGraph {
		t.Fatalf("expected graph, got %s", s)
	}
	s = NextStyle(s)
	if s != StyleCard {
		t.Fatalf("expected card, got %s", s)
	}
}

func TestRingHistoryOrderAndWrap(t *testing.T) {
	r := NewRingHistory(3)
	r.Push(10)
	r.Push(20)
	r.Push(30)
	r.Push(40)
	got := r.Slice()
	if len(got) != 3 || got[0] != 20 || got[1] != 30 || got[2] != 40 {
		t.Fatalf("unexpected ring slice: %v", got)
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := FormatRate(2.5*1024*1024, NetUnitAuto); got != "2.5 MB/s" {
		t.Fatalf("FormatRate auto = %q", got)
	}
	if got := FormatRate(1_250_000, NetUnitMbps); got != "10.0 Mbps" {
		t.Fatalf("FormatRate mbps = %q", got)
	}
	if got := FormatRateCompact(1536*1024, NetUnitAuto); got != "1.5M" {
		t.Fatalf("FormatRateCompact = %q", got)
	}
	if got := FormatBytes(3 * 1024 * 1024 * 1024); got != "3.0 GB" {
		t.Fatalf("FormatBytes = %q", got)
	}
	if got := FormatUptime(26*time.Hour + 15*time.Minute); got != "1天 2小时 15分" {
		t.Fatalf("FormatUptime = %q", got)
	}
}

func TestTrafficStorePersistenceAndDayRollover(t *testing.T) {
	dir := t.TempDir()
	day1 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.Local)
	ts := NewTrafficStore(dir, day1)
	td, tu, sd, su := ts.Add(1000, 500, day1)
	if td != 1000 || tu != 500 || sd != 1000 || su != 500 {
		t.Fatalf("unexpected day1 totals: %d %d %d %d", td, tu, sd, su)
	}
	ts.Flush()

	// Reload on same day preserves today's cumulative bytes.
	ts2 := NewTrafficStore(dir, day1.Add(time.Minute))
	td, tu, _, _ = ts2.Add(200, 100, day1.Add(time.Minute))
	if td != 1200 || tu != 600 {
		t.Fatalf("expected persisted 1200/600, got %d/%d", td, tu)
	}

	// Next day resets daily counters cleanly.
	day2 := day1.Add(24 * time.Hour)
	td, tu, _, _ = ts2.Add(300, 50, day2)
	ts2.Flush()
	if td != 300 || tu != 50 {
		t.Fatalf("expected day rollover 300/50, got %d/%d", td, tu)
	}
}

func TestBGRACanvasPremultipliedInvariants(t *testing.T) {
	w, h := 120, 60
	pix := make([]byte, w*h*4)
	cv := newBGRACanvas(w, h, pix)
	end := uint32(0x102030)
	cv.fillRoundedPlate(0, 0, w, h, 10, 0x203040, &end, 180, 0x8090A0, 200)
	cv.drawProgressBar(10, 12, 100, 6, 65, 0x333333, 80, 0x4CC2FF)
	cv.drawSparkline(10, 24, 100, 28, []float64{10, 40, 25, 80, 60, 90}, 100, 0x2DD4BF, 1.5)

	nonZero := 0
	for i := 0; i < len(pix); i += 4 {
		b, g, r, a := pix[i], pix[i+1], pix[i+2], pix[i+3]
		if a > 0 {
			nonZero++
		}
		if b > a || g > a || r > a {
			t.Fatalf("invalid premultiplied pixel at %d: BGRA=(%d,%d,%d,%d)", i/4, b, g, r, a)
		}
	}
	if nonZero < w*h/2 {
		t.Fatalf("expected filled canvas pixels, got %d", nonZero)
	}
}

func TestPluginManifestValidJSON(t *testing.T) {
	data, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID                string   `json:"id"`
		ProtocolVersion   int      `json:"protocolVersion"`
		Executable        string   `json:"executable"`
		BackgroundStartup bool     `json:"backgroundStartup"`
		Keywords          []string `json:"keywords"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "official.monitor" || m.ProtocolVersion != 1 || m.Executable != "monitor.exe" || !m.BackgroundStartup {
		t.Fatalf("unexpected manifest metadata: %+v", m)
	}
	if len(m.Keywords) == 0 {
		t.Fatal("manifest keywords must not be empty")
	}
}
