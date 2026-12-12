//go:build windows

package main

import (
	"context"
	"testing"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type shotMockHost struct {
	locale string
	opened []string
}

func (m *shotMockHost) Configuration() pluginsdk.HostConfiguration {
	return pluginsdk.HostConfiguration{Locale: m.locale}
}

func (m *shotMockHost) Supports(service string, _ int) bool {
	return service == "view.open" || service == "view.update" || service == "view.close"
}

func (m *shotMockHost) Call(_ context.Context, service string, params any, _ any) error {
	if service == "view.open" {
		if payload, ok := params.(map[string]any); ok {
			if id, ok := payload["viewId"].(string); ok {
				m.opened = append(m.opened, id)
			}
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
