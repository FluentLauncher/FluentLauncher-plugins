package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/dict"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/vocab"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	viewTabDict      = "dict"
	viewTabTranslate = "translate"
	viewTabReview    = "review"
	viewTabNotebook  = "notebook"
)

const (
	dirAuto = "自动检测"
	dirEnZh = "英 → 中"
	dirZhEn = "中 → 英"
)

type viewSessionState struct {
	mu        sync.Mutex
	sessionID string
	tab       string
	closed    bool

	// Dictionary tab state
	dictQuery    string
	selectedWord string
	dictLoading  bool
	dictCancel   context.CancelFunc

	// Translate tab state
	transInput    string
	transDir      string
	transProvider string
	transLoading  bool
	transResult   *translate.RichEntry
	transErr      string
	transCancel   context.CancelFunc

	// Review flashcard tab state
	reviewIndex    int
	reviewRevealed bool
	reviewWordID   string

	// Notebook tab state
	notebookQuery      string
	notebookSelectedID string

	statusMsg string
}

func (s *viewSessionState) cancelPendingLocked() {
	if s.dictCancel != nil {
		s.dictCancel()
		s.dictCancel = nil
	}
	if s.transCancel != nil {
		s.transCancel()
		s.transCancel = nil
	}
}

func (p *englishPlugin) getOrCreateSession(sessionID string) *viewSessionState {
	p.viewsMu.Lock()
	defer p.viewsMu.Unlock()
	if p.views == nil {
		p.views = make(map[string]*viewSessionState)
	}
	if s, ok := p.views[sessionID]; ok {
		return s
	}
	s := &viewSessionState{
		sessionID: sessionID,
		tab:       viewTabDict,
		transDir:  dirAuto,
	}
	p.views[sessionID] = s
	return s
}

func (p *englishPlugin) findSession(sessionID string) *viewSessionState {
	p.viewsMu.Lock()
	defer p.viewsMu.Unlock()
	if p.views == nil {
		return nil
	}
	return p.views[sessionID]
}

// OpenView implements pluginsdk.ViewHandler.
func (p *englishPlugin) OpenView(ctx context.Context, req pluginsdk.ViewOpenRequest) (pluginsdk.ViewModel, error) {
	cfg := p.currentConfig(ctx)
	s := p.getOrCreateSession(req.SessionID)

	s.mu.Lock()
	s.closed = false
	s.cancelPendingLocked()
	s.transProvider = cfg.TranslateProvider
	if s.transDir == "" {
		s.transDir = dirAuto
	}
	s.statusMsg = ""

	switch req.ViewID {
	case viewTabTranslate:
		s.tab = viewTabTranslate
		if txt := strings.TrimSpace(req.Params["text"]); txt != "" {
			s.transInput = txt
			s.transResult = nil
			s.transErr = ""
		}
	case viewTabReview:
		s.tab = viewTabReview
		s.reviewRevealed = false
		s.reviewIndex = 0
		s.reviewWordID = ""
	case viewTabNotebook:
		s.tab = viewTabNotebook
	default:
		s.tab = viewTabDict
		if w := strings.TrimSpace(req.Params["word"]); w != "" {
			s.dictQuery = w
			s.selectedWord = strings.ToLower(w)
		}
	}
	s.mu.Unlock()

	return p.renderAndKickAsync(ctx, s, cfg), nil
}

// HandleViewEvent implements pluginsdk.ViewHandler.
func (p *englishPlugin) HandleViewEvent(ctx context.Context, ev pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	s := p.findSession(ev.SessionID)
	if s == nil {
		return pluginsdk.ViewEventResult{Close: true}, nil
	}
	cfg := p.currentConfig(ctx)

	switch ev.Type {
	case pluginsdk.ViewEventTab:
		s.mu.Lock()
		s.cancelPendingLocked()
		s.tab = ev.TargetID
		s.statusMsg = ""
		if ev.TargetID == viewTabReview {
			s.reviewRevealed = false
			s.reviewIndex = 0
			s.reviewWordID = ""
		}
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventSearch:
		s.mu.Lock()
		s.statusMsg = ""
		switch s.tab {
		case viewTabNotebook:
			s.notebookQuery = strings.TrimSpace(ev.Value)
			s.notebookSelectedID = ""
		default:
			s.dictQuery = strings.TrimSpace(ev.Value)
			s.selectedWord = ""
			if s.dictCancel != nil {
				s.dictCancel()
				s.dictCancel = nil
			}
			s.dictLoading = false
		}
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventSelect:
		s.mu.Lock()
		s.statusMsg = ""
		switch s.tab {
		case viewTabNotebook:
			s.notebookSelectedID = ev.TargetID
		default:
			s.selectedWord = ev.TargetID
			if s.dictCancel != nil {
				s.dictCancel()
				s.dictCancel = nil
			}
			s.dictLoading = false
		}
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventInput:
		s.mu.Lock()
		s.transInput = ev.Value
		s.transResult = nil
		s.transErr = ""
		s.statusMsg = ""
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventDropdown:
		s.mu.Lock()
		s.statusMsg = ""
		switch ev.TargetID {
		case "direction":
			s.transDir = ev.Value
			s.transResult = nil
			s.transErr = ""
		case "provider":
			s.transProvider = ev.Value
			s.transResult = nil
			s.transErr = ""
		}
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventAction:
		p.handleViewAction(ctx, s, cfg, ev.TargetID)
		vm := p.renderViewModel(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil
	}

	vm := p.renderViewModel(ctx, s, cfg)
	return pluginsdk.ViewEventResult{View: &vm}, nil
}

// CloseView implements pluginsdk.ViewHandler.
func (p *englishPlugin) CloseView(_ context.Context, req pluginsdk.ViewCloseRequest) error {
	p.viewsMu.Lock()
	s := p.views[req.SessionID]
	delete(p.views, req.SessionID)
	p.viewsMu.Unlock()

	if s != nil {
		s.mu.Lock()
		s.closed = true
		s.cancelPendingLocked()
		s.mu.Unlock()
	}
	return nil
}

func (p *englishPlugin) handleViewAction(ctx context.Context, s *viewSessionState, cfg Config, actionID string) {
	switch actionID {
	case "dict:play":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		audioURL := p.cachedAudioURL(word)
		if err := p.playWordAudio(word, audioURL); err != nil {
			p.setSessionStatus(s, "朗读失败："+err.Error())
		} else {
			p.setSessionStatus(s, "正在朗读："+word)
		}

	case "dict:save":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		p.saveWordFromView(ctx, s, word)

	case "dict:enrich":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		p.startAsyncDictEnrich(s, cfg, word, true)

	case "dict:copy":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		if e := p.lookupWordEntry(word); e != nil {
			txt := e.Word
			if e.Phonetic != "" {
				txt += " /" + e.Phonetic + "/"
			}
			txt += "\n" + e.Translation
			p.writeClipboard(ctx, txt)
			p.setSessionStatus(s, "已复制 "+e.Word+" 的释义")
		}

	case "dict:cambridge":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		target := "https://dictionary.cambridge.org/dictionary/english-chinese-simplified/" + url.PathEscape(strings.ToLower(word))
		p.openExternalURL(ctx, target)

	case "dict:to-translate":
		s.mu.Lock()
		q := strings.TrimSpace(s.dictQuery)
		s.tab = viewTabTranslate
		if q != "" {
			s.transInput = q
			s.transResult = nil
			s.transErr = ""
		}
		s.mu.Unlock()
		p.startAsyncTranslate(s, cfg, true)

	case "trans:run":
		p.startAsyncTranslate(s, cfg, true)

	case "trans:swap":
		s.mu.Lock()
		switch s.transDir {
		case dirEnZh:
			s.transDir = dirZhEn
		case dirZhEn:
			s.transDir = dirEnZh
		default:
			if translate.ContainsChinese(s.transInput) {
				s.transDir = dirEnZh
			} else {
				s.transDir = dirZhEn
			}
		}
		if s.transResult != nil && strings.TrimSpace(s.transResult.Translation) != "" {
			s.transInput = s.transResult.Translation
		}
		s.transResult = nil
		s.transErr = ""
		s.mu.Unlock()
		p.startAsyncTranslate(s, cfg, true)

	case "trans:play":
		s.mu.Lock()
		in := strings.TrimSpace(s.transInput)
		res := s.transResult
		s.mu.Unlock()
		speak := in
		if translate.ContainsChinese(in) && res != nil && strings.TrimSpace(res.Translation) != "" {
			speak = res.Translation
		}
		if speak == "" {
			return
		}
		if err := p.playWordAudio(speak, ""); err != nil {
			p.setSessionStatus(s, "朗读失败："+err.Error())
		} else {
			p.setSessionStatus(s, "正在朗读英文…")
		}

	case "trans:copy":
		s.mu.Lock()
		res := s.transResult
		s.mu.Unlock()
		if res != nil && res.Translation != "" {
			p.writeClipboard(ctx, res.Translation)
			p.setSessionStatus(s, "已复制译文到剪贴板")
		}

	case "trans:copy-both":
		s.mu.Lock()
		res := s.transResult
		s.mu.Unlock()
		if res != nil && res.Translation != "" {
			p.writeClipboard(ctx, res.Query+"\n"+res.Translation)
			p.setSessionStatus(s, "已复制双语对照")
		}

	case "trans:save":
		s.mu.Lock()
		res := s.transResult
		s.mu.Unlock()
		if res == nil || strings.TrimSpace(res.Query) == "" {
			return
		}
		_, added, err := p.store.Save(vocab.Item{
			Word:           res.Query,
			IsSentence:     res.IsSentence,
			Translation:    singleLine(res.Translation, 90),
			FullDefinition: res.Translation,
		})
		if err != nil {
			p.setSessionStatus(s, "收藏失败："+err.Error())
		} else if added {
			p.setSessionStatus(s, "已收藏到生词本")
		} else {
			p.setSessionStatus(s, "已更新生词本记录")
		}

	case "trans:use-auto":
		s.mu.Lock()
		s.transProvider = "auto"
		s.transResult = nil
		s.transErr = ""
		s.mu.Unlock()
		p.startAsyncTranslate(s, cfg, true)

	case "review:reveal":
		s.mu.Lock()
		s.reviewRevealed = true
		s.mu.Unlock()

	case "review:good":
		p.gradeCurrentReview(s, vocab.GradeGood, "认识")
	case "review:hard":
		p.gradeCurrentReview(s, vocab.GradeHard, "模糊")
	case "review:again":
		p.gradeCurrentReview(s, vocab.GradeAgain, "忘了")

	case "review:play":
		if item, ok := p.currentReviewItem(s, cfg); ok {
			audioURL := firstNonEmpty(item.AudioURL, p.cachedAudioURL(item.Word))
			if err := p.playWordAudio(item.Word, audioURL); err != nil {
				p.setSessionStatus(s, "朗读失败："+err.Error())
			} else {
				p.setSessionStatus(s, "正在朗读："+item.Word)
			}
		}

	case "review:delete":
		if item, ok := p.currentReviewItem(s, cfg); ok {
			_, _ = p.store.Delete(item.ID)
			s.mu.Lock()
			s.reviewRevealed = false
			s.reviewWordID = ""
			s.statusMsg = "已移出生词本：" + item.Word
			s.mu.Unlock()
		}

	case "notebook:play":
		if item, ok := p.currentNotebookItem(s); ok {
			audioURL := firstNonEmpty(item.AudioURL, p.cachedAudioURL(item.Word))
			if err := p.playWordAudio(item.Word, audioURL); err != nil {
				p.setSessionStatus(s, "朗读失败："+err.Error())
			} else {
				p.setSessionStatus(s, "正在朗读："+item.Word)
			}
		}

	case "notebook:copy":
		if item, ok := p.currentNotebookItem(s); ok {
			body := item.FullDefinition
			if body == "" {
				body = item.Translation
			}
			p.writeClipboard(ctx, item.Word+"\n"+body)
			p.setSessionStatus(s, "已复制："+item.Word)
		}

	case "notebook:delete":
		if item, ok := p.currentNotebookItem(s); ok {
			_, _ = p.store.Delete(item.ID)
			s.mu.Lock()
			s.notebookSelectedID = ""
			s.statusMsg = "已删除：" + item.Word
			s.mu.Unlock()
		}

	case "export:csv":
		if err := p.execExport(ctx, "csv"); err == nil {
			p.setSessionStatus(s, "已导出 CSV 生词本")
		}
	case "export:anki":
		if err := p.execExport(ctx, "anki"); err == nil {
			p.setSessionStatus(s, "已导出 Anki TSV 生词本")
		}
	}
}

func (p *englishPlugin) renderAndKickAsync(ctx context.Context, s *viewSessionState, cfg Config) pluginsdk.ViewModel {
	vm := p.renderViewModel(ctx, s, cfg)
	s.mu.Lock()
	tab := s.tab
	selected := s.selectedWord
	transIn := strings.TrimSpace(s.transInput)
	hasTrans := s.transResult != nil || s.transErr != ""
	s.mu.Unlock()

	switch tab {
	case viewTabDict:
		if selected != "" && cfg.EnableFreeDict {
			var fd dict.FreeDictEntry
			if !p.cache.Get("freedict", selected, &fd) {
				p.startAsyncDictEnrich(s, cfg, selected, false)
				vm = p.renderViewModel(ctx, s, cfg)
			}
		}
	case viewTabTranslate:
		if transIn != "" && !hasTrans {
			p.startAsyncTranslate(s, cfg, false)
			vm = p.renderViewModel(ctx, s, cfg)
		}
	}
	return vm
}

func (p *englishPlugin) renderViewModel(ctx context.Context, s *viewSessionState, cfg Config) pluginsdk.ViewModel {
	total, dueCount := p.store.Stats(p.now())
	dueBadge := ""
	if dueCount > 0 {
		dueBadge = strconv.Itoa(dueCount)
	}
	nbBadge := ""
	if total > 0 {
		nbBadge = strconv.Itoa(total)
	}
	tabs := []pluginsdk.ViewTab{
		{ID: viewTabDict, Title: "查词"},
		{ID: viewTabTranslate, Title: "翻译"},
		{ID: viewTabReview, Title: "复习", Badge: dueBadge},
		{ID: viewTabNotebook, Title: "生词本", Badge: nbBadge},
	}

	s.mu.Lock()
	tab := s.tab
	s.mu.Unlock()

	switch tab {
	case viewTabTranslate:
		return p.renderTranslateView(s, cfg, tabs)
	case viewTabReview:
		return p.renderReviewView(s, cfg, tabs, total, dueCount)
	case viewTabNotebook:
		return p.renderNotebookView(s, tabs, total)
	default:
		return p.renderDictView(ctx, s, cfg, tabs)
	}
}

func (p *englishPlugin) renderDictView(ctx context.Context, s *viewSessionState, cfg Config, tabs []pluginsdk.ViewTab) pluginsdk.ViewModel {
	s.mu.Lock()
	query := strings.TrimSpace(s.dictQuery)
	selected := s.selectedWord
	loading := s.dictLoading
	status := s.statusMsg
	s.mu.Unlock()

	ld := p.currentLocalDict()
	_ = ld.Wait(ctx)

	var items []pluginsdk.ViewListItem
	var activeEntry *dict.WordEntry
	var lemmaNote string

	if query == "" {
		// Show recently saved words or starter sample words when search box is empty.
		savedAll := p.store.All()
		for _, it := range savedAll {
			if it.IsSentence {
				continue
			}
			badge := ""
			if len(it.Tags) > 0 {
				badge = it.Tags[0]
			}
			items = append(items, pluginsdk.ViewListItem{
				ID:       strings.ToLower(it.Word),
				Title:    it.Word,
				Subtitle: it.Translation,
				Badge:    badge,
			})
			if len(items) >= 12 {
				break
			}
		}
		if len(items) == 0 {
			for _, sample := range []string{"implement", "algorithm", "architecture", "serendipity", "ephemeral"} {
				if e := p.lookupWordEntry(sample); e != nil {
					badge := ""
					if len(e.Tags) > 0 {
						badge = e.Tags[0]
					}
					items = append(items, pluginsdk.ViewListItem{
						ID:       e.Lower,
						Title:    e.Word,
						Subtitle: dict.CompactSummary(e.Translation, 36),
						Badge:    badge,
					})
				}
			}
		}
	} else if translate.IsSingleWord(query) {
		res := ld.Lookup(query)
		prefs := ld.PrefixSearch(query, 10, true)
		seen := map[string]bool{}
		addEntry := func(e dict.WordEntry, note string) {
			if seen[e.Lower] {
				return
			}
			seen[e.Lower] = true
			badge := ""
			if len(e.Tags) > 0 {
				badge = e.Tags[0]
			}
			sub := dict.CompactSummary(e.Translation, 36)
			if note != "" {
				sub = note + " · " + sub
			}
			items = append(items, pluginsdk.ViewListItem{
				ID:       e.Lower,
				Title:    e.Word,
				Subtitle: sub,
				Badge:    badge,
			})
		}
		if res.Exact != nil {
			addEntry(*res.Exact, res.LemmaNote)
		}
		if res.Lemma != nil {
			addEntry(*res.Lemma, res.LemmaNote)
			if res.Exact == nil {
				lemmaNote = res.LemmaNote
			}
		}
		for _, pe := range prefs {
			addEntry(pe, "")
		}
	}

	if selected == "" && len(items) > 0 {
		selected = items[0].ID
		s.mu.Lock()
		s.selectedWord = selected
		s.mu.Unlock()
	}
	if selected != "" {
		activeEntry = p.lookupWordEntry(selected)
	}

	var blocks []pluginsdk.ViewBlock
	if activeEntry != nil {
		var fd dict.FreeDictEntry
		hasFD := p.cache.Get("freedict", activeEntry.Lower, &fd)
		var az translate.RichEntry
		hasAZ := p.cache.Get("azuredict", activeEntry.Lower, &az)

		phonetic := firstNonEmpty(activeEntry.Phonetic, fd.PhoneticUS, fd.PhoneticUK)
		subLine := ""
		if fd.PhoneticUS != "" && fd.PhoneticUK != "" && fd.PhoneticUS != fd.PhoneticUK {
			subLine = fmt.Sprintf("美 /%s/   英 /%s/", fd.PhoneticUS, fd.PhoneticUK)
		} else if phonetic != "" {
			subLine = "/" + phonetic + "/"
		}
		if lemmaNote != "" {
			if subLine != "" {
				subLine += "   ·   " + lemmaNote
			} else {
				subLine = lemmaNote
			}
		}

		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:     "heading",
			Title:    activeEntry.Word,
			Subtitle: subLine,
		})
		if len(activeEntry.Tags) > 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:   "badges",
				Badges: activeEntry.Tags,
			})
		}

		saved := p.store.Contains(activeEntry.Lower)
		saveBtn := pluginsdk.ViewButton{
			ID:       "dict:save",
			Title:    "加入生词本",
			Icon:     "star",
			Shortcut: "Ctrl+S",
		}
		if saved {
			saveBtn.Title = "已收藏"
			saveBtn.Icon = "star-filled"
		}
		audioTitle := "朗读发音"
		if fd.AudioURL != "" {
			audioTitle = "真人发音"
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "dict:play", Title: audioTitle, Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				saveBtn,
				{ID: "dict:copy", Title: "复制释义", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "dict:enrich", Title: "刷新例句", Icon: "refresh"},
				{ID: "dict:cambridge", Title: "剑桥词典", Icon: "external", Tone: "subtle"},
			},
		})
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "section",
			Title: "中文释义",
			Text:  activeEntry.Translation,
		})
		if exText := dict.FormatExchange(activeEntry.Exchange); exText != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "词形变化",
				Text:  exText,
			})
		}
		if hasFD && len(fd.Definitions) > 0 {
			var engLines []string
			for _, d := range fd.Definitions {
				engLines = append(engLines, d.POS+" "+strings.Join(d.Meanings, " ; "))
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "英英释义（Free Dictionary）",
				Text:  strings.Join(engLines, "\n"),
			})
		}
		if hasAZ && len(az.Examples) > 0 {
			var lines []string
			for _, ex := range az.Examples {
				if ex.ZH != "" {
					lines = append(lines, "• "+ex.EN+"\n  "+ex.ZH)
				} else {
					lines = append(lines, "• "+ex.EN)
				}
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "双语例句（Azure）",
				Text:  strings.Join(lines, "\n"),
			})
		} else if hasFD && len(fd.Examples) > 0 {
			var lines []string
			for _, ex := range fd.Examples {
				lines = append(lines, "• "+ex)
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "英文例句（Free Dictionary）",
				Text:  strings.Join(lines, "\n"),
			})
		} else if loading {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "loading",
				Text: "正在后台拉取英英释义、例句与 MP3 发音…",
			})
		}
	} else if query != "" {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "info",
			Title: "本地离线词库未收录该表达",
			Text:  "你可以直接切换到「翻译」标签页进行中英整句/短语翻译。",
		})
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "dict:to-translate", Title: "去翻译页翻译这句话", Icon: "swap", Tone: "primary"},
			},
		})
	} else {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "info",
			Title: "在上方输入英文单词即可秒查",
			Text:  "内置 80,000 词条离线词库，支持前缀联想、词形还原、一键真人/TTS 发音与生词本收藏。",
		})
	}

	if status == "" {
		status = fmt.Sprintf("本地词库 %d 词就绪 · Ctrl+P 发音 · Ctrl+S 收藏", ld.Count())
	}

	return pluginsdk.ViewModel{
		ViewID:            viewTabDict,
		Title:             "英语查词",
		Layout:            pluginsdk.ViewLayoutListDetail,
		Detachable:        true,
		Loading:           loading,
		StatusText:        status,
		SearchPlaceholder: "输入英文单词实时查词（如 implement / ran / serendipity）…",
		SearchValue:       query,
		Tabs:              tabs,
		ActiveTab:         viewTabDict,
		Items:             items,
		SelectedItemID:    selected,
		Blocks:            blocks,
	}
}

func (p *englishPlugin) renderTranslateView(s *viewSessionState, cfg Config, tabs []pluginsdk.ViewTab) pluginsdk.ViewModel {
	s.mu.Lock()
	input := s.transInput
	dir := s.transDir
	provider := s.transProvider
	loading := s.transLoading
	res := s.transResult
	errText := s.transErr
	status := s.statusMsg
	s.mu.Unlock()

	if provider == "" {
		provider = cfg.TranslateProvider
	}
	if dir == "" {
		dir = dirAuto
	}

	var blocks []pluginsdk.ViewBlock
	switch {
	case strings.TrimSpace(input) == "":
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "info",
			Title: "输入或粘贴任意英文/中文句子",
			Text:  "停止输入 300ms 后自动异步翻译，支持多行文本与长句，不受搜索面板 1500ms 超时限制。",
		})
	case loading:
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "loading",
			Text: fmt.Sprintf("正在通过 %s 异步翻译中…", provider),
		})
	case errText != "":
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "warning",
			Title: "翻译未完成",
			Text:  errText,
		})
		btns := []pluginsdk.ViewButton{
			{ID: "trans:run", Title: "重试翻译", Icon: "refresh", Tone: "primary"},
		}
		if provider != "auto" {
			btns = append(btns, pluginsdk.ViewButton{ID: "trans:use-auto", Title: "切换为 auto 免费模式", Icon: "swap"})
		}
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "buttons", Buttons: btns})
	case res != nil:
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "section",
			Title: fmt.Sprintf("译文（%s）", res.Source),
			Text:  res.Translation,
		})
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "trans:play", Title: "朗读英文", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "trans:copy", Title: "复制译文", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "trans:save", Title: "收藏到生词本", Icon: "star", Shortcut: "Ctrl+S"},
				{ID: "trans:copy-both", Title: "复制双语", Icon: "copy", Tone: "subtle"},
				{ID: "trans:run", Title: "重译", Icon: "refresh", Tone: "subtle"},
			},
		})
		if len(res.Definitions) > 0 {
			var lines []string
			for _, d := range res.Definitions {
				prefix := ""
				if d.POS != "" {
					prefix = d.POS + " "
				}
				lines = append(lines, prefix+strings.Join(d.Meanings, "；"))
			}
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "词典释义",
				Text:  strings.Join(lines, "\n"),
			})
		}
		if len(res.Examples) > 0 {
			var lines []string
			for _, ex := range res.Examples {
				if ex.ZH != "" {
					lines = append(lines, "• "+ex.EN+"\n  "+ex.ZH)
				} else {
					lines = append(lines, "• "+ex.EN)
				}
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "参考例句",
				Text:  strings.Join(lines, "\n"),
			})
		}
	}

	if status == "" {
		status = fmt.Sprintf("当前翻译引擎：%s · 方向：%s", provider, dir)
	}

	return pluginsdk.ViewModel{
		ViewID:           viewTabTranslate,
		Title:            "整句翻译",
		Layout:           pluginsdk.ViewLayoutSplitIO,
		Detachable:       true,
		Loading:          loading,
		StatusText:       status,
		Tabs:             tabs,
		ActiveTab:        viewTabTranslate,
		InputLabel:       "原文（支持多行粘贴）",
		InputPlaceholder: "输入或粘贴需要翻译的英文/中文句子…",
		InputValue:       input,
		Dropdowns: []pluginsdk.ViewDropdown{
			{ID: "direction", Label: "方向", Value: dir, Options: []string{dirAuto, dirEnZh, dirZhEn}},
			{ID: "provider", Label: "引擎", Value: provider, Options: []string{"auto", "edge_free", "google_gtx", "baidu", "tencent", "azure"}},
		},
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "trans:swap", Title: "互换", Icon: "swap", Tone: "subtle"},
			{ID: "trans:run", Title: "翻译", Icon: "refresh", Tone: "primary"},
		},
		Blocks: blocks,
	}
}

func (p *englishPlugin) renderReviewView(s *viewSessionState, cfg Config, tabs []pluginsdk.ViewTab, total, dueCount int) pluginsdk.ViewModel {
	item, ok := p.currentReviewItem(s, cfg)
	s.mu.Lock()
	revealed := s.reviewRevealed
	status := s.statusMsg
	s.mu.Unlock()

	headerActions := []pluginsdk.ViewButton{
		{ID: "export:csv", Title: "导出 CSV", Icon: "download", Tone: "subtle"},
		{ID: "export:anki", Title: "Anki TSV", Icon: "download", Tone: "subtle"},
	}

	var blocks []pluginsdk.ViewBlock
	if !ok {
		title := "今日复习已全部完成"
		msg := fmt.Sprintf("生词本共收录 %d 个词条，当前没有到期需要复习的生词。", total)
		if total == 0 {
			title = "生词本还是空的"
			msg = "切换到「查词」或「翻译」标签页，点击「加入生词本」后，这里会自动生成 SM-2 复习闪卡。"
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "success",
			Title: title,
			Text:  msg,
		})
	} else {
		phoneticLine := ""
		if item.Phonetic != "" {
			phoneticLine = "/" + item.Phonetic + "/"
		}
		metaInfo := fmt.Sprintf("剩余 %d 个待复习 · 已复习 %d 次 · 当前间隔 %d 天", dueCount, item.Review.ReviewCount, item.Review.IntervalDays)
		if phoneticLine != "" {
			phoneticLine += "   ·   " + metaInfo
		} else {
			phoneticLine = metaInfo
		}

		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:     "heading",
			Title:    item.Word,
			Subtitle: phoneticLine,
		})
		if len(item.Tags) > 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:   "badges",
				Badges: item.Tags,
			})
		}
		if item.ContextSentence != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "callout",
				Tone:  "info",
				Title: "收藏原句",
				Text:  item.ContextSentence,
			})
		}

		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "review:play", Title: "朗读发音", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "review:delete", Title: "移出生词本", Icon: "trash", Tone: "subtle"},
			},
		})
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})

		if !revealed {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "review:reveal", Title: "显示中文释义与例句", Icon: "book", Tone: "primary", Shortcut: "Space"},
				},
			})
		} else {
			meaning := item.FullDefinition
			if meaning == "" {
				meaning = item.Translation
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "中文释义",
				Text:  meaning,
			})
			if item.Exchange != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "section",
					Title: "词形变化",
					Text:  item.Exchange,
				})
			}
			var fd dict.FreeDictEntry
			if !item.IsSentence && p.cache.Get("freedict", strings.ToLower(item.Word), &fd) && len(fd.Examples) > 0 {
				var lines []string
				for _, ex := range fd.Examples {
					lines = append(lines, "• "+ex)
				}
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "section",
					Title: "参考例句",
					Text:  strings.Join(lines, "\n"),
				})
			}
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "review:again", Title: "忘了（明天再见）", Tone: "danger", Shortcut: "1"},
					{ID: "review:hard", Title: "模糊（短间隔）", Shortcut: "2"},
					{ID: "review:good", Title: "认识（拉长间隔）", Icon: "check", Tone: "primary", Shortcut: "3"},
				},
			})
		}
	}

	if status == "" {
		status = fmt.Sprintf("SM-2 间隔重复 · 今日待复习 %d / 共 %d 词 · Space 翻面 · 1/2/3 打分", dueCount, total)
	}

	return pluginsdk.ViewModel{
		ViewID:        viewTabReview,
		Title:         "生词闪卡复习",
		Layout:        pluginsdk.ViewLayoutCard,
		Detachable:    true,
		StatusText:    status,
		Tabs:          tabs,
		ActiveTab:     viewTabReview,
		HeaderActions: headerActions,
		Blocks:        blocks,
	}
}

func (p *englishPlugin) renderNotebookView(s *viewSessionState, tabs []pluginsdk.ViewTab, total int) pluginsdk.ViewModel {
	s.mu.Lock()
	query := strings.ToLower(strings.TrimSpace(s.notebookQuery))
	selectedID := s.notebookSelectedID
	status := s.statusMsg
	s.mu.Unlock()

	all := p.store.All()
	var filtered []vocab.Item
	for _, it := range all {
		if query == "" ||
			strings.Contains(strings.ToLower(it.Word), query) ||
			strings.Contains(strings.ToLower(it.Translation), query) ||
			strings.Contains(strings.ToLower(it.ContextSentence), query) {
			filtered = append(filtered, it)
		}
	}

	items := make([]pluginsdk.ViewListItem, 0, len(filtered))
	var active *vocab.Item
	for i := range filtered {
		it := filtered[i]
		badge := ""
		if it.Review.IsDue(p.now()) {
			badge = "待复习"
		} else if it.Review.IntervalDays > 0 {
			badge = fmt.Sprintf("%d天", it.Review.IntervalDays)
		}
		items = append(items, pluginsdk.ViewListItem{
			ID:       it.ID,
			Title:    singleLine(it.Word, 28),
			Subtitle: singleLine(it.Translation, 34),
			Badge:    badge,
		})
		if selectedID == it.ID {
			cp := it
			active = &cp
		}
	}
	if active == nil && len(filtered) > 0 {
		cp := filtered[0]
		active = &cp
		selectedID = cp.ID
		s.mu.Lock()
		s.notebookSelectedID = selectedID
		s.mu.Unlock()
	}

	var blocks []pluginsdk.ViewBlock
	if active != nil {
		sub := ""
		if active.Phonetic != "" {
			sub = "/" + active.Phonetic + "/  ·  "
		}
		sub += fmt.Sprintf("复习 %d 次 · 间隔 %d 天 · 下次 %s",
			active.Review.ReviewCount,
			active.Review.IntervalDays,
			active.Review.NextReviewAt.Format("2006-01-02"),
		)
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:     "heading",
			Title:    active.Word,
			Subtitle: sub,
		})
		if len(active.Tags) > 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "badges", Badges: active.Tags})
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "notebook:play", Title: "朗读发音", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "notebook:copy", Title: "复制", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "notebook:delete", Title: "删除", Icon: "trash", Tone: "danger"},
			},
		})
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
		meaning := active.FullDefinition
		if meaning == "" {
			meaning = active.Translation
		}
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "释义", Text: meaning})
		if active.Exchange != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "词形变化", Text: active.Exchange})
		}
		if active.ContextSentence != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "收藏原句", Text: active.ContextSentence})
		}
	} else {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "info",
			Title: "暂无匹配的生词",
			Text:  "可在「查词」或「翻译」页一键收藏单词与例句。",
		})
	}

	if status == "" {
		status = fmt.Sprintf("生词本共 %d 条 · 筛选命中 %d 条", total, len(filtered))
	}

	return pluginsdk.ViewModel{
		ViewID:            viewTabNotebook,
		Title:             "生词本管理",
		Layout:            pluginsdk.ViewLayoutListDetail,
		Detachable:        true,
		StatusText:        status,
		SearchPlaceholder: "按单词、中文释义或原句筛选生词…",
		SearchValue:       s.notebookQuery,
		Tabs:              tabs,
		ActiveTab:         viewTabNotebook,
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "export:csv", Title: "导出 CSV", Icon: "download", Tone: "subtle"},
			{ID: "export:anki", Title: "Anki TSV", Icon: "download", Tone: "subtle"},
		},
		Items:          items,
		SelectedItemID: selectedID,
		Blocks:         blocks,
	}
}

func (p *englishPlugin) startAsyncDictEnrich(s *viewSessionState, cfg Config, word string, force bool) {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" {
		return
	}
	if !force && !cfg.EnableFreeDict {
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.dictCancel != nil {
		s.dictCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	s.dictCancel = cancel
	s.dictLoading = true
	s.mu.Unlock()

	go func() {
		defer cancel()
		if cfg.EnableFreeDict {
			if fd, err := p.freeDict.Lookup(ctx, lower); err == nil && fd != nil {
				p.cache.Set("freedict", lower, fd)
			}
		}
		if cfg.TranslateProvider == "azure" && cfg.APIKeySecret != "" && ctx.Err() == nil {
			az := translate.NewAzureTranslator(cfg.APIKeySecret, cfg.AzureRegion)
			if defs, examples, err := az.LookupDictionary(ctx, lower); err == nil && (len(defs) > 0 || len(examples) > 0) {
				p.cache.Set("azuredict", lower, translate.RichEntry{
					Query:       lower,
					Definitions: defs,
					Examples:    examples,
					Source:      "Azure Translator",
				})
			}
		}

		s.mu.Lock()
		stillSame := !s.closed && s.tab == viewTabDict && s.selectedWord == lower
		if stillSame {
			s.dictLoading = false
		}
		s.mu.Unlock()

		if stillSame && ctx.Err() == nil {
			p.pushSessionView(s, cfg)
		}
	}()
}

func (p *englishPlugin) startAsyncTranslate(s *viewSessionState, cfg Config, immediate bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.transCancel != nil {
		s.transCancel()
		s.transCancel = nil
	}
	text := strings.TrimSpace(s.transInput)
	dir := s.transDir
	provider := s.transProvider
	if provider == "" {
		provider = cfg.TranslateProvider
	}
	if text == "" {
		s.transLoading = false
		s.transResult = nil
		s.transErr = ""
		s.mu.Unlock()
		return
	}

	from, to := resolveDirection(text, dir)
	cacheKey := fmt.Sprintf("%s|%s|%s|%s", provider, from, to, text)
	var cached translate.RichEntry
	if !immediate && p.cache.Get("tr", cacheKey, &cached) && cached.Translation != "" {
		cp := cached
		s.transLoading = false
		s.transResult = &cp
		s.transErr = ""
		s.mu.Unlock()
		return
	}

	effCfg := cfg
	effCfg.TranslateProvider = provider
	tr, buildErr := p.buildTranslator(effCfg)
	if buildErr != nil {
		s.transLoading = false
		s.transResult = nil
		s.transErr = buildErr.Error()
		s.mu.Unlock()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	s.transCancel = cancel
	s.transLoading = true
	s.transResult = nil
	s.transErr = ""
	s.mu.Unlock()

	go func() {
		defer cancel()
		if !immediate {
			delay := p.debounce
			if delay <= 0 {
				delay = 250 * time.Millisecond
			}
			if err := debounceWait(ctx, delay); err != nil {
				return
			}
		}

		entry, err := tr.Translate(ctx, translate.Request{
			Text: text,
			From: from,
			To:   to,
		})
		if ctx.Err() != nil && !errors.Is(err, context.DeadlineExceeded) {
			return
		}

		s.mu.Lock()
		if s.closed || strings.TrimSpace(s.transInput) != text {
			s.mu.Unlock()
			return
		}
		s.transLoading = false
		if err != nil {
			s.transErr = err.Error()
			s.transResult = nil
		} else {
			p.cache.Set("tr", cacheKey, entry)
			s.transResult = entry
			s.transErr = ""
		}
		s.mu.Unlock()

		p.pushSessionView(s, cfg)
	}()
}

func (p *englishPlugin) pushSessionView(s *viewSessionState, cfg Config) {
	host := p.currentHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	vm := p.renderViewModel(context.Background(), s, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = pluginsdk.UpdateHostView(ctx, host, s.sessionID, vm)
}

func (p *englishPlugin) currentViewWord(s *viewSessionState) string {
	s.mu.Lock()
	w := s.selectedWord
	if w == "" {
		w = strings.ToLower(strings.TrimSpace(s.dictQuery))
	}
	s.mu.Unlock()
	return w
}

func (p *englishPlugin) lookupWordEntry(word string) *dict.WordEntry {
	ld := p.currentLocalDict()
	if ld.Wait(context.Background()) != nil {
		return nil
	}
	res := ld.Lookup(word)
	if res.Exact != nil {
		return res.Exact
	}
	return res.Lemma
}

func (p *englishPlugin) cachedAudioURL(word string) string {
	var fd dict.FreeDictEntry
	if p.cache.Get("freedict", strings.ToLower(strings.TrimSpace(word)), &fd) {
		return fd.AudioURL
	}
	return ""
}

func (p *englishPlugin) playWordAudio(text, audioURL string) error {
	if p.player == nil {
		return errors.New("音频播放器未初始化")
	}
	return p.player.PlayAsync(text, audioURL)
}

func (p *englishPlugin) saveWordFromView(ctx context.Context, s *viewSessionState, word string) {
	e := p.lookupWordEntry(word)
	if e == nil {
		return
	}
	contextSentence := ""
	if host := p.currentHost(); host != nil && host.Supports("clipboard.readText", 1) {
		if clip, err := pluginsdk.ReadClipboardText(ctx, host); err == nil {
			contextSentence = extractClipboardContext(clip, e.Word)
		}
	}
	_, added, err := p.store.Save(vocab.Item{
		ID:              e.Lower,
		Word:            e.Word,
		Phonetic:        e.Phonetic,
		Tags:            e.Tags,
		Translation:     dict.CompactSummary(e.Translation, 64),
		FullDefinition:  e.Translation,
		ContextSentence: contextSentence,
		Exchange:        dict.FormatExchange(e.Exchange),
		AudioURL:        p.cachedAudioURL(e.Lower),
	})
	if err != nil {
		p.setSessionStatus(s, "收藏失败："+err.Error())
		return
	}
	if added {
		msg := "已加入生词本：" + e.Word
		if contextSentence != "" {
			msg += "（已附带剪贴板原句）"
		}
		p.setSessionStatus(s, msg)
	} else {
		p.setSessionStatus(s, "已更新生词本："+e.Word)
	}
}

func (p *englishPlugin) currentReviewItem(s *viewSessionState, cfg Config) (vocab.Item, bool) {
	due := p.store.DueItems(p.now(), cfg.DailyReviewLimit)
	if len(due) == 0 {
		return vocab.Item{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reviewWordID != "" {
		for _, it := range due {
			if it.ID == s.reviewWordID {
				return it, true
			}
		}
	}
	if s.reviewIndex < 0 || s.reviewIndex >= len(due) {
		s.reviewIndex = 0
	}
	s.reviewWordID = due[s.reviewIndex].ID
	return due[s.reviewIndex], true
}

func (p *englishPlugin) gradeCurrentReview(s *viewSessionState, quality int, label string) {
	cfg := p.currentConfig(context.Background())
	item, ok := p.currentReviewItem(s, cfg)
	if !ok {
		return
	}
	updated, err := p.store.RecordReview(item.ID, quality)
	if err != nil {
		p.setSessionStatus(s, "更新复习状态失败："+err.Error())
		return
	}
	s.mu.Lock()
	s.reviewRevealed = false
	s.reviewWordID = ""
	s.statusMsg = fmt.Sprintf("「%s」%s · 下次复习 %d 天后（%s）",
		label, updated.Word, updated.Review.IntervalDays, updated.Review.NextReviewAt.Format("01-02"))
	s.mu.Unlock()
}

func (p *englishPlugin) currentNotebookItem(s *viewSessionState) (vocab.Item, bool) {
	s.mu.Lock()
	id := s.notebookSelectedID
	s.mu.Unlock()
	if id == "" {
		all := p.store.All()
		if len(all) == 0 {
			return vocab.Item{}, false
		}
		return all[0], true
	}
	return p.store.Get(id)
}

func (p *englishPlugin) setSessionStatus(s *viewSessionState, msg string) {
	s.mu.Lock()
	s.statusMsg = msg
	s.mu.Unlock()
}

func (p *englishPlugin) writeClipboard(ctx context.Context, text string) {
	host := p.currentHost()
	if host == nil || !host.Supports("clipboard.writeText", 1) {
		return
	}
	_ = pluginsdk.WriteClipboardText(ctx, host, text)
}

func (p *englishPlugin) openExternalURL(ctx context.Context, target string) {
	host := p.currentHost()
	if host == nil || !host.Supports("shell.open", 1) {
		return
	}
	_ = host.Call(ctx, "shell.open", map[string]string{"target": target}, nil)
}

func (p *englishPlugin) supportsViews() bool {
	host := p.currentHost()
	return host != nil && host.Supports("view.open", 1)
}

func encodeOpenViewAction(viewID string, params map[string]string, detached bool) string {
	b, _ := json.Marshal(pluginsdk.OpenViewAction{
		ViewID:   viewID,
		Params:   params,
		Detached: detached,
	})
	return string(b)
}

func resolveDirection(text, dir string) (string, string) {
	switch dir {
	case dirEnZh:
		return "en", "zh"
	case dirZhEn:
		return "zh", "en"
	default:
		return translate.DetectDirection(text)
	}
}
