package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type fakeCall struct {
	method string
	params map[string]any
}

type fakeHost struct {
	mu          sync.Mutex
	cfg         pluginsdk.HostConfiguration
	settings    map[string]any
	dialogPaths []string
	calls       []fakeCall
	callCh      chan fakeCall
}

func newFakeHost(dataDir string) *fakeHost {
	return &fakeHost{
		cfg: pluginsdk.HostConfiguration{
			APIVersion: 1,
			Locale:     "zh-Hans",
			DataDir:    dataDir,
			Services: []pluginsdk.HostService{
				{Name: "ui.notify", Version: 1},
				{Name: "settings.get", Version: 1},
				{Name: "settings.set", Version: 1},
				{Name: "clipboard.writeText", Version: 1},
				{Name: "dialogs.open", Version: 1},
				{Name: "shell.open", Version: 1},
				{Name: "view.open", Version: 1},
				{Name: "view.update", Version: 1},
				{Name: "view.close", Version: 1},
			},
		},
		settings: map[string]any{},
		callCh:   make(chan fakeCall, 64),
	}
}

func (f *fakeHost) Supports(service string, version int) bool {
	for _, s := range f.cfg.Services {
		if s.Name == service && s.Version >= version {
			return true
		}
	}
	return false
}

func (f *fakeHost) Configuration() pluginsdk.HostConfiguration {
	return f.cfg
}

func (f *fakeHost) Call(_ context.Context, method string, params any, result any) error {
	var pmap map[string]any
	if params != nil {
		if b, err := json.Marshal(params); err == nil {
			_ = json.Unmarshal(b, &pmap)
		}
	}
	f.mu.Lock()
	c := fakeCall{method: method, params: pmap}
	f.calls = append(f.calls, c)
	if method == "settings.set" && pmap != nil {
		if vals, ok := pmap["values"].(map[string]any); ok {
			for k, v := range vals {
				f.settings[k] = v
			}
		} else if k, ok := pmap["key"].(string); ok {
			f.settings[k] = pmap["value"]
		}
	}
	snapshotSettings := make(map[string]json.RawMessage, len(f.settings))
	for k, v := range f.settings {
		b, _ := json.Marshal(v)
		snapshotSettings[k] = b
	}
	f.mu.Unlock()

	select {
	case f.callCh <- c:
	default:
	}

	if method == "settings.get" && result != nil {
		out := struct {
			Values map[string]json.RawMessage `json:"values"`
		}{Values: snapshotSettings}
		b, _ := json.Marshal(out)
		return json.Unmarshal(b, result)
	}
	if method == "dialogs.open" && result != nil {
		f.mu.Lock()
		paths := append([]string(nil), f.dialogPaths...)
		f.mu.Unlock()
		out := struct {
			Paths []string `json:"paths"`
		}{Paths: paths}
		b, _ := json.Marshal(out)
		return json.Unmarshal(b, result)
	}
	return nil
}

func (f *fakeHost) waitForCall(t *testing.T, method string) fakeCall {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case c := <-f.callCh:
			if c.method == method {
				return c
			}
		case <-deadline:
			t.Fatalf("timed out waiting for host call %q", method)
		}
	}
}

func (f *fakeHost) settingValue(key string) (any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.settings[key]
	return v, ok
}

func TestQueryResultsAndCommands(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	host := newFakeHost(t.TempDir())
	h.SetHost(host)

	ctx := context.Background()
	// Default compact mode returns 2 core entries.
	results, err := h.Query(ctx, pluginsdk.Query{Text: "moyu", MaxResults: 10})
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 compact results by default, got %d", len(results))
	}

	// Disabling compact mode expands all 6 entries.
	cfgFull := h.getConfig()
	cfgFull.CompactSearchResults = false
	h.applyConfigUpdates(cfgFull, nil, 0)
	results, err = h.Query(ctx, pluginsdk.Query{Text: "moyu", MaxResults: 10})
	if err != nil {
		t.Fatalf("Query full failed: %v", err)
	}
	if len(results) < 4 || len(results) > 6 {
		t.Fatalf("expected 4..6 results when compactSearchResults=false, got %d", len(results))
	}

	// Disabling search results returns empty slice.
	cfgOff := h.getConfig()
	cfgOff.EnableSearchResults = false
	h.applyConfigUpdates(cfgOff, nil, 0)
	results, err = h.Query(ctx, pluginsdk.Query{Text: "moyu", MaxResults: 10})
	if err != nil {
		t.Fatalf("Query disabled failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected 0 results when enableSearchResults=false, got %d", len(results))
	}
	cfgRestore := h.getConfig()
	cfgRestore.EnableSearchResults = true
	cfgRestore.CompactSearchResults = true
	h.applyConfigUpdates(cfgRestore, nil, 0)

	// Verify toggle commands update config and persist
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-reader-bar"}); err != nil {
		t.Fatalf("toggle-reader-bar failed: %v", err)
	}
	if !h.getConfig().ShowFloat {
		t.Fatalf("expected ShowFloat true after toggle-reader-bar")
	}
	host.waitForCall(t, "settings.set")
	if v, ok := host.settingValue("showFloat"); !ok || v != true {
		t.Fatalf("expected showFloat persisted as true, got %v (ok=%v)", v, ok)
	}

	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-taskbar"}); err != nil {
		t.Fatalf("toggle-taskbar failed: %v", err)
	}
	if !h.getConfig().ShowTaskbar {
		t.Fatalf("expected ShowTaskbar true after toggle-taskbar")
	}

	prevStyle := h.getConfig().FloatStyle
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-disguise"}); err != nil {
		t.Fatalf("toggle-disguise failed: %v", err)
	}
	if h.getConfig().FloatStyle == prevStyle {
		t.Fatalf("expected floatStyle to cycle away from %q", prevStyle)
	}

	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-clickthrough"}); err != nil {
		t.Fatalf("toggle-clickthrough failed: %v", err)
	}
	if !h.getConfig().ClickThrough {
		t.Fatalf("expected ClickThrough true")
	}

	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "reader-next"}); err != nil {
		t.Fatalf("reader-next failed: %v", err)
	}
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "reader-prev"}); err != nil {
		t.Fatalf("reader-prev failed: %v", err)
	}
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "open-hub"}); err != nil {
		t.Fatalf("open-hub failed: %v", err)
	}
}

func TestBossKeyStateMachineAndActivity(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	host := newFakeHost(t.TempDir())
	h.SetHost(host)
	ctx := context.Background()

	// Open hub on reader tab
	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "sess-1",
		ViewID:    viewIDHub,
		Params:    map[string]string{"tab": hubTabReader},
	})
	if err != nil {
		t.Fatalf("OpenView failed: %v", err)
	}
	if vm.ActiveTab != hubTabReader {
		t.Fatalf("expected reader tab, got %q", vm.ActiveTab)
	}

	// Start slacking timer
	h.dashboard.ToggleSlacking(time.Now())

	// Trigger boss key -> hide
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "boss-key"}); err != nil {
		t.Fatalf("boss-key hide failed: %v", err)
	}
	if !h.desktop.IsBossHidden() {
		t.Fatalf("expected desktop boss hidden")
	}
	active, err := h.HasActivity(ctx)
	if err != nil || !active {
		t.Fatalf("expected HasActivity true while boss-hidden, got %v err=%v", active, err)
	}
	closeCall := host.waitForCall(t, "view.close")
	if closeCall.params["sessionId"] != "sess-1" {
		t.Fatalf("expected view.close for sess-1, got %v", closeCall.params)
	}
	snap := h.dashboard.Snapshot(time.Now(), h.getConfig(), langZhHans)
	if snap.SlackingActive {
		t.Fatalf("expected slacking paused during boss hide")
	}

	// Trigger boss key again -> restore
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "boss-key"}); err != nil {
		t.Fatalf("boss-key restore failed: %v", err)
	}
	if h.desktop.IsBossHidden() {
		t.Fatalf("expected desktop boss hidden cleared")
	}
	openCall := host.waitForCall(t, "view.open")
	if openCall.params["viewId"] != viewIDHub {
		t.Fatalf("expected view.open for %s, got %v", viewIDHub, openCall.params)
	}
	params, _ := openCall.params["params"].(map[string]any)
	if params["tab"] != hubTabReader {
		t.Fatalf("expected restored tab %q, got %v", hubTabReader, params)
	}
}

func TestHubFourTabsAndInteractions(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	host := newFakeHost(t.TempDir())
	// Disable network feeds for deterministic offline test
	cfg := h.getConfig()
	cfg.EnableNetworkFeeds = false
	h.applyConfigUpdates(cfg, nil, 0)
	h.SetHost(host)
	ctx := context.Background()

	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "hub-1",
		ViewID:    viewIDHub,
	})
	if err != nil {
		t.Fatalf("OpenView hub failed: %v", err)
	}
	if len(vm.Tabs) != 4 || vm.ActiveTab != hubTabDashboard {
		t.Fatalf("unexpected hub tabs/active: %v / %s", vm.Tabs, vm.ActiveTab)
	}

	// Switch to reader tab and flip page
	res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventTab,
		TargetID:  hubTabReader,
	})
	if err != nil || res.View == nil || res.View.ActiveTab != hubTabReader {
		t.Fatalf("switch to reader failed: %v", err)
	}
	if res.View.Layout != pluginsdk.ViewLayoutListDetail {
		t.Fatalf("expected reader list-detail layout, got %s", res.View.Layout)
	}
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "reader-next",
	}); err != nil {
		t.Fatalf("reader-next action failed: %v", err)
	}

	// Switch to feeds tab
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventTab,
		TargetID:  hubTabFeeds,
	})
	if err != nil || res.View == nil || res.View.ActiveTab != hubTabFeeds {
		t.Fatalf("switch to feeds failed: %v", err)
	}

	// Switch to games tab and interact with 2048, xiuxian, wordle
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventTab,
		TargetID:  hubTabGames,
	})
	if err != nil || res.View == nil || res.View.ActiveTab != hubTabGames {
		t.Fatalf("switch to games failed: %v", err)
	}
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1", ViewID: viewIDHub, Type: pluginsdk.ViewEventAction, TargetID: "game-2048-left",
	}); err != nil {
		t.Fatalf("2048 left failed: %v", err)
	}
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1", ViewID: viewIDHub, Type: pluginsdk.ViewEventAction, TargetID: "game-select-xiuxian",
	}); err != nil {
		t.Fatalf("select xiuxian failed: %v", err)
	}
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1", ViewID: viewIDHub, Type: pluginsdk.ViewEventAction, TargetID: "game-xx-meditate",
	}); err != nil {
		t.Fatalf("xiuxian meditate failed: %v", err)
	}
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1", ViewID: viewIDHub, Type: pluginsdk.ViewEventAction, TargetID: "game-select-wordle",
	})
	if err != nil || res.View == nil || res.View.InlineInputSubmitID != "game-wordle-guess" {
		t.Fatalf("expected wordle inline input, got %+v err=%v", res.View, err)
	}
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-1", ViewID: viewIDHub, Type: pluginsdk.ViewEventAction, TargetID: "game-wordle-guess", Value: "CRANE",
	}); err != nil {
		t.Fatalf("wordle guess failed: %v", err)
	}
}

func TestSettingsViewCoversAllManifestFieldsAndPersists(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	host := newFakeHost(t.TempDir())
	h.SetHost(host)
	ctx := context.Background()

	// Collect all control IDs across all 4 settings tabs and verify compact 2-column layout.
	seen := map[string]bool{}
	var collect func(blocks []pluginsdk.ViewBlock)
	collect = func(blocks []pluginsdk.ViewBlock) {
		for _, b := range blocks {
			if b.Kind == pluginsdk.BlockGrid && (b.Columns < 1 || b.Columns > 2) {
				t.Errorf("settings grid %q uses %d columns; expected compact 1..2 columns", b.ID, b.Columns)
			}
			if b.Control != nil && b.Control.ID != "" {
				if b.Control.Kind == pluginsdk.ControlNumber {
					t.Errorf("settings control %q uses narrow ControlNumber; prefer TextControl or SliderControl", b.Control.ID)
				}
				seen[b.Control.ID] = true
			}
			collect(b.Children)
		}
	}
	var readerVM pluginsdk.ViewModel
	for _, tab := range []string{stabWork, stabFloat, stabReader, stabHealth} {
		vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
			SessionID: "set-" + tab,
			ViewID:    viewIDSettings,
			Params:    map[string]string{"tab": tab},
		})
		if err != nil {
			t.Fatalf("OpenView settings/%s failed: %v", tab, err)
		}
		if len(vm.HeaderActions) != 0 {
			t.Errorf("settings/%s should not expose redundant HeaderActions, got %+v", tab, vm.HeaderActions)
		}
		if tab == stabReader {
			readerVM = vm
		}
		collect(vm.Blocks)
	}

	if !seen["activeBook"] {
		t.Errorf("settings/reader should include activeBook selector")
	}
	foundOpenTOC := false
	for _, b := range readerVM.Blocks {
		for _, btn := range b.Buttons {
			if btn.ID == "open-reader-toc" {
				foundOpenTOC = true
			}
		}
	}
	if !foundOpenTOC {
		t.Errorf("settings/reader should expose open-reader-toc button")
	}

	// Clicking open-reader-toc in settings opens hub reader with toc=1
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-reader",
		ViewID:    viewIDSettings,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "open-reader-toc",
	}); err != nil {
		t.Fatalf("open-reader-toc failed: %v", err)
	}
	openCall := host.waitForCall(t, "view.open")
	if params, _ := openCall.params["params"].(map[string]any); params["tab"] != hubTabReader || params["toc"] != "1" {
		t.Fatalf("expected open-reader-toc to open reader with toc=1, got %v", openCall.params)
	}

	defMap := DefaultConfig().ToSettingsMap()
	for key := range defMap {
		if !seen[key] {
			t.Errorf("settings view is missing control for manifest field %q", key)
		}
	}

	// Change a setting and verify persistence
	_, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-work",
		ViewID:    viewIDSettings,
		Type:      pluginsdk.ViewEventChange,
		TargetID:  "monthlySalary",
		Value:     "25000",
	})
	if err != nil {
		t.Fatalf("settings change failed: %v", err)
	}
	if h.getConfig().MonthlySalary != 25000 {
		t.Fatalf("expected monthlySalary 25000, got %v", h.getConfig().MonthlySalary)
	}
	host.waitForCall(t, "settings.set")
	if v, ok := host.settingValue("monthlySalary"); !ok || v != float64(25000) {
		t.Fatalf("expected monthlySalary persisted as 25000, got %v (ok=%v)", v, ok)
	}

	// Reset all defaults
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "set-work",
		ViewID:    viewIDSettings,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "reset-all",
	}); err != nil {
		t.Fatalf("reset-all failed: %v", err)
	}
	if h.getConfig().MonthlySalary != DefaultConfig().MonthlySalary {
		t.Fatalf("expected monthlySalary reset to default, got %v", h.getConfig().MonthlySalary)
	}
}

func TestReaderImportRunsSynchronouslyInViewEvent(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	tmp := t.TempDir()
	bookPath1 := filepath.Join(tmp, "demo-novel.txt")
	bookPath2 := filepath.Join(tmp, "demo-sequel.txt")
	if err := os.WriteFile(bookPath1, []byte("第一章 启程\n这是一段用于验证同步导入测试的小说正文内容。"), 0o644); err != nil {
		t.Fatalf("write sample txt 1: %v", err)
	}
	if err := os.WriteFile(bookPath2, []byte("第一章 续篇\n第二本同时选中的本地小说正文内容。"), 0o644); err != nil {
		t.Fatalf("write sample txt 2: %v", err)
	}

	host := newFakeHost(tmp)
	host.dialogPaths = []string{bookPath1, bookPath2}
	h.SetHost(host)

	ctx := context.Background()
	if _, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "hub-import",
		ViewID:    viewIDHub,
		Params:    map[string]string{"tab": hubTabReader},
	}); err != nil {
		t.Fatalf("OpenView reader failed: %v", err)
	}

	res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-import",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "reader-import",
	})
	if err != nil {
		t.Fatalf("reader-import failed: %v", err)
	}
	if res.View == nil {
		t.Fatalf("expected updated reader view synchronously after import")
	}

	// dialogs.open must have been invoked synchronously with multiple=true before HandleViewEvent returned.
	host.mu.Lock()
	calledDialog := false
	multipleEnabled := false
	for _, c := range host.calls {
		if c.method == "dialogs.open" {
			calledDialog = true
			if m, ok := c.params["multiple"].(bool); ok && m {
				multipleEnabled = true
			}
			break
		}
	}
	host.mu.Unlock()
	if !calledDialog {
		t.Fatalf("expected dialogs.open to be invoked synchronously during viewEvent")
	}
	if !multipleEnabled {
		t.Fatalf("expected dialogs.open to request multiple=true for multi-book selection")
	}
	found1, found2 := false, false
	for _, it := range res.View.Items {
		if it.Title == "demo-novel" {
			found1 = true
		}
		if it.Title == "demo-sequel" {
			found2 = true
		}
	}
	if !found1 || !found2 {
		t.Fatalf("expected both imported books in reader items, got %+v", res.View.Items)
	}
}

func TestReaderTOCAndQuickJump(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	host := newFakeHost(t.TempDir())
	h.SetHost(host)
	ctx := context.Background()

	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "hub-toc",
		ViewID:    viewIDHub,
		Params:    map[string]string{"tab": hubTabReader},
	})
	if err != nil {
		t.Fatalf("OpenView reader failed: %v", err)
	}
	if vm.InlineInputSubmitID != "reader-jump" {
		t.Fatalf("expected reader-jump inline input, got %q", vm.InlineInputSubmitID)
	}

	// Open TOC view
	res, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-toc",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "reader-toggle-toc",
	})
	if err != nil || res.View == nil {
		t.Fatalf("reader-toggle-toc failed: %v", err)
	}
	foundChapterBtn := false
	for _, b := range res.View.Blocks {
		for _, btn := range b.Buttons {
			if btn.ID == "jump-chapter:2" {
				foundChapterBtn = true
			}
		}
	}
	if !foundChapterBtn {
		t.Fatalf("expected jump-chapter:2 button in TOC view")
	}

	// Click chapter 3 (index 2) from TOC
	res, err = h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-toc",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "jump-chapter:2",
	})
	if err != nil || res.View == nil {
		t.Fatalf("jump-chapter:2 failed: %v", err)
	}
	page := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans)
	if page.ChapterIndex != 2 {
		t.Fatalf("expected ChapterIndex 2 after TOC jump, got %d", page.ChapterIndex)
	}

	// Step next/prev chapter via commands
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "reader-next-chapter"}); err != nil {
		t.Fatalf("reader-next-chapter failed: %v", err)
	}
	if got := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans).ChapterIndex; got != 3 {
		t.Fatalf("expected ChapterIndex 3 after next-chapter, got %d", got)
	}
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "reader-prev-chapter"}); err != nil {
		t.Fatalf("reader-prev-chapter failed: %v", err)
	}
	if got := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans).ChapterIndex; got != 2 {
		t.Fatalf("expected ChapterIndex 2 after prev-chapter, got %d", got)
	}

	// Quick jump by percentage "50%"
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-toc",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "reader-jump",
		Value:     "50%",
	}); err != nil {
		t.Fatalf("reader-jump 50%% failed: %v", err)
	}
	p50 := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans)
	if p50.ProgressPct < 45 || p50.ProgressPct > 55 {
		t.Fatalf("expected progress around 50%%, got %.1f%%", p50.ProgressPct)
	}

	// Opening reader with toc=1 opens directly in TOC view
	tocVM, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "hub-toc-direct",
		ViewID:    viewIDHub,
		Params:    map[string]string{"tab": hubTabReader, "toc": "1"},
	})
	if err != nil {
		t.Fatalf("OpenView reader toc=1 failed: %v", err)
	}
	foundDirectTOC := false
	for _, b := range tocVM.Blocks {
		for _, btn := range b.Buttons {
			if btn.ID == "jump-chapter:0" {
				foundDirectTOC = true
			}
		}
	}
	if !foundDirectTOC {
		t.Fatalf("expected TOC chapter buttons when opening with toc=1")
	}

	// Opening parameter-less desktop alias views directly enters reader / TOC
	readerAliasVM, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "hub-reader-alias",
		ViewID:    viewIDReader,
	})
	if err != nil || readerAliasVM.ViewID != viewIDHub || readerAliasVM.ActiveTab != hubTabReader {
		t.Fatalf("expected viewIDReader to open hub reader tab, got %+v err=%v", readerAliasVM, err)
	}
	tocAliasVM, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{
		SessionID: "hub-toc-alias",
		ViewID:    viewIDReaderTOC,
	})
	if err != nil || tocAliasVM.ViewID != viewIDHub || tocAliasVM.ActiveTab != hubTabReader {
		t.Fatalf("expected viewIDReaderTOC to open hub reader TOC, got %+v err=%v", tocAliasVM, err)
	}
	foundAliasTOC := false
	for _, b := range tocAliasVM.Blocks {
		for _, btn := range b.Buttons {
			if btn.ID == "jump-chapter:0" {
				foundAliasTOC = true
			}
		}
	}
	if !foundAliasTOC {
		t.Fatalf("expected TOC chapter buttons when opening viewIDReaderTOC")
	}

	// Quick jump by chapter label "第2章"
	if _, err := h.HandleViewEvent(ctx, pluginsdk.ViewEvent{
		SessionID: "hub-toc",
		ViewID:    viewIDHub,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "reader-jump",
		Value:     "第2章",
	}); err != nil {
		t.Fatalf("reader-jump 第2章 failed: %v", err)
	}
	if got := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans).ChapterIndex; got != 1 {
		t.Fatalf("expected ChapterIndex 1 after 第2章 jump, got %d", got)
	}

	// Execute search result chapter actions
	if err := h.Execute(ctx, pluginsdk.ExecuteRequest{ActionID: "reader-next-chapter"}); err != nil {
		t.Fatalf("Execute reader-next-chapter failed: %v", err)
	}
	if got := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans).ChapterIndex; got != 2 {
		t.Fatalf("expected ChapterIndex 2 after Execute next-chapter, got %d", got)
	}
	if err := h.Execute(ctx, pluginsdk.ExecuteRequest{ActionID: "reader-prev-chapter"}); err != nil {
		t.Fatalf("Execute reader-prev-chapter failed: %v", err)
	}
	if got := h.reader.CurrentPage(36, 1, floatStyleCodeLog, langZhHans).ChapterIndex; got != 1 {
		t.Fatalf("expected ChapterIndex 1 after Execute prev-chapter, got %d", got)
	}
}

type recordingDesktop struct {
	mu         sync.Mutex
	cfg        Config
	bossHidden bool
	hasViews   bool
	applyCalls int
}

func (r *recordingDesktop) ApplyConfig(cfg Config) {
	r.mu.Lock()
	r.cfg = cfg.Normalize()
	r.applyCalls++
	r.mu.Unlock()
}
func (r *recordingDesktop) SetTheme(pluginsdk.Theme)       {}
func (r *recordingDesktop) SetLang(langCode)               {}
func (r *recordingDesktop) SetDataDir(string)              {}
func (r *recordingDesktop) SetContent(DesktopContent)      {}
func (r *recordingDesktop) SetBossHidden(hidden bool)      { r.mu.Lock(); r.bossHidden = hidden; r.mu.Unlock() }
func (r *recordingDesktop) SetHasViews(v bool)             { r.mu.Lock(); r.hasViews = v; r.mu.Unlock() }
func (r *recordingDesktop) IsBossHidden() bool             { r.mu.Lock(); defer r.mu.Unlock(); return r.bossHidden }
func (r *recordingDesktop) IsAutoHidden() bool             { return false }
func (r *recordingDesktop) Close()                         {}
func (r *recordingDesktop) HasActivity() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.ShowFloat || r.cfg.ShowTaskbar || r.bossHidden || r.hasViews
}
func (r *recordingDesktop) snapshot() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func swapDesktopForTest(h *moyuHandler) *recordingDesktop {
	if h.desktop != nil {
		h.desktop.Close()
	}
	rec := &recordingDesktop{cfg: DefaultConfig()}
	h.desktop = rec
	return rec
}

func waitForCondition(t *testing.T, timeout time.Duration, check func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if check() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestOpenedAtLoginHidesOverlaysUntilExplicitRestore(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	rec := swapDesktopForTest(h)

	host := newFakeHost(t.TempDir())
	host.cfg.OpenedAtLogin = true
	host.settings["showFloat"] = true
	host.settings["showTaskbar"] = true
	h.SetHost(host)

	waitForCondition(t, 2*time.Second, func() bool {
		cfg := h.getConfig()
		return cfg.ShowFloat && cfg.ShowTaskbar
	}, "expected persisted showFloat/showTaskbar settings to load")

	// Persisted settings stay true, while actual desktop overlays stay hidden.
	got := rec.snapshot()
	if got.ShowFloat || got.ShowTaskbar {
		t.Fatalf("expected both float and taskbar hidden on login startup, got float=%v taskbar=%v", got.ShowFloat, got.ShowTaskbar)
	}
	if active, err := h.HasActivity(context.Background()); err != nil || !active {
		t.Fatalf("expected HasActivity=true while overlays are hidden at login, got active=%v err=%v", active, err)
	}

	// Changing unrelated settings must not accidentally show the hidden overlays.
	cfgEdit := h.getConfig()
	cfgEdit.MonthlySalary = 22000
	h.applyConfigUpdates(cfgEdit, map[string]any{"monthlySalary": 22000}, 0)
	got = rec.snapshot()
	if got.ShowFloat || got.ShowTaskbar {
		t.Fatalf("unrelated setting update unhid login-suppressed overlays: %+v", got)
	}

	// Search & hub labels reflect current hidden state rather than persisted true.
	ctx := context.Background()
	results, err := h.Query(ctx, pluginsdk.Query{Text: "float", MaxResults: 10})
	if err != nil || len(results) == 0 {
		t.Fatalf("Query float failed: %v", err)
	}
	if results[0].Title != "显示桌面隐蔽浮窗条" {
		t.Fatalf("expected float query title to offer showing bar, got %q", results[0].Title)
	}
	vm, err := h.OpenView(ctx, pluginsdk.ViewOpenRequest{SessionID: "hub-login", ViewID: viewIDHub})
	if err != nil {
		t.Fatalf("OpenView hub failed: %v", err)
	}
	foundShowBtn := false
	for _, btn := range vm.HeaderActions {
		if btn.ID == "toggle-float" && btn.Title == "显示浮窗" {
			foundShowBtn = true
		}
	}
	if !foundShowBtn {
		t.Fatalf("expected hub toggle-float button to say 显示浮窗, got %+v", vm.HeaderActions)
	}
	_ = h.CloseView(ctx, pluginsdk.ViewCloseRequest{SessionID: "hub-login"})

	// First toggle-reader-bar restores float immediately without flipping persisted setting to false.
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-reader-bar"}); err != nil {
		t.Fatalf("toggle-reader-bar failed: %v", err)
	}
	got = rec.snapshot()
	if !got.ShowFloat || got.ShowTaskbar {
		t.Fatalf("expected only float restored after toggle-reader-bar, got float=%v taskbar=%v", got.ShowFloat, got.ShowTaskbar)
	}
	if !h.getConfig().ShowFloat {
		t.Fatalf("expected persisted ShowFloat to remain true")
	}

	// First toggle-taskbar restores taskbar immediately.
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-taskbar"}); err != nil {
		t.Fatalf("toggle-taskbar failed: %v", err)
	}
	got = rec.snapshot()
	if !got.ShowFloat || !got.ShowTaskbar {
		t.Fatalf("expected both float and taskbar visible after toggle-taskbar, got float=%v taskbar=%v", got.ShowFloat, got.ShowTaskbar)
	}

	// Subsequent toggle-reader-bar behaves normally and turns ShowFloat off.
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "toggle-reader-bar"}); err != nil {
		t.Fatalf("second toggle-reader-bar failed: %v", err)
	}
	if h.getConfig().ShowFloat || rec.snapshot().ShowFloat {
		t.Fatalf("expected second toggle-reader-bar to disable ShowFloat")
	}
}

func TestOpenedAtLoginBossKeyRestoresAllOverlaysInOnePress(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	rec := swapDesktopForTest(h)

	host := newFakeHost(t.TempDir())
	host.cfg.OpenedAtLogin = true
	host.settings["showFloat"] = true
	host.settings["showTaskbar"] = true
	h.SetHost(host)

	waitForCondition(t, 2*time.Second, func() bool {
		cfg := h.getConfig()
		return cfg.ShowFloat && cfg.ShowTaskbar
	}, "expected persisted settings to load")

	if got := rec.snapshot(); got.ShowFloat || got.ShowTaskbar {
		t.Fatalf("expected overlays hidden on login startup, got %+v", got)
	}

	ctx := context.Background()
	// One press of boss-key restores both float and taskbar overlays.
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "boss-key"}); err != nil {
		t.Fatalf("boss-key restore failed: %v", err)
	}
	if h.isBossHidden() {
		t.Fatalf("expected boss-key to restore login-hidden overlays instead of entering bossHidden")
	}
	if got := rec.snapshot(); !got.ShowFloat || !got.ShowTaskbar {
		t.Fatalf("expected both overlays visible after boss-key, got float=%v taskbar=%v", got.ShowFloat, got.ShowTaskbar)
	}

	// Next press of boss-key hides normally.
	if err := h.ExecuteCommand(ctx, pluginsdk.ExecuteCommandRequest{CommandID: "boss-key"}); err != nil {
		t.Fatalf("boss-key hide failed: %v", err)
	}
	if !h.isBossHidden() {
		t.Fatalf("expected boss-key to hide overlays on second press")
	}
}

func TestNormalStartupShowsConfiguredOverlays(t *testing.T) {
	h := newMoyuHandler()
	defer h.Close()
	rec := swapDesktopForTest(h)

	host := newFakeHost(t.TempDir())
	host.cfg.OpenedAtLogin = false
	host.settings["showFloat"] = true
	host.settings["showTaskbar"] = true
	h.SetHost(host)

	waitForCondition(t, 2*time.Second, func() bool {
		got := rec.snapshot()
		return got.ShowFloat && got.ShowTaskbar
	}, "expected normal startup to show configured float and taskbar overlays")
}
