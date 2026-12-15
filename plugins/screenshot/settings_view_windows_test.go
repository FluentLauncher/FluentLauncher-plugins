//go:build windows

package main

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type shotMockHost struct {
	locale      string
	opened      []string
	shownQuery  []string
	copiedTexts []string
	services    map[string]bool
}

func (m *shotMockHost) Configuration() pluginsdk.HostConfiguration {
	return pluginsdk.HostConfiguration{Locale: m.locale}
}

func (m *shotMockHost) Supports(service string, _ int) bool {
	if m.services != nil {
		return m.services[service]
	}
	return service == "view.open" || service == "view.update" || service == "view.close" ||
		service == "launcher.show" || service == "clipboard.writeText"
}

func (m *shotMockHost) Call(_ context.Context, service string, params any, _ any) error {
	var payload map[string]any
	if pm, ok := params.(map[string]any); ok {
		payload = pm
	} else if params != nil {
		if raw, err := json.Marshal(params); err == nil {
			_ = json.Unmarshal(raw, &payload)
		}
	}
	switch service {
	case "view.open":
		if id, ok := payload["viewId"].(string); ok {
			m.opened = append(m.opened, id)
		}
	case "launcher.show":
		if q, ok := payload["query"].(string); ok {
			m.shownQuery = append(m.shownQuery, q)
		}
	case "clipboard.writeText":
		if txt, ok := payload["text"].(string); ok {
			m.copiedTexts = append(m.copiedTexts, txt)
		}
	}
	return nil
}

func collectShotControls(blocks []pluginsdk.ViewBlock) map[string]*pluginsdk.ViewControl {
	out := map[string]*pluginsdk.ViewControl{}
	var walk func(items []pluginsdk.ViewBlock)
	walk = func(items []pluginsdk.ViewBlock) {
		for _, blk := range items {
			switch blk.Kind {
			case pluginsdk.BlockGrid, pluginsdk.BlockCollapsible:
				walk(blk.Children)
			case pluginsdk.BlockControl:
				if blk.Control != nil {
					out[blk.Control.ID] = blk.Control
				}
			}
		}
	}
	walk(blocks)
	return out
}

func TestScreenshotSettingsViewTabsConditionalsPersistenceAndI18n(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx := context.Background()

	d := &desktop{preferences: defaultPreferences()}
	h := handler{desktop: d}
	host := &shotMockHost{locale: "en-US"}
	h.SetHost(host)

	// Open settings view (Capture tab default).
	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "shot-1", ViewID: viewIDSettings})
	if err != nil {
		t.Fatalf("OpenView failed: %v", err)
	}
	if vm.ViewID != viewIDSettings || vm.Title != "Screenshot & Pin Settings" {
		t.Fatalf("unexpected header: %+v", vm)
	}
	if len(vm.Tabs) != 3 || vm.ActiveTab != stabCapture {
		t.Fatalf("expected 3 tabs with capture active, got tabs=%d active=%q", len(vm.Tabs), vm.ActiveTab)
	}
	ctrls := collectShotControls(vm.Blocks)
	if ctrls["snapWindows"] == nil || ctrls["snapElements"] == nil {
		t.Fatalf("expected snap controls visible by default: %+v", ctrls)
	}

	// Disable snapWindows -> snapElements hides and change persists to settings.json.
	res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "snapWindows", Value: "false"})
	if err != nil || res.View == nil {
		t.Fatalf("disable snapWindows failed: %v", err)
	}
	ctrls = collectShotControls(res.View.Blocks)
	if ctrls["snapElements"] != nil {
		t.Fatal("expected snapElements hidden when snapWindows is false")
	}
	if reloaded := loadPreferences(); reloaded.SnapWindows {
		t.Fatal("expected snapWindows=false persisted to settings.json")
	}

	// Switch to Recording tab: MP4 default shows system volume (true) and hides mic volume (false).
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabRecording})
	if err != nil || res.View == nil {
		t.Fatalf("switch to recording tab failed: %v", err)
	}
	ctrls = collectShotControls(res.View.Blocks)
	if ctrls["recMP4FPS"] == nil || ctrls["recSystemVolume"] == nil || ctrls["recMicVolume"] != nil || ctrls["recGIFFPS"] != nil {
		t.Fatalf("unexpected default mp4 controls: %+v", ctrls)
	}

	// Enable microphone -> recMicVolume appears and volume slider persists.
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "recMicrophone", Value: "true"})
	if err != nil || res.View == nil {
		t.Fatalf("enable recMicrophone failed: %v", err)
	}
	if ctrls := collectShotControls(res.View.Blocks); ctrls["recMicVolume"] == nil {
		t.Fatal("expected recMicVolume visible after enabling microphone")
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "recMicVolume", Value: "75"})
	if err != nil {
		t.Fatalf("change recMicVolume failed: %v", err)
	}
	if reloaded := loadPreferences(); !reloaded.Recording.Microphone || reloaded.Recording.MicVolume != 75 {
		t.Fatalf("expected mic=true vol=75 persisted, got %+v", reloaded.Recording)
	}

	// Switch format to GIF -> GIF controls appear and audio controls hide.
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "recFormat", Value: "gif"})
	if err != nil || res.View == nil {
		t.Fatalf("switch format to gif failed: %v", err)
	}
	ctrls = collectShotControls(res.View.Blocks)
	if ctrls["recGIFFPS"] == nil || ctrls["recGIFMaxSeconds"] == nil || ctrls["recSystemAudio"] != nil || ctrls["recMP4FPS"] != nil {
		t.Fatalf("unexpected gif controls: %+v", ctrls)
	}

	// Switch to Annotation tab -> update color and stroke width.
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabAnnotation})
	if err != nil || res.View == nil {
		t.Fatalf("switch to annotation tab failed: %v", err)
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "annColor", Value: "#22C55E"})
	if err != nil {
		t.Fatalf("set annColor failed: %v", err)
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "annStrokeWidth", Value: "6"})
	if err != nil {
		t.Fatalf("set annStrokeWidth failed: %v", err)
	}
	reloaded := loadPreferences()
	if reloaded.Annotation.Color == nil || *reloaded.Annotation.Color != 0x22c55e || reloaded.Annotation.StrokeWidth != 6 {
		t.Fatalf("unexpected annotation preferences: %+v", reloaded.Annotation)
	}

	// Clear color resets pointer to nil.
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange, TargetID: "annColor", Value: ""})
	if err != nil {
		t.Fatalf("clear annColor failed: %v", err)
	}
	if loadPreferences().Annotation.Color != nil {
		t.Fatal("expected annColor cleared to nil")
	}

	// Reset all restores defaults.
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "reset_all"})
	if err != nil || res.View == nil {
		t.Fatalf("reset_all failed: %v", err)
	}
	reloaded = loadPreferences()
	if !reloaded.SnapWindows || reloaded.Recording.Format != "mp4" || reloaded.Annotation.StrokeWidth != 0 {
		t.Fatalf("expected defaults restored, got %+v", reloaded)
	}

	// Verify zh-Hant localization.
	host.locale = "zh-Hant"
	vmHant, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "shot-2", ViewID: viewIDSettings})
	if err != nil || vmHant.Title != "截圖與貼圖設定" {
		t.Fatalf("expected zh-Hant title, got %+v err=%v", vmHant, err)
	}

	// Verify executing "settings" opens native L2 settings view when host supports view.open.
	if err := h.execute(ctx, "settings", false); err != nil {
		t.Fatalf("execute settings failed: %v", err)
	}
	if len(host.opened) != 1 || host.opened[0] != viewIDSettings {
		t.Fatalf("expected view.open(settings), got %+v", host.opened)
	}

	// Verify CloseView removes session.
	if err := h.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "shot-1"}); err != nil {
		t.Fatalf("CloseView failed: %v", err)
	}
	if res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{SessionID: "shot-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabCapture}); err != nil || !res.Close {
		t.Fatalf("expected closed session to return Close=true, got %+v err=%v", res, err)
	}
}

func TestScreenshotSaveFormatTemplateOCRViewAndLocale(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx := context.Background()

	// 1. Filename template & JPEG export round-trip.
	now := time.Date(2026, 12, 15, 9, 30, 45, 123000000, time.UTC)
	name := formatScreenshotFilename("Cap_{date}_{hms}:bad*", "jpeg", now)
	if name != "Cap_20261215_093045_bad_.jpg" {
		t.Fatalf("unexpected formatted filename: %q", name)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 120, B: 40, A: 255})
		}
	}
	jpgPath := filepath.Join(t.TempDir(), name)
	if err := saveImage(jpgPath, img, "jpeg", 88, true); err != nil {
		t.Fatalf("saveImage jpeg: %v", err)
	}
	f, err := os.Open(jpgPath)
	if err != nil {
		t.Fatalf("open jpeg: %v", err)
	}
	defer f.Close()
	if _, err := jpeg.Decode(f); err != nil {
		t.Fatalf("decode saved jpeg: %v", err)
	}

	// 2. Settings view: saveDir, imageFormat=jpeg -> jpegQuality slider appears, LocaleChanged updates Query.
	d := &desktop{preferences: defaultPreferences()}
	h := handler{desktop: d}
	host := &shotMockHost{locale: "zh-CN"}
	h.SetHost(host)

	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "s-cfg", ViewID: viewIDSettings})
	if err != nil {
		t.Fatalf("OpenView: %v", err)
	}
	ctrls := collectShotControls(vm.Blocks)
	if ctrls["saveDir"] == nil || ctrls["filenameTemplate"] == nil || ctrls["imageFormat"] == nil || ctrls["jpegQuality"] != nil {
		t.Fatalf("unexpected initial save controls: %+v", ctrls)
	}
	res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "s-cfg", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange,
		TargetID: "imageFormat", Value: "jpeg",
	})
	if err != nil || res.View == nil {
		t.Fatalf("change imageFormat: %v", err)
	}
	if collectShotControls(res.View.Blocks)["jpegQuality"] == nil {
		t.Fatal("expected jpegQuality slider when imageFormat=jpeg")
	}

	// Live locale switch updates Query results.
	if err := h.LocaleChanged(ctx, "en-US"); err != nil {
		t.Fatalf("LocaleChanged: %v", err)
	}
	rows, err := h.Query(ctx, pluginsdk.Query{Text: "ocr", MaxResults: 5})
	if err != nil || len(rows) == 0 || !strings.Contains(rows[0].Title, "OCR") {
		t.Fatalf("expected English OCR query result after LocaleChanged, got %+v err=%v", rows, err)
	}

	// 3. OCR Result View: edit, copy, translate, lookup.
	ocrVM, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "ocr-1", ViewID: viewIDOCR, Params: map[string]string{"text": "ephemeral"},
	})
	if err != nil || ocrVM.ViewID != viewIDOCR || ocrVM.InputValue != "ephemeral" {
		t.Fatalf("unexpected ocr view: %+v err=%v", ocrVM, err)
	}
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "ocr-1", ViewID: viewIDOCR, Type: pluginsdk.ViewEventInput, Value: "Hello world\nSecond line",
	})
	if err != nil || res.View == nil || res.View.InputValue != "Hello world\nSecond line" {
		t.Fatalf("ocr input edit failed: %+v err=%v", res, err)
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "ocr-1", ViewID: viewIDOCR, Type: pluginsdk.ViewEventAction, TargetID: "ocr_copy",
	})
	if err != nil || len(host.copiedTexts) != 1 || host.copiedTexts[0] != "Hello world\nSecond line" {
		t.Fatalf("ocr copy failed: copied=%+v err=%v", host.copiedTexts, err)
	}
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "ocr-1", ViewID: viewIDOCR, Type: pluginsdk.ViewEventAction, TargetID: "ocr_translate",
	})
	if err != nil || !res.Close || len(host.shownQuery) != 1 || host.shownQuery[0] != "fy Hello world Second line" {
		t.Fatalf("ocr translate failed: shown=%+v res=%+v err=%v", host.shownQuery, res, err)
	}
}

func TestHighlighterAndGaussianBlurAnnotations(t *testing.T) {
	// High-contrast checkerboard image to verify blur smooths contrast and highlighter tints semi-transparently.
	src := image.NewRGBA(image.Rect(0, 0, 80, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 80; x++ {
			if (x/4+y/4)%2 == 0 {
				src.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				src.SetRGBA(x, y, color.RGBA{R: 20, G: 20, B: 20, A: 255})
			}
		}
	}
	marks := []annotation{
		{kind: "highlighter", points: []image.Point{{10, 15}, {40, 15}}, color: 0xfacc15, width: 3},
		{kind: "blur", points: []image.Point{{10, 30}, {60, 55}}, width: 4},
	}
	out, err := renderAnnotations(src, marks)
	if err != nil {
		t.Fatalf("renderAnnotations: %v", err)
	}
	// Highlighter over dark square should keep dark base partially visible (semi-transparent, not opaque yellow).
	hl := out.RGBAAt(25, 15)
	if hl.R <= 50 || hl.R >= 250 || hl.G <= 40 {
		t.Fatalf("expected translucent yellow highlighter blend, got %+v", hl)
	}
	// Blur region interior should smooth extremes away from pure 255 / 20.
	bl := out.RGBAAt(35, 42)
	if bl.R < 70 || bl.R > 210 {
		t.Fatalf("expected Gaussian blur to smooth checkerboard contrast, got %+v", bl)
	}
	// Hit-testing & handles work for both new mark kinds.
	if !marks[0].hitBody(image.Pt(25, 15), image.Rectangle{}, 4) {
		t.Fatal("expected highlighter hitBody true")
	}
	if !marks[1].hitBody(image.Pt(35, 42), image.Rectangle{}, 4) || len(marks[1].handles(image.Rectangle{})) != 8 {
		t.Fatal("expected blur hitBody true and 8 resize handles")
	}
}
