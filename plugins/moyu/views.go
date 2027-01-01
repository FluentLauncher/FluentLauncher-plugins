package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type viewSession struct {
	sessionID          string
	viewID             string
	activeTab          string
	readerSearch       string
	readerTOC          bool
	readerTOCPage      int
	readerJumpDraft    string
	readerJumpFeedback string
	selectedFeed       string
	feedLoading        bool
	feedError          string
	wordleDraft        string
	wordleFeedback     string
}

type viewManager struct {
	mu       sync.Mutex
	sessions map[string]*viewSession
	handler  *moyuHandler
	fetching map[string]bool
}

func newViewManager(h *moyuHandler) *viewManager {
	return &viewManager{
		sessions: make(map[string]*viewSession),
		handler:  h,
		fetching: make(map[string]bool),
	}
}

func (v *viewManager) hasSessions() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.sessions) > 0
}

func (v *viewManager) hasHubSessions() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, s := range v.sessions {
		if s.viewID == viewIDHub {
			return true
		}
	}
	return false
}

func (v *viewManager) syncDesktopHasViewsLocked() {
	if v.handler.desktop != nil {
		v.handler.desktop.SetHasViews(len(v.sessions) > 0)
	}
}

// detachHubSessions removes and returns all active moyu-hub sessions (used by boss-key).
func (v *viewManager) detachHubSessions() []viewSession {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []viewSession
	for id, s := range v.sessions {
		if s.viewID == viewIDHub {
			out = append(out, *s)
			delete(v.sessions, id)
		}
	}
	v.syncDesktopHasViewsLocked()
	return out
}

func (v *viewManager) open(req pluginsdk.ViewOpenRequest) pluginsdk.ViewModel {
	viewID := req.ViewID
	tab := req.Params["tab"]
	openTOC := req.Params["toc"] == "1" || strings.EqualFold(req.Params["toc"], "true")

	switch viewID {
	case "", viewIDHub:
		viewID = viewIDHub
		tab = normalizeHubTab(tab)
	case viewIDReader:
		viewID = viewIDHub
		tab = hubTabReader
	case viewIDReaderTOC:
		viewID = viewIDHub
		tab = hubTabReader
		openTOC = true
	case viewIDSettings:
		tab = normalizeSettingsTab(tab)
	default:
		viewID = viewIDHub
		tab = normalizeHubTab(tab)
	}

	sess := &viewSession{
		sessionID: req.SessionID,
		viewID:    viewID,
		activeTab: tab,
		readerTOC: viewID == viewIDHub && tab == hubTabReader && openTOC,
	}
	if sess.readerTOC {
		chapters := v.handler.reader.Chapters()
		cfg := v.handler.getConfig()
		page := v.handler.reader.CurrentPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines(), cfg.FloatStyle, v.handler.getLang())
		for i, ch := range chapters {
			if ch.Index == page.ChapterIndex {
				sess.readerTOCPage = i / readerTOCPageSize
				break
			}
		}
	}
	v.mu.Lock()
	v.sessions[req.SessionID] = sess
	v.syncDesktopHasViewsLocked()
	cp := *sess
	v.mu.Unlock()

	if viewID == viewIDHub && tab == hubTabFeeds {
		v.ensureFeedFetchAsync(v.handler.getFeedSource(), false)
	}

	cfg := v.handler.getConfig()
	snap := v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang())
	return v.buildModel(&cp, cfg, snap)
}

func (v *viewManager) close(sessionID string) {
	v.mu.Lock()
	delete(v.sessions, sessionID)
	v.syncDesktopHasViewsLocked()
	v.mu.Unlock()
}

func (v *viewManager) renderSession(sessionID string) pluginsdk.ViewEventResult {
	v.mu.Lock()
	sess, ok := v.sessions[sessionID]
	if !ok {
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{}
	}
	cp := *sess
	v.mu.Unlock()
	cfg := v.handler.getConfig()
	snap := v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang())
	vm := v.buildModel(&cp, cfg, snap)
	return pluginsdk.ViewEventResult{View: &vm}
}

func (v *viewManager) pushDashboardTick(snap DashboardSnapshot) {
	host := v.handler.getHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	v.mu.Lock()
	var targets []viewSession
	for _, s := range v.sessions {
		if s.viewID == viewIDHub && s.activeTab == hubTabDashboard {
			targets = append(targets, *s)
		}
	}
	v.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	cfg := v.handler.getConfig()
	for i := range targets {
		vm := v.buildModel(&targets[i], cfg, snap)
		v.sendViewUpdateAsync(host, targets[i].sessionID, vm)
	}
}

func (v *viewManager) pushDashboardNow() {
	cfg := v.handler.getConfig()
	snap := v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang())
	v.pushDashboardTick(snap)
}

func (v *viewManager) pushReaderIfOpen() {
	host := v.handler.getHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	v.mu.Lock()
	var targets []viewSession
	for _, s := range v.sessions {
		if s.viewID == viewIDHub && s.activeTab == hubTabReader {
			targets = append(targets, *s)
		}
	}
	v.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	cfg := v.handler.getConfig()
	snap := v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang())
	for i := range targets {
		vm := v.buildModel(&targets[i], cfg, snap)
		v.sendViewUpdateAsync(host, targets[i].sessionID, vm)
	}
}

func (v *viewManager) pushFeedsIfOpen() {
	host := v.handler.getHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	v.mu.Lock()
	var targets []viewSession
	for _, s := range v.sessions {
		if s.viewID == viewIDHub && s.activeTab == hubTabFeeds {
			targets = append(targets, *s)
		}
	}
	v.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	cfg := v.handler.getConfig()
	snap := v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang())
	for i := range targets {
		vm := v.buildModel(&targets[i], cfg, snap)
		v.sendViewUpdateAsync(host, targets[i].sessionID, vm)
	}
}

func (v *viewManager) pushAll() {
	host := v.handler.getHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	v.mu.Lock()
	if len(v.sessions) == 0 {
		v.mu.Unlock()
		return
	}
	targets := make([]viewSession, 0, len(v.sessions))
	for _, s := range v.sessions {
		targets = append(targets, *s)
	}
	v.mu.Unlock()

	cfg := v.handler.getConfig()
	snap := v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang())
	for i := range targets {
		vm := v.buildModel(&targets[i], cfg, snap)
		v.sendViewUpdateAsync(host, targets[i].sessionID, vm)
	}
}

func (v *viewManager) sendViewUpdateAsync(host pluginsdk.Host, sid string, vm pluginsdk.ViewModel) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		defer cancel()
		if err := pluginsdk.UpdateHostView(ctx, host, sid, vm); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "session") {
				v.close(sid)
			}
		}
	}()
}

func (v *viewManager) ensureFeedFetchAsync(source string, force bool) {
	cfg := v.handler.getConfig()
	if !cfg.EnableNetworkFeeds {
		return
	}
	if !force {
		if items, ts := v.handler.feeds.Cached(source); len(items) > 0 && time.Since(ts) < 5*time.Minute {
			return
		}
	}
	v.mu.Lock()
	if v.fetching[source] {
		v.mu.Unlock()
		return
	}
	v.fetching[source] = true
	for _, s := range v.sessions {
		if s.viewID == viewIDHub && s.activeTab == hubTabFeeds {
			s.feedLoading = true
			s.feedError = ""
		}
	}
	v.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		_, err := v.handler.feeds.Fetch(ctx, source, cfg, force)

		v.mu.Lock()
		delete(v.fetching, source)
		for _, s := range v.sessions {
			if s.viewID == viewIDHub && s.activeTab == hubTabFeeds {
				s.feedLoading = false
				if err != nil {
					s.feedError = err.Error()
				} else {
					s.feedError = ""
				}
			}
		}
		v.mu.Unlock()
		v.pushFeedsIfOpen()
	}()
}

func (v *viewManager) handleEvent(ctx context.Context, event pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	v.mu.Lock()
	sess, ok := v.sessions[event.SessionID]
	if !ok {
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{Close: true}, nil
	}
	viewID := sess.viewID
	v.mu.Unlock()

	if viewID == viewIDSettings {
		return v.handleSettingsEvent(ctx, event)
	}
	return v.handleHubEvent(ctx, event)
}

func (v *viewManager) handleHubEvent(ctx context.Context, event pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	v.mu.Lock()
	sess, ok := v.sessions[event.SessionID]
	if !ok {
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{Close: true}, nil
	}

	switch event.Type {
	case pluginsdk.ViewEventTab:
		sess.activeTab = normalizeHubTab(event.TargetID)
		needFeed := sess.activeTab == hubTabFeeds
		v.mu.Unlock()
		if needFeed {
			v.ensureFeedFetchAsync(v.handler.getFeedSource(), false)
		}
		return v.renderSession(event.SessionID), nil

	case pluginsdk.ViewEventSearch:
		if sess.activeTab == hubTabReader {
			sess.readerSearch = event.Value
			sess.readerTOCPage = 0
		}
		v.mu.Unlock()
		return v.renderSession(event.SessionID), nil

	case pluginsdk.ViewEventInput:
		switch sess.activeTab {
		case hubTabGames:
			sess.wordleDraft = strings.TrimSpace(event.Value)
		case hubTabReader:
			sess.readerJumpDraft = strings.TrimSpace(event.Value)
		}
		v.mu.Unlock()
		return pluginsdk.ViewEventResult{}, nil

	case pluginsdk.ViewEventSelect:
		switch sess.activeTab {
		case hubTabReader:
			sess.readerTOC = false
			sess.readerTOCPage = 0
			sess.readerJumpFeedback = ""
			v.mu.Unlock()
			if err := v.handler.reader.SelectBook(event.TargetID); err == nil {
				cfg := v.handler.getConfig()
				v.handler.refreshDesktopContent(time.Now(), v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang()))
			}
			return v.renderSession(event.SessionID), nil
		case hubTabFeeds:
			sess.selectedFeed = event.TargetID
			v.mu.Unlock()
			return v.renderSession(event.SessionID), nil
		}
		v.mu.Unlock()
		return v.renderSession(event.SessionID), nil

	case pluginsdk.ViewEventDropdown:
		v.mu.Unlock()
		switch event.TargetID {
		case "reader-chapter":
			v.jumpChapterByDropdown(event.Value)
		case "feed-source":
			src := parseFeedSourceLabel(event.Value)
			v.handler.setFeedSource(src)
			v.mu.Lock()
			if s, exists := v.sessions[event.SessionID]; exists {
				s.selectedFeed = ""
				s.feedError = ""
			}
			v.mu.Unlock()
			v.ensureFeedFetchAsync(src, false)
		case "game-select":
			v.handler.games.SelectGame(parseGameLabel(event.Value))
		}
		return v.renderSession(event.SessionID), nil

	case pluginsdk.ViewEventAction:
		wordleDraft := sess.wordleDraft
		readerJumpDraft := sess.readerJumpDraft
		selectedFeed := sess.selectedFeed
		v.mu.Unlock()
		return v.handleHubAction(ctx, event, wordleDraft, readerJumpDraft, selectedFeed)
	}

	v.mu.Unlock()
	return v.renderSession(event.SessionID), nil
}

func (v *viewManager) handleHubAction(ctx context.Context, event pluginsdk.ViewEvent, wordleDraft, readerJumpDraft, selectedFeed string) (pluginsdk.ViewEventResult, error) {
	lang := v.handler.getLang()
	target := event.TargetID

	if strings.HasPrefix(target, "jump-offset:") {
		if off, err := strconv.Atoi(strings.TrimPrefix(target, "jump-offset:")); err == nil {
			v.handler.reader.JumpOffset(off)
			v.mu.Lock()
			if s, ok := v.sessions[event.SessionID]; ok {
				s.readerTOC = false
				s.readerJumpFeedback = ""
			}
			v.mu.Unlock()
			cfg := v.handler.getConfig()
			v.handler.refreshDesktopContent(time.Now(), v.handler.dashboard.Snapshot(time.Now(), cfg, lang))
		}
		return v.renderSession(event.SessionID), nil
	}
	if strings.HasPrefix(target, "jump-chapter:") {
		if chIdx, err := strconv.Atoi(strings.TrimPrefix(target, "jump-chapter:")); err == nil {
			v.handler.reader.JumpChapter(chIdx)
			v.mu.Lock()
			if s, ok := v.sessions[event.SessionID]; ok {
				s.readerTOC = false
				s.readerJumpFeedback = ""
			}
			v.mu.Unlock()
			cfg := v.handler.getConfig()
			v.handler.refreshDesktopContent(time.Now(), v.handler.dashboard.Snapshot(time.Now(), cfg, lang))
		}
		return v.renderSession(event.SessionID), nil
	}

	switch target {
	// Common header actions
	case "boss-key":
		hidden := v.handler.toggleBossKey(ctx)
		if hidden {
			return pluginsdk.ViewEventResult{Close: true}, nil
		}
		return v.renderSession(event.SessionID), nil
	case "toggle-float":
		v.handler.toggleBoolSetting("showFloat")
		return v.renderSession(event.SessionID), nil
	case "open-settings":
		if host := v.handler.getHost(); host != nil && host.Supports("view.open", 1) {
			if err := pluginsdk.OpenHostView(ctx, host, viewIDSettings, nil, true); err != nil {
				v.handler.notifyHost("error", tr(lang, "无法打开设置", "無法開啟設定", "Cannot open settings"), err.Error(), "moyu-settings")
			}
		}
		return pluginsdk.ViewEventResult{}, nil

	// Dashboard actions
	case "toggle-slacking":
		v.handler.dashboard.ToggleSlacking(time.Now())
		return v.renderSession(event.SessionID), nil
	case "reset-slacking":
		v.handler.dashboard.ResetSlacking(time.Now())
		return v.renderSession(event.SessionID), nil
	case "copy-calendar":
		cfg := v.handler.getConfig()
		snap := v.handler.dashboard.Snapshot(time.Now(), cfg, lang)
		text := v.handler.dashboard.FormatCopyableCalendar(snap, cfg, lang)
		if host := v.handler.getHost(); host != nil {
			_ = pluginsdk.WriteClipboardText(ctx, host, text)
			v.handler.notifyHost("success", tr(lang, "已复制摸鱼日历", "已複製摸魚日曆", "Moyu calendar copied"), "", "moyu-copy")
		}
		return pluginsdk.ViewEventResult{}, nil

	// Reader actions
	case "reader-prev":
		v.handler.flipReaderPage(-1)
		return v.renderSession(event.SessionID), nil
	case "reader-next":
		v.handler.flipReaderPage(1)
		return v.renderSession(event.SessionID), nil
	case "reader-prev-chapter":
		if _, moved := v.handler.stepReaderChapter(-1); !moved {
			v.setReaderFeedback(event.SessionID, tr(lang, "已经是第一章", "已經是第一章", "Already at first chapter"))
		} else {
			v.setReaderFeedback(event.SessionID, "")
		}
		return v.renderSession(event.SessionID), nil
	case "reader-next-chapter":
		if _, moved := v.handler.stepReaderChapter(1); !moved {
			v.setReaderFeedback(event.SessionID, tr(lang, "已经是最后一章", "已經是最後一章", "Already at last chapter"))
		} else {
			v.setReaderFeedback(event.SessionID, "")
		}
		return v.renderSession(event.SessionID), nil
	case "reader-toggle-toc":
		chapters := v.handler.reader.Chapters()
		cfg := v.handler.getConfig()
		page := v.handler.reader.CurrentPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines(), cfg.FloatStyle, lang)
		v.mu.Lock()
		if s, ok := v.sessions[event.SessionID]; ok {
			s.readerTOC = !s.readerTOC
			if s.readerTOC {
				curPos := 0
				for i, ch := range chapters {
					if ch.Index == page.ChapterIndex {
						curPos = i
						break
					}
				}
				s.readerTOCPage = curPos / readerTOCPageSize
			}
		}
		v.mu.Unlock()
		return v.renderSession(event.SessionID), nil
	case "reader-toc-first":
		v.setReaderTOCPage(event.SessionID, 0)
		return v.renderSession(event.SessionID), nil
	case "reader-toc-prev":
		v.stepReaderTOCPage(event.SessionID, -1)
		return v.renderSession(event.SessionID), nil
	case "reader-toc-next":
		v.stepReaderTOCPage(event.SessionID, 1)
		return v.renderSession(event.SessionID), nil
	case "reader-toc-last":
		v.setReaderTOCPage(event.SessionID, 1<<20)
		return v.renderSession(event.SessionID), nil
	case "reader-jump":
		raw := strings.TrimSpace(event.Value)
		if raw == "" {
			raw = readerJumpDraft
		}
		fb := v.executeReaderJump(raw, lang)
		v.mu.Lock()
		if s, ok := v.sessions[event.SessionID]; ok {
			s.readerJumpDraft = ""
			s.readerJumpFeedback = fb
			s.readerTOC = false
		}
		v.mu.Unlock()
		return v.renderSession(event.SessionID), nil
	case "reader-send-float":
		cfg := v.handler.getConfig()
		cfg.FloatMode = floatModeReader
		cfg.ShowFloat = true
		v.handler.applyConfigUpdates(cfg, map[string]any{"floatMode": floatModeReader, "showFloat": true}, 0)
		v.handler.notifyHost("info", tr(lang, "已切换到浮窗阅读模式", "已切換到浮窗閱讀模式", "Switched bar to reader mode"), "", "moyu-mode")
		return v.renderSession(event.SessionID), nil
	case "reader-remove":
		activeID := v.handler.reader.ActiveBookID()
		if err := v.handler.reader.RemoveBook(activeID); err != nil {
			v.handler.notifyHost("error", tr(lang, "无法移除书籍", "無法移除書籍", "Cannot remove book"), err.Error(), "moyu-reader")
		} else {
			cfg := v.handler.getConfig()
			v.handler.refreshDesktopContent(time.Now(), v.handler.dashboard.Snapshot(time.Now(), cfg, lang))
		}
		return v.renderSession(event.SessionID), nil
	case "reader-import":
		v.importBookSync(ctx)
		return v.renderSession(event.SessionID), nil

	// Feed actions
	case "feed-refresh":
		v.ensureFeedFetchAsync(v.handler.getFeedSource(), true)
		return v.renderSession(event.SessionID), nil
	case "feed-send-float":
		cfg := v.handler.getConfig()
		cfg.FloatMode = floatModeFeed
		cfg.ShowFloat = true
		v.handler.applyConfigUpdates(cfg, map[string]any{"floatMode": floatModeFeed, "showFloat": true}, 0)
		v.handler.notifyHost("info", tr(lang, "已发送热榜到浮窗轮播", "已傳送熱榜到浮窗輪播", "Sent feed headlines to floating bar"), "", "moyu-mode")
		return v.renderSession(event.SessionID), nil
	case "feed-open-url":
		src := v.handler.getFeedSource()
		items, _ := v.handler.feeds.Cached(src)
		if item := findFeedItem(items, selectedFeed); item != nil && item.URL != "" {
			if host := v.handler.getHost(); host != nil && host.Supports("shell.open", 1) {
				if err := pluginsdk.OpenShell(ctx, host, item.URL); err != nil {
					v.handler.notifyHost("error", tr(lang, "打开链接失败", "開啟連結失敗", "Failed to open link"), err.Error(), "moyu-feed-open")
				}
			}
		}
		return pluginsdk.ViewEventResult{}, nil

	// Game selector actions
	case "game-select-2048":
		v.handler.games.SelectGame(GameID2048)
		return v.renderSession(event.SessionID), nil
	case "game-select-xiuxian":
		v.handler.games.SelectGame(GameIDXiuxian)
		return v.renderSession(event.SessionID), nil
	case "game-select-wordle":
		v.handler.games.SelectGame(GameIDWordle)
		return v.renderSession(event.SessionID), nil

	// 2048 actions
	case "game-2048-up":
		v.handler.games.Move2048("up")
		return v.renderSession(event.SessionID), nil
	case "game-2048-down":
		v.handler.games.Move2048("down")
		return v.renderSession(event.SessionID), nil
	case "game-2048-left":
		v.handler.games.Move2048("left")
		return v.renderSession(event.SessionID), nil
	case "game-2048-right":
		v.handler.games.Move2048("right")
		return v.renderSession(event.SessionID), nil
	case "game-2048-undo":
		v.handler.games.Move2048("undo")
		return v.renderSession(event.SessionID), nil
	case "game-2048-reset":
		v.handler.games.Move2048("reset")
		return v.renderSession(event.SessionID), nil

	// Xiuxian actions
	case "game-xx-meditate", "game-xx-breakthrough", "game-xx-explore", "game-xx-reset":
		act := strings.TrimPrefix(target, "game-xx-")
		cfg := v.handler.getConfig()
		snap := v.handler.dashboard.Snapshot(time.Now(), cfg, lang)
		v.handler.games.XiuxianAction(act, int(snap.TotalSlackingToday.Seconds()))
		return v.renderSession(event.SessionID), nil

	// Wordle actions
	case "game-wordle-guess":
		guess := strings.TrimSpace(event.Value)
		if guess == "" {
			guess = wordleDraft
		}
		if guess != "" {
			fb := v.handler.games.GuessWordle(guess)
			v.mu.Lock()
			if s, ok := v.sessions[event.SessionID]; ok {
				s.wordleDraft = ""
				s.wordleFeedback = fb
			}
			v.mu.Unlock()
		}
		return v.renderSession(event.SessionID), nil
	case "game-wordle-reset":
		v.handler.games.ResetWordle()
		v.mu.Lock()
		if s, ok := v.sessions[event.SessionID]; ok {
			s.wordleDraft = ""
			s.wordleFeedback = ""
		}
		v.mu.Unlock()
		return v.renderSession(event.SessionID), nil
	}

	return v.renderSession(event.SessionID), nil
}

// importBookSync calls dialogs.open synchronously inside the active viewEvent
// interaction context so the host permits the native file picker. Supports selecting
// multiple local books at once.
func (v *viewManager) importBookSync(ctx context.Context) {
	host := v.handler.getHost()
	lang := v.handler.getLang()
	if host == nil || !host.Supports("dialogs.open", 1) {
		v.handler.notifyHost("error", tr(lang, "宿主不支持文件对话框", "宿主不支援檔案對話方塊", "Host does not support file dialogs"), "", "moyu-import")
		return
	}
	paths, err := pluginsdk.OpenFileDialog(ctx, host, pluginsdk.OpenDialogOptions{
		Title:    tr(lang, "导入本地电子书（可多选 TXT / MD / EPUB）", "匯入本機電子書（可多選 TXT / MD / EPUB）", "Import Local Books (Multi-select TXT / MD / EPUB)"),
		Multiple: true,
		Filters: []pluginsdk.FileFilter{
			{Name: tr(lang, "电子书与文本", "電子書與文字", "Books & Text"), Extensions: []string{"txt", "md", "markdown", "epub"}},
		},
	})
	if err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "cancel") {
			v.handler.notifyHost("error", tr(lang, "打开文件选择器失败", "開啟檔案選擇器失敗", "File picker failed"), err.Error(), "moyu-import")
		}
		return
	}
	if len(paths) == 0 {
		return
	}

	var (
		imported int
		failed   int
		firstErr error
		lastMeta BookMeta
	)
	for _, p := range paths {
		meta, importErr := v.handler.reader.ImportFile(p)
		if importErr != nil {
			failed++
			if firstErr == nil {
				firstErr = importErr
			}
			continue
		}
		imported++
		lastMeta = meta
	}

	if imported == 0 {
		msg := ""
		if firstErr != nil {
			msg = firstErr.Error()
		}
		v.handler.notifyHost("error", tr(lang, "导入失败", "匯入失敗", "Import failed"), msg, "moyu-import")
		return
	}

	_ = v.handler.reader.SelectBook(lastMeta.ID)
	cfg := v.handler.getConfig()
	v.handler.refreshDesktopContent(time.Now(), v.handler.dashboard.Snapshot(time.Now(), cfg, lang))

	switch {
	case imported == 1 && failed == 0:
		v.handler.notifyHost("success", tr(lang, "已导入书籍", "已匯入書籍", "Book imported"), lastMeta.Title, "moyu-import")
	case failed == 0:
		v.handler.notifyHost("success",
			fmt.Sprintf(tr(lang, "已批量导入 %d 本书籍", "已批次匯入 %d 本書籍", "Imported %d books"), imported),
			fmt.Sprintf("%s%s", tr(lang, "当前已切换至：", "目前已切換至：", "Active: "), lastMeta.Title),
			"moyu-import")
	default:
		msg := lastMeta.Title
		if firstErr != nil {
			msg = firstErr.Error()
		}
		v.handler.notifyHost("warning",
			fmt.Sprintf(tr(lang, "已导入 %d 本，%d 本失败", "已匯入 %d 本，%d 本失敗", "Imported %d, %d failed"), imported, failed),
			msg,
			"moyu-import")
	}
}

func (v *viewManager) jumpChapterByDropdown(selected string) {
	chapters := v.handler.reader.Chapters()
	if len(chapters) == 0 {
		return
	}
	for i, ch := range chapters {
		if formatChapterOption(i, ch) == selected || ch.Title == selected {
			v.handler.reader.JumpChapter(ch.Index)
			cfg := v.handler.getConfig()
			v.handler.refreshDesktopContent(time.Now(), v.handler.dashboard.Snapshot(time.Now(), cfg, v.handler.getLang()))
			return
		}
	}
}

func (v *viewManager) buildModel(sess *viewSession, cfg Config, snap DashboardSnapshot) pluginsdk.ViewModel {
	if sess.viewID == viewIDSettings {
		return v.buildSettingsModel(sess, cfg)
	}
	lang := v.handler.getLang()
	tab := normalizeHubTab(sess.activeTab)

	floatLabel := tr(lang, "显示浮窗", "顯示浮窗", "Show Bar")
	if v.handler.isFloatVisible() {
		floatLabel = tr(lang, "隐藏浮窗", "隱藏浮窗", "Hide Bar")
	}

	vm := pluginsdk.ViewModel{
		ViewID:     viewIDHub,
		Title:      tr(lang, "主面板", "主面板", "Hub"),
		Subtitle:   fmt.Sprintf("%s · %s", snap.PhaseLabel, floatStyleLabel(cfg.FloatStyle, lang)),
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		StatusText: snap.Now.Format("15:04:05"),
		Tabs: []pluginsdk.ViewTab{
			{ID: hubTabDashboard, Title: tr(lang, "摸鱼看板", "摸魚看板", "Dashboard")},
			{ID: hubTabReader, Title: tr(lang, "隐蔽阅读", "隱蔽閱讀", "Reader")},
			{ID: hubTabFeeds, Title: tr(lang, "轻热榜", "輕熱榜", "Feeds")},
			{ID: hubTabGames, Title: tr(lang, "小游戏", "小遊戲", "Games")},
		},
		ActiveTab: tab,
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "boss-key", Title: tr(lang, "老板键", "老闆鍵", "Boss Key"), Tone: "danger"},
			{ID: "toggle-float", Title: floatLabel},
			{ID: "open-settings", Title: tr(lang, "设置", "設定", "Settings")},
		},
	}

	switch tab {
	case hubTabReader:
		v.populateReaderView(&vm, sess, cfg, lang)
	case hubTabFeeds:
		v.populateFeedsView(&vm, sess, cfg, lang)
	case hubTabGames:
		v.populateGamesView(&vm, sess, lang)
	default:
		v.populateDashboardView(&vm, cfg, snap, lang)
	}
	return vm
}

func (v *viewManager) populateDashboardView(vm *pluginsdk.ViewModel, cfg Config, snap DashboardSnapshot, lang langCode) {
	vm.Layout = pluginsdk.ViewLayoutCard
	calendar := v.handler.dashboard.FormatCopyableCalendar(snap, cfg, lang)

	progressPct := snap.WorkProgress * 100
	if progressPct < 0 {
		progressPct = 0
	}
	if progressPct > 100 {
		progressPct = 100
	}
	statusBody := fmt.Sprintf("%s  ·  %s %s\n%s  %.1f%%",
		snap.PhaseLabel,
		tr(lang, "距下班", "距下班", "Off work in"),
		formatShortDuration(snap.OffWorkRemaining),
		formatProgressBar(snap.WorkProgress, 24),
		progressPct,
	)
	if snap.LunchRemaining > 0 && snap.Phase == "working" {
		statusBody += fmt.Sprintf("\n%s %s", tr(lang, "距午休", "距午休", "Lunch in"), formatShortDuration(snap.LunchRemaining))
	}

	salaryText := tr(lang, "已隐藏薪资显示", "已隱藏薪資顯示", "Salary hidden")
	if cfg.ShowSalary && cfg.MonthlySalary > 0 {
		salaryText = fmt.Sprintf("%s ¥%.2f\n%s ¥%.2f\n%s ¥%.4f/s",
			tr(lang, "今日已赚", "今日已賺", "Today"), snap.TodayEarned,
			tr(lang, "本月已赚", "本月已賺", "Month"), snap.MonthEarned,
			tr(lang, "实时流速", "即時流速", "Rate"), snap.SalaryPerSecond,
		)
	}

	countdownText := fmt.Sprintf("%s %d %s\n%s %d %s",
		tr(lang, "距周末", "距週末", "Weekend in"), snap.DaysToWeekend, tr(lang, "天", "天", "d"),
		tr(lang, "距发薪", "距發薪", "Payday in"), snap.DaysToPayday, tr(lang, "天", "天", "d"),
	)
	if snap.NextHolidayName != "" {
		countdownText += fmt.Sprintf("\n%s %s %d %s",
			tr(lang, "下个假期", "下個假期", "Holiday"), snap.NextHolidayName, snap.DaysToHoliday, tr(lang, "天", "天", "d"))
	}

	slackState := tr(lang, "已暂停", "已暫停", "Paused")
	if snap.SlackingActive {
		slackState = tr(lang, "计时中", "計時中", "Running")
	}
	slackingText := fmt.Sprintf("%s · %s\n%s %s",
		slackState, formatShortDuration(snap.SlackingElapsed),
		tr(lang, "今日累计", "今日累計", "Today"), formatShortDuration(snap.TotalSlackingToday),
	)
	if cfg.ShowSalary && cfg.MonthlySalary > 0 {
		slackingText += fmt.Sprintf("\n%s ¥%.2f", tr(lang, "摸鱼已赚", "摸魚已賺", "Break earned"), snap.TotalSlackingEarn)
	}

	toggleSlackTitle := tr(lang, "开始带薪摸鱼", "開始帶薪摸魚", "Start Paid Break")
	if snap.SlackingActive {
		toggleSlackTitle = tr(lang, "暂停带薪摸鱼", "暫停帶薪摸魚", "Pause Paid Break")
	}

	vm.Blocks = []pluginsdk.ViewBlock{
		{
			Kind:       pluginsdk.BlockSection,
			Title:      snap.CalendarDateLine,
			Text:       statusBody,
			Muted:      snap.DailyQuote,
			Selectable: true,
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "dashboard-stats",
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				{Kind: pluginsdk.BlockSection, Title: tr(lang, "薪资进度", "薪資進度", "Earnings"), Text: salaryText, Selectable: true},
				{Kind: pluginsdk.BlockSection, Title: tr(lang, "假期与发薪", "假期與發薪", "Countdowns"), Text: countdownText, Selectable: true},
			},
		},
		{
			Kind:       pluginsdk.BlockSection,
			Title:      tr(lang, "带薪摸鱼计时", "帶薪摸魚計時", "Paid Break Timer"),
			Text:       slackingText,
			Selectable: true,
		},
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "toggle-slacking", Title: toggleSlackTitle},
				{ID: "reset-slacking", Title: tr(lang, "重置摸鱼计时", "重設摸魚計時", "Reset Timer")},
				{ID: "copy-calendar", Title: tr(lang, "复制摸鱼日历", "複製摸魚日曆", "Copy Calendar"), Icon: pluginsdk.IconCopy},
			},
		},
		{
			Kind:       pluginsdk.BlockSection,
			Title:      tr(lang, "摸鱼日历预览", "摸魚日曆預覽", "Calendar Preview"),
			Text:       calendar,
			Selectable: true,
		},
	}
}

const readerTOCPageSize = 20

func (v *viewManager) setReaderFeedback(sessionID, msg string) {
	v.mu.Lock()
	if s, ok := v.sessions[sessionID]; ok {
		s.readerJumpFeedback = msg
	}
	v.mu.Unlock()
}

func (v *viewManager) setReaderTOCPage(sessionID string, page int) {
	v.mu.Lock()
	if s, ok := v.sessions[sessionID]; ok {
		if page < 0 {
			page = 0
		}
		s.readerTOCPage = page
	}
	v.mu.Unlock()
}

func (v *viewManager) stepReaderTOCPage(sessionID string, delta int) {
	v.mu.Lock()
	if s, ok := v.sessions[sessionID]; ok {
		next := s.readerTOCPage + delta
		if next < 0 {
			next = 0
		}
		s.readerTOCPage = next
	}
	v.mu.Unlock()
}

// executeReaderJump supports jumping by:
// - percentage: "35%", "35.5%"
// - chapter number: "第12章", "12章", "c12", "#12", or plain "12" (within chapter count)
// - character offset: "@12000" or plain number exceeding chapter count
// - chapter title / full-text keyword fallback
func (v *viewManager) executeReaderJump(raw string, lang langCode) string {
	q := strings.TrimSpace(raw)
	if q == "" {
		return tr(lang, "请输入跳转目标，例如：35%、第12章、12 或 @5000", "請輸入跳轉目標，例如：35%、第12章、12 或 @5000", "Enter target: 35%, ch 12, 12, or @5000")
	}

	cfg := v.handler.getConfig()
	chapters := v.handler.reader.Chapters()
	refresh := func() ReaderPage {
		now := time.Now()
		v.handler.refreshDesktopContent(now, v.handler.dashboard.Snapshot(now, cfg, lang))
		return v.handler.reader.CurrentPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines(), cfg.FloatStyle, lang)
	}

	// 1. Percentage: e.g. "35%" or "35.5%"
	if strings.HasSuffix(q, "%") {
		numStr := strings.TrimSpace(strings.TrimSuffix(q, "%"))
		if pct, err := strconv.ParseFloat(numStr, 64); err == nil {
			v.handler.reader.JumpPercent(pct)
			p := refresh()
			return fmt.Sprintf("%s %.1f%% (%s)", tr(lang, "已跳转到", "已跳轉到", "Jumped to"), p.ProgressPct, p.ChapterTitle)
		}
	}

	// 2. Explicit offset: "@12000"
	if strings.HasPrefix(q, "@") {
		if off, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(q, "@"))); err == nil {
			v.handler.reader.JumpOffset(off)
			p := refresh()
			return fmt.Sprintf("%s @%d (%.1f%%)", tr(lang, "已跳转到", "已跳轉到", "Jumped to"), p.Offset, p.ProgressPct)
		}
	}

	// 3. Chapter number forms: "第12章", "12章", "ch 12", "c12", "#12", or plain integer
	if num, explicitChapter, ok := parseJumpNumber(q); ok {
		if len(chapters) > 0 && (explicitChapter || (num >= 1 && num <= len(chapters))) {
			idx := clampInt(num-1, 0, len(chapters)-1)
			v.handler.reader.JumpChapter(chapters[idx].Index)
			p := refresh()
			return fmt.Sprintf("%s %d. %s (%.1f%%)", tr(lang, "已跳转到", "已跳轉到", "Jumped to"), idx+1, p.ChapterTitle, p.ProgressPct)
		}
		v.handler.reader.JumpOffset(num)
		p := refresh()
		return fmt.Sprintf("%s @%d (%.1f%%)", tr(lang, "已跳转到", "已跳轉到", "Jumped to"), p.Offset, p.ProgressPct)
	}

	// 4. Match chapter title first
	lowerQ := strings.ToLower(q)
	for i, ch := range chapters {
		if strings.Contains(strings.ToLower(ch.Title), lowerQ) {
			v.handler.reader.JumpChapter(ch.Index)
			p := refresh()
			return fmt.Sprintf("%s %d. %s (%.1f%%)", tr(lang, "已跳转到", "已跳轉到", "Jumped to"), i+1, p.ChapterTitle, p.ProgressPct)
		}
	}

	// 5. Fallback to full-text search first hit
	if hits := v.handler.reader.Search(q, 1); len(hits) > 0 {
		v.handler.reader.JumpOffset(hits[0].Offset)
		p := refresh()
		return fmt.Sprintf("%s \"%s\" (%.1f%%)", tr(lang, "已定位到", "已定位到", "Located"), q, p.ProgressPct)
	}

	return fmt.Sprintf("%s %q", tr(lang, "未找到匹配章节或正文：", "未找到符合章節或正文：", "No matching chapter or text: "), q)
}

func parseJumpNumber(s string) (num int, explicitChapter bool, ok bool) {
	cleaned := strings.TrimSpace(s)
	if n, err := strconv.Atoi(cleaned); err == nil {
		return n, false, true
	}
	low := strings.ToLower(cleaned)
	for _, prefix := range []string{"第", "chapter", "ch.", "ch", "c", "#"} {
		if strings.HasPrefix(low, prefix) {
			rest := strings.TrimSpace(cleaned[len(prefix):])
			for _, suffix := range []string{"章", "回", "节", "節", "卷"} {
				rest = strings.TrimSpace(strings.TrimSuffix(rest, suffix))
			}
			if n, err := strconv.Atoi(rest); err == nil {
				return n, true, true
			}
		}
	}
	for _, suffix := range []string{"章", "回", "节", "節", "卷"} {
		if strings.HasSuffix(cleaned, suffix) {
			rest := strings.TrimSpace(strings.TrimSuffix(cleaned, suffix))
			if n, err := strconv.Atoi(rest); err == nil {
				return n, true, true
			}
		}
	}
	return 0, false, false
}

func (v *viewManager) populateReaderView(vm *pluginsdk.ViewModel, sess *viewSession, cfg Config, lang langCode) {
	vm.Layout = pluginsdk.ViewLayoutListDetail
	if sess.readerTOC {
		vm.SearchPlaceholder = tr(lang, "筛选章节目录标题...", "篩選章節目錄標題...", "Filter chapter titles...")
	} else {
		vm.SearchPlaceholder = tr(lang, "在当前书中全文搜索...", "在目前書中全文搜尋...", "Search in active book...")
	}
	vm.SearchValue = sess.readerSearch

	vm.InlineInputLabel = tr(lang, "快速跳转（支持 35%、第12章、章号、@字符位置 或 章节关键词）", "快速跳轉（支援 35%、第12章、章號、@字元位置 或 章節關鍵字）", "Quick Jump (35%, ch 12, #12, @offset, or keyword)")
	vm.InlineInputPlaceholder = tr(lang, "例如：35% 或 第12章", "例如：35% 或 第12章", "e.g. 35% or ch 12")
	vm.InlineInputValue = sess.readerJumpDraft
	vm.InlineInputSubmitID = "reader-jump"
	vm.InlineInputSubmitTitle = tr(lang, "跳转", "跳轉", "Jump")

	books := v.handler.reader.Books()
	activeID := v.handler.reader.ActiveBookID()
	var activeFormat string
	items := make([]pluginsdk.ViewListItem, 0, len(books))
	for _, b := range books {
		pct := 0.0
		if b.TotalChars > 0 {
			pct = float64(b.CurrentOffset) / float64(b.TotalChars) * 100
		}
		if b.ID == activeID {
			activeFormat = b.Format
		}
		items = append(items, pluginsdk.ViewListItem{
			ID:       b.ID,
			Title:    b.Title,
			Subtitle: strings.ToUpper(b.Format),
			Badge:    fmt.Sprintf("%.0f%%", pct),
		})
	}
	vm.Items = items
	vm.SelectedItemID = activeID

	chapters := v.handler.reader.Chapters()
	page := v.handler.reader.CurrentPage(cfg.ReaderCharsPerPage, cfg.EffectiveFloatLines(), cfg.FloatStyle, lang)
	if len(chapters) > 0 {
		opts, curVal := buildChapterDropdownOptions(chapters, page.ChapterIndex)
		vm.Dropdowns = []pluginsdk.ViewDropdown{
			{
				ID:      "reader-chapter",
				Label:   tr(lang, "章节", "章節", "Chapter"),
				Value:   curVal,
				Options: opts,
			},
		}
	}

	tocBtnTitle := fmt.Sprintf("%s (%d)", tr(lang, "章节目录", "章節目錄", "Chapters"), len(chapters))
	if sess.readerTOC {
		tocBtnTitle = tr(lang, "返回正文", "返回正文", "Back to Text")
	}

	vm.HeaderActions = append([]pluginsdk.ViewButton{
		{ID: "reader-import", Title: tr(lang, "导入书籍（可多选）", "匯入書籍（可多選）", "Import Books"), Icon: pluginsdk.IconBook},
		{ID: "reader-toggle-toc", Title: tocBtnTitle},
	}, vm.HeaderActions...)

	chapterLabel := page.ChapterTitle
	if chapterLabel == "" {
		chapterLabel = page.BookTitle
	}
	bodyText := page.DetailText
	if bodyText == "" {
		bodyText = strings.Join(page.Lines, "\n")
	}

	blocks := []pluginsdk.ViewBlock{
		{
			Kind:     pluginsdk.BlockHeading,
			Title:    chapterLabel,
			Subtitle: fmt.Sprintf("%s · %d / %d", page.BookTitle, page.Offset, page.TotalRunes),
			Badges: []string{
				fmt.Sprintf("%.1f%%", page.ProgressPct),
				fmt.Sprintf("%s %d/%d", tr(lang, "章", "章", "Ch"), min(page.ChapterIndex+1, max(1, len(chapters))), max(1, len(chapters))),
				strings.ToUpper(activeFormat),
			},
		},
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "reader-prev-chapter", Title: tr(lang, "上一章", "上一章", "Prev Ch"), Disabled: len(chapters) <= 1 || page.ChapterIndex <= 0},
				{ID: "reader-prev", Title: tr(lang, "上一页", "上一頁", "Prev Page")},
				{ID: "reader-next", Title: tr(lang, "下一页", "下一頁", "Next Page")},
				{ID: "reader-next-chapter", Title: tr(lang, "下一章", "下一章", "Next Ch"), Disabled: len(chapters) <= 1 || page.ChapterIndex >= len(chapters)-1},
				{ID: "reader-send-float", Title: tr(lang, "浮窗阅读", "浮窗閱讀", "Send to Bar")},
				{ID: "reader-remove", Title: tr(lang, "移除本书", "移除本書", "Remove"), Icon: pluginsdk.IconTrash, Disabled: activeFormat == "builtin"},
			},
		},
	}

	if fb := strings.TrimSpace(sess.readerJumpFeedback); fb != "" {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  pluginsdk.BlockCallout,
			Tone:  "info",
			Title: fb,
		})
	}

	if sess.readerTOC {
		filter := strings.ToLower(strings.TrimSpace(sess.readerSearch))
		filtered := make([]ChapterInfo, 0, len(chapters))
		for _, ch := range chapters {
			if filter == "" || strings.Contains(strings.ToLower(ch.Title), filter) {
				filtered = append(filtered, ch)
			}
		}
		if len(filtered) == 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  pluginsdk.BlockCallout,
				Tone:  "info",
				Title: tr(lang, "未找到匹配章节", "未找到符合章節", "No matching chapters"),
			})
		} else {
			totalPages := (len(filtered) + readerTOCPageSize - 1) / readerTOCPageSize
			tocPage := clampInt(sess.readerTOCPage, 0, totalPages-1)
			start := tocPage * readerTOCPageSize
			end := min(len(filtered), start+readerTOCPageSize)

			tocButtons := make([]pluginsdk.ViewButton, 0, end-start)
			for _, ch := range filtered[start:end] {
				pct := 0.0
				if page.TotalRunes > 0 {
					pct = float64(ch.Offset) / float64(page.TotalRunes) * 100
				}
				prefix := ""
				if ch.Index == page.ChapterIndex {
					prefix = "✓ "
				}
				label := fmt.Sprintf("%s%d. %s (%.0f%%)", prefix, ch.Index+1, ch.Title, pct)
				tocButtons = append(tocButtons, pluginsdk.ViewButton{
					ID:    fmt.Sprintf("jump-chapter:%d", ch.Index),
					Title: label,
				})
			}

			blocks = append(blocks,
				pluginsdk.ViewBlock{
					Kind:  pluginsdk.BlockSection,
					Title: fmt.Sprintf("%s (%d / %d %s · %d %s)", tr(lang, "章节目录", "章節目錄", "Table of Contents"), tocPage+1, totalPages, tr(lang, "页", "頁", "p"), len(filtered), tr(lang, "章", "章", "ch")),
					Muted: tr(lang, "点击任意章节立即跳转；可在上方搜索框筛选章节名，或在下方输入百分比/章号直达。", "點擊任意章節立即跳轉；可在上方搜尋框篩選章節名，或在下方輸入百分比/章號直達。", "Click any chapter to jump; filter titles above or jump by % / chapter # below."),
				},
				pluginsdk.ViewBlock{
					Kind:    pluginsdk.BlockButtons,
					Buttons: tocButtons,
				},
			)
			if totalPages > 1 {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind: pluginsdk.BlockButtons,
					Buttons: []pluginsdk.ViewButton{
						{ID: "reader-toc-first", Title: tr(lang, "首页", "首頁", "First"), Disabled: tocPage == 0},
						{ID: "reader-toc-prev", Title: tr(lang, "上一页目录", "上一頁目錄", "Prev TOC"), Disabled: tocPage == 0},
						{ID: "reader-toc-next", Title: tr(lang, "下一页目录", "下一頁目錄", "Next TOC"), Disabled: tocPage >= totalPages-1},
						{ID: "reader-toc-last", Title: tr(lang, "末页", "末頁", "Last"), Disabled: tocPage >= totalPages-1},
					},
				})
			}
		}
		vm.Blocks = blocks
		return
	}

	if q := strings.TrimSpace(sess.readerSearch); q != "" {
		hits := v.handler.reader.Search(q, 8)
		if len(hits) == 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  pluginsdk.BlockCallout,
				Tone:  "info",
				Title: tr(lang, "未找到匹配片段", "未找到符合片段", "No matching excerpts"),
			})
		} else {
			var hitLines []string
			var jumpButtons []pluginsdk.ViewButton
			for i, hit := range hits {
				hitLines = append(hitLines, fmt.Sprintf("%d. [%d] %s", i+1, hit.Offset, hit.Snippet))
				if i < 6 {
					jumpButtons = append(jumpButtons, pluginsdk.ViewButton{
						ID:    fmt.Sprintf("jump-offset:%d", hit.Offset),
						Title: fmt.Sprintf("#%d", i+1),
					})
				}
			}
			blocks = append(blocks,
				pluginsdk.ViewBlock{
					Kind:       pluginsdk.BlockSection,
					Title:      fmt.Sprintf("%s (%d)", tr(lang, "搜索结果", "搜尋結果", "Search Hits"), len(hits)),
					Text:       strings.Join(hitLines, "\n"),
					Selectable: true,
				},
				pluginsdk.ViewBlock{Kind: pluginsdk.BlockButtons, Buttons: jumpButtons},
			)
		}
	}

	blocks = append(blocks, pluginsdk.ViewBlock{Kind: pluginsdk.BlockSection, Text: bodyText, Selectable: true})
	vm.Blocks = blocks
}

func (v *viewManager) populateFeedsView(vm *pluginsdk.ViewModel, sess *viewSession, cfg Config, lang langCode) {
	vm.Layout = pluginsdk.ViewLayoutListDetail
	src := v.handler.getFeedSource()
	vm.Dropdowns = []pluginsdk.ViewDropdown{
		{
			ID:    "feed-source",
			Label: tr(lang, "订阅源", "訂閱源", "Source"),
			Value: feedSourceLabel(src, lang),
			Options: []string{
				feedSourceLabel(feedSourceHN, lang),
				feedSourceLabel(feedSourceV2EX, lang),
				feedSourceLabel(feedSourceCustom, lang),
			},
		},
	}

	items, updatedAt := v.handler.feeds.Cached(src)
	vm.Loading = sess.feedLoading
	if !updatedAt.IsZero() {
		vm.StatusText = updatedAt.Format("15:04:05")
	}

	list := make([]pluginsdk.ViewListItem, 0, len(items))
	for _, it := range items {
		list = append(list, pluginsdk.ViewListItem{
			ID:       it.ID,
			Title:    it.Title,
			Subtitle: it.Source,
			Badge:    it.Meta,
		})
	}
	vm.Items = list

	selected := findFeedItem(items, sess.selectedFeed)
	if selected != nil {
		vm.SelectedItemID = selected.ID
	}

	var blocks []pluginsdk.ViewBlock
	if !cfg.EnableNetworkFeeds {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  pluginsdk.BlockCallout,
			Tone:  "warning",
			Title: tr(lang, "当前处于离线模式", "目前處於離線模式", "Offline Mode Enabled"),
			Text:  tr(lang, "请在「设置 → 阅读与热榜」开启在线轻热榜与 RSS。", "請在「設定 → 閱讀與熱榜」開啟線上輕熱榜與 RSS。", "Enable online feeds in Settings → Reader & Feeds."),
		})
	}
	if sess.feedError != "" {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  pluginsdk.BlockCallout,
			Tone:  "danger",
			Title: tr(lang, "抓取失败", "抓取失敗", "Fetch failed"),
			Text:  sess.feedError,
		})
	}
	if sess.feedLoading {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockLoading,
			Text: tr(lang, "正在拉取最新标题...", "正在拉取最新標題...", "Fetching latest headlines..."),
		})
	}

	if selected != nil {
		badges := []string{selected.Source}
		if selected.Meta != "" {
			badges = append(badges, selected.Meta)
		}
		if !selected.PublishedAt.IsZero() {
			badges = append(badges, selected.PublishedAt.Format("01-02 15:04"))
		}
		summary := strings.TrimSpace(selected.Summary)
		if summary == "" {
			summary = selected.URL
		}
		blocks = append(blocks,
			pluginsdk.ViewBlock{Kind: pluginsdk.BlockHeading, Title: selected.Title},
			pluginsdk.ViewBlock{Kind: pluginsdk.BlockBadges, Badges: badges},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockButtons,
				Buttons: []pluginsdk.ViewButton{
					{ID: "feed-open-url", Title: tr(lang, "浏览器打开原文", "瀏覽器開啟原文", "Open in Browser"), Icon: pluginsdk.IconExternal, Disabled: selected.URL == ""},
					{ID: "feed-send-float", Title: tr(lang, "发送到浮窗轮播", "傳送到浮窗輪播", "Send to Bar Ticker")},
					{ID: "feed-refresh", Title: tr(lang, "刷新", "重新整理", "Refresh"), Icon: pluginsdk.IconRefresh},
				},
			},
			pluginsdk.ViewBlock{Kind: pluginsdk.BlockSection, Text: summary, Selectable: true},
		)
	} else if !sess.feedLoading {
		blocks = append(blocks,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockButtons,
				Buttons: []pluginsdk.ViewButton{
					{ID: "feed-refresh", Title: tr(lang, "刷新", "重新整理", "Refresh"), Icon: pluginsdk.IconRefresh},
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockSection,
				Text: tr(lang, "点击刷新获取纯文本轻热榜。", "點擊重新整理取得純文字輕熱榜。", "Click Refresh to load text-only headlines."),
			},
		)
	}
	vm.Blocks = blocks
}

func (v *viewManager) populateGamesView(vm *pluginsdk.ViewModel, sess *viewSession, lang langCode) {
	vm.Layout = pluginsdk.ViewLayoutCard
	active := v.handler.games.ActiveGame()
	if active != GameID2048 && active != GameIDXiuxian && active != GameIDWordle {
		active = GameID2048
	}

	markGame := func(id string) string {
		lbl := gameLabel(id, lang)
		if id == active {
			return "✓ " + lbl
		}
		return lbl
	}

	blocks := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "game-select-2048", Title: markGame(GameID2048)},
				{ID: "game-select-xiuxian", Title: markGame(GameIDXiuxian)},
				{ID: "game-select-wordle", Title: markGame(GameIDWordle)},
			},
		},
	}

	switch active {
	case GameIDXiuxian:
		summary, logText, realm, qi, nextQi := v.handler.games.RenderXiuxian(lang)
		progress := 0.0
		if nextQi > 0 {
			progress = float64(qi) / float64(nextQi)
		}
		blocks = append(blocks,
			pluginsdk.ViewBlock{Kind: pluginsdk.BlockBadges, Badges: []string{
				realm,
				fmt.Sprintf("%s %d / %d", tr(lang, "灵气", "靈氣", "Qi"), qi, nextQi),
			}},
			pluginsdk.ViewBlock{
				Kind:       pluginsdk.BlockSection,
				Title:      tr(lang, "修为进度", "修為進度", "Cultivation"),
				Text:       fmt.Sprintf("%s\n%s", formatProgressBar(progress, 24), summary),
				Selectable: true,
			},
			pluginsdk.ViewBlock{
				Kind:       pluginsdk.BlockSection,
				Title:      tr(lang, "奇遇日志", "奇遇日誌", "Adventure Log"),
				Text:       logText,
				Selectable: true,
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockButtons,
				Buttons: []pluginsdk.ViewButton{
					{ID: "game-xx-meditate", Title: tr(lang, "打坐吐纳", "打坐吐納", "Meditate")},
					{ID: "game-xx-breakthrough", Title: tr(lang, "尝试突破", "嘗試突破", "Breakthrough")},
					{ID: "game-xx-explore", Title: tr(lang, "外出历练", "外出歷練", "Explore")},
					{ID: "game-xx-reset", Title: tr(lang, "转世重修", "轉世重修", "Reincarnate")},
				},
			},
		)
	case GameIDWordle:
		board, status, attempts, maxAttempts, done := v.handler.games.RenderWordle(lang)
		vm.InlineInputLabel = tr(lang, "输入 5 字母单词", "輸入 5 字母單字", "5-letter word")
		vm.InlineInputPlaceholder = "CRANE"
		vm.InlineInputValue = sess.wordleDraft
		vm.InlineInputSubmitID = "game-wordle-guess"
		vm.InlineInputSubmitTitle = tr(lang, "猜词", "猜詞", "Guess")
		blocks = append(blocks,
			pluginsdk.ViewBlock{Kind: pluginsdk.BlockBadges, Badges: []string{
				fmt.Sprintf("%d / %d", attempts, maxAttempts),
				status,
			}},
			pluginsdk.ViewBlock{
				Kind:       pluginsdk.BlockSection,
				Title:      tr(lang, "5 字母猜词棋盘", "5 字母猜詞棋盤", "Wordle Board"),
				Text:       board,
				Selectable: true,
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockButtons,
				Buttons: []pluginsdk.ViewButton{
					{ID: "game-wordle-reset", Title: tr(lang, "新开一局", "新開一局", "New Game")},
				},
			},
		)
		if done {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  pluginsdk.BlockCallout,
				Tone:  "info",
				Title: status,
			})
		} else if fb := strings.TrimSpace(sess.wordleFeedback); fb != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  pluginsdk.BlockCallout,
				Tone:  "info",
				Title: fb,
			})
		}
	default:
		board, status, score, best := v.handler.games.Render2048(lang)
		blocks = append(blocks,
			pluginsdk.ViewBlock{Kind: pluginsdk.BlockBadges, Badges: []string{
				fmt.Sprintf("%s %d", tr(lang, "分数", "分數", "Score"), score),
				fmt.Sprintf("%s %d", tr(lang, "最高", "最高", "Best"), best),
				status,
			}},
			pluginsdk.ViewBlock{
				Kind:       pluginsdk.BlockSection,
				Title:      "2048",
				Text:       board,
				Selectable: true,
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockButtons,
				Buttons: []pluginsdk.ViewButton{
					{ID: "game-2048-up", Title: tr(lang, "↑ 上", "↑ 上", "↑ Up")},
					{ID: "game-2048-down", Title: tr(lang, "↓ 下", "↓ 下", "↓ Down")},
					{ID: "game-2048-left", Title: tr(lang, "← 左", "← 左", "← Left")},
					{ID: "game-2048-right", Title: tr(lang, "→ 右", "→ 右", "→ Right")},
					{ID: "game-2048-undo", Title: tr(lang, "撤销", "復原", "Undo")},
					{ID: "game-2048-reset", Title: tr(lang, "重开", "重開", "Restart")},
				},
			},
		)
	}
	vm.Blocks = blocks
}

func normalizeHubTab(tab string) string {
	switch tab {
	case hubTabDashboard, hubTabReader, hubTabFeeds, hubTabGames:
		return tab
	default:
		return hubTabDashboard
	}
}

func formatChapterOption(i int, ch ChapterInfo) string {
	title := strings.TrimSpace(ch.Title)
	if title == "" {
		return fmt.Sprintf("%d", i+1)
	}
	return fmt.Sprintf("%d. %s", i+1, title)
}

// buildChapterDropdownOptions caps chapter dropdown choices for very long books
// around the active chapter while keeping the first and last chapters reachable.
func buildChapterDropdownOptions(chapters []ChapterInfo, activeChapterIndex int) ([]string, string) {
	const maxOptions = 60
	if len(chapters) <= maxOptions {
		opts := make([]string, len(chapters))
		curVal := formatChapterOption(0, chapters[0])
		for i, ch := range chapters {
			opts[i] = formatChapterOption(i, ch)
			if ch.Index == activeChapterIndex {
				curVal = opts[i]
			}
		}
		return opts, curVal
	}

	curPos := 0
	for i, ch := range chapters {
		if ch.Index == activeChapterIndex {
			curPos = i
			break
		}
	}
	half := (maxOptions - 2) / 2
	start := curPos - half
	if start < 1 {
		start = 1
	}
	end := start + (maxOptions - 2)
	if end > len(chapters)-1 {
		end = len(chapters) - 1
		start = max(1, end-(maxOptions-2))
	}

	opts := make([]string, 0, maxOptions)
	opts = append(opts, formatChapterOption(0, chapters[0]))
	for i := start; i < end; i++ {
		opts = append(opts, formatChapterOption(i, chapters[i]))
	}
	opts = append(opts, formatChapterOption(len(chapters)-1, chapters[len(chapters)-1]))
	return opts, formatChapterOption(curPos, chapters[curPos])
}

func findFeedItem(items []FeedItem, id string) *FeedItem {
	if len(items) == 0 {
		return nil
	}
	if id != "" {
		for i := range items {
			if items[i].ID == id {
				return &items[i]
			}
		}
	}
	return &items[0]
}

func gameLabel(id string, lang langCode) string {
	switch id {
	case GameIDXiuxian:
		return tr(lang, "摸鱼修仙", "摸魚修仙", "Moyu Xiuxian")
	case GameIDWordle:
		return tr(lang, "5 字母猜词", "5 字母猜詞", "5-Letter Wordle")
	default:
		return "2048"
	}
}

func parseGameLabel(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "修仙"), strings.Contains(l, "xiuxian"):
		return GameIDXiuxian
	case strings.Contains(l, "猜"), strings.Contains(l, "wordle"):
		return GameIDWordle
	default:
		return GameID2048
	}
}
