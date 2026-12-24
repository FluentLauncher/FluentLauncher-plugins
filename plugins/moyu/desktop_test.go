//go:build windows

package main

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestMeetingProcessAndAutoHide(t *testing.T) {
	cases := []struct {
		exe    string
		title  string
		full   bool
		want   bool
		reason string
	}{
		{"teams.exe", "Microsoft Teams - Chat", false, false, ""},
		{"C:\\Program Files\\Teams\\ms-teams.exe", "Project Meeting", false, true, "meeting"},
		{"Zoom.exe", "Zoom 会议", false, true, "meeting"},
		{"wemeetapp.exe", "腾讯会议 - 屏幕共享", false, true, "meeting"},
		{"DingTalk.exe", "群聊", false, false, ""},
		{"Feishu.exe", "飞书视频会议", false, true, "meeting"},
		{"obs64.exe", "OBS 30 - Recording", false, true, "meeting"},
		{"obs32.exe", "OBS Studio", true, true, "meeting_fullscreen"},
		{"bandicam.exe", "Bandicam - 录制中", false, true, "meeting"},
		{"ShareX.exe", "ShareX - Screen capture", false, true, "meeting"},
		{"notepad.exe", "notes.txt", false, false, ""},
		{"vlc.exe", "movie.mp4", true, true, "fullscreen"},
	}
	for _, tc := range cases {
		got, reason := shouldAutoHideForForeground(tc.exe, tc.title, tc.full)
		if got != tc.want || reason != tc.reason {
			t.Errorf("shouldAutoHideForForeground(%q, %q, %v) = (%v, %q), want (%v, %q)",
				tc.exe, tc.title, tc.full, got, reason, tc.want, tc.reason)
		}
	}
}

func TestFadeAlphaComputation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Opacity = 0.85
	cfg.FadeOnLeave = true
	cfg.IdleOpacity = 0.15

	if got := computeTargetOpacity(cfg, true); math.Abs(got-0.85) > 1e-6 {
		t.Fatalf("hovered opacity = %v, want 0.85", got)
	}
	if got := computeTargetOpacity(cfg, false); math.Abs(got-0.15) > 1e-6 {
		t.Fatalf("idle opacity = %v, want 0.15", got)
	}

	cfg.IdleOpacity = 0.0
	if got := opacityToByte(computeTargetOpacity(cfg, false)); got != 0 {
		t.Fatalf("idle byte at 0 = %d, want 0", got)
	}

	cfg.FadeOnLeave = false
	if got := computeTargetOpacity(cfg, false); math.Abs(got-0.85) > 1e-6 {
		t.Fatalf("no-fade opacity = %v, want 0.85", got)
	}

	cur := 0.85
	reached := false
	for range 30 {
		var done bool
		cur, done = stepOpacity(cur, 0.2)
		if done {
			reached = true
			break
		}
	}
	if !reached || math.Abs(cur-0.2) > 1e-6 {
		t.Fatalf("stepOpacity did not converge: cur=%v reached=%v", cur, reached)
	}
}

func TestFloatSizeAndStyleMeasurement(t *testing.T) {
	cfg := DefaultConfig()
	cfg.FloatWidth = 500
	cfg.FloatLines = 1
	cfg.FloatFontSize = 13

	cfg.FloatStyle = floatStyleTransparent
	szTrans := measureFloatSize(cfg, 1.0)
	cfg.FloatStyle = floatStyleCodeLog
	szCode := measureFloatSize(cfg, 1.0)
	cfg.FloatStyle = floatStyleCard
	szCard := measureFloatSize(cfg, 1.0)

	if szTrans.w != 500 || szCode.w != 500 || szCard.w != 500 {
		t.Fatalf("unexpected widths: trans=%d code=%d card=%d", szTrans.w, szCode.w, szCard.w)
	}
	if !(szTrans.h < szCode.h && szCode.h < szCard.h) {
		t.Fatalf("expected trans < code < card heights, got %d, %d, %d", szTrans.h, szCode.h, szCard.h)
	}

	cfg.FloatLines = 3
	szCard3 := measureFloatSize(cfg, 1.0)
	if szCard3.h <= szCard.h {
		t.Fatalf("expected 3 lines height (%d) > 1 line height (%d)", szCard3.h, szCard.h)
	}
	szCardScaled := measureFloatSize(cfg, 1.5)
	if szCardScaled.w <= szCard3.w || szCardScaled.h <= szCard3.h {
		t.Fatalf("expected DPI scaling to enlarge float size: 1.0=(%d,%d) 1.5=(%d,%d)",
			szCard3.w, szCard3.h, szCardScaled.w, szCardScaled.h)
	}
}

func TestExtractProgressPctAndTextColor(t *testing.T) {
	if pct, ok := extractProgressPct("42.5%"); !ok || math.Abs(pct-42.5) > 1e-6 {
		t.Fatalf("extractProgressPct(42.5%%) = (%v, %v)", pct, ok)
	}
	if pct, ok := extractProgressPct("第3章 78%"); !ok || math.Abs(pct-78) > 1e-6 {
		t.Fatalf("extractProgressPct(第3章 78%%) = (%v, %v)", pct, ok)
	}
	if _, ok := extractProgressPct("no pct here"); ok {
		t.Fatal("expected false for string without percentage")
	}

	theme := defaultPluginTheme()
	cfg := DefaultConfig()
	cfg.ReaderTextColor = "#8a9ba8"
	if got := resolveFloatTextColor(cfg, theme); got != 0x8A9BA8 {
		t.Fatalf("resolveFloatTextColor = %06X, want 8A9BA8", got)
	}
	cfg.ReaderTextColor = ""
	cfg.FloatStyle = floatStyleCard
	if got := resolveFloatTextColor(cfg, theme); got != theme.Text {
		t.Fatalf("card fallback color = %06X, want %06X", got, theme.Text)
	}
}

func TestPlacementPersistenceAndClamp(t *testing.T) {
	dir := t.TempDir()
	empty := loadPlacementState(dir)
	if empty.HasPosition {
		t.Fatal("expected empty placement initially")
	}
	want := placementState{HasPosition: true, X: 320, Y: 640}
	savePlacementState(dir, want)

	if _, err := os.Stat(filepath.Join(dir, "placement.json")); err != nil {
		t.Fatalf("placement.json missing: %v", err)
	}
	got := loadPlacementState(dir)
	if got != want {
		t.Fatalf("loaded placement = %+v, want %+v", got, want)
	}

	// Clamp within multi-monitor work area (negative X on left monitor).
	leftWork := image.Rect(-1920, 0, 0, 1040)
	if p := clampToWorkArea(image.Pt(-2100, -50), 400, 40, leftWork); p != image.Pt(-1920, 0) {
		t.Fatalf("clamped top-left = %v, want (-1920,0)", p)
	}
	if p := clampToWorkArea(image.Pt(-10, 1020), 400, 40, leftWork); p != image.Pt(-400, 1000) {
		t.Fatalf("clamped bottom-right = %v, want (-400,1000)", p)
	}
	// Edge snap within 12px.
	if p := clampToWorkArea(image.Pt(-1912, 50), 400, 40, leftWork); p.X != -1920 {
		t.Fatalf("expected snap to left edge, got %v", p)
	}
}

func TestTaskbarWidgetRect(t *testing.T) {
	tb := taskbarLayout{
		barRect:  image.Rect(0, 1032, 1920, 1080),
		trayRect: image.Rect(1680, 1032, 1920, 1080),
		scale:    1.0,
		valid:    true,
	}
	r := computeTaskbarWidgetRect(tb, 240, 40, 0)
	if r.Max.X >= tb.trayRect.Min.X {
		t.Fatalf("expected widget left of tray, got %v vs tray %v", r, tb.trayRect)
	}
	if r.Min.Y < tb.barRect.Min.Y || r.Max.Y > tb.barRect.Max.Y {
		t.Fatalf("widget vertically outside taskbar: %v vs %v", r, tb.barRect)
	}
	rClamped := computeTaskbarWidgetRect(tb, 240, 40, 800)
	if rClamped.Max.X > tb.barRect.Max.X-4 {
		t.Fatalf("offset widget exceeded taskbar right bound: %v", rClamped)
	}
}

func TestHasActivityKeepAliveContract(t *testing.T) {
	d := &moyuDesktopUI{}
	if d.HasActivity() {
		t.Fatal("expected inactive initially")
	}
	d.bossHidden.Store(true)
	if !d.HasActivity() {
		t.Fatal("expected HasActivity()=true while bossHidden so host keeps process alive")
	}
	d.bossHidden.Store(false)
	d.SetHasViews(true)
	if !d.HasActivity() {
		t.Fatal("expected HasActivity()=true while views are open")
	}
}
