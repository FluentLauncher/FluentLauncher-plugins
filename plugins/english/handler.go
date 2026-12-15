package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/ai"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/audio"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/dict"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/vocab"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	defaultDebounceDelay    = 200 * time.Millisecond
	queryTranslateBudget    = 950 * time.Millisecond
)

type cachedResultMeta struct {
	Word            string
	IsSentence      bool
	Phonetic        string
	Tags            []string
	Translation     string
	FullDefinition  string
	ContextSentence string
	Exchange        string
	AudioURL        string
	SpeakText       string
	VocabID         string
}

type englishPlugin struct {
	mu           sync.RWMutex
	host         pluginsdk.Host
	locale       string
	cfg          Config
	cfgLoaded    bool
	dataDir      string
	cacheDir     string
	debounce     time.Duration
	nowFn        func() time.Time

	localDict *dict.LocalDict
	freeDict  *dict.FreeDictClient
	edgeTr    *translate.EdgeTranslator
	googleTr  *translate.GoogleTranslator
	cache     *translate.Cache
	store     *vocab.Store
	state     *userStateStore
	player    *audio.Player
	selPopup  *screenSelectionController

	// Optional hooks for tests to override translator / AI client creation.
	translatorFactory func(cfg Config) (translate.Translator, error)
	aiClientFactory   func(cfg Config) *ai.Client

	metaMu  sync.RWMutex
	metaMap map[string]cachedResultMeta

	viewsMu sync.Mutex
	views   map[string]*viewSessionState

	settingsViewsMu sync.Mutex
	settingsViews   map[string]*settingsViewSession
}

func newEnglishPlugin() *englishPlugin {
	dataDir := fallbackDataDir()
	cacheDir := fallbackCacheDir()
	edgeTr := translate.NewEdgeTranslator()
	cache := translate.NewCache(cacheDir)
	cache.SetAsyncWrite(true)
	state := newUserStateStore(dataDir)
	state.SetAsyncSave(1500 * time.Millisecond)
	p := &englishPlugin{
		cfg:       defaultConfig(),
		dataDir:   dataDir,
		cacheDir:  cacheDir,
		debounce:  defaultDebounceDelay,
		nowFn:     time.Now,
		localDict: dict.NewLocalDict(),
		freeDict:  dict.NewFreeDictClient(),
		edgeTr:    edgeTr,
		googleTr:  translate.NewGoogleTranslator(),
		cache:     cache,
		store:     vocab.NewStore(dataDir),
		state:     state,
		player:    audio.NewPlayer(cacheDir),
		metaMap:   make(map[string]cachedResultMeta),
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		edgeTr.Warmup(ctx)
	}()
	return p
}

// StartScreenSelection starts the native Windows screen-selection badge and
// translation popup controller. Called only in main() so unit tests stay headless.
func (p *englishPlugin) StartScreenSelection() {
	ctrl := newScreenSelectionController(selectionCallbacks{
		onLookup:   p.lookupForSelectionPopup,
		onSpeak:    func(text, lang string) { _ = p.speakAudio(audio.SpeakRequest{Text: text, Lang: lang}) },
		onCopy:     func(text string) {
			if host := p.currentHost(); host != nil && host.Supports("clipboard.writeText", 1) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = pluginsdk.WriteClipboardText(ctx, host, text)
			}
		},
		onSave:     p.saveSelectionToVocab,
		onOpenFull: p.openFullWindowForSelection,
	})
	p.mu.Lock()
	p.selPopup = ctrl
	cfg := p.cfg
	loc := p.locale
	p.mu.Unlock()
	if loc != "" {
		ctrl.SetLang(parseSettingsLocale(loc))
	}
	ctrl.SetConfig(cfg.EnableScreenSelection, cfg.SelectionAutoPopup)
}

func (p *englishPlugin) syncScreenSelection(cfg Config) {
	p.mu.RLock()
	ctrl := p.selPopup
	p.mu.RUnlock()
	if ctrl != nil {
		ctrl.SetConfig(cfg.EnableScreenSelection, cfg.SelectionAutoPopup)
	}
}

// SetTheme implements pluginsdk.ThemeHandler to sync launcher palette with native selection popups.
func (p *englishPlugin) SetTheme(_ context.Context, theme pluginsdk.Theme) error {
	p.mu.RLock()
	ctrl := p.selPopup
	p.mu.RUnlock()
	if ctrl != nil {
		ctrl.SetTheme(theme)
	}
	return nil
}

// LocaleChanged implements pluginsdk.LocaleHandler to refresh UI strings live when launcher language changes.
func (p *englishPlugin) LocaleChanged(_ context.Context, locale string) error {
	p.mu.Lock()
	p.locale = strings.TrimSpace(locale)
	ctrl := p.selPopup
	p.mu.Unlock()
	if ctrl != nil {
		ctrl.SetLang(parseSettingsLocale(locale))
	}
	p.settingsViewsMu.Lock()
	sessions := make([]*settingsViewSession, 0, len(p.settingsViews))
	for _, s := range p.settingsViews {
		sessions = append(sessions, s)
	}
	p.settingsViewsMu.Unlock()
	for _, s := range sessions {
		go p.pushSettingsView(s)
	}
	return nil
}

// HasActivity implements pluginsdk.ActivityHandler so screen selection stays alive
// in the background while enabled or while any popup/workspace view is open.
func (p *englishPlugin) HasActivity(context.Context) (bool, error) {
	p.mu.RLock()
	ctrl := p.selPopup
	p.mu.RUnlock()
	if ctrl != nil && ctrl.HasActiveWindow() {
		return true, nil
	}
	p.viewsMu.Lock()
	hasViews := len(p.views) > 0
	p.viewsMu.Unlock()
	return hasViews, nil
}

func (p *englishPlugin) lookupForSelectionPopup(text string, update func(selectionLookupResult)) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := p.currentConfig(ctx)
	from, to := translate.DetectDirection(text)
	isWord := translate.IsSingleWord(text)
	saved := p.store.Contains(vocab.CanonicalID(text, !isWord))

	res := selectionLookupResult{
		Original: text,
		Lang:     from,
		Saved:    saved,
	}

	// Instant local dictionary hit for English words.
	if isWord {
		if ld := p.currentLocalDict(); ld.Wait(ctx) == nil {
			lookup := ld.Lookup(text)
			entry := lookup.Exact
			if entry == nil {
				entry = lookup.Lemma
			}
			if entry != nil {
				res.Phonetic = entry.Phonetic
				res.Translation = entry.Translation
				res.Source = "离线词库"
				if p.currentSettingsLang() == langEn {
					res.Source = "Offline Dictionary"
				}
				update(res)
				if cfg.TranslateProvider == "off" {
					return
				}
			}
		}
	}

	// Online / AI translation enrichment.
	if cfg.TranslateProvider == "off" {
		if res.Translation == "" {
			res.Error = "已关闭线上翻译且离线词库未收录"
			if p.currentSettingsLang() == langEn {
				res.Error = "Online translation is off and word not found offline"
			}
		}
		update(res)
		return
	}
	tr, err := p.buildTranslator(cfg)
	if err != nil {
		if res.Translation == "" {
			res.Error = err.Error()
		}
		update(res)
		return
	}
	rich, err := tr.Translate(ctx, translate.Request{Text: text, From: from, To: to})
	if err != nil {
		if res.Translation == "" {
			res.Error = err.Error()
		}
		update(res)
		return
	}
	if rich != nil && strings.TrimSpace(rich.Translation) != "" {
		if res.Translation == "" || !isWord {
			res.Translation = strings.TrimSpace(rich.Translation)
			res.Source = rich.Source
		}
		if res.Phonetic == "" {
			if rich.PhoneticUS != "" {
				res.Phonetic = rich.PhoneticUS
			} else if rich.PhoneticUK != "" {
				res.Phonetic = rich.PhoneticUK
			}
		}
	}
	update(res)
}

func (p *englishPlugin) saveSelectionToVocab(res selectionLookupResult) bool {
	isSentence := !translate.IsSingleWord(res.Original)
	item := vocab.Item{
		Word:        res.Original,
		IsSentence:  isSentence,
		Phonetic:    res.Phonetic,
		Translation: res.Translation,
	}
	_, _, err := p.store.Save(item)
	return err == nil
}

func (p *englishPlugin) openFullWindowForSelection(text string) {
	host := p.currentHost()
	if host == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if host.Supports("view.open", 1) {
		if translate.IsSingleWord(text) {
			_ = pluginsdk.OpenHostView(ctx, host, viewTabDict, map[string]string{"word": text}, true)
		} else {
			_ = pluginsdk.OpenHostView(ctx, host, viewTabTranslate, map[string]string{"text": text}, true)
		}
		return
	}
	if translate.IsSingleWord(text) {
		_ = pluginsdk.ShowQuery(ctx, host, "en "+text)
	} else {
		_ = pluginsdk.ShowQuery(ctx, host, "fy "+text)
	}
}

func (p *englishPlugin) enrichVocabWord(word string) (phonetic, translation, fullDef string, tags []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ld := p.currentLocalDict()
	if ld == nil || ld.Wait(ctx) != nil {
		return "", "", "", nil
	}
	res := ld.Lookup(word)
	entry := res.Exact
	if entry == nil {
		entry = res.Lemma
	}
	if entry == nil {
		return "", "", "", nil
	}
	return entry.Phonetic, entry.Translation, entry.Translation, entry.Tags
}

// Close cancels background view tasks and flushes pending async cache and user state writes.
func (p *englishPlugin) Close() {
	p.mu.Lock()
	ctrl := p.selPopup
	p.selPopup = nil
	p.mu.Unlock()
	if ctrl != nil {
		ctrl.Close()
	}

	p.viewsMu.Lock()
	for _, s := range p.views {
		s.mu.Lock()
		s.closed = true
		s.cancelPendingLocked()
		s.mu.Unlock()
	}
	clear(p.views)
	p.viewsMu.Unlock()

	if p.state != nil {
		_ = p.state.Flush()
	}
	if p.cache != nil {
		p.cache.Close()
	}
}

// SetHost implements pluginsdk.HostAware.
func (p *englishPlugin) SetHost(host pluginsdk.Host) {
	p.mu.Lock()
	p.host = host
	p.cfgLoaded = false
	var dataDir, cacheDir, locale string
	if host != nil {
		hc := host.Configuration()
		dataDir = strings.TrimSpace(hc.DataDir)
		cacheDir = strings.TrimSpace(hc.CacheDir)
		locale = strings.TrimSpace(hc.Locale)
	}
	p.locale = ""
	if dataDir != "" {
		p.dataDir = dataDir
	}
	if cacheDir != "" {
		p.cacheDir = cacheDir
	}
	dd := p.dataDir
	cd := p.cacheDir
	ctrl := p.selPopup
	p.mu.Unlock()
	if ctrl != nil && locale != "" {
		ctrl.SetLang(parseSettingsLocale(locale))
	}
	if host != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			cfg := p.currentConfig(ctx)
			p.syncScreenSelection(cfg)
		}()
	}

	if dd != "" {
		if err := p.store.SetDataDir(dd); err != nil {
			log.Printf("load vocab from %s: %v", dd, err)
		}
		if p.state != nil {
			p.state.SetDataDir(dd)
		}
		customDict := filepath.Join(dd, "dict.tsv.gz")
		if info, err := os.Stat(customDict); err == nil && !info.IsDir() {
			p.mu.Lock()
			p.localDict = dict.NewLocalDictFromFile(customDict)
			p.mu.Unlock()
		}
	}
	if cd != "" {
		if p.cache != nil {
			p.cache.SetCacheDir(cd)
		}
		if p.player != nil {
			p.player.SetCacheDir(cd)
		}
	}
}

// SettingsChanged implements pluginsdk.SettingsHandler.
func (p *englishPlugin) SettingsChanged(ctx context.Context) error {
	host := p.currentHost()
	cfg := loadConfigFromHost(ctx, host)
	p.mu.Lock()
	p.cfg = cfg
	p.cfgLoaded = true
	p.mu.Unlock()
	if p.player != nil {
		p.player.Configure(cfg.TTSConfig())
	}
	p.syncScreenSelection(cfg)
	return nil
}

func (p *englishPlugin) currentHost() pluginsdk.Host {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.host
}

func (p *englishPlugin) currentConfig(ctx context.Context) Config {
	p.mu.RLock()
	loaded := p.cfgLoaded
	cfg := p.cfg
	host := p.host
	p.mu.RUnlock()

	if loaded || host == nil {
		return cfg
	}
	fresh := loadConfigFromHost(ctx, host)
	p.mu.Lock()
	p.cfg = fresh
	p.cfgLoaded = true
	p.mu.Unlock()
	if p.player != nil {
		p.player.Configure(fresh.TTSConfig())
	}
	p.syncScreenSelection(fresh)
	return fresh
}

func (p *englishPlugin) currentLocalDict() *dict.LocalDict {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.localDict
}

func (p *englishPlugin) now() time.Time {
	if p.nowFn != nil {
		return p.nowFn()
	}
	return time.Now()
}

// Query implements pluginsdk.Handler.
func (p *englishPlugin) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	kw := strings.ToLower(strings.TrimSpace(q.Keyword))
	text := strings.TrimSpace(q.Text)
	cfg := p.currentConfig(ctx)

	switch kw {
	case "fy":
		explicitTarget, stripped := translate.ParseQueryTarget(text)
		if explicitTarget == "" && translate.IsSingleWord(stripped) {
			if ld := p.currentLocalDict(); ld.Wait(ctx) == nil {
				if res := ld.Lookup(stripped); res.Exact != nil || res.Lemma != nil {
					return p.queryWord(ctx, stripped, cfg)
				}
			}
		}
		return p.queryTranslate(ctx, text, cfg)
	case "en":
		if text == "" || strings.EqualFold(text, "r") || strings.EqualFold(text, "review") {
			return p.queryReview(ctx, cfg)
		}
		if strings.EqualFold(text, "export") {
			return p.queryExportMenu(), nil
		}
		if !translate.IsSingleWord(text) {
			return p.queryTranslate(ctx, text, cfg)
		}
		return p.queryWord(ctx, text, cfg)
	default:
		// Global query fallback: handle explicit single English word or sentence only when non-empty.
		if text == "" {
			return p.queryReview(ctx, cfg)
		}
		if translate.IsSingleWord(text) {
			return p.queryWord(ctx, text, cfg)
		}
		return p.queryTranslate(ctx, text, cfg)
	}
}

func (p *englishPlugin) queryReview(ctx context.Context, cfg Config) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := p.now()
	total, dueCount := p.store.Stats(now)
	dueItems := p.store.DueItems(now, cfg.DailyReviewLimit)

	results := make([]pluginsdk.Result, 0, len(dueItems)+1)

	var summaryTitle, summarySub, summaryPreview string
	if total == 0 {
		summaryTitle = "生词本为空 · 输入 en <单词> 开始查词与收藏"
		summarySub = "示例：en implement 查词 · fy Hello world 翻译整句 · 支持快捷键一键查剪贴板"
		summaryPreview = "使用提示：\n1. 输入 en <英文单词>：离线秒查音标、词性、释义与考试标签，支持一键收藏。\n2. 输入 fy <句子> 或 en <英文句子>：自动双语翻译（默认免配置）。\n3. 收藏后输入 en 或 en r 即可基于 SM-2 算法碎片复习。"
	} else if dueCount == 0 {
		summaryTitle = fmt.Sprintf("今日待复习：0 个单词（生词本共 %d 个，已全部完成）", total)
		summarySub = "输入 en <单词> 继续查词收藏，或在此导出 CSV / Anki 词库"
		summaryPreview = fmt.Sprintf("生词本统计：共 %d 个词条，当前无到期复习项。\n你可以通过动作导出为 CSV 或 Anki TSV 备份复习。", total)
	} else {
		summaryTitle = fmt.Sprintf("今日待复习：%d 个单词（生词本共 %d 个）", dueCount, total)
		summarySub = "选中下方单词展开预览核对释义，并通过动作标记「认识 / 模糊 / 忘了」"
		summaryPreview = fmt.Sprintf("SM-2 碎片复习队列：当前展示前 %d 条到期生词（共 %d 条到期，总词库 %d 条）。\n可在当前条目直接导出 CSV 或 Anki TSV。", len(dueItems), dueCount, total)
	}

	summaryActions := []pluginsdk.Action{}
	if p.supportsViews() {
		summaryActions = append(summaryActions,
			pluginsdk.Action{
				ID:    "view:review",
				Title: "打开生词闪卡复习页",
				Kind:  pluginsdk.KindOpenView,
				Value: encodeOpenViewAction(viewTabReview, nil, false),
			},
			pluginsdk.Action{
				ID:    "view:window",
				Title: "在独立窗口打开英语学习空间",
				Kind:  pluginsdk.KindOpenView,
				Value: encodeOpenViewAction(viewTabReview, nil, true),
			},
			pluginsdk.Action{
				ID:    "view:notebook",
				Title: "打开生词本管理",
				Kind:  pluginsdk.KindOpenView,
				Value: encodeOpenViewAction(viewTabNotebook, nil, false),
			},
		)
	}
	summaryActions = append(summaryActions,
		pluginsdk.Action{ID: "export:csv", Title: "导出 CSV", Kind: pluginsdk.KindInvoke},
		pluginsdk.Action{ID: "export:anki", Title: "导出 Anki TSV", Kind: pluginsdk.KindInvoke},
	)
	results = append(results, pluginsdk.Result{
		ID:          "review:summary",
		Title:       summaryTitle,
		Subtitle:    summarySub,
		Actions:     summaryActions,
		PreviewText: summaryPreview,
	})

	for _, item := range dueItems {
		resID := "review:item:" + item.ID
		title := formatWordTitle(item.Word, item.Phonetic, item.Tags, false)
		subtitle := strings.TrimSpace(item.ContextSentence)
		if subtitle == "" {
			if item.Review.ReviewCount == 0 {
				subtitle = "新收藏 · 展开预览查看中文释义，再用动作打分"
			} else {
				subtitle = fmt.Sprintf("已复习 %d 次 · 当前间隔 %d 天 · 展开预览核对释义", item.Review.ReviewCount, item.Review.IntervalDays)
			}
		}

		var preview strings.Builder
		preview.WriteString("（向下查看释义，先回忆再核对）\n\n\n")
		if item.FullDefinition != "" {
			preview.WriteString(item.FullDefinition)
		} else {
			preview.WriteString(item.Translation)
		}
		if item.Exchange != "" {
			preview.WriteString("\n\n词形变化：")
			preview.WriteString(item.Exchange)
		}
		if item.ContextSentence != "" {
			preview.WriteString("\n\n收藏原句：\n")
			preview.WriteString(item.ContextSentence)
		}
		var fd dict.FreeDictEntry
		if !item.IsSentence && p.cache.Get("freedict", strings.ToLower(item.Word), &fd) && len(fd.Examples) > 0 {
			preview.WriteString("\n\n参考例句：")
			for _, ex := range fd.Examples {
				preview.WriteString("\n• ")
				preview.WriteString(ex)
			}
		}

		p.putMeta(resID, cachedResultMeta{
			Word:            item.Word,
			IsSentence:      item.IsSentence,
			Phonetic:        item.Phonetic,
			Tags:            item.Tags,
			Translation:     item.Translation,
			FullDefinition:  item.FullDefinition,
			ContextSentence: item.ContextSentence,
			Exchange:        item.Exchange,
			AudioURL:        firstNonEmpty(item.AudioURL, fd.AudioURL),
			SpeakText:       item.Word,
			VocabID:         item.ID,
		})

		results = append(results, pluginsdk.Result{
			ID:       resID,
			Title:    title,
			Subtitle: subtitle,
			Actions: []pluginsdk.Action{
				{ID: "review:good", Title: "认识（拉长间隔）", Kind: pluginsdk.KindInvoke},
				{ID: "review:hard", Title: "模糊（短间隔）", Kind: pluginsdk.KindInvoke},
				{ID: "review:again", Title: "忘了（重置间隔）", Kind: pluginsdk.KindInvoke},
				{ID: "audio:play", Title: "朗读发音", Kind: pluginsdk.KindInvoke},
				{ID: "vocab:delete", Title: "移出生词本", Kind: pluginsdk.KindInvoke},
			},
			PreviewText: preview.String(),
		})
	}

	return results, nil
}

func (p *englishPlugin) queryExportMenu() []pluginsdk.Result {
	total, due := p.store.Stats(p.now())
	sub := fmt.Sprintf("生词本共 %d 条（其中 %d 条待复习）", total, due)
	return []pluginsdk.Result{
		{
			ID:       "export:csv",
			Title:    "导出生词本为 CSV",
			Subtitle: sub,
			Actions: []pluginsdk.Action{
				{ID: "export:csv", Title: "保存 CSV 文件", Kind: pluginsdk.KindInvoke},
			},
		},
		{
			ID:       "export:anki",
			Title:    "导出生词本为 Anki TSV",
			Subtitle: sub + " · 正面/背面/标签三列格式，可直接导入 Anki",
			Actions: []pluginsdk.Action{
				{ID: "export:anki", Title: "保存 Anki TSV 文件", Kind: pluginsdk.KindInvoke},
			},
		},
	}
}

func (p *englishPlugin) queryWord(ctx context.Context, word string, cfg Config) ([]pluginsdk.Result, error) {
	ld := p.currentLocalDict()
	if err := ld.Wait(ctx); err != nil {
		return nil, err
	}

	lookup := ld.Lookup(word)
	prefixes := ld.PrefixSearch(word, 5, true)

	ordered := make([]struct {
		entry     dict.WordEntry
		lemmaNote string
	}, 0, 7)
	seen := make(map[string]bool)

	if lookup.Exact != nil {
		ordered = append(ordered, struct {
			entry     dict.WordEntry
			lemmaNote string
		}{entry: *lookup.Exact, lemmaNote: lookup.LemmaNote})
		seen[lookup.Exact.Lower] = true
	}
	if lookup.Lemma != nil && !seen[lookup.Lemma.Lower] {
		ordered = append(ordered, struct {
			entry     dict.WordEntry
			lemmaNote string
		}{entry: *lookup.Lemma, lemmaNote: lookup.LemmaNote})
		seen[lookup.Lemma.Lower] = true
	}
	for _, pe := range prefixes {
		if !seen[pe.Lower] {
			ordered = append(ordered, struct {
				entry     dict.WordEntry
				lemmaNote string
			}{entry: pe})
			seen[pe.Lower] = true
		}
		if len(ordered) >= 6 {
			break
		}
	}

	if len(ordered) == 0 {
		// Fallback to online translation when the word is absent from the compact local dictionary.
		return p.queryTranslate(ctx, word, cfg)
	}

	results := make([]pluginsdk.Result, 0, len(ordered))
	for i, item := range ordered {
		e := item.entry
		resID := "word:" + e.Lower
		saved := p.store.Contains(e.Lower)

		var fd dict.FreeDictEntry
		hasFD := p.cache.Get("freedict", e.Lower, &fd)
		var azEntry translate.RichEntry
		hasAZ := p.cache.Get("azuredict", e.Lower, &azEntry)

		phonetic := firstNonEmpty(e.Phonetic, fd.PhoneticUS, fd.PhoneticUK)
		title := formatWordTitle(e.Word, phonetic, e.Tags, saved)

		summary := dict.CompactSummary(e.Translation, 64)
		subtitle := summary
		if item.lemmaNote != "" && i == 0 {
			subtitle = item.lemmaNote + " · " + summary
		}

		exchangeText := dict.FormatExchange(e.Exchange)
		preview := buildWordPreview(e, exchangeText, hasFD, fd, hasAZ, azEntry)

		copyText := e.Word
		if phonetic != "" {
			copyText += " /" + phonetic + "/"
		}
		copyText += "\n" + e.Translation

		saveTitle := "加入生词本"
		if saved {
			saveTitle = "更新生词本（已收藏）"
		}

		actions := make([]pluginsdk.Action, 0, 7)
		if p.supportsViews() {
			actions = append(actions,
				pluginsdk.Action{
					ID:    "view:dict",
					Title: "打开查词详情页（发音 / 例句 / 收藏）",
					Kind:  pluginsdk.KindOpenView,
					Value: encodeOpenViewAction(viewTabDict, map[string]string{"word": e.Lower}, false),
				},
				pluginsdk.Action{
					ID:    "view:dict-window",
					Title: "在独立窗口查词",
					Kind:  pluginsdk.KindOpenView,
					Value: encodeOpenViewAction(viewTabDict, map[string]string{"word": e.Lower}, true),
				},
			)
		}
		actions = append(actions,
			pluginsdk.Action{ID: "vocab:save", Title: saveTitle, Kind: pluginsdk.KindInvoke},
			pluginsdk.Action{ID: "detail:enrich", Title: "联网获取详细例句与发音", Kind: pluginsdk.KindInvoke},
			pluginsdk.Action{ID: "audio:play", Title: "播放发音", Kind: pluginsdk.KindInvoke},
			pluginsdk.Action{ID: "copy:trans", Title: "复制释义", Kind: pluginsdk.KindCopyText, Value: copyText},
			pluginsdk.Action{
				ID:    "open:cambridge",
				Title: "打开剑桥词典",
				Kind:  pluginsdk.KindOpenURL,
				Value: "https://dictionary.cambridge.org/dictionary/english-chinese-simplified/" + url.PathEscape(e.Lower),
			},
		)

		p.putMeta(resID, cachedResultMeta{
			Word:           e.Word,
			IsSentence:     false,
			Phonetic:       phonetic,
			Tags:           e.Tags,
			Translation:    summary,
			FullDefinition: e.Translation,
			Exchange:       exchangeText,
			AudioURL:       fd.AudioURL,
			SpeakText:      e.Word,
			VocabID:        e.Lower,
		})

		results = append(results, pluginsdk.Result{
			ID:          resID,
			Title:       title,
			Subtitle:    subtitle,
			Actions:     actions,
			PreviewText: preview,
		})
	}
	return results, nil
}

func (p *englishPlugin) queryTranslate(ctx context.Context, text string, cfg Config) ([]pluginsdk.Result, error) {
	if text == "" {
		actions := []pluginsdk.Action{}
		if p.supportsViews() {
			actions = append(actions,
				pluginsdk.Action{
					ID:    "view:translate",
					Title: "打开整句翻译页面（多行输入 / 异步翻译）",
					Kind:  pluginsdk.KindOpenView,
					Value: encodeOpenViewAction(viewTabTranslate, nil, false),
				},
				pluginsdk.Action{
					ID:    "view:translate-window",
					Title: "在独立窗口打开翻译",
					Kind:  pluginsdk.KindOpenView,
					Value: encodeOpenViewAction(viewTabTranslate, nil, true),
				},
			)
		}
		actions = append(actions, pluginsdk.Action{ID: "copy:help", Title: "复制示例", Kind: pluginsdk.KindCopyText, Value: "fy We will implement the new feature tomorrow."})
		return []pluginsdk.Result{{
			ID:       "trans:help",
			Title:    "输入 fy <英文或中文句子> 进行双语翻译（回车打开独立翻译页）",
			Subtitle: fmt.Sprintf("当前线上翻译模式：%s（支持多行异步翻译与一键朗读）", cfg.TranslateProvider),
			Actions:  actions,
		}}, nil
	}

	explicitTarget, stripped := translate.ParseQueryTarget(text)
	if stripped != "" {
		text = stripped
	}
	var from, to string
	if explicitTarget != "" {
		from, to = translate.ResolveLangPair(text, translate.LangAuto, explicitTarget)
	} else {
		from, to = translate.DetectDirection(text)
	}
	cacheKey := fmt.Sprintf("%s|%s|%s|%s", cfg.TranslateProvider, from, to, text)

	var cached translate.RichEntry
	if p.cache.Get("tr", cacheKey, &cached) && cached.Translation != "" {
		return p.buildTranslateResults(&cached, from, to, true), nil
	}

	tr, err := p.buildTranslator(cfg)
	if err != nil {
		return p.buildTranslateConfigErrorResult(text, err), nil
	}

	// Debounce before sending online HTTP requests; canceled immediately if the user keeps typing.
	if err := debounceWait(ctx, p.debounce); err != nil {
		return nil, err
	}

	// Bound online request duration inside the launcher's 1500ms query timeout
	// so slow networks return a helpful card instead of pausing the plugin.
	reqCtx, cancel := context.WithTimeout(ctx, queryTranslateBudget)
	defer cancel()

	entry, err := tr.Translate(reqCtx, translate.Request{
		Text: text,
		From: from,
		To:   to,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var miss *translate.MissingCredentialsError
		if errors.As(err, &miss) {
			return p.buildTranslateConfigErrorResult(text, err), nil
		}
		if errors.Is(err, context.DeadlineExceeded) {
			viewParams := map[string]string{"text": text}
			if explicitTarget != "" {
				viewParams["target"] = explicitTarget
			}
			actions := []pluginsdk.Action{}
			if p.supportsViews() {
				actions = append(actions,
					pluginsdk.Action{
						ID:    "view:translate",
						Title: "在翻译页面中继续异步翻译",
						Kind:  pluginsdk.KindOpenView,
						Value: encodeOpenViewAction(viewTabTranslate, viewParams, false),
					},
					pluginsdk.Action{
						ID:    "view:translate-window",
						Title: "在独立窗口翻译",
						Kind:  pluginsdk.KindOpenView,
						Value: encodeOpenViewAction(viewTabTranslate, viewParams, true),
					},
				)
			}
			actions = append(actions, pluginsdk.Action{ID: "copy:src", Title: "复制原文", Kind: pluginsdk.KindCopyText, Value: text})
			return []pluginsdk.Result{{
				ID:       "trans:slow",
				Title:    "按回车进入翻译页面完成异步翻译",
				Subtitle: "原文：" + singleLine(text, 64),
				PreviewText: fmt.Sprintf("原文：%s\n\n当前线上翻译超过快速搜索预算（%dms）。\n按回车进入原生翻译页面即可完整异步等待，不触发超时。",
					text, queryTranslateBudget.Milliseconds()),
				Actions: actions,
			}}, nil
		}
		return []pluginsdk.Result{{
			ID:       "trans:error",
			Title:    "线上翻译暂时不可用",
			Subtitle: err.Error(),
			PreviewText: fmt.Sprintf("原文：%s\n\n错误详情：%s\n\n提示：可在插件设置中切换翻译引擎（auto / edge_free / google_gtx / baidu / tencent / azure）。",
				text, err.Error()),
			Actions: []pluginsdk.Action{
				{ID: "copy:src", Title: "复制原文", Kind: pluginsdk.KindCopyText, Value: text},
			},
		}}, nil
	}

	if entry.TargetLang == "" {
		entry.TargetLang = to
	}
	p.cache.Set("tr", cacheKey, entry)
	return p.buildTranslateResults(entry, from, to, false), nil
}

func (p *englishPlugin) buildTranslator(cfg Config) (translate.Translator, error) {
	if p.translatorFactory != nil {
		return p.translatorFactory(cfg)
	}
	if strings.EqualFold(strings.TrimSpace(cfg.TranslateProvider), "ai_llm") {
		client := p.buildAIClient(cfg)
		if !client.Configured() {
			return nil, &translate.MissingCredentialsError{
				Provider: "AI 大模型翻译",
				Hint:     "请在插件设置中填写 AI BaseURL、AI API Key 和模型名（如 deepseek-chat），或切回 auto 免费模式。",
			}
		}
		return client, nil
	}
	return translate.BuildTranslator(translate.ProviderConfig{
		Provider:     cfg.TranslateProvider,
		APIKeyID:     cfg.APIKeyID,
		APIKeySecret: cfg.APIKeySecret,
		AzureRegion:  cfg.AzureRegion,
	}, p.edgeTr, p.googleTr)
}

func (p *englishPlugin) buildAIClient(cfg Config) *ai.Client {
	if p.aiClientFactory != nil {
		return p.aiClientFactory(cfg)
	}
	return ai.NewClient(cfg.AIConfig())
}

func (p *englishPlugin) buildTranslateConfigErrorResult(text string, err error) []pluginsdk.Result {
	var miss *translate.MissingCredentialsError
	if errors.As(err, &miss) {
		return []pluginsdk.Result{{
			ID:       "trans:missing-key",
			Title:    fmt.Sprintf("请先配置 %s 密钥，或切回 auto 免费模式", miss.Provider),
			Subtitle: miss.Hint,
			PreviewText: fmt.Sprintf("当前选择的翻译服务：%s\n\n配置说明：\n%s\n\n待翻译原文：\n%s",
				miss.Provider, miss.Hint, text),
			Actions: []pluginsdk.Action{
				{ID: "copy:src", Title: "复制原文", Kind: pluginsdk.KindCopyText, Value: text},
			},
		}}
	}
	if errors.Is(err, translate.ErrDisabled) {
		return []pluginsdk.Result{{
			ID:       "trans:disabled",
			Title:    "线上翻译功能已关闭",
			Subtitle: "请在「设置 → 插件市场 → 英语查词与生词本」中将线上翻译服务设为 auto 或其他引擎",
			Actions: []pluginsdk.Action{
				{ID: "copy:src", Title: "复制原文", Kind: pluginsdk.KindCopyText, Value: text},
			},
		}}
	}
	return []pluginsdk.Result{{
		ID:       "trans:error",
		Title:    "翻译服务初始化失败",
		Subtitle: err.Error(),
		Actions: []pluginsdk.Action{
			{ID: "copy:src", Title: "复制原文", Kind: pluginsdk.KindCopyText, Value: text},
		},
	}}
}

func (p *englishPlugin) buildTranslateResults(entry *translate.RichEntry, from, to string, fromCache bool) []pluginsdk.Result {
	resolvedFrom := from
	if entry.DetectedLang != "" && entry.DetectedLang != translate.LangAuto {
		resolvedFrom = entry.DetectedLang
	}
	resolvedTo := to
	if entry.TargetLang != "" && entry.TargetLang != translate.LangAuto {
		resolvedTo = entry.TargetLang
	}
	dirLabel := fmt.Sprintf("%s → %s", translate.LangLabel(resolvedFrom), translate.LangLabel(resolvedTo))
	speakText := entry.Translation
	if resolvedTo == translate.LangZhHans || resolvedTo == translate.LangZhHant {
		speakText = entry.Query
	}
	sourceLabel := entry.Source
	if fromCache {
		sourceLabel += " · 缓存"
	}

	var preview strings.Builder
	preview.WriteString("原文：\n")
	preview.WriteString(entry.Query)
	preview.WriteString("\n\n译文：\n")
	preview.WriteString(entry.Translation)
	if len(entry.Definitions) > 0 {
		preview.WriteString("\n\n词典释义：")
		for _, d := range entry.Definitions {
			preview.WriteString("\n")
			if d.POS != "" {
				preview.WriteString(d.POS + " ")
			}
			preview.WriteString(strings.Join(d.Meanings, "；"))
		}
	}
	if len(entry.Examples) > 0 {
		preview.WriteString("\n\n例句：")
		for _, ex := range entry.Examples {
			preview.WriteString("\n• " + ex.EN)
			if ex.ZH != "" {
				preview.WriteString("\n  " + ex.ZH)
			}
		}
	}

	sum := sha1.Sum([]byte(entry.Query + "\x00" + entry.Translation))
	resID := "trans:" + hex.EncodeToString(sum[:8])
	vocabID := vocab.CanonicalID(entry.Query, entry.IsSentence)

	p.putMeta(resID, cachedResultMeta{
		Word:           entry.Query,
		IsSentence:     entry.IsSentence,
		Phonetic:       firstNonEmpty(entry.PhoneticUS, entry.PhoneticUK),
		Translation:    entry.Translation,
		FullDefinition: entry.Translation,
		AudioURL:       entry.AudioURL,
		SpeakText:      speakText,
		VocabID:        vocabID,
	})

	both := entry.Query + "\n" + entry.Translation
	saveTitle := "收藏到生词本"
	if entry.IsSentence {
		saveTitle = "收藏句段到生词本"
	}

	actions := []pluginsdk.Action{
		{ID: "copy:trans", Title: "复制译文", Kind: pluginsdk.KindCopyText, Value: entry.Translation},
	}
	if p.supportsViews() {
		viewParams := map[string]string{"text": entry.Query}
		if resolvedTo != "" && resolvedTo != translate.LangAuto {
			viewParams["target"] = resolvedTo
		}
		actions = append(actions,
			pluginsdk.Action{
				ID:    "view:translate",
				Title: "在翻译页面查看 / 切换语种与引擎 / 朗读",
				Kind:  pluginsdk.KindOpenView,
				Value: encodeOpenViewAction(viewTabTranslate, viewParams, false),
			},
			pluginsdk.Action{
				ID:    "view:translate-window",
				Title: "在独立窗口打开翻译",
				Kind:  pluginsdk.KindOpenView,
				Value: encodeOpenViewAction(viewTabTranslate, viewParams, true),
			},
		)
	}
	actions = append(actions,
		pluginsdk.Action{ID: "audio:play", Title: "朗读英文", Kind: pluginsdk.KindInvoke},
		pluginsdk.Action{ID: "vocab:save", Title: saveTitle, Kind: pluginsdk.KindInvoke},
		pluginsdk.Action{ID: "copy:both", Title: "复制双语对照", Kind: pluginsdk.KindCopyText, Value: both},
	)

	return []pluginsdk.Result{{
		ID:          resID,
		Title:       singleLine(entry.Translation, 90),
		Subtitle:    fmt.Sprintf("%s · %s · 回车复制译文", sourceLabel, dirLabel),
		Actions:     actions,
		PreviewText: preview.String(),
	}}
}

// Execute implements pluginsdk.Handler for KindInvoke actions.
func (p *englishPlugin) Execute(ctx context.Context, req pluginsdk.ExecuteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	switch req.ActionID {
	case "vocab:save":
		return p.execSaveVocab(ctx, req.ResultID)
	case "vocab:delete":
		return p.execDeleteVocab(ctx, req.ResultID)
	case "review:good":
		return p.execReview(ctx, req.ResultID, vocab.GradeGood, "认识")
	case "review:hard":
		return p.execReview(ctx, req.ResultID, vocab.GradeHard, "模糊")
	case "review:again":
		return p.execReview(ctx, req.ResultID, vocab.GradeAgain, "忘了")
	case "detail:enrich":
		return p.execEnrichDetail(ctx, req.ResultID)
	case "audio:play":
		return p.execPlayAudio(ctx, req.ResultID)
	case "export:csv":
		return p.execExport(ctx, "csv")
	case "export:anki":
		return p.execExport(ctx, "anki")
	default:
		return fmt.Errorf("未知动作 %q", req.ActionID)
	}
}

// ExecuteCommand implements pluginsdk.CommandHandler for global shortcut commands.
func (p *englishPlugin) ExecuteCommand(ctx context.Context, req pluginsdk.ExecuteCommandRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	host := p.currentHost()

	switch req.CommandID {
	case "lookup-selection":
		if host == nil {
			return errors.New("划词取词需要新版宿主支持")
		}
		raw, err := pluginsdk.ReadSelectionText(ctx, host)
		if err != nil {
			p.notify(ctx, "error", "划词取词失败", err.Error(), "english-sel")
			return err
		}
		cleaned := normalizeClipboardText(raw)
		if cleaned == "" {
			p.notify(ctx, "info", "未检测到选中文本", "请先在窗口中拖选英文单词或句子，再按划词快捷键。", "english-sel")
			return nil
		}
		p.mu.RLock()
		ctrl := p.selPopup
		p.mu.RUnlock()
		if ctrl != nil {
			ctrl.ShowForText(cleaned, 0, 0, false)
			return nil
		}
		if host.Supports("view.open", 1) {
			if translate.IsSingleWord(cleaned) {
				return pluginsdk.OpenHostView(ctx, host, viewTabDict, map[string]string{"word": cleaned}, false)
			}
			return pluginsdk.OpenHostView(ctx, host, viewTabTranslate, map[string]string{"text": cleaned}, false)
		}
		if translate.IsSingleWord(cleaned) {
			return pluginsdk.ShowQuery(ctx, host, "en "+cleaned)
		}
		return pluginsdk.ShowQuery(ctx, host, "fy "+cleaned)

	case "open-workspace":
		if host == nil {
			return errors.New("打开英语学习窗口需要新版宿主支持")
		}
		if host.Supports("view.open", 1) {
			return pluginsdk.OpenHostView(ctx, host, viewTabDict, nil, true)
		}
		return pluginsdk.ShowQuery(ctx, host, "en ")

	case "lookup-clipboard":
		if host == nil {
			return errors.New("读取剪贴板需要新版宿主支持")
		}
		raw, err := pluginsdk.ReadClipboardText(ctx, host)
		if err != nil {
			p.notify(ctx, "error", "读取剪贴板失败", err.Error(), "english-clip")
			return err
		}
		cleaned := normalizeClipboardText(raw)
		if cleaned == "" {
			p.notify(ctx, "info", "剪贴板为空", "请先复制一个英文单词或句子。", "english-clip")
			return nil
		}
		if host.Supports("view.open", 1) {
			if translate.IsSingleWord(cleaned) {
				return pluginsdk.OpenHostView(ctx, host, viewTabDict, map[string]string{"word": cleaned}, false)
			}
			return pluginsdk.OpenHostView(ctx, host, viewTabTranslate, map[string]string{"text": cleaned}, false)
		}
		var targetQuery string
		if translate.IsSingleWord(cleaned) {
			targetQuery = "en " + cleaned
		} else {
			targetQuery = "fy " + cleaned
		}
		return pluginsdk.ShowQuery(ctx, host, targetQuery)

	case "open-review":
		if host == nil {
			return errors.New("打开复习面板需要新版宿主支持")
		}
		if host.Supports("view.open", 1) {
			return pluginsdk.OpenHostView(ctx, host, viewTabReview, nil, false)
		}
		return pluginsdk.ShowQuery(ctx, host, "en ")

	default:
		return fmt.Errorf("未知命令 %q", req.CommandID)
	}
}

func (p *englishPlugin) execSaveVocab(ctx context.Context, resultID string) error {
	meta, ok := p.resolveMeta(resultID)
	if !ok {
		return fmt.Errorf("未找到对应的词条数据 (%s)", resultID)
	}

	contextSentence := meta.ContextSentence
	// Opportunistically capture a clipboard sentence containing this word as study context.
	if !meta.IsSentence && contextSentence == "" {
		if host := p.currentHost(); host != nil && host.Supports("clipboard.readText", 1) {
			if clip, err := pluginsdk.ReadClipboardText(ctx, host); err == nil {
				if sent := extractClipboardContext(clip, meta.Word); sent != "" {
					contextSentence = sent
				}
			}
		}
	}

	saved, added, err := p.store.Save(vocab.Item{
		ID:              meta.VocabID,
		Word:            meta.Word,
		IsSentence:      meta.IsSentence,
		Phonetic:        meta.Phonetic,
		Tags:            meta.Tags,
		Translation:     meta.Translation,
		FullDefinition:  meta.FullDefinition,
		ContextSentence: contextSentence,
		Exchange:        meta.Exchange,
		AudioURL:        meta.AudioURL,
	})
	if err != nil {
		p.notify(ctx, "error", "收藏生词失败", err.Error(), "english-vocab")
		return err
	}

	msg := saved.Word
	if contextSentence != "" {
		msg += "（已附带剪贴板例句）"
	}
	if added {
		p.notify(ctx, "success", "已加入生词本", msg, "english-vocab")
	} else {
		p.notify(ctx, "info", "已更新生词本", msg, "english-vocab")
	}
	return nil
}

func (p *englishPlugin) execDeleteVocab(ctx context.Context, resultID string) error {
	vocabID := strings.TrimPrefix(resultID, "review:item:")
	if meta, ok := p.getMeta(resultID); ok && meta.VocabID != "" {
		vocabID = meta.VocabID
	}
	deleted, err := p.store.Delete(vocabID)
	if err != nil {
		p.notify(ctx, "error", "移出生词本失败", err.Error(), "english-vocab")
		return err
	}
	if deleted {
		p.notify(ctx, "info", "已移出生词本", vocabID, "english-vocab")
		if host := p.currentHost(); host != nil && host.Supports("launcher.show", 1) {
			_ = pluginsdk.ShowQuery(ctx, host, "en ")
		}
	}
	return nil
}

func (p *englishPlugin) execReview(ctx context.Context, resultID string, quality int, label string) error {
	vocabID := strings.TrimPrefix(resultID, "review:item:")
	if meta, ok := p.getMeta(resultID); ok && meta.VocabID != "" {
		vocabID = meta.VocabID
	}
	updated, err := p.store.RecordReview(vocabID, quality)
	if err != nil {
		p.notify(ctx, "error", "更新复习记录失败", err.Error(), "english-review")
		return err
	}
	if p.state != nil {
		p.state.RecordStudyReview()
	}

	msg := fmt.Sprintf("%s · 下次复习：%d 天后（%s）",
		updated.Word,
		updated.Review.IntervalDays,
		updated.Review.NextReviewAt.Format("01-02"),
	)
	p.notify(ctx, "success", fmt.Sprintf("已标记「%s」", label), msg, "english-review")

	if host := p.currentHost(); host != nil && host.Supports("launcher.show", 1) {
		_ = pluginsdk.ShowQuery(ctx, host, "en ")
	}
	return nil
}

func (p *englishPlugin) execEnrichDetail(ctx context.Context, resultID string) error {
	meta, ok := p.resolveMeta(resultID)
	if !ok {
		return fmt.Errorf("未找到词条 %q", resultID)
	}
	word := strings.ToLower(strings.TrimSpace(meta.Word))
	cfg := p.currentConfig(ctx)

	var notes []string
	var lastErr error

	if cfg.EnableFreeDict {
		fd, err := p.freeDict.Lookup(ctx, word)
		if err == nil && fd != nil {
			p.cache.Set("freedict", word, fd)
			notes = append(notes, fmt.Sprintf("Free Dictionary（%d 条例句）", len(fd.Examples)))
			if fd.AudioURL != "" {
				meta.AudioURL = fd.AudioURL
				p.putMeta(resultID, meta)
			}
		} else if err != nil {
			lastErr = err
		}
	}

	// If Azure credentials are configured, also fetch bilingual dictionary & examples.
	if cfg.TranslateProvider == "azure" && cfg.APIKeySecret != "" {
		az := translate.NewAzureTranslator(cfg.APIKeySecret, cfg.AzureRegion)
		defs, examples, err := az.LookupDictionary(ctx, word)
		if err == nil && (len(defs) > 0 || len(examples) > 0) {
			p.cache.Set("azuredict", word, translate.RichEntry{
				Query:       word,
				Definitions: defs,
				Examples:    examples,
				Source:      "Azure Translator",
			})
			notes = append(notes, fmt.Sprintf("Azure 双语例句（%d 条）", len(examples)))
		} else if err != nil && lastErr == nil {
			lastErr = err
		}
	}

	if len(notes) == 0 {
		if !cfg.EnableFreeDict && (cfg.TranslateProvider != "azure" || cfg.APIKeySecret == "") {
			p.notify(ctx, "info", "未启用线上词典增强", "请在插件设置中启用 Free Dictionary 或配置 Azure Translator。", "english-enrich")
			return nil
		}
		errMsg := "未能获取到额外的例句或发音"
		if lastErr != nil {
			errMsg = lastErr.Error()
		}
		p.notify(ctx, "error", "获取词条详情失败", errMsg, "english-enrich")
		return lastErr
	}

	p.notify(ctx, "success", "已补齐单词详情", word+"："+strings.Join(notes, " + "), "english-enrich")
	if host := p.currentHost(); host != nil && host.Supports("launcher.show", 1) {
		_ = pluginsdk.ShowQuery(ctx, host, "en "+word)
	}
	return nil
}

func (p *englishPlugin) execPlayAudio(ctx context.Context, resultID string) error {
	meta, ok := p.resolveMeta(resultID)
	if !ok {
		return fmt.Errorf("未找到朗读目标 (%s)", resultID)
	}
	speakText := firstNonEmpty(meta.SpeakText, meta.Word)
	audioURL := meta.AudioURL

	if audioURL == "" && !meta.IsSentence {
		var fd dict.FreeDictEntry
		if p.cache.Get("freedict", strings.ToLower(meta.Word), &fd) && fd.AudioURL != "" {
			audioURL = fd.AudioURL
		}
	}

	if p.player == nil {
		return errors.New("音频播放器未初始化")
	}
	if err := p.player.PlayAsync(speakText, audioURL); err != nil {
		p.notify(ctx, "error", "发音播放失败", err.Error(), "english-audio")
		return err
	}
	return nil
}

func (p *englishPlugin) execExport(ctx context.Context, format string) error {
	items := p.store.All()
	if len(items) == 0 {
		p.notify(ctx, "info", "生词本为空", "暂无可导出的生词。", "english-export")
		return nil
	}

	ext := "csv"
	filterName := "CSV 表格文件"
	if format == "anki" {
		ext = "tsv"
		filterName = "Anki TSV 文件"
	}
	defaultName := fmt.Sprintf("fluent-english-vocab-%s.%s", p.now().Format("20060102"), ext)
	p.mu.RLock()
	dd := p.dataDir
	p.mu.RUnlock()
	if dd == "" {
		dd = os.TempDir()
	}
	targetPath := filepath.Join(dd, "exports", defaultName)

	host := p.currentHost()
	if host != nil && host.Supports("dialogs.save", 1) {
		var dialogResp struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := host.Call(ctx, "dialogs.save", map[string]any{
			"title":       "导出生词本",
			"defaultPath": defaultName,
			"filters": []map[string]any{
				{"name": filterName, "extensions": []string{ext}},
			},
		}, &dialogResp)
		if err == nil {
			if dialogResp.Cancelled {
				return nil
			}
			if strings.TrimSpace(dialogResp.Path) != "" {
				targetPath = dialogResp.Path
			}
		}
	}

	if err := vocab.WriteExportFile(targetPath, format, items); err != nil {
		p.notify(ctx, "error", "导出失败", err.Error(), "english-export")
		return err
	}
	p.notify(ctx, "success", "生词本导出成功", fmt.Sprintf("已导出 %d 条至 %s", len(items), targetPath), "english-export")
	if host != nil && host.Supports("shell.reveal", 1) {
		_ = host.Call(ctx, "shell.reveal", map[string]string{"target": targetPath}, nil)
	}
	return nil
}

func (p *englishPlugin) notify(ctx context.Context, kind, title, message, replaceID string) {
	host := p.currentHost()
	if host == nil || !host.Supports("ui.notify", 1) {
		return
	}
	_ = pluginsdk.Notify(ctx, host, pluginsdk.Notice{
		Kind:      kind,
		Title:     title,
		Message:   message,
		ReplaceID: replaceID,
	})
}

func (p *englishPlugin) putMeta(id string, meta cachedResultMeta) {
	p.metaMu.Lock()
	defer p.metaMu.Unlock()
	if len(p.metaMap) > 300 {
		p.metaMap = make(map[string]cachedResultMeta)
	}
	p.metaMap[id] = meta
}

func (p *englishPlugin) getMeta(id string) (cachedResultMeta, bool) {
	p.metaMu.RLock()
	defer p.metaMu.RUnlock()
	m, ok := p.metaMap[id]
	return m, ok
}

func (p *englishPlugin) resolveMeta(resultID string) (cachedResultMeta, bool) {
	if m, ok := p.getMeta(resultID); ok {
		return m, true
	}
	if strings.HasPrefix(resultID, "word:") {
		w := strings.TrimPrefix(resultID, "word:")
		ld := p.currentLocalDict()
		if ld.Wait(context.Background()) == nil {
			res := ld.Lookup(w)
			e := res.Exact
			if e == nil {
				e = res.Lemma
			}
			if e != nil {
				return cachedResultMeta{
					Word:           e.Word,
					Phonetic:       e.Phonetic,
					Tags:           e.Tags,
					Translation:    dict.CompactSummary(e.Translation, 64),
					FullDefinition: e.Translation,
					Exchange:       dict.FormatExchange(e.Exchange),
					SpeakText:      e.Word,
					VocabID:        e.Lower,
				}, true
			}
		}
	}
	if strings.HasPrefix(resultID, "review:item:") {
		id := strings.TrimPrefix(resultID, "review:item:")
		if item, ok := p.store.Get(id); ok {
			return cachedResultMeta{
				Word:            item.Word,
				IsSentence:      item.IsSentence,
				Phonetic:        item.Phonetic,
				Tags:            item.Tags,
				Translation:     item.Translation,
				FullDefinition:  item.FullDefinition,
				ContextSentence: item.ContextSentence,
				Exchange:        item.Exchange,
				AudioURL:        item.AudioURL,
				SpeakText:       item.Word,
				VocabID:         item.ID,
			}, true
		}
	}
	return cachedResultMeta{}, false
}

func formatWordTitle(word, phonetic string, tags []string, saved bool) string {
	var b strings.Builder
	b.WriteString(word)
	if phonetic != "" {
		b.WriteString("  /")
		b.WriteString(phonetic)
		b.WriteString("/")
	}
	if len(tags) > 0 {
		b.WriteString("  [")
		b.WriteString(strings.Join(tags, " · "))
		b.WriteString("]")
	}
	if saved {
		b.WriteString("  ★")
	}
	return b.String()
}

func buildWordPreview(e dict.WordEntry, exchangeText string, hasFD bool, fd dict.FreeDictEntry, hasAZ bool, az translate.RichEntry) string {
	var b strings.Builder
	b.WriteString(e.Word)
	if e.Phonetic != "" {
		b.WriteString("  /")
		b.WriteString(e.Phonetic)
		b.WriteString("/")
	}
	if len(e.Tags) > 0 {
		b.WriteString("  [")
		b.WriteString(strings.Join(e.Tags, " · "))
		b.WriteString("]")
	}
	b.WriteString("\n\n")
	b.WriteString(e.Translation)

	if exchangeText != "" {
		b.WriteString("\n\n词形变化：\n")
		b.WriteString(exchangeText)
	}

	if hasFD {
		if len(fd.Definitions) > 0 {
			b.WriteString("\n\n英英释义（Free Dictionary）：")
			for _, d := range fd.Definitions {
				b.WriteString("\n" + d.POS + " " + strings.Join(d.Meanings, " ; "))
			}
		}
		if len(fd.Examples) > 0 {
			b.WriteString("\n\n英文例句：")
			for _, ex := range fd.Examples {
				b.WriteString("\n• " + ex)
			}
		}
	}

	if hasAZ && len(az.Examples) > 0 {
		b.WriteString("\n\n双语例句（Azure）：")
		for _, ex := range az.Examples {
			b.WriteString("\n• " + ex.EN)
			if ex.ZH != "" {
				b.WriteString("\n  " + ex.ZH)
			}
		}
	}

	return b.String()
}

func debounceWait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func normalizeClipboardText(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	runes := []rune(joined)
	if len(runes) > 600 {
		joined = string(runes[:600])
	}
	return joined
}

func extractClipboardContext(clip, word string) string {
	cleaned := normalizeClipboardText(clip)
	if cleaned == "" || translate.IsSingleWord(cleaned) {
		return ""
	}
	if len([]rune(cleaned)) > 240 {
		return ""
	}
	if strings.Contains(strings.ToLower(cleaned), strings.ToLower(word)) {
		return cleaned
	}
	return ""
}

func singleLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
