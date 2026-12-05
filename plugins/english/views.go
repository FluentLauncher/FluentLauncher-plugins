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

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/audio"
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

type zhCandidate struct {
	Word        string
	Translation string
}

type viewSessionState struct {
	mu        sync.Mutex
	sessionID string
	tab       string
	closed    bool

	// Dictionary tab state
	dictQuery      string
	selectedWord   string
	dictLoading    bool
	dictCancel     context.CancelFunc
	zhQuery        string
	zhCandidates   []zhCandidate
	zhErr          string
	zhLoading      bool
	lastRecordedEn string

	// Translate tab state
	transInput    string
	transSource   string // canonical lang code: "auto", "zh-Hans", "en", "ja", ...
	transTarget   string // canonical lang code: "smart", "zh-Hans", "en", "ja", ...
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
	prefs := p.userPrefs()
	s := &viewSessionState{
		sessionID:     sessionID,
		tab:           viewTabDict,
		transSource:   prefs.SourceLang,
		transTarget:   prefs.TargetLang,
		transProvider: prefs.TranslateProvider,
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
	prefs := p.userPrefs()
	s := p.getOrCreateSession(req.SessionID)

	s.mu.Lock()
	s.closed = false
	s.cancelPendingLocked()
	if s.transSource == "" {
		s.transSource = prefs.SourceLang
	}
	if s.transTarget == "" {
		s.transTarget = prefs.TargetLang
	}
	if s.transProvider == "" {
		if prefs.TranslateProvider != "" {
			s.transProvider = prefs.TranslateProvider
		} else {
			s.transProvider = cfg.TranslateProvider
		}
	}
	s.statusMsg = ""

	switch req.ViewID {
	case viewTabTranslate:
		s.tab = viewTabTranslate
		if target := strings.TrimSpace(req.Params["target"]); target != "" {
			s.transTarget = translate.NormalizeLangCode(target)
		}
		if source := strings.TrimSpace(req.Params["source"]); source != "" {
			s.transSource = translate.NormalizeLangCode(source)
		}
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
			if translate.IsSingleWord(w) {
				s.selectedWord = strings.ToLower(w)
				s.zhQuery = ""
				s.zhCandidates = nil
			} else {
				s.selectedWord = ""
			}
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
			s.zhErr = ""
			if s.dictQuery != s.zhQuery {
				s.zhCandidates = nil
				s.zhLoading = false
			}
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
		case "source":
			code := translate.LangCodeFromLabel(ev.Value, false)
			s.transSource = code
			s.transResult = nil
			s.transErr = ""
			p.savePref(func(pr *UserPrefs) { pr.SourceLang = code })
		case "target":
			code := translate.LangCodeFromLabel(ev.Value, true)
			s.transTarget = code
			s.transResult = nil
			s.transErr = ""
			p.savePref(func(pr *UserPrefs) { pr.TargetLang = code })
		case "provider":
			s.transProvider = ev.Value
			s.transResult = nil
			s.transErr = ""
			p.savePref(func(pr *UserPrefs) { pr.TranslateProvider = ev.Value })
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
	if strings.HasPrefix(actionID, "trans:save-kw:") {
		word := strings.TrimPrefix(actionID, "trans:save-kw:")
		p.saveKeywordFromTranslate(s, word)
		return
	}
	if strings.HasPrefix(actionID, "trans:hist:") {
		idx, err := strconv.Atoi(strings.TrimPrefix(actionID, "trans:hist:"))
		if err == nil && p.state != nil {
			recent := p.state.Recent("translate", 6)
			if idx >= 0 && idx < len(recent) {
				s.mu.Lock()
				s.transInput = recent[idx].Query
				s.transResult = nil
				s.transErr = ""
				s.mu.Unlock()
				p.startAsyncTranslate(s, cfg, true)
			}
		}
		return
	}

	switch actionID {
	case "dict:play", "dict:play-us":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		if err := p.speakAudio(audio.SpeakRequest{
			Text:     word,
			Lang:     translate.LangEn,
			Accent:   "us",
			AudioURL: p.cachedAccentAudioURL(word, "us"),
		}); err != nil {
			p.setSessionStatus(s, "美音朗读失败："+err.Error())
		} else {
			p.setSessionStatus(s, "正在朗读（美音）："+word)
		}

	case "dict:play-uk":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		if err := p.speakAudio(audio.SpeakRequest{
			Text:     word,
			Lang:     translate.LangEn,
			Accent:   "uk",
			AudioURL: p.cachedAccentAudioURL(word, "uk"),
		}); err != nil {
			p.setSessionStatus(s, "英音朗读失败："+err.Error())
		} else {
			p.setSessionStatus(s, "正在朗读（英音）："+word)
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
		} else {
			p.writeClipboard(ctx, word)
			p.setSessionStatus(s, "已复制 "+word)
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
		src, dst := translate.ResolveLangPair(s.transInput, s.transSource, s.transTarget)
		if s.transResult != nil && s.transResult.DetectedLang != "" && src == translate.LangAuto {
			src = s.transResult.DetectedLang
		}
		if src == translate.LangAuto {
			src = translate.GuessTextLanguage(s.transInput)
		}
		s.transSource = dst
		s.transTarget = src
		if s.transResult != nil && strings.TrimSpace(s.transResult.Translation) != "" {
			s.transInput = s.transResult.Translation
		}
		s.transResult = nil
		s.transErr = ""
		newSrc, newDst := s.transSource, s.transTarget
		s.mu.Unlock()

		p.savePref(func(pr *UserPrefs) {
			pr.SourceLang = newSrc
			pr.TargetLang = newDst
		})
		p.startAsyncTranslate(s, cfg, true)

	case "trans:play", "trans:play-dst":
		s.mu.Lock()
		in := strings.TrimSpace(s.transInput)
		src, dst := s.transSource, s.transTarget
		res := s.transResult
		s.mu.Unlock()
		if res == nil || strings.TrimSpace(res.Translation) == "" {
			return
		}
		_, resolvedDst := translate.ResolveLangPair(in, src, dst)
		if res.TargetLang != "" && res.TargetLang != translate.LangAuto {
			resolvedDst = res.TargetLang
		}
		if err := p.speakAudio(audio.SpeakRequest{
			Text: res.Translation,
			Lang: resolvedDst,
		}); err != nil {
			p.setSessionStatus(s, "朗读译文失败："+err.Error())
		} else {
			p.setSessionStatus(s, "正在朗读译文（"+translate.LangLabel(resolvedDst)+"）…")
		}

	case "trans:play-src":
		s.mu.Lock()
		in := strings.TrimSpace(s.transInput)
		src, dst := s.transSource, s.transTarget
		res := s.transResult
		s.mu.Unlock()
		if in == "" {
			return
		}
		resolvedSrc, _ := translate.ResolveLangPair(in, src, dst)
		if res != nil && res.DetectedLang != "" && res.DetectedLang != translate.LangAuto {
			resolvedSrc = res.DetectedLang
		}
		if resolvedSrc == translate.LangAuto {
			resolvedSrc = translate.GuessTextLanguage(in)
		}
		if err := p.speakAudio(audio.SpeakRequest{
			Text: in,
			Lang: resolvedSrc,
		}); err != nil {
			p.setSessionStatus(s, "朗读原文失败："+err.Error())
		} else {
			p.setSessionStatus(s, "正在朗读原文（"+translate.LangLabel(resolvedSrc)+"）…")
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
		p.savePref(func(pr *UserPrefs) { pr.TranslateProvider = "auto" })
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
			lang := translate.GuessTextLanguage(item.Word)
			audioURL := firstNonEmpty(item.AudioURL, p.cachedAccentAudioURL(item.Word, "us"))
			if err := p.speakAudio(audio.SpeakRequest{
				Text:     item.Word,
				Lang:     lang,
				Accent:   "us",
				AudioURL: audioURL,
			}); err != nil {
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
			lang := translate.GuessTextLanguage(item.Word)
			audioURL := firstNonEmpty(item.AudioURL, p.cachedAccentAudioURL(item.Word, "us"))
			if err := p.speakAudio(audio.SpeakRequest{
				Text:     item.Word,
				Lang:     lang,
				Accent:   "us",
				AudioURL: audioURL,
			}); err != nil {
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
	query := strings.TrimSpace(s.dictQuery)
	selected := s.selectedWord
	zhQuery := s.zhQuery
	zhLoading := s.zhLoading
	transIn := strings.TrimSpace(s.transInput)
	hasTrans := s.transResult != nil || s.transErr != ""
	s.mu.Unlock()

	switch tab {
	case viewTabDict:
		if translate.ContainsChinese(query) && query != zhQuery && !zhLoading {
			p.startAsyncZhToEnLookup(s, cfg, query)
			vm = p.renderViewModel(ctx, s, cfg)
		} else if selected != "" && translate.IsSingleWord(selected) {
			p.recordWordHistoryIfNew(s, selected)
			if cfg.EnableFreeDict {
				var fd dict.FreeDictEntry
				if !p.cache.Get("freedict", selected, &fd) {
					p.startAsyncDictEnrich(s, cfg, selected, false)
					vm = p.renderViewModel(ctx, s, cfg)
				}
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
	loading := s.dictLoading || s.zhLoading
	zhCands := append([]zhCandidate(nil), s.zhCandidates...)
	zhErr := s.zhErr
	zhLoading := s.zhLoading
	status := s.statusMsg
	s.mu.Unlock()

	ld := p.currentLocalDict()
	_ = ld.Wait(ctx)

	var items []pluginsdk.ViewListItem
	var activeEntry *dict.WordEntry
	var activePhrase *zhCandidate
	var lemmaNote string

	switch {
	case query == "":
		// Prefer recent lookup history first so users can revisit words effortlessly.
		if p.state != nil {
			for _, h := range p.state.Recent("word", 12) {
				badge := ""
				if h.Count > 1 {
					badge = fmt.Sprintf("×%d", h.Count)
				}
				items = append(items, pluginsdk.ViewListItem{
					ID:       strings.ToLower(h.Query),
					Title:    h.Query,
					Subtitle: h.Summary,
					Badge:    badge,
				})
			}
		}
		if len(items) == 0 {
			for _, it := range p.store.All() {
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

	case translate.ContainsChinese(query):
		// Online Chinese-to-English reverse dictionary lookup (no local zh-en bloat).
		for _, c := range zhCands {
			id := strings.ToLower(strings.TrimSpace(c.Word))
			sub := c.Translation
			badge := "汉译英"
			if e := p.lookupWordEntry(id); e != nil {
				sub = dict.CompactSummary(e.Translation, 36)
				if len(e.Tags) > 0 {
					badge = e.Tags[0]
				}
			}
			items = append(items, pluginsdk.ViewListItem{
				ID:       id,
				Title:    c.Word,
				Subtitle: sub,
				Badge:    badge,
			})
		}

	case translate.IsSingleWord(query):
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
		if activeEntry == nil {
			for i := range zhCands {
				if strings.EqualFold(zhCands[i].Word, selected) {
					cp := zhCands[i]
					activePhrase = &cp
					break
				}
			}
		}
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
		if !saved && p.state != nil {
			if cnt := p.state.LookupCount("word", activeEntry.Lower); cnt >= 3 {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "callout",
					Tone:  "info",
					Title: fmt.Sprintf("你已查询过「%s」%d 次", activeEntry.Word, cnt),
					Text:  "高频遗忘词建议加入生词本，交给 SM-2 闪卡帮你巩固记忆。",
				})
			}
		}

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
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "dict:play-us", Title: "美音", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "dict:play-uk", Title: "英音", Icon: "volume"},
				saveBtn,
				{ID: "dict:copy", Title: "复制", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "dict:enrich", Title: "刷新例句", Icon: "refresh", Tone: "subtle"},
				{ID: "dict:cambridge", Title: "剑桥", Icon: "external", Tone: "subtle"},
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
				Text: "正在后台拉取英英释义、例句与真人 MP3 发音…",
			})
		}
	} else if activePhrase != nil {
		// Online reverse-lookup returned a multi-word English phrase not in single-word local dict.
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:     "heading",
			Title:    activePhrase.Word,
			Subtitle: "在线汉译英反查结果 · 对应中文：" + query,
		})
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "dict:play-us", Title: "美音", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "dict:play-uk", Title: "英音", Icon: "volume"},
				{ID: "dict:save", Title: "加入生词本", Icon: "star", Shortcut: "Ctrl+S"},
				{ID: "dict:copy", Title: "复制", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "dict:to-translate", Title: "去翻译页展开", Icon: "swap", Tone: "subtle"},
			},
		})
		if activePhrase.Translation != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "参考说明",
				Text:  activePhrase.Translation,
			})
		}
	} else if translate.ContainsChinese(query) {
		if zhLoading {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "loading",
				Text: fmt.Sprintf("正在在线反查「%s」对应的英文词汇…", query),
			})
		} else if zhErr != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "callout",
				Tone:  "warning",
				Title: "在线汉英反查未成功",
				Text:  zhErr,
			})
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "dict:to-translate", Title: "去翻译页切换引擎翻译", Icon: "swap", Tone: "primary"},
				},
			})
		}
	} else if query != "" {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "info",
			Title: "本地离线词库未收录该表达",
			Text:  "你可以直接切换到「翻译」标签页进行多语种在线翻译。",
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
			Title: "输入英文单词秒查，或输入中文在线反查英文词",
			Text:  "内置 80,000 词条离线英汉词库，支持 ↑/↓ 盲操切词、美/英双音点播与高频查词自动提醒。",
		})
	}

	if status == "" {
		status = fmt.Sprintf("本地词库 %d 词 · 支持中文在线反查 · ↑/↓ 切词 · Ctrl+P 美音 · Ctrl+S 收藏", ld.Count())
	}

	return pluginsdk.ViewModel{
		ViewID:            viewTabDict,
		Title:             "英语查词",
		Layout:            pluginsdk.ViewLayoutListDetail,
		Detachable:        true,
		Loading:           loading,
		StatusText:        status,
		SearchPlaceholder: "输入英文查词或输入中文反查英文（支持 ↑/↓ 选词）…",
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
	srcCode := s.transSource
	dstCode := s.transTarget
	provider := s.transProvider
	loading := s.transLoading
	res := s.transResult
	errText := s.transErr
	status := s.statusMsg
	s.mu.Unlock()

	if srcCode == "" {
		srcCode = translate.LangAuto
	}
	if dstCode == "" {
		dstCode = translate.LangSmart
	}
	if provider == "" {
		provider = cfg.TranslateProvider
	}

	var blocks []pluginsdk.ViewBlock
	switch {
	case strings.TrimSpace(input) == "":
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "info",
			Title: "支持 9 种语言在线互译（中 / 英 / 繁 / 日 / 韩 / 法 / 德 / 西 / 俄）",
			Text:  "停止输入后自动异步翻译，或按 Ctrl+Enter 立即翻译；译文支持局部鼠标划选复制与多语种原文/译文双朗读。",
		})
		if p.state != nil {
			recent := p.state.Recent("translate", 5)
			if len(recent) > 0 {
				btns := make([]pluginsdk.ViewButton, 0, len(recent))
				for i, r := range recent {
					btns = append(btns, pluginsdk.ViewButton{
						ID:    fmt.Sprintf("trans:hist:%d", i),
						Title: singleLine(r.Query, 26),
						Icon:  "refresh",
						Tone:  "subtle",
					})
				}
				blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "最近翻译（点击恢复）"})
				blocks = append(blocks, pluginsdk.ViewBlock{Kind: "buttons", Buttons: btns})
			}
		}

	case loading:
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "loading",
			Text: fmt.Sprintf("正在通过 %s 异步翻译中（%s → %s）…", provider, translate.LangLabel(srcCode), translate.LangLabel(dstCode)),
		})

	case errText != "":
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "warning",
			Title: "翻译未完成",
			Text:  errText,
		})
		btns := []pluginsdk.ViewButton{
			{ID: "trans:run", Title: "重试翻译", Icon: "refresh", Tone: "primary", Shortcut: "Ctrl+Enter"},
		}
		if provider != "auto" {
			btns = append(btns, pluginsdk.ViewButton{ID: "trans:use-auto", Title: "切换为 auto 免费模式", Icon: "swap"})
		}
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "buttons", Buttons: btns})

	case res != nil:
		resolvedSrc, resolvedDst := translate.ResolveLangPair(input, srcCode, dstCode)
		if res.DetectedLang != "" && res.DetectedLang != translate.LangAuto {
			resolvedSrc = res.DetectedLang
		}
		if res.TargetLang != "" && res.TargetLang != translate.LangAuto {
			resolvedDst = res.TargetLang
		}
		titleLine := fmt.Sprintf("译文（%s · %s → %s）",
			res.Source,
			translate.LangLabel(resolvedSrc),
			translate.LangLabel(resolvedDst),
		)
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:       "section",
			Title:      titleLine,
			Text:       res.Translation,
			Selectable: true,
		})
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "trans:play-dst", Title: "朗读译文", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "trans:play-src", Title: "朗读原文", Icon: "volume"},
				{ID: "trans:copy", Title: "复制译文", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "trans:save", Title: "收藏句段", Icon: "star", Shortcut: "Ctrl+S"},
				{ID: "trans:copy-both", Title: "复制双语", Icon: "copy", Tone: "subtle"},
			},
		})

		// Reading-to-Vocab loop: extract exam keywords offline from English source or target text.
		engPassage := ""
		if resolvedSrc == translate.LangEn || (!translate.ContainsChinese(input) && !translate.ContainsJapaneseKana(input) && !translate.ContainsHangul(input)) {
			engPassage = input
		} else if resolvedDst == translate.LangEn {
			engPassage = res.Translation
		}
		if engPassage != "" {
			if kws := p.currentLocalDict().ExtractKeyWords(engPassage, 8); len(kws) > 0 {
				kwBtns := make([]pluginsdk.ViewButton, 0, len(kws))
				for _, kw := range kws {
					saved := p.store.Contains(kw.Lower)
					btn := pluginsdk.ViewButton{
						ID:    "trans:save-kw:" + kw.Lower,
						Title: "+ " + kw.Word,
						Icon:  "star",
					}
					if saved {
						btn.Title = kw.Word
						btn.Icon = "check"
						btn.Tone = "subtle"
					}
					kwBtns = append(kwBtns, btn)
				}
				blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "section",
					Title: "段落重点词汇（点击带当前英文原句一键收入生词本）",
				})
				blocks = append(blocks, pluginsdk.ViewBlock{Kind: "buttons", Buttons: kwBtns})
			}
		}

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
		status = fmt.Sprintf("引擎：%s · %s → %s · Ctrl+Enter 立即翻译 · 译文支持鼠标划选",
			provider, translate.LangLabel(srcCode), translate.LangLabel(dstCode))
	}

	return pluginsdk.ViewModel{
		ViewID:           viewTabTranslate,
		Title:            "多语种翻译",
		Layout:           pluginsdk.ViewLayoutSplitIO,
		Detachable:       true,
		Loading:          loading,
		StatusText:       status,
		Tabs:             tabs,
		ActiveTab:        viewTabTranslate,
		InputLabel:       "原文（支持多行粘贴 · Ctrl+Enter 立即翻译）",
		InputPlaceholder: "输入或粘贴任意语种文本（如中文、英文、日文、韩文…）",
		InputValue:       input,
		Dropdowns: []pluginsdk.ViewDropdown{
			{ID: "source", Label: "源语言", Value: translate.LangLabel(srcCode), Options: translate.SourceLabels()},
			{ID: "target", Label: "目标语言", Value: translate.LangLabel(dstCode), Options: translate.TargetLabels()},
			{ID: "provider", Label: "引擎", Value: provider, Options: []string{"auto", "edge_free", "google_gtx", "baidu", "tencent", "azure"}},
		},
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "trans:swap", Title: "互换", Icon: "swap", Tone: "subtle"},
			{ID: "trans:run", Title: "翻译", Icon: "refresh", Tone: "primary", Shortcut: "Ctrl+Enter"},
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
			msg = "切换到「查词」或「翻译」标签页，点击「加入生词本」或段落重点词后，这里会自动生成 SM-2 复习闪卡。"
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
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "释义", Text: meaning, Selectable: true})
		if active.Exchange != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "词形变化", Text: active.Exchange})
		}
		if active.ContextSentence != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "收藏原句", Text: active.ContextSentence, Selectable: true})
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
		SearchPlaceholder: "按单词、中文释义或原句筛选生词（支持 ↑/↓ 切换）…",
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

func (p *englishPlugin) startAsyncZhToEnLookup(s *viewSessionState, cfg Config, zhText string) {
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
	s.zhQuery = zhText
	s.zhLoading = true
	s.zhErr = ""
	provider := s.transProvider
	if provider == "" {
		provider = cfg.TranslateProvider
	}
	s.mu.Unlock()

	go func() {
		defer cancel()
		if err := debounceWait(ctx, p.debounce); err != nil {
			return
		}

		effCfg := cfg
		effCfg.TranslateProvider = provider
		tr, err := p.buildTranslator(effCfg)
		if err != nil {
			s.mu.Lock()
			if !s.closed && s.zhQuery == zhText {
				s.zhLoading = false
				s.zhErr = err.Error()
			}
			s.mu.Unlock()
			p.pushSessionView(s, cfg)
			return
		}

		cacheKey := fmt.Sprintf("zh2en|%s|%s", provider, zhText)
		var entry translate.RichEntry
		if !p.cache.Get("tr", cacheKey, &entry) || entry.Translation == "" {
			res, terr := tr.Translate(ctx, translate.Request{
				Text: zhText,
				From: translate.LangZhHans,
				To:   translate.LangEn,
			})
			if ctx.Err() != nil {
				return
			}
			if terr != nil {
				s.mu.Lock()
				if !s.closed && s.zhQuery == zhText {
					s.zhLoading = false
					s.zhErr = terr.Error()
				}
				s.mu.Unlock()
				p.pushSessionView(s, cfg)
				return
			}
			entry = *res
			p.cache.Set("tr", cacheKey, entry)
		}

		cands := extractEnglishCandidates(&entry)
		s.mu.Lock()
		stillSame := !s.closed && s.tab == viewTabDict && s.zhQuery == zhText
		if stillSame {
			s.zhLoading = false
			s.zhCandidates = cands
			if len(cands) > 0 {
				s.selectedWord = strings.ToLower(strings.TrimSpace(cands[0].Word))
			}
		}
		s.mu.Unlock()

		if stillSame {
			p.pushSessionView(s, cfg)
		}
	}()
}

func extractEnglishCandidates(entry *translate.RichEntry) []zhCandidate {
	if entry == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []zhCandidate
	add := func(word, note string) {
		w := strings.TrimSpace(strings.Trim(word, ".,;!?\"'()"))
		if w == "" {
			return
		}
		key := strings.ToLower(w)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, zhCandidate{Word: w, Translation: note})
	}

	if entry.Translation != "" {
		add(entry.Translation, entry.Source+" 主译")
		// Also split comma/semicolon-separated English terms if any.
		for _, part := range strings.FieldsFunc(entry.Translation, func(r rune) bool { return r == ',' || r == ';' || r == '/' }) {
			part = strings.TrimSpace(part)
			if translate.IsSingleWord(part) {
				add(part, entry.Source)
			}
		}
	}
	for _, d := range entry.Definitions {
		for _, m := range d.Meanings {
			add(m, d.POS)
			if len(out) >= 10 {
				return out
			}
		}
	}
	return out
}

func (p *englishPlugin) startAsyncDictEnrich(s *viewSessionState, cfg Config, word string, force bool) {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" || !translate.IsSingleWord(lower) {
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
	srcCode := s.transSource
	dstCode := s.transTarget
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

	from, to := translate.ResolveLangPair(text, srcCode, dstCode)
	cacheKey := fmt.Sprintf("%s|%s|%s|%s", provider, from, to, text)
	var cached translate.RichEntry
	if !immediate && p.cache.Get("tr", cacheKey, &cached) && cached.Translation != "" {
		cp := cached
		s.transLoading = false
		s.transResult = &cp
		s.transErr = ""
		s.mu.Unlock()
		if p.state != nil {
			p.state.RecordLookup("translate", text, singleLine(cp.Translation, 48))
		}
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
			if entry.TargetLang == "" {
				entry.TargetLang = to
			}
			p.cache.Set("tr", cacheKey, entry)
			s.transResult = entry
			s.transErr = ""
			if p.state != nil {
				p.state.RecordLookup("translate", text, singleLine(entry.Translation, 48))
			}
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

func (p *englishPlugin) recordWordHistoryIfNew(s *viewSessionState, lowerWord string) {
	if p.state == nil || lowerWord == "" {
		return
	}
	s.mu.Lock()
	if s.lastRecordedEn == lowerWord {
		s.mu.Unlock()
		return
	}
	s.lastRecordedEn = lowerWord
	s.mu.Unlock()

	if e := p.lookupWordEntry(lowerWord); e != nil {
		p.state.RecordLookup("word", e.Word, dict.CompactSummary(e.Translation, 36))
	}
}

func (p *englishPlugin) saveKeywordFromTranslate(s *viewSessionState, word string) {
	e := p.lookupWordEntry(word)
	if e == nil {
		return
	}
	s.mu.Lock()
	ctxSentence := strings.TrimSpace(s.transInput)
	if translate.ContainsChinese(ctxSentence) && s.transResult != nil {
		ctxSentence = strings.TrimSpace(s.transResult.Translation)
	}
	s.mu.Unlock()
	if runes := []rune(ctxSentence); len(runes) > 260 {
		ctxSentence = string(runes[:260]) + "…"
	}

	_, added, err := p.store.Save(vocab.Item{
		ID:              e.Lower,
		Word:            e.Word,
		Phonetic:        e.Phonetic,
		Tags:            e.Tags,
		Translation:     dict.CompactSummary(e.Translation, 64),
		FullDefinition:  e.Translation,
		ContextSentence: ctxSentence,
		Exchange:        dict.FormatExchange(e.Exchange),
		AudioURL:        p.cachedAccentAudioURL(e.Lower, "us"),
	})
	if err != nil {
		p.setSessionStatus(s, "收藏失败："+err.Error())
		return
	}
	if added {
		p.setSessionStatus(s, "已收藏重点词「"+e.Word+"」（已附带当前英文原句）")
	} else {
		p.setSessionStatus(s, "已更新生词「"+e.Word+"」（附带当前原句）")
	}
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

func (p *englishPlugin) cachedAccentAudioURL(word, accent string) string {
	var fd dict.FreeDictEntry
	if !p.cache.Get("freedict", strings.ToLower(strings.TrimSpace(word)), &fd) {
		return ""
	}
	if strings.EqualFold(accent, "uk") {
		return fd.AudioURLUK
	}
	if fd.AudioURLUS != "" {
		return fd.AudioURLUS
	}
	return fd.AudioURL
}

func (p *englishPlugin) speakAudio(req audio.SpeakRequest) error {
	if p.player == nil {
		return errors.New("音频播放器未初始化")
	}
	return p.player.SpeakAsync(req)
}

func (p *englishPlugin) saveWordFromView(ctx context.Context, s *viewSessionState, word string) {
	if e := p.lookupWordEntry(word); e != nil {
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
			AudioURL:        p.cachedAccentAudioURL(e.Lower, "us"),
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
		return
	}

	// Fallback: save multi-word English phrase from zh-to-en reverse lookup.
	s.mu.Lock()
	zh := s.zhQuery
	s.mu.Unlock()
	if _, added, err := p.store.Save(vocab.Item{
		Word:           word,
		IsSentence:     !translate.IsSingleWord(word),
		Translation:    zh,
		FullDefinition: zh,
	}); err == nil {
		if added {
			p.setSessionStatus(s, "已加入生词本："+word)
		} else {
			p.setSessionStatus(s, "已更新生词本："+word)
		}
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

func (p *englishPlugin) userPrefs() UserPrefs {
	if p.state == nil {
		return UserPrefs{SourceLang: translate.LangAuto, TargetLang: translate.LangSmart}
	}
	return p.state.Prefs()
}

func (p *englishPlugin) savePref(fn func(*UserPrefs)) {
	if p.state != nil {
		p.state.UpdatePrefs(fn)
	}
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
