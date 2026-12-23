//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type monitorMockHost struct {
	mu       sync.Mutex
	locale   string
	dataDir  string
	services map[string]bool
	saved    map[string]any
	opened   []string
	updated  []string
	copied   []string
	notified []string
}

func (m *monitorMockHost) Configuration() pluginsdk.HostConfiguration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return pluginsdk.HostConfiguration{
		Locale:  m.locale,
		DataDir: m.dataDir,
	}
}

func (m *monitorMockHost) Supports(service string, _ int) bool {
	if m.services != nil {
		return m.services[service]
	}
	return true
}

func (m *monitorMockHost) Call(_ context.Context, service string, params any, result any) error {
	var payload map[string]any
	if pm, ok := params.(map[string]any); ok {
		payload = pm
	} else if params != nil {
		if raw, err := json.Marshal(params); err == nil {
			_ = json.Unmarshal(raw, &payload)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch service {
	case "settings.get":
		if result != nil {
			raw, _ := json.Marshal(map[string]any{"values": m.saved})
			_ = json.Unmarshal(raw, result)
		}
	case "settings.set":
		if m.saved == nil {
			m.saved = map[string]any{}
		}
		if k, ok := payload["key"].(string); ok && k != "" {
			m.saved[k] = payload["value"]
		}
		if vals, ok := payload["values"].(map[string]any); ok {
			for k, v := range vals {
				m.saved[k] = v
			}
		}
	case "view.open":
		if id, ok := payload["viewId"].(string); ok {
			m.opened = append(m.opened, id)
		}
	case "view.update":
		if sid, ok := payload["sessionId"].(string); ok {
			m.updated = append(m.updated, sid)
		}
	case "clipboard.writeText":
		if txt, ok := payload["text"].(string); ok {
			m.copied = append(m.copied, txt)
		}
	case "ui.notify":
		if title, ok := payload["title"].(string); ok {
			m.notified = append(m.notified, title)
		}
	}
	return nil
}

func newHeadlessMonitorHandler(t *testing.T, locale string) (*monitorHandler, *monitorMockHost) {
	t.Helper()
	dir := t.TempDir()
	d := &desktopUI{
		cfg:   DefaultConfig(),
		theme: defaultPluginTheme(),
		lang:  parseLocale(locale),
	}
	d.closed.Store(true) // prevent posting to a real Win32 loop in unit tests
	h := &monitorHandler{
		cfg:        DefaultConfig(),
		lang:       parseLocale(locale),
		collector:  NewCollector(dir),
		desktop:    d,
		lastAlerts: make(map[string]time.Time),
	}
	h.views = newViewManager(h)
	host := &monitorMockHost{locale: locale, dataDir: dir}
	h.SetHost(host)
	t.Cleanup(func() {
		h.flushPendingSaves()
		h.collector.Close()
	})
	return h, host
}

func collectMonitorControls(blocks []pluginsdk.ViewBlock) map[string]*pluginsdk.ViewControl {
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

func TestMonitorI18nLocalesAndStrings(t *testing.T) {
	cases := []struct {
		locale string
		want   langCode
	}{
		{"en-US", langEn},
		{"en", langEn},
		{"zh-TW", langZhHant},
		{"zh-Hant", langZhHant},
		{"zh-CN", langZhHans},
		{"zh-Hans", langZhHans},
	}
	for _, tc := range cases {
		if got := parseLocale(tc.locale); got != tc.want {
			t.Fatalf("parseLocale(%q) = %v, want %v", tc.locale, got, tc.want)
		}
		s := getStrings(tc.want)
		if s.MenuDashboard == "" || s.MenuSettings == "" || s.MenuTaskMgr == "" || s.DashTitle == "" {
			t.Fatalf("missing required localized strings for %q: %+v", tc.locale, s)
		}
		if s.MenuDashboard == s.MenuTaskMgr {
			t.Fatalf("dashboard and taskmgr menu labels must be distinct for %q", tc.locale)
		}
	}
}

func TestMonitorHandlerQueryCommandsAndLocaleChanged(t *testing.T) {
	ctx := context.Background()
	h, host := newHeadlessMonitorHandler(t, "zh-CN")

	// Query returns live overview & action items in Simplified Chinese.
	results, err := h.Query(ctx, pluginsdk.Query{Text: "", MaxResults: 20})
	if err != nil || len(results) == 0 {
		t.Fatalf("Query failed: results=%d err=%v", len(results), err)
	}
	if !strings.Contains(results[0].Title, "系统监控") {
		t.Fatalf("expected zh-Hans overview title, got %q", results[0].Title)
	}

	// ExecuteCommand toggles float, taskbar, click-through, and cycles style.
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "cycle-style"}); err != nil {
		t.Fatalf("cycle-style: %v", err)
	}
	if got := h.getConfig().FloatStyle; got != StyleCompact {
		t.Fatalf("expected StyleCompact after cycle-style, got %q", got)
	}
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-clickthrough"}); err != nil {
		t.Fatalf("toggle-clickthrough: %v", err)
	}
	if !h.getConfig().ClickThrough {
		t.Fatal("expected ClickThrough=true after toggle-clickthrough")
	}
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "open-dashboard"}); err != nil {
		t.Fatalf("open-dashboard: %v", err)
	}
	host.mu.Lock()
	openedDash := append([]string(nil), host.opened...)
	host.mu.Unlock()
	if len(openedDash) == 0 || openedDash[0] != viewIDDashboard {
		t.Fatalf("expected open-dashboard to open native dashboard view, got %+v", openedDash)
	}

	// Desktop callback opens native dashboard and settings views via host.
	h.openViewFromDesktop(42, viewIDDashboard)
	h.openViewFromDesktop(42, viewIDSettings)
	host.mu.Lock()
	openedAll := append([]string(nil), host.opened...)
	host.mu.Unlock()
	if len(openedAll) < 3 || openedAll[len(openedAll)-2] != viewIDDashboard || openedAll[len(openedAll)-1] != viewIDSettings {
		t.Fatalf("expected dashboard + settings opened from desktop callbacks, got %+v", openedAll)
	}

	// Open settings view and switch locale live via LocaleChanged.
	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "m-set", ViewID: viewIDSettings})
	if err != nil || vm.ViewID != viewIDSettings {
		t.Fatalf("OpenView settings failed: %+v err=%v", vm, err)
	}
	if err := h.LocaleChanged(ctx, "en-US"); err != nil {
		t.Fatalf("LocaleChanged: %v", err)
	}
	if h.getLang() != langEn {
		t.Fatalf("expected langEn after LocaleChanged, got %v", h.getLang())
	}
	enResults, err := h.Query(ctx, pluginsdk.Query{Text: "", MaxResults: 5})
	if err != nil || len(enResults) == 0 || !strings.Contains(enResults[0].Title, "System Monitor") {
		t.Fatalf("expected English query result after LocaleChanged, got %+v err=%v", enResults, err)
	}
	_ = h.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "m-set"})
}

func TestMonitorDashboardAndSettingsViews(t *testing.T) {
	ctx := context.Background()
	h, host := newHeadlessMonitorHandler(t, "en-US")

	// 1. Dashboard tabs, sorting, and copy summary.
	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "dash-1", ViewID: viewIDDashboard})
	if err != nil {
		t.Fatalf("OpenView dashboard: %v", err)
	}
	if vm.ViewID != viewIDDashboard || len(vm.Tabs) != 4 || vm.ActiveTab != tabOverview {
		t.Fatalf("unexpected dashboard header: %+v", vm)
	}
	for _, tab := range []string{tabProcesses, tabNetwork, tabSensors, tabOverview} {
		res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
			SessionID: "dash-1", ViewID: viewIDDashboard, Type: pluginsdk.ViewEventTab, TargetID: tab,
		})
		if err != nil || res.View == nil || res.View.ActiveTab != tab {
			t.Fatalf("switch dashboard tab %s failed: %+v err=%v", tab, res, err)
		}
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "dash-1", ViewID: viewIDDashboard, Type: pluginsdk.ViewEventAction, TargetID: "copy-summary",
	})
	if err != nil {
		t.Fatalf("copy-summary: %v", err)
	}
	host.mu.Lock()
	copiedCount := len(host.copied)
	host.mu.Unlock()
	if copiedCount != 1 {
		t.Fatalf("expected 1 copied summary, got %d", copiedCount)
	}

	// HasActivity reflects open views.
	if active, err := h.HasActivity(ctx); err != nil || !active {
		t.Fatalf("expected HasActivity=true while dashboard open, got active=%v err=%v", active, err)
	}
	_ = h.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "dash-1"})

	// 2. Settings view tabs, control changes, reset colors & reset all.
	svm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "set-1", ViewID: viewIDSettings})
	if err != nil {
		t.Fatalf("OpenView settings: %v", err)
	}
	if len(svm.Tabs) != 4 || svm.ActiveTab != stabFloat {
		t.Fatalf("unexpected settings tabs: %+v", svm.Tabs)
	}
	ctrls := collectMonitorControls(svm.Blocks)
	if ctrls["showFloat"] == nil || ctrls["floatStyle"] == nil {
		t.Fatalf("missing float controls: %+v", ctrls)
	}
	res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange,
		TargetID: "floatStyle", Value: StyleGraph,
	})
	if err != nil || res.View == nil || h.getConfig().FloatStyle != StyleGraph {
		t.Fatalf("change floatStyle failed: cfg=%+v err=%v", h.getConfig(), err)
	}

	for _, tab := range []string{stabTaskbar, stabColorsAlerts, stabHardware} {
		res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
			SessionID: "set-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: tab,
		})
		if err != nil || res.View == nil || res.View.ActiveTab != tab {
			t.Fatalf("switch settings tab %s failed: %+v err=%v", tab, res, err)
		}
	}

	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventChange,
		TargetID: "colorCPU", Value: "#FF5500",
	})
	if err != nil || h.getConfig().ColorCPU != "#FF5500" {
		t.Fatalf("change colorCPU failed: got %q err=%v", h.getConfig().ColorCPU, err)
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "reset-colors",
	})
	if err != nil || h.getConfig().ColorCPU != "" {
		t.Fatalf("reset-colors failed: got %q err=%v", h.getConfig().ColorCPU, err)
	}
	_, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventAction, TargetID: "reset-all",
	})
	if err != nil || h.getConfig().FloatStyle != StyleCard {
		t.Fatalf("reset-all failed: got %q err=%v", h.getConfig().FloatStyle, err)
	}

	_ = h.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "set-1"})
	if res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-1", ViewID: viewIDSettings, Type: pluginsdk.ViewEventTab, TargetID: stabFloat,
	}); err != nil || !res.Close {
		t.Fatalf("expected closed settings session to return Close=true, got %+v err=%v", res, err)
	}
}

// Exercise the Win32 command dispatch with no desktop or task manager side effects.
func TestDesktopMenuRoutesEachCommand(t *testing.T) {
	type action struct {
		hwnd uintptr
		id   string
	}
	actions := make(chan action, 3)
	d := desktopUI{cb: desktopCallbacks{
		onOpenView:    func(hwnd uintptr, viewID string) { actions <- action{hwnd, viewID} },
		onOpenTaskMgr: func() { actions <- action{0, "taskmgr"} },
	}}
	for _, tc := range []struct {
		command uintptr
		want    action
	}{
		{menuCmdOpenDashboard, action{42, viewIDDashboard}},
		{menuCmdOpenSettings, action{42, viewIDSettings}},
		{menuCmdOpenTaskMgr, action{0, "taskmgr"}},
	} {
		d.handleMenuCommand(42, tc.command)
		select {
		case got := <-actions:
			if got != tc.want {
				t.Fatalf("command %d = %+v, want %+v", tc.command, got, tc.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("command %d did not dispatch", tc.command)
		}
	}
}

type desktopViewHost struct {
	monitorMockHost
	openedViews chan map[string]any
	notices     chan pluginsdk.Notice
}

func (h *desktopViewHost) Call(ctx context.Context, method string, params, result any) error {
	switch method {
	case "view.open":
		h.openedViews <- params.(map[string]any)
		return errors.New("interaction_required")
	case "ui.notify":
		h.notices <- params.(pluginsdk.Notice)
		return nil
	default:
		return h.monitorMockHost.Call(ctx, method, params, result)
	}
}

func TestDesktopMenuRejectedViewReportsFailure(t *testing.T) {
	host := &desktopViewHost{openedViews: make(chan map[string]any, 1), notices: make(chan pluginsdk.Notice, 1)}
	h := &monitorHandler{host: host, lang: langZhHans}
	for _, id := range []string{viewIDDashboard, viewIDSettings} {
		h.openViewFromDesktop(42, id)
		select {
		case req := <-host.openedViews:
			if req["viewId"] != id || req["detached"] != true || req["sourceWindow"] != uintptr(42) {
				t.Fatal(req)
			}
		default:
			t.Fatal("missing open request", id)
		}
		select {
		case notice := <-host.notices:
			if notice.Kind != "error" || notice.Message == "" {
				t.Fatal(notice)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("open error was swallowed", id)
		}
	}
}
