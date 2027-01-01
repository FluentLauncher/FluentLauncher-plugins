package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type moyuHandler struct {
	mu           sync.Mutex
	host         pluginsdk.Host
	cfg          Config
	cfgGen       uint64
	lang         langCode
	theme        pluginsdk.Theme
	dataDir            string
	bossHidden         bool
	startupHideFloat   bool
	startupHideTaskbar bool
	savedHubTabs       []string

	feedSource     string
	feedStep       int
	lastFeedRotate time.Time
	lastAutoScroll time.Time
	lastRemind     time.Time

	dashboard *DashboardEngine
	reader    *ReaderEngine
	feeds     *FeedManager
	games     *GameManager
	desktop   DesktopController
	views     *viewManager

	saveMu       sync.Mutex
	pendingSaves map[string]any
	saveTimer    *time.Timer
	saveRunning  bool
	saveDone     chan struct{}
	selfEchoes   int
	lastSelfSave time.Time

	stopOnce sync.Once
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func newMoyuHandler() *moyuHandler {
	h := &moyuHandler{
		cfg:            DefaultConfig(),
		lang:           defaultSystemLang(),
		theme:          defaultPluginTheme(),
		feedSource:     feedSourceHN,
		lastFeedRotate: time.Now(),
		lastAutoScroll: time.Now(),
		dashboard:      NewDashboardEngine(""),
		reader:         NewReaderEngine(""),
		feeds:          NewFeedManager(),
		games:          NewGameManager(""),
		stopCh:         make(chan struct{}),
	}
	h.views = newViewManager(h)
	h.desktop = newDesktopController(DesktopCallbacks{
		OnNextPage: func() {
			h.flipReaderPage(1)
		},
		OnPrevPage: func() {
			h.flipReaderPage(-1)
		},
		OnNextChapter: func() {
			h.stepReaderChapter(1)
		},
		OnPrevChapter: func() {
			h.stepReaderChapter(-1)
		},
		OnBossKey: func() {
			h.toggleBossKey(context.Background())
		},
		OnCycleStyle: func() {
			h.cycleFloatStyle()
		},
		OnCycleMode: func() {
			h.cycleFloatMode()
		},
		OnToggleSetting: func(key string, value any) {
			h.setSettingValue(key, value)
		},
		OnOpenView: func(hwnd uintptr, viewID string) {
			h.openViewFromDesktop(hwnd, viewID)
		},
		OnOpenReaderTOC: func(hwnd uintptr) {
			h.openViewFromDesktop(hwnd, viewIDReaderTOC)
		},
		OnAutoHideChange: func(hidden bool, reason string) {
			if hidden {
				log.Printf("moyu auto-hide enabled: %s", reason)
			}
		},
	})
	h.desktop.SetTheme(h.theme)
	h.desktop.SetLang(h.lang)
	h.desktop.ApplyConfig(h.cfg)
	h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), h.cfg, h.lang))

	h.wg.Add(1)
	go h.runLoop()
	return h
}

func (h *moyuHandler) Close() {
	h.stopOnce.Do(func() {
		close(h.stopCh)
	})
	h.wg.Wait()
	h.flushPendingSaves()
	if h.desktop != nil {
		h.desktop.Close()
	}
}

func (h *moyuHandler) runLoop() {
	defer h.wg.Done()
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-h.stopCh:
			return
		case now := <-ticker.C:
			h.tick(now)
		}
	}
}

// tick executes one 1-second background cycle: updates desktop widgets,
// auto-scrolls reader / rotates feed ticker, pushes live dashboard updates,
// and checks health/off-work reminders every 30 seconds.
func (h *moyuHandler) tick(now time.Time) {
	h.mu.Lock()
	cfg := h.cfg
	lang := h.lang
	bossHidden := h.bossHidden
	feedSrc := h.feedSource
	anyOverlayVisible := !bossHidden && (h.isFloatActiveLocked() || h.isTaskbarActiveLocked())

	shouldScroll := anyOverlayVisible &&
		cfg.FloatMode == floatModeReader &&
		cfg.ReaderAutoScrollSec > 0 &&
		now.Sub(h.lastAutoScroll) >= time.Duration(cfg.ReaderAutoScrollSec)*time.Second
	if shouldScroll {
		h.lastAutoScroll = now
	}

	if cfg.FloatMode == floatModeFeed && now.Sub(h.lastFeedRotate) >= 12*time.Second {
		h.lastFeedRotate = now
		h.feedStep++
	}

	checkReminders := !bossHidden && (h.lastRemind.IsZero() || now.Sub(h.lastRemind) >= 30*time.Second)
	if checkReminders {
		h.lastRemind = now
	}
	h.mu.Unlock()

	if shouldScroll {
		h.reader.NextPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines())
		h.views.pushReaderIfOpen()
	}

	if cfg.FloatMode == floatModeFeed && cfg.EnableNetworkFeeds && anyOverlayVisible {
		if items, _ := h.feeds.Cached(feedSrc); len(items) == 0 {
			h.views.ensureFeedFetchAsync(feedSrc, false)
		}
	}

	snap := h.dashboard.Snapshot(now, cfg, lang)
	h.refreshDesktopContent(now, snap)

	if !bossHidden {
		h.views.pushDashboardTick(snap)
	}

	if checkReminders {
		if replaceID, title, msg, ok := h.dashboard.CheckReminders(now, cfg, lang); ok {
			h.notifyHost("info", title, msg, replaceID)
		}
	}
}

func (h *moyuHandler) getHost() pluginsdk.Host {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.host
}

func (h *moyuHandler) getConfig() Config {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

func (h *moyuHandler) getLang() langCode {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lang
}

func (h *moyuHandler) getFeedSource() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.feedSource == "" {
		return feedSourceHN
	}
	return h.feedSource
}

func (h *moyuHandler) setFeedSource(src string) {
	switch src {
	case feedSourceHN, feedSourceV2EX, feedSourceCustom:
	default:
		src = feedSourceHN
	}
	h.mu.Lock()
	h.feedSource = src
	h.feedStep = 0
	h.lastFeedRotate = time.Now()
	h.mu.Unlock()
}

func (h *moyuHandler) isBossHidden() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bossHidden
}

func (h *moyuHandler) effectiveDesktopConfigLocked(cfg Config) Config {
	if h.startupHideFloat {
		cfg.ShowFloat = false
	}
	if h.startupHideTaskbar {
		cfg.ShowTaskbar = false
	}
	return cfg
}

func (h *moyuHandler) isFloatActiveLocked() bool {
	return h.cfg.ShowFloat && !h.startupHideFloat
}

func (h *moyuHandler) isTaskbarActiveLocked() bool {
	return h.cfg.ShowTaskbar && !h.startupHideTaskbar
}

func (h *moyuHandler) hasStartupHiddenOverlayLocked() bool {
	return (h.startupHideFloat && h.cfg.ShowFloat) || (h.startupHideTaskbar && h.cfg.ShowTaskbar)
}

func (h *moyuHandler) isFloatVisible() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isFloatActiveLocked() && !h.bossHidden
}

func (h *moyuHandler) isTaskbarVisible() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isTaskbarActiveLocked() && !h.bossHidden
}

func (h *moyuHandler) isFloatStartupHidden() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startupHideFloat && h.cfg.ShowFloat
}

func (h *moyuHandler) isTaskbarStartupHidden() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startupHideTaskbar && h.cfg.ShowTaskbar
}

func (h *moyuHandler) canBossKeyRestoreStartup() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.bossHidden && h.hasStartupHiddenOverlayLocked() && !h.isFloatActiveLocked() && !h.isTaskbarActiveLocked()
}

func (h *moyuHandler) SetHost(host pluginsdk.Host) {
	if host == nil {
		return
	}
	hostCfg := host.Configuration()
	lang := parseLocale(hostCfg.Locale)
	h.mu.Lock()
	h.host = host
	h.lang = lang
	h.dataDir = hostCfg.DataDir
	if hostCfg.OpenedAtLogin {
		h.startupHideFloat = true
		h.startupHideTaskbar = true
	}
	initGen := h.cfgGen
	desktopCfg := h.effectiveDesktopConfigLocked(h.cfg)
	h.mu.Unlock()

	h.dashboard.SetDataDir(hostCfg.DataDir)
	h.reader.SetDataDir(hostCfg.DataDir)
	h.games.SetDataDir(hostCfg.DataDir)
	h.desktop.SetLang(lang)
	h.desktop.SetDataDir(hostCfg.DataDir)
	if hostCfg.OpenedAtLogin {
		h.desktop.ApplyConfig(desktopCfg)
	}

	go h.reloadSettings(initGen)
}

func (h *moyuHandler) SetTheme(ctx context.Context, theme pluginsdk.Theme) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	h.theme = theme
	h.mu.Unlock()
	h.desktop.SetTheme(theme)
	return nil
}

func (h *moyuHandler) LocaleChanged(_ context.Context, locale string) error {
	lang := parseLocale(locale)
	h.mu.Lock()
	h.lang = lang
	cfg := h.cfg
	h.mu.Unlock()
	h.desktop.SetLang(lang)
	h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), cfg, lang))
	h.views.pushAll()
	return nil
}

func (h *moyuHandler) SettingsChanged(_ context.Context) error {
	if h.consumeSelfSettingsEcho() {
		return nil
	}
	h.mu.Lock()
	gen := h.cfgGen
	h.mu.Unlock()
	go h.reloadSettings(gen)
	return nil
}

func (h *moyuHandler) HasActivity(_ context.Context) (bool, error) {
	h.mu.Lock()
	keepAlive := h.bossHidden || h.hasStartupHiddenOverlayLocked()
	h.mu.Unlock()
	return keepAlive || h.desktop.HasActivity() || h.views.hasSessions(), nil
}

func (h *moyuHandler) OpenView(_ context.Context, req pluginsdk.ViewOpenRequest) (pluginsdk.ViewModel, error) {
	return h.views.open(req), nil
}

func (h *moyuHandler) HandleViewEvent(ctx context.Context, event pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	return h.views.handleEvent(ctx, event)
}

func (h *moyuHandler) CloseView(_ context.Context, req pluginsdk.ViewCloseRequest) error {
	h.views.close(req.SessionID)
	return nil
}

func (h *moyuHandler) consumeSelfSettingsEcho() bool {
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

func (h *moyuHandler) reloadSettings(expectedGen uint64) {
	h.mu.Lock()
	host := h.host
	stale := h.cfgGen != expectedGen
	h.mu.Unlock()
	if stale || host == nil || !host.Supports("settings.get", 1) {
		return
	}
	h.saveMu.Lock()
	hasLocalEdits := len(h.pendingSaves) > 0 || h.saveRunning
	h.saveMu.Unlock()
	if hasLocalEdits {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := pluginsdk.GetSettings(ctx, host)
	if err != nil {
		return
	}
	h.saveMu.Lock()
	hasLocalEdits = len(h.pendingSaves) > 0 || h.saveRunning
	h.saveMu.Unlock()
	if hasLocalEdits {
		return
	}
	cfg := ParseConfig(raw)
	h.mu.Lock()
	if h.cfgGen != expectedGen {
		h.mu.Unlock()
		return
	}
	h.cfg = cfg
	if !cfg.ShowFloat {
		h.startupHideFloat = false
	}
	if !cfg.ShowTaskbar {
		h.startupHideTaskbar = false
	}
	desktopCfg := h.effectiveDesktopConfigLocked(cfg)
	lang := h.lang
	h.mu.Unlock()
	h.desktop.ApplyConfig(desktopCfg)
	h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), cfg, lang))
	h.views.pushAll()
}

func (h *moyuHandler) applyConfigUpdates(cfg Config, updates map[string]any, delay time.Duration) {
	cfg = cfg.Normalize()
	h.mu.Lock()
	h.cfg = cfg
	h.cfgGen++
	if !cfg.ShowFloat {
		h.startupHideFloat = false
	} else if _, explicit := updates["showFloat"]; explicit {
		h.startupHideFloat = false
	}
	if !cfg.ShowTaskbar {
		h.startupHideTaskbar = false
	} else if _, explicit := updates["showTaskbar"]; explicit {
		h.startupHideTaskbar = false
	}
	desktopCfg := h.effectiveDesktopConfigLocked(cfg)
	lang := h.lang
	h.mu.Unlock()
	h.desktop.ApplyConfig(desktopCfg)
	h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), cfg, lang))
	if len(updates) > 0 {
		h.enqueueSettingsSave(updates, delay)
	}
}

func (h *moyuHandler) setSettingValue(key string, value any) {
	cfg := h.getConfig()
	updates := map[string]any{}
	switch key {
	case "showFloat":
		if b, ok := value.(bool); ok {
			cfg.ShowFloat = b
			updates[key] = b
		}
	case "showTaskbar":
		if b, ok := value.(bool); ok {
			cfg.ShowTaskbar = b
			updates[key] = b
		}
	case "floatMode":
		if s, ok := value.(string); ok {
			cfg.FloatMode = s
			updates[key] = s
		}
	case "floatStyle":
		if s, ok := value.(string); ok {
			cfg.FloatStyle = s
			updates[key] = s
		}
	case "lockPosition":
		if b, ok := value.(bool); ok {
			cfg.LockPosition = b
			updates[key] = b
		}
	case "clickThrough":
		if b, ok := value.(bool); ok {
			cfg.ClickThrough = b
			updates[key] = b
		}
	case "excludeFromCapture":
		if b, ok := value.(bool); ok {
			cfg.ExcludeFromCapture = b
			updates[key] = b
		}
	case "autoHideMeeting":
		if b, ok := value.(bool); ok {
			cfg.AutoHideMeeting = b
			updates[key] = b
		}
	}
	if len(updates) > 0 {
		h.applyConfigUpdates(cfg, updates, 0)
		h.views.pushAll()
	}
}

func (h *moyuHandler) toggleBoolSetting(key string) bool {
	h.mu.Lock()
	cfg := h.cfg
	var next bool
	persist := true
	switch key {
	case "showFloat":
		if h.startupHideFloat && cfg.ShowFloat {
			h.startupHideFloat = false
			next = true
			persist = false
		} else {
			h.startupHideFloat = false
			next = !cfg.ShowFloat
			cfg.ShowFloat = next
		}
	case "showTaskbar":
		if h.startupHideTaskbar && cfg.ShowTaskbar {
			h.startupHideTaskbar = false
			next = true
			persist = false
		} else {
			h.startupHideTaskbar = false
			next = !cfg.ShowTaskbar
			cfg.ShowTaskbar = next
		}
	case "clickThrough":
		next = !cfg.ClickThrough
		cfg.ClickThrough = next
	case "lockPosition":
		next = !cfg.LockPosition
		cfg.LockPosition = next
	case "showSalary":
		next = !cfg.ShowSalary
		cfg.ShowSalary = next
	default:
		h.mu.Unlock()
		return false
	}
	h.mu.Unlock()
	var updates map[string]any
	if persist {
		updates = map[string]any{key: next}
	}
	h.applyConfigUpdates(cfg, updates, 0)
	h.views.pushAll()
	return next
}

func (h *moyuHandler) cycleFloatStyle() string {
	cfg := h.getConfig()
	next := cycleFloatStyle(cfg.FloatStyle)
	cfg.FloatStyle = next
	updates := map[string]any{"floatStyle": next}
	h.applyConfigUpdates(cfg, updates, 0)
	h.views.pushAll()
	return next
}

func (h *moyuHandler) cycleFloatMode() string {
	cfg := h.getConfig()
	next := cycleFloatMode(cfg.FloatMode)
	cfg.FloatMode = next
	updates := map[string]any{"floatMode": next}
	h.applyConfigUpdates(cfg, updates, 0)
	h.views.pushAll()
	return next
}

func (h *moyuHandler) enqueueSettingsSave(updates map[string]any, delay time.Duration) {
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

func (h *moyuHandler) startSaveWorkerLocked() {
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

			h.saveMu.Lock()
			h.selfEchoes++
			h.lastSelfSave = time.Now()
			h.saveMu.Unlock()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := pluginsdk.SetSettings(ctx, host, batch, true)
			cancel()
			if err != nil {
				// Fallback to per-key SetSetting for older hosts that may not accept batch values.
				for k, v := range batch {
					h.saveMu.Lock()
					h.selfEchoes++
					h.lastSelfSave = time.Now()
					h.saveMu.Unlock()
					c, cancelOne := context.WithTimeout(context.Background(), 2*time.Second)
					e := pluginsdk.SetSetting(c, host, k, v, true)
					cancelOne()
					if e != nil {
						h.saveMu.Lock()
						if h.selfEchoes > 0 {
							h.selfEchoes--
						}
						h.saveMu.Unlock()
					}
				}
			}
		}
	}()
}

func (h *moyuHandler) flushPendingSaves() {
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

func (h *moyuHandler) notifyHost(kind, title, msg, replaceID string) {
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

func (h *moyuHandler) openViewFromDesktop(hwnd uintptr, viewID string) {
	host := h.getHost()
	if host == nil || !host.Supports("view.open", 1) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := pluginsdk.OpenDesktopView(ctx, host, viewID, hwnd); err != nil {
			log.Printf("open moyu view %s from desktop: %v", viewID, err)
		}
	}()
}

func (h *moyuHandler) openHostViewAsync(viewID string, params map[string]string, detached bool) {
	host := h.getHost()
	if host == nil || !host.Supports("view.open", 1) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := pluginsdk.OpenHostView(ctx, host, viewID, params, detached); err != nil {
			log.Printf("open moyu view %s: %v", viewID, err)
		}
	}()
}

func (h *moyuHandler) flipReaderPage(delta int) ReaderPage {
	cfg := h.getConfig()
	lang := h.getLang()
	var page ReaderPage
	if delta >= 0 {
		page = h.reader.NextPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines())
	} else {
		page = h.reader.PrevPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines())
	}
	h.mu.Lock()
	h.lastAutoScroll = time.Now()
	h.mu.Unlock()
	h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), cfg, lang))
	h.views.pushReaderIfOpen()
	return page
}

func (h *moyuHandler) stepReaderChapter(delta int) (ChapterInfo, bool) {
	ch, moved := h.reader.StepChapter(delta)
	if !moved {
		return ch, false
	}
	cfg := h.getConfig()
	now := time.Now()
	h.mu.Lock()
	h.lastAutoScroll = now
	h.mu.Unlock()
	h.refreshDesktopContent(now, h.dashboard.Snapshot(now, cfg, h.getLang()))
	h.views.pushReaderIfOpen()
	return ch, true
}

func (h *moyuHandler) refreshDesktopContent(now time.Time, snap DashboardSnapshot) {
	if h.desktop == nil {
		return
	}
	cfg := h.getConfig()
	lang := h.getLang()
	content := h.buildDesktopContent(now, cfg, lang, snap)
	h.desktop.SetContent(content)
}

func (h *moyuHandler) buildDesktopContent(_ time.Time, cfg Config, lang langCode, snap DashboardSnapshot) DesktopContent {
	switch cfg.FloatMode {
	case floatModeCountdown:
		line := snap.CompactBarText
		if line == "" {
			line = fmt.Sprintf("%s · %s", snap.PhaseLabel, formatShortDuration(snap.OffWorkRemaining))
		}
		subtitle := snap.PhaseLabel
		if cfg.ShowSalary && cfg.MonthlySalary > 0 {
			subtitle = fmt.Sprintf("%s · ¥%.2f", snap.PhaseLabel, snap.TodayEarned)
		}
		if cfg.FloatStyle == floatStyleCodeLog {
			line = formatCodeLogLine("sched", line)
		}
		return DesktopContent{
			Lines:       []string{line},
			TaskbarText: snap.CompactBarText,
			Subtitle:    subtitle,
			Mode:        floatModeCountdown,
			Disguised:   cfg.FloatStyle == floatStyleCodeLog,
		}
	case floatModeFeed:
		h.mu.Lock()
		src := h.feedSource
		step := h.feedStep
		h.mu.Unlock()
		ticker := h.feeds.CurrentTicker(src, step)
		if ticker == "" {
			ticker = tr(lang, "暂无热榜缓存，打开独立面板刷新", "暫無熱榜快取，開啟獨立面板重新整理", "No cached headlines, open Hub to refresh")
		}
		line := ticker
		if cfg.FloatStyle == floatStyleCodeLog {
			line = formatCodeLogLine("sync", ticker)
		}
		return DesktopContent{
			Lines:       []string{line},
			TaskbarText: ticker,
			Subtitle:    feedSourceLabel(src, lang),
			Mode:        floatModeFeed,
			Disguised:   cfg.FloatStyle == floatStyleCodeLog,
		}
	default:
		page := h.reader.CurrentPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines(), cfg.FloatStyle, lang)
		lines, taskbar := h.reader.FormatForBar(page, cfg.FloatStyle)
		if len(lines) == 0 && page.BarPlain != "" {
			lines = []string{page.BarPlain}
		}
		if taskbar == "" {
			taskbar = page.BarPlain
		}
		return DesktopContent{
			Lines:       lines,
			TaskbarText: taskbar,
			Subtitle:    fmt.Sprintf("%s %.0f%%", page.BookTitle, page.ProgressPct),
			Mode:        floatModeReader,
			Disguised:   cfg.FloatStyle == floatStyleCodeLog,
		}
	}
}

// toggleBossKey implements the boss-key hide/restore state machine:
//   - Hiding: records all active moyu-hub sessions & their tabs, closes them on
//     the host, hides desktop overlays, and pauses paid slacking timer.
//   - Restoring: restores desktop overlays, and if bossRestoreHub is enabled
//     and hub was open before hiding, reopens it on its previous tab.
func (h *moyuHandler) toggleBossKey(_ context.Context) bool {
	hasHub := h.views.hasHubSessions()
	h.mu.Lock()
	if !h.bossHidden && h.hasStartupHiddenOverlayLocked() && !h.isFloatActiveLocked() && !h.isTaskbarActiveLocked() && !hasHub {
		h.startupHideFloat = false
		h.startupHideTaskbar = false
		cfg := h.cfg
		desktopCfg := h.effectiveDesktopConfigLocked(cfg)
		lang := h.lang
		h.mu.Unlock()
		h.desktop.ApplyConfig(desktopCfg)
		h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), cfg, lang))
		h.views.pushAll()
		return false
	}
	hiding := !h.bossHidden
	h.bossHidden = hiding
	cfg := h.cfg
	var savedTabs []string
	if !hiding {
		savedTabs = append([]string(nil), h.savedHubTabs...)
		h.savedHubTabs = nil
	}
	h.mu.Unlock()

	if hiding {
		captured := h.views.detachHubSessions()
		tabs := make([]string, 0, len(captured))
		for _, s := range captured {
			tabs = append(tabs, s.activeTab)
		}
		h.mu.Lock()
		h.savedHubTabs = tabs
		h.mu.Unlock()

		h.desktop.SetBossHidden(true)
		h.dashboard.PauseSlacking(time.Now())

		if host := h.getHost(); host != nil && host.Supports("view.close", 1) {
			for _, s := range captured {
				sid := s.sessionID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					_ = pluginsdk.CloseHostView(ctx, host, sid)
				}()
			}
		}
		return true
	}

	h.desktop.SetBossHidden(false)
	h.refreshDesktopContent(time.Now(), h.dashboard.Snapshot(time.Now(), cfg, h.getLang()))
	if cfg.BossRestoreHub && len(savedTabs) > 0 {
		for _, tab := range savedTabs {
			params := map[string]string(nil)
			if tab != "" {
				params = map[string]string{"tab": tab}
			}
			h.openHostViewAsync(viewIDHub, params, true)
		}
	}
	return false
}

func (h *moyuHandler) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	cfg := h.getConfig()
	if !cfg.EnableSearchResults {
		return []pluginsdk.Result{}, nil
	}
	lang := h.getLang()
	snap := h.dashboard.Snapshot(now, cfg, lang)
	calendar := h.dashboard.FormatCopyableCalendar(snap, cfg, lang)
	page := h.reader.CurrentPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines(), cfg.FloatStyle, lang)
	bossHidden := h.isBossHidden()

	type queryEntry struct {
		result   pluginsdk.Result
		keywords string
		core     bool
	}

	countdownTitle := fmt.Sprintf("%s · %s", snap.PhaseLabel, formatShortDuration(snap.OffWorkRemaining))
	if snap.Phase == "after_work" || snap.Phase == "weekend" || snap.Phase == "holiday" {
		countdownTitle = fmt.Sprintf("%s · %s", tr(lang, "摸鱼看板", "摸魚看板", "Moyu Dashboard"), snap.PhaseLabel)
	}
	var subParts []string
	if cfg.ShowSalary && cfg.MonthlySalary > 0 {
		subParts = append(subParts, fmt.Sprintf("%s ¥%.2f", tr(lang, "今日已赚", "今日已賺", "Today"), snap.TodayEarned))
	}
	subParts = append(subParts,
		fmt.Sprintf("%s %dd", tr(lang, "周末", "週末", "Weekend"), snap.DaysToWeekend),
		fmt.Sprintf("%s %dd", tr(lang, "发薪", "發薪", "Payday"), snap.DaysToPayday),
	)
	if snap.NextHolidayName != "" {
		subParts = append(subParts, fmt.Sprintf("%s %dd", snap.NextHolidayName, snap.DaysToHoliday))
	}

	slackingActionTitle := tr(lang, "开始带薪摸鱼计时", "開始帶薪摸魚計時", "Start Paid Break Timer")
	if snap.SlackingActive {
		slackingActionTitle = tr(lang, "暂停带薪摸鱼计时", "暫停帶薪摸魚計時", "Pause Paid Break Timer")
	}

	floatTitle := tr(lang, "显示桌面隐蔽浮窗条", "顯示桌面隱蔽浮窗條", "Show Stealth Floating Bar")
	if h.isFloatVisible() {
		floatTitle = tr(lang, "隐藏桌面隐蔽浮窗条", "隱藏桌面隱蔽浮窗條", "Hide Stealth Floating Bar")
	}
	taskbarTitle := tr(lang, "显示任务栏摸鱼条", "顯示工作列摸魚條", "Show Taskbar Strip")
	if h.isTaskbarVisible() {
		taskbarTitle = tr(lang, "隐藏任务栏摸鱼条", "隱藏工作列摸魚條", "Hide Taskbar Strip")
	}
	bossTitle := tr(lang, "老板键：一键隐身", "老闆鍵：一鍵隱身", "Boss Key: Hide All")
	if bossHidden || (h.canBossKeyRestoreStartup() && !h.views.hasHubSessions()) {
		bossTitle = tr(lang, "老板键：恢复摸鱼状态", "老闆鍵：恢復摸魚狀態", "Boss Key: Restore")
	}

	readerLine := strings.TrimSpace(page.BarPlain)
	if readerLine == "" {
		readerLine = tr(lang, "回车翻下一页或打开隐蔽阅读器", "Enter 翻下一頁或開啟隱蔽閱讀器", "Press Enter for next page or open Reader")
	}

	entries := []queryEntry{
		{
			core:     true,
			keywords: "countdown dashboard calendar salary offwork 摸鱼 下班 倒计时 薪资 看板 日历 带薪",
			result: pluginsdk.Result{
				ID:          "countdown",
				Title:       countdownTitle,
				Subtitle:    strings.Join(subParts, " · "),
				PreviewText: calendar,
				Actions: []pluginsdk.Action{
					pluginsdk.NewOpenViewAction("open-hub", tr(lang, "打开摸鱼独立面板", "開啟摸魚獨立面板", "Open Moyu Hub"), viewIDHub, map[string]string{"tab": hubTabDashboard}, true),
					{ID: "toggle-float", Title: floatTitle, Kind: pluginsdk.KindInvoke},
					{ID: "boss-key", Title: bossTitle, Kind: pluginsdk.KindInvoke},
					{ID: "copy-calendar", Title: tr(lang, "复制摸鱼日历", "複製摸魚日曆", "Copy Moyu Calendar"), Kind: pluginsdk.KindCopyText, Value: calendar},
					{ID: "toggle-slacking", Title: slackingActionTitle, Kind: pluginsdk.KindInvoke},
					pluginsdk.NewOpenViewAction("open-settings", tr(lang, "摸鱼设置", "摸魚設定", "Moyu Settings"), viewIDSettings, nil, true),
				},
			},
		},
		{
			core:     true,
			keywords: "reader book novel txt md epub 小说 阅读 书架 翻页",
			result: pluginsdk.Result{
				ID:          "reader",
				Title:       fmt.Sprintf("%s · %s (%.1f%%)", tr(lang, "隐蔽阅读", "隱蔽閱讀", "Stealth Reader"), page.BookTitle, page.ProgressPct),
				Subtitle:    readerLine,
				PreviewText: page.DetailText,
				Actions: []pluginsdk.Action{
					pluginsdk.NewOpenViewAction("open-reader", tr(lang, "打开书架阅读（目录/跳转/导入）", "開啟書架閱讀（目錄/跳轉/匯入）", "Open Reader Window"), viewIDHub, map[string]string{"tab": hubTabReader}, true),
					pluginsdk.NewOpenViewAction("open-reader-toc", tr(lang, "打开章节目录与跳转", "開啟章節目錄與跳轉", "Open Chapters & Jump"), viewIDHub, map[string]string{"tab": hubTabReader, "toc": "1"}, true),
					{ID: "reader-import", Title: tr(lang, "导入本地书籍（可多选 TXT/MD/EPUB）", "匯入本機書籍（可多選 TXT/MD/EPUB）", "Import Local Books"), Kind: pluginsdk.KindInvoke},
					{ID: "reader-next-chapter", Title: tr(lang, "下一章", "下一章", "Next Chapter"), Kind: pluginsdk.KindInvoke},
					{ID: "reader-prev-chapter", Title: tr(lang, "上一章", "上一章", "Previous Chapter"), Kind: pluginsdk.KindInvoke},
					{ID: "reader-next", Title: tr(lang, "翻下一页", "翻下一頁", "Next Page"), Kind: pluginsdk.KindInvoke},
					{ID: "reader-prev", Title: tr(lang, "翻上一页", "翻上一頁", "Previous Page"), Kind: pluginsdk.KindInvoke},
					{ID: "float-reader-mode", Title: tr(lang, "发送到浮窗阅读", "傳送到浮窗閱讀", "Send to Floating Bar"), Kind: pluginsdk.KindInvoke},
				},
			},
		},
		{
			keywords: "float bar disguise style clickthrough 浮窗 隐蔽 伪装 穿透",
			result: pluginsdk.Result{
				ID:       "toggle-float",
				Title:    floatTitle,
				Subtitle: fmt.Sprintf("%s · %s · %s: %v", floatModeLabel(cfg.FloatMode, lang), floatStyleLabel(cfg.FloatStyle, lang), tr(lang, "鼠标穿透", "滑鼠穿透", "Click-Through"), cfg.ClickThrough),
				Actions: []pluginsdk.Action{
					{ID: "toggle-float", Title: floatTitle, Kind: pluginsdk.KindInvoke},
					{ID: "cycle-style", Title: tr(lang, "切换浮窗伪装皮肤", "切換浮窗偽裝皮膚", "Cycle Disguise Style"), Kind: pluginsdk.KindInvoke},
					{ID: "toggle-clickthrough", Title: tr(lang, "切换浮窗鼠标穿透", "切換浮窗滑鼠穿透", "Toggle Click-Through"), Kind: pluginsdk.KindInvoke},
				},
			},
		},
		{
			keywords: "taskbar 任务栏 内嵌",
			result: pluginsdk.Result{
				ID:       "toggle-taskbar",
				Title:    taskbarTitle,
				Subtitle: tr(lang, "在 Win11 任务栏空白区嵌入单行摸鱼条", "在 Win11 工作列空白區嵌入單行摸魚條", "Embed a single-line strip inside Win11 taskbar"),
				Actions: []pluginsdk.Action{
					{ID: "toggle-taskbar", Title: taskbarTitle, Kind: pluginsdk.KindInvoke},
				},
			},
		},
		{
			keywords: "boss hide panic stealth 老板 老板键 隐身 恢复",
			result: pluginsdk.Result{
				ID:       "boss-key",
				Title:    bossTitle,
				Subtitle: tr(lang, "瞬隐所有浮窗、关闭独立面板并暂停计时（可无损恢复）", "瞬隱所有浮窗、關閉獨立面板並暫停計時（可無損恢復）", "Hide overlays, close hub, pause timer (restorable)"),
				Actions: []pluginsdk.Action{
					{ID: "boss-key", Title: bossTitle, Kind: pluginsdk.KindInvoke},
				},
			},
		},
		{
			keywords: "game games 2048 xiuxian wordle news feed rss hn v2ex 游戏 小游戏 修仙 猜词 热榜 新闻",
			result: pluginsdk.Result{
				ID:       "games-feeds",
				Title:    tr(lang, "轻热榜与极简小游戏", "輕熱榜與極簡小遊戲", "Light Feeds & Mini-Games"),
				Subtitle: tr(lang, "Hacker News / V2EX / RSS · 2048 / 摸鱼修仙 / 猜词", "Hacker News / V2EX / RSS · 2048 / 摸魚修仙 / 猜詞", "Hacker News / V2EX / RSS · 2048 / Xiuxian / Wordle"),
				Actions: []pluginsdk.Action{
					pluginsdk.NewOpenViewAction("open-games", tr(lang, "打开小游戏", "開啟小遊戲", "Open Mini-Games"), viewIDHub, map[string]string{"tab": hubTabGames}, true),
					pluginsdk.NewOpenViewAction("open-feeds", tr(lang, "打开轻热榜", "開啟輕熱榜", "Open Light Feeds"), viewIDHub, map[string]string{"tab": hubTabFeeds}, true),
					pluginsdk.NewOpenViewAction("open-settings", tr(lang, "摸鱼设置", "摸魚設定", "Moyu Settings"), viewIDSettings, nil, true),
				},
			},
		},
	}

	filter := strings.ToLower(strings.TrimSpace(q.Text))
	results := make([]pluginsdk.Result, 0, len(entries))
	if filter != "" {
		for _, e := range entries {
			hay := strings.ToLower(e.result.ID + " " + e.result.Title + " " + e.result.Subtitle + " " + e.keywords)
			if strings.Contains(hay, filter) {
				results = append(results, e.result)
			}
		}
	}
	// When user typed only plugin trigger keyword (e.g. moyu/my/摸鱼) or empty,
	// return either the 2 core entries (compact mode) or all 6 entries.
	if len(results) == 0 {
		for _, e := range entries {
			if cfg.CompactSearchResults && !e.core {
				continue
			}
			results = append(results, e.result)
		}
	}
	if q.MaxResults > 0 && len(results) > q.MaxResults {
		results = results[:q.MaxResults]
	}
	return results, nil
}

func (h *moyuHandler) Execute(ctx context.Context, req pluginsdk.ExecuteRequest) error {
	switch req.ActionID {
	case "toggle-float":
		h.toggleBoolSetting("showFloat")
	case "toggle-taskbar":
		h.toggleBoolSetting("showTaskbar")
	case "toggle-clickthrough":
		h.toggleBoolSetting("clickThrough")
	case "cycle-style":
		h.cycleFloatStyle()
	case "boss-key":
		h.toggleBossKey(ctx)
	case "reader-next":
		h.flipReaderPage(1)
	case "reader-prev":
		h.flipReaderPage(-1)
	case "reader-next-chapter":
		h.stepReaderChapter(1)
	case "reader-prev-chapter":
		h.stepReaderChapter(-1)
	case "reader-import":
		h.views.importBookSync(ctx)
		h.views.pushReaderIfOpen()
	case "float-reader-mode":
		cfg := h.getConfig()
		cfg.FloatMode = floatModeReader
		cfg.ShowFloat = true
		h.applyConfigUpdates(cfg, map[string]any{"floatMode": floatModeReader, "showFloat": true}, 0)
		h.views.pushAll()
	case "toggle-slacking":
		h.dashboard.ToggleSlacking(time.Now())
		h.views.pushDashboardNow()
	default:
		return fmt.Errorf("unknown action %q", req.ActionID)
	}
	return nil
}

func (h *moyuHandler) ExecuteCommand(ctx context.Context, req pluginsdk.ExecuteCommandRequest) error {
	lang := h.getLang()
	switch req.CommandID {
	case "boss-key":
		h.toggleBossKey(ctx)
	case "open-hub":
		if host := h.getHost(); host != nil && host.Supports("view.open", 1) {
			return pluginsdk.OpenHostView(ctx, host, viewIDHub, nil, true)
		}
		return fmt.Errorf("%s", tr(lang, "宿主不支持独立视图", "宿主不支援獨立檢視", "Host does not support views"))
	case "toggle-reader-bar":
		h.toggleBoolSetting("showFloat")
	case "toggle-taskbar":
		h.toggleBoolSetting("showTaskbar")
	case "reader-next":
		h.flipReaderPage(1)
	case "reader-prev":
		h.flipReaderPage(-1)
	case "reader-next-chapter":
		h.stepReaderChapter(1)
	case "reader-prev-chapter":
		h.stepReaderChapter(-1)
	case "toggle-disguise":
		next := h.cycleFloatStyle()
		h.notifyHost("info", tr(lang, "浮窗皮肤：", "浮窗皮膚：", "Bar Style: ")+floatStyleLabel(next, lang), "", "moyu-style")
	case "toggle-clickthrough":
		next := h.toggleBoolSetting("clickThrough")
		msg := tr(lang, "浮窗鼠标穿透已关闭", "浮窗滑鼠穿透已關閉", "Click-through disabled")
		if next {
			msg = tr(lang, "浮窗鼠标穿透已开启", "浮窗滑鼠穿透已開啟", "Click-through enabled")
		}
		h.notifyHost("info", msg, "", "moyu-clickthrough")
	default:
		return fmt.Errorf("unknown command %q", req.CommandID)
	}
	return nil
}

func formatShortDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(math.Round(d.Seconds()))
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func formatProgressBar(progress float64, width int) string {
	if width <= 0 {
		width = 20
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	filled := int(math.Round(progress * float64(width)))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func formatCodeLogLine(tag, text string) string {
	return fmt.Sprintf("[%s] [%s] %s", time.Now().Format("15:04:05"), tag, text)
}

func floatModeLabel(mode string, lang langCode) string {
	switch mode {
	case floatModeCountdown:
		return tr(lang, "倒计时与薪资", "倒數與薪資", "Countdown & Salary")
	case floatModeFeed:
		return tr(lang, "轻热榜轮播", "輕熱榜輪播", "Feed Ticker")
	default:
		return tr(lang, "隐蔽阅读", "隱蔽閱讀", "Stealth Reader")
	}
}

func floatStyleLabel(style string, lang langCode) string {
	switch style {
	case floatStyleTransparent:
		return tr(lang, "透明纯文", "透明純文", "Transparent Text")
	case floatStyleCard:
		return tr(lang, "主题卡片", "主題卡片", "Theme Card")
	default:
		return tr(lang, "代码日志伪装", "程式碼日誌偽裝", "Code Log Disguise")
	}
}

func feedSourceLabel(src string, lang langCode) string {
	switch src {
	case feedSourceV2EX:
		return tr(lang, "V2EX 热议", "V2EX 熱議", "V2EX Hot")
	case feedSourceCustom:
		return tr(lang, "自定义 RSS", "自訂 RSS", "Custom RSS")
	default:
		return "Hacker News"
	}
}

func parseFeedSourceLabel(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "v2ex"):
		return feedSourceV2EX
	case strings.Contains(l, "rss"), strings.Contains(l, "自"):
		return feedSourceCustom
	default:
		return feedSourceHN
	}
}
