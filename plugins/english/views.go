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

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/ai"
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
	aiWordLoading  bool
	aiWordErr      string
	aiWordCancel   context.CancelFunc

	// Translate tab state
	transInput        string
	transSource       string // canonical lang code: "auto", "zh-Hans", "en", "ja", ...
	transTarget       string // canonical lang code: "smart", "zh-Hans", "en", "ja", ...
	transProvider     string
	transCompare      bool
	transLoading      bool
	transResult       *translate.RichEntry
	transCompareRes   *translate.RichEntry
	transCompareErr   string
	transErr          string
	transCancel       context.CancelFunc
	aiPolishLoading   bool
	aiPolishResult    *ai.PolishResult
	aiPolishErr       string
	aiPolishCancel    context.CancelFunc
	kwPassage         string
	kwEntries         []dict.WordEntry

	// Review tab state (flashcard + spelling mode)
	reviewIndex     int
	reviewRevealed  bool
	reviewWordID    string
	reviewSpelling  bool
	spellLastInput  string
	spellChecked    bool
	spellCorrect    bool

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
	if s.aiWordCancel != nil {
		s.aiWordCancel()
		s.aiWordCancel = nil
	}
	if s.transCancel != nil {
		s.transCancel()
		s.transCancel = nil
	}
	if s.aiPolishCancel != nil {
		s.aiPolishCancel()
		s.aiPolishCancel = nil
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
	if req.ViewID == viewIDSettings {
		return p.openSettingsView(ctx, req)
	}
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
			s.transCompareRes = nil
			s.transCompareErr = ""
			s.transErr = ""
			s.aiPolishResult = nil
			s.aiPolishErr = ""
		}
	case viewTabReview:
		s.tab = viewTabReview
		s.reviewRevealed = false
		s.reviewIndex = 0
		s.reviewWordID = ""
		s.spellChecked = false
		s.spellCorrect = false
		s.spellLastInput = ""
	case viewTabNotebook:
		s.tab = viewTabNotebook
	default:
		s.tab = viewTabDict
		if w := strings.TrimSpace(req.Params["word"]); w != "" {
			s.dictQuery = w
			s.aiWordErr = ""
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

	return p.renderAndKickAsync(ctx, s, cfg, true, true), nil
}

// HandleViewEvent implements pluginsdk.ViewHandler.
func (p *englishPlugin) HandleViewEvent(ctx context.Context, ev pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	if ev.ViewID == viewIDSettings || p.findSettingsSession(ev.SessionID) != nil {
		return p.handleSettingsViewEvent(ctx, ev)
	}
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
			s.spellChecked = false
			s.spellCorrect = false
			s.spellLastInput = ""
		}
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg, true, false)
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
			s.aiWordErr = ""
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
		vm := p.renderAndKickAsync(ctx, s, cfg, false, false)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventSelect:
		s.mu.Lock()
		s.statusMsg = ""
		switch s.tab {
		case viewTabNotebook:
			s.notebookSelectedID = ev.TargetID
		default:
			s.selectedWord = ev.TargetID
			s.aiWordErr = ""
			if s.dictCancel != nil {
				s.dictCancel()
				s.dictCancel = nil
			}
			s.dictLoading = false
		}
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg, false, true)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventInput:
		s.mu.Lock()
		s.transInput = ev.Value
		s.transResult = nil
		s.transCompareRes = nil
		s.transCompareErr = ""
		s.transErr = ""
		s.aiPolishResult = nil
		s.aiPolishErr = ""
		s.statusMsg = ""
		s.mu.Unlock()
		vm := p.renderAndKickAsync(ctx, s, cfg, false, false)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventDropdown:
		var prefUpdate func(*UserPrefs)
		s.mu.Lock()
		s.statusMsg = ""
		switch ev.TargetID {
		case "source":
			code := translate.LangCodeFromLabel(ev.Value, false)
			s.transSource = code
			s.transResult = nil
			s.transCompareRes = nil
			s.transErr = ""
			s.aiPolishResult = nil
			prefUpdate = func(pr *UserPrefs) { pr.SourceLang = code }
		case "target":
			code := translate.LangCodeFromLabel(ev.Value, true)
			s.transTarget = code
			s.transResult = nil
			s.transCompareRes = nil
			s.transErr = ""
			s.aiPolishResult = nil
			prefUpdate = func(pr *UserPrefs) { pr.TargetLang = code }
		case "provider":
			val := ev.Value
			s.transProvider = val
			s.transResult = nil
			s.transCompareRes = nil
			s.transErr = ""
			prefUpdate = func(pr *UserPrefs) { pr.TranslateProvider = val }
		}
		s.mu.Unlock()
		if prefUpdate != nil {
			p.savePref(prefUpdate)
		}
		vm := p.renderAndKickAsync(ctx, s, cfg, true, false)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventAction:
		p.handleViewAction(ctx, s, cfg, ev.TargetID, ev.Value)
		vm := p.renderViewModel(ctx, s, cfg)
		return pluginsdk.ViewEventResult{View: &vm}, nil
	}

	vm := p.renderViewModel(ctx, s, cfg)
	return pluginsdk.ViewEventResult{View: &vm}, nil
}

// CloseView implements pluginsdk.ViewHandler.
func (p *englishPlugin) CloseView(_ context.Context, req pluginsdk.ViewCloseRequest) error {
	if p.closeSettingsSession(req.SessionID) {
		return nil
	}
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

func (p *englishPlugin) handleViewAction(ctx context.Context, s *viewSessionState, cfg Config, actionID, value string) {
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
				s.transCompareRes = nil
				s.transErr = ""
				s.aiPolishResult = nil
				s.mu.Unlock()
				p.startAsyncTranslate(s, cfg, true, false)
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
			p.setSessionStatus(s, fmt.Sprintf("正在朗读（美音 · %s）：%s", p.playerLabel(), word))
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
			p.setSessionStatus(s, fmt.Sprintf("正在朗读（英音 · %s）：%s", p.playerLabel(), word))
		}

	case "dict:play-example":
		word := p.currentViewWord(s)
		if ex := p.firstWordExample(word); ex != "" {
			if err := p.speakAudio(audio.SpeakRequest{Text: ex, Lang: translate.LangEn, Accent: "us"}); err != nil {
				p.setSessionStatus(s, "朗读例句失败："+err.Error())
			} else {
				p.setSessionStatus(s, "正在朗读例句…")
			}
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
		p.startAsyncDictEnrich(s, cfg, word, true, true)

	case "dict:ai-analyze":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		p.startAsyncAIWordAnalyze(s, cfg, word)

	case "dict:apply-ai-note":
		word := p.currentViewWord(s)
		if word == "" {
			return
		}
		var insight ai.WordInsight
		if !p.cache.Get("ai_word", strings.ToLower(word), &insight) {
			return
		}
		note := strings.TrimSpace(insight.Mnemonic)
		if insight.Synonyms != "" {
			if note != "" {
				note += "\n"
			}
			note += "辨析：" + strings.TrimSpace(insight.Synonyms)
		}
		if !p.store.Contains(strings.ToLower(word)) {
			p.saveWordFromView(ctx, s, word)
		}
		if _, err := p.store.UpdateNote(strings.ToLower(word), note); err != nil {
			p.setSessionStatus(s, "写入笔记失败："+err.Error())
		} else {
			p.setSessionStatus(s, "已将 AI 助记写入「"+word+"」的生词笔记")
		}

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
			s.transCompareRes = nil
			s.transErr = ""
			s.aiPolishResult = nil
		}
		s.mu.Unlock()
		p.startAsyncTranslate(s, cfg, true, false)

	case "trans:run":
		p.startAsyncTranslate(s, cfg, true, true)

	case "trans:toggle-compare":
		s.mu.Lock()
		s.transCompare = !s.transCompare
		hasInput := strings.TrimSpace(s.transInput) != ""
		if !s.transCompare {
			s.transCompareRes = nil
			s.transCompareErr = ""
		}
		s.mu.Unlock()
		if hasInput {
			p.startAsyncTranslate(s, cfg, true, false)
		}

	case "trans:ai-polish":
		p.startAsyncAIPolish(s, cfg)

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
		s.transCompareRes = nil
		s.transErr = ""
		s.aiPolishResult = nil
		newSrc, newDst := s.transSource, s.transTarget
		s.mu.Unlock()

		p.savePref(func(pr *UserPrefs) {
			pr.SourceLang = newSrc
			pr.TargetLang = newDst
		})
		p.startAsyncTranslate(s, cfg, true, false)

	case "trans:play", "trans:play-dst":
		p.playTranslateResult(s, false)
	case "trans:play-cmp":
		p.playTranslateResult(s, true)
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
		if err := p.speakAudio(audio.SpeakRequest{Text: in, Lang: resolvedSrc}); err != nil {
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

	case "trans:copy-cmp":
		s.mu.Lock()
		res := s.transCompareRes
		s.mu.Unlock()
		if res != nil && res.Translation != "" {
			p.writeClipboard(ctx, res.Translation)
			p.setSessionStatus(s, "已复制对比译文")
		}

	case "trans:copy-both":
		s.mu.Lock()
		res := s.transResult
		s.mu.Unlock()
		if res != nil && res.Translation != "" {
			p.writeClipboard(ctx, res.Query+"\n"+res.Translation)
			p.setSessionStatus(s, "已复制双语对照")
		}

	case "trans:copy-casual", "trans:copy-pro", "trans:copy-acad":
		s.mu.Lock()
		pol := s.aiPolishResult
		s.mu.Unlock()
		if pol == nil {
			return
		}
		var text string
		switch actionID {
		case "trans:copy-casual":
			text = pol.Casual
		case "trans:copy-pro":
			text = pol.Professional
		case "trans:copy-acad":
			text = pol.Academic
		}
		if text != "" {
			p.writeClipboard(ctx, text)
			p.setSessionStatus(s, "已复制 AI 润色表达")
		}

	case "trans:play-casual", "trans:play-pro", "trans:play-acad":
		s.mu.Lock()
		pol := s.aiPolishResult
		src, dst := s.transSource, s.transTarget
		in := s.transInput
		s.mu.Unlock()
		if pol == nil {
			return
		}
		_, targetLang := translate.ResolveLangPair(in, src, dst)
		var text string
		switch actionID {
		case "trans:play-casual":
			text = pol.Casual
		case "trans:play-pro":
			text = pol.Professional
		case "trans:play-acad":
			text = pol.Academic
		}
		if text != "" {
			_ = p.speakAudio(audio.SpeakRequest{Text: text, Lang: targetLang})
			p.setSessionStatus(s, "正在朗读 AI 润色版本…")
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
		s.transCompareRes = nil
		s.transErr = ""
		s.mu.Unlock()
		p.savePref(func(pr *UserPrefs) { pr.TranslateProvider = "auto" })
		p.startAsyncTranslate(s, cfg, true, true)

	case "review:toggle-mode":
		s.mu.Lock()
		s.reviewSpelling = !s.reviewSpelling
		s.reviewRevealed = false
		s.spellChecked = false
		s.spellCorrect = false
		s.spellLastInput = ""
		s.mu.Unlock()

	case "review:spell-check":
		if item, ok := p.currentReviewItem(s, cfg); ok {
			attempt := strings.TrimSpace(value)
			correct := strings.EqualFold(attempt, strings.TrimSpace(item.Word))
			s.mu.Lock()
			s.spellLastInput = attempt
			s.spellChecked = true
			s.spellCorrect = correct
			if correct {
				s.reviewRevealed = true
				s.statusMsg = "拼写完全正确！可按 3 或点击「认识」进入下一个词"
			} else {
				s.statusMsg = "拼写有误，请对照正确拼写再试一次"
			}
			s.mu.Unlock()
		}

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
			s.spellChecked = false
			s.spellCorrect = false
			s.spellLastInput = ""
			s.statusMsg = "已移出生词本：" + item.Word
			s.mu.Unlock()
		}

	case "notebook:save-note":
		if item, ok := p.currentNotebookItem(s); ok {
			if _, err := p.store.UpdateNote(item.ID, value); err != nil {
				p.setSessionStatus(s, "保存笔记失败："+err.Error())
			} else {
				p.setSessionStatus(s, "已保存「"+item.Word+"」的个人笔记")
			}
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

func (p *englishPlugin) playTranslateResult(s *viewSessionState, useCompare bool) {
	s.mu.Lock()
	in := strings.TrimSpace(s.transInput)
	src, dst := s.transSource, s.transTarget
	res := s.transResult
	if useCompare {
		res = s.transCompareRes
	}
	s.mu.Unlock()
	if res == nil || strings.TrimSpace(res.Translation) == "" {
		return
	}
	_, resolvedDst := translate.ResolveLangPair(in, src, dst)
	if res.TargetLang != "" && res.TargetLang != translate.LangAuto {
		resolvedDst = res.TargetLang
	}
	if err := p.speakAudio(audio.SpeakRequest{Text: res.Translation, Lang: resolvedDst}); err != nil {
		p.setSessionStatus(s, "朗读译文失败："+err.Error())
	} else {
		p.setSessionStatus(s, "正在朗读译文（"+translate.LangLabel(resolvedDst)+"）…")
	}
}

func (p *englishPlugin) renderAndKickAsync(ctx context.Context, s *viewSessionState, cfg Config, immediate, recordHistory bool) pluginsdk.ViewModel {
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
	case viewTabTranslate:
		if transIn != "" && !hasTrans {
			p.startAsyncTranslate(s, cfg, immediate, false)
		}
		return p.renderViewModel(ctx, s, cfg)

	case viewTabDict:
		if translate.ContainsChinese(query) {
			if query != zhQuery && !zhLoading {
				p.startAsyncZhToEnLookup(s, cfg, query, immediate)
			}
			return p.renderViewModel(ctx, s, cfg)
		}
		if selected != "" && translate.IsSingleWord(selected) {
			if recordHistory {
				p.recordWordHistoryIfNew(s, selected)
			}
			if cfg.EnableFreeDict && !p.cache.IsNegative("freedict", selected) {
				var fd dict.FreeDictEntry
				if !p.cache.Get("freedict", selected, &fd) {
					p.startAsyncDictEnrich(s, cfg, selected, false, immediate)
				}
			}
			return p.renderViewModel(ctx, s, cfg)
		}
		// selected was empty (e.g. dict search); render once to resolve the top item,
		// then kick debounced enrichment without rendering a second time.
		vm := p.renderViewModel(ctx, s, cfg)
		s.mu.Lock()
		resolved := s.selectedWord
		s.mu.Unlock()
		if resolved != "" && translate.IsSingleWord(resolved) {
			if recordHistory {
				p.recordWordHistoryIfNew(s, resolved)
			}
			if cfg.EnableFreeDict && !p.cache.IsNegative("freedict", resolved) {
				var fd dict.FreeDictEntry
				if !p.cache.Get("freedict", resolved, &fd) {
					p.startAsyncDictEnrich(s, cfg, resolved, false, immediate)
				}
			}
		}
		return vm
	}
	return p.renderViewModel(ctx, s, cfg)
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
	loading := s.dictLoading || s.zhLoading || s.aiWordLoading
	aiWordLoading := s.aiWordLoading
	aiWordErr := s.aiWordErr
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
		var aiInsight ai.WordInsight
		hasAI := p.cache.Get("ai_word", activeEntry.Lower, &aiInsight)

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

		saved := p.store.Contains(activeEntry.Lower)
		headingBlock := pluginsdk.ViewBlock{
			Kind:     "heading",
			Title:    activeEntry.Word,
			Subtitle: subLine,
		}
		if p.state != nil {
			if cnt := p.state.LookupCount("word", activeEntry.Lower); cnt >= 2 {
				headingBlock.Badges = []string{fmt.Sprintf("%d次", cnt)}
				if !saved && cnt >= 3 {
					headingBlock.Muted = fmt.Sprintf("已查询过「%s」%d 次，可加入生词本巩固记忆", activeEntry.Word, cnt)
				} else {
					headingBlock.Muted = fmt.Sprintf("已查询过「%s」%d 次", activeEntry.Word, cnt)
				}
			}
		}
		blocks = append(blocks, headingBlock)
		if len(activeEntry.Tags) > 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "badges", Badges: activeEntry.Tags})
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
				{ID: "dict:ai-analyze", Title: "AI 解析", Icon: "book"},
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

		// AI Word Insight section (mnemonic, synonym comparison, bilingual examples)
		if aiWordLoading {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "loading",
				Text: "正在调用 AI 生成词根助记、近义词辨析与实用例句…",
			})
		} else if aiWordErr != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "callout",
				Tone:  "warning",
				Title: "AI 深度解析不可用",
				Text:  aiWordErr,
			})
		} else if hasAI {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			if aiInsight.Mnemonic != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "section",
					Title: "AI 词根与助记（" + firstNonEmpty(aiInsight.Model, "AI") + "）",
					Text:  aiInsight.Mnemonic,
				})
			}
			if aiInsight.Synonyms != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "section",
					Title: "AI 近义词辨析",
					Text:  aiInsight.Synonyms,
				})
			}
			if len(aiInsight.Examples) > 0 {
				var lines []string
				for _, ex := range aiInsight.Examples {
					if ex.ZH != "" {
						lines = append(lines, "• "+ex.EN+"\n  "+ex.ZH)
					} else {
						lines = append(lines, "• "+ex.EN)
					}
				}
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:       "section",
					Title:      "AI 场景例句",
					Text:       strings.Join(lines, "\n"),
					Selectable: true,
				})
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "dict:apply-ai-note", Title: "将助记写入生词笔记", Icon: "star"},
					{ID: "dict:play-example", Title: "朗读例句", Icon: "volume", Tone: "subtle"},
				},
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

		hasExternalExample := false
		if hasAZ && len(az.Examples) > 0 {
			hasExternalExample = true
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
			hasExternalExample = true
			var lines []string
			for _, ex := range fd.Examples {
				lines = append(lines, "• "+ex)
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "section",
				Title: "英文例句（Free Dictionary）",
				Text:  strings.Join(lines, "\n"),
			})
		} else if s.dictLoading {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "loading",
				Text: "正在后台拉取英英释义、例句与真人 MP3 发音…",
			})
		}
		if hasExternalExample && !hasAI {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "dict:play-example", Title: "朗读首条例句", Icon: "volume", Tone: "subtle"},
				},
			})
		}
	} else if activePhrase != nil {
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
			Text:  "支持 ↑/↓ 盲操切词、美/英双音点播、AI 词根助记与高频遗忘提醒。",
		})
	}

	if status == "" {
		status = fmt.Sprintf("本地词库 %d 词 · 语音：%s · ↑/↓ 切词 · Ctrl+P 美音", ld.Count(), p.playerLabel())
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
	compare := s.transCompare
	loading := s.transLoading || s.aiPolishLoading
	transLoading := s.transLoading
	res := s.transResult
	cmpRes := s.transCompareRes
	cmpErr := s.transCompareErr
	errText := s.transErr
	polLoading := s.aiPolishLoading
	polRes := s.aiPolishResult
	polErr := s.aiPolishErr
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
			Title: "支持 9 语种互译、双引擎对比校对与 AI 多风格润色",
			Text:  "输入后自动异步翻译或按 Ctrl+Enter 立即翻译；支持局部划选复制与原文/译文多语种朗读。",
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

	case transLoading:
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
				{ID: "trans:ai-polish", Title: "AI 润色", Icon: "book"},
				{ID: "trans:copy", Title: "复制译文", Icon: "copy", Shortcut: "Ctrl+C"},
				{ID: "trans:save", Title: "收藏句段", Icon: "star", Shortcut: "Ctrl+S"},
				{ID: "trans:copy-both", Title: "复制双语", Icon: "copy", Tone: "subtle"},
			},
		})

		// Multi-engine side-by-side comparison block
		if compare {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			if cmpRes != nil {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:       "section",
					Title:      fmt.Sprintf("对比译文（%s）", cmpRes.Source),
					Text:       cmpRes.Translation,
					Selectable: true,
				})
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind: "buttons",
					Buttons: []pluginsdk.ViewButton{
						{ID: "trans:play-cmp", Title: "朗读对比译文", Icon: "volume", Tone: "subtle"},
						{ID: "trans:copy-cmp", Title: "复制对比译文", Icon: "copy", Tone: "subtle"},
					},
				})
			} else if cmpErr != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "callout",
					Tone:  "warning",
					Title: "对比引擎暂不可用",
					Text:  cmpErr,
				})
			}
		}

		// AI Multi-Style Polish section (Casual / Professional / Academic)
		if polLoading {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "loading",
				Text: "正在调用 AI 生成自然口语 / 商务专业 / 学术书面三种润色表达…",
			})
		} else if polErr != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "callout",
				Tone:  "warning",
				Title: "AI 多风格润色不可用",
				Text:  polErr,
			})
		} else if polRes != nil {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "divider"})
			if polRes.Casual != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:       "section",
					Title:      "AI 润色 · 自然口语（Casual）",
					Text:       polRes.Casual,
					Selectable: true,
				})
			}
			if polRes.Professional != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:       "section",
					Title:      "AI 润色 · 商务专业（Professional）",
					Text:       polRes.Professional,
					Selectable: true,
				})
			}
			if polRes.Academic != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:       "section",
					Title:      "AI 润色 · 学术书面（Academic）",
					Text:       polRes.Academic,
					Selectable: true,
				})
			}
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "trans:copy-casual", Title: "复制口语", Icon: "copy", Tone: "subtle"},
					{ID: "trans:play-casual", Title: "朗读口语", Icon: "volume", Tone: "subtle"},
					{ID: "trans:copy-pro", Title: "复制商务", Icon: "copy", Tone: "subtle"},
					{ID: "trans:play-pro", Title: "朗读商务", Icon: "volume", Tone: "subtle"},
					{ID: "trans:copy-acad", Title: "复制学术", Icon: "copy", Tone: "subtle"},
				},
			})
		}

		// Reading-to-Vocab loop: extract exam keywords offline from English source or target text.
		engPassage := ""
		if resolvedSrc == translate.LangEn || (!translate.ContainsChinese(input) && !translate.ContainsJapaneseKana(input) && !translate.ContainsHangul(input)) {
			engPassage = input
		} else if resolvedDst == translate.LangEn {
			engPassage = res.Translation
		}
		if engPassage != "" {
			if kws := p.cachedExtractKeyWords(s, engPassage, 8); len(kws) > 0 {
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

	compareBtn := pluginsdk.ViewButton{
		ID:    "trans:toggle-compare",
		Title: "对比",
		Icon:  "swap",
		Tone:  "subtle",
	}
	if compare {
		compareBtn.Title = "对比中"
		compareBtn.Tone = "primary"
	}

	if status == "" {
		status = fmt.Sprintf("引擎：%s · %s → %s · 语音：%s · Ctrl+Enter 立即翻译",
			provider, translate.LangLabel(srcCode), translate.LangLabel(dstCode), p.playerLabel())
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
			{ID: "provider", Label: "引擎", Value: provider, Options: []string{"auto", "edge_free", "google_gtx", "baidu", "tencent", "azure", "ai_llm"}},
		},
		HeaderActions: []pluginsdk.ViewButton{
			compareBtn,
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
	spelling := s.reviewSpelling
	spellChecked := s.spellChecked
	spellCorrect := s.spellCorrect
	spellLast := s.spellLastInput
	status := s.statusMsg
	s.mu.Unlock()

	modeTitle := "拼写自测"
	if spelling {
		modeTitle = "切回闪卡"
	}
	headerActions := []pluginsdk.ViewButton{
		{ID: "review:toggle-mode", Title: modeTitle, Icon: "book", Tone: "subtle"},
		{ID: "export:csv", Title: "导出 CSV", Icon: "download", Tone: "subtle"},
		{ID: "export:anki", Title: "Anki TSV", Icon: "download", Tone: "subtle"},
	}

	var study StudyStats
	if p.state != nil {
		study = p.state.Study()
	}
	mastered := p.store.MasteredCount()

	vm := pluginsdk.ViewModel{
		ViewID:        viewTabReview,
		Title:         "生词复习",
		Layout:        pluginsdk.ViewLayoutCard,
		Detachable:    true,
		Tabs:          tabs,
		ActiveTab:     viewTabReview,
		HeaderActions: headerActions,
	}

	var blocks []pluginsdk.ViewBlock
	if !ok {
		title := "今日复习已全部完成"
		msg := fmt.Sprintf("今日已复习 %d 词 · 连续学习 %d 天 · 已掌握 %d / %d 词。", study.ReviewedToday, study.StreakDays, mastered, total)
		if total == 0 {
			title = "生词本还是空的"
			msg = "切换到「查词」或「翻译」标签页，点击「加入生词本」或段落重点词后，这里会自动生成 SM-2 复习卡片。"
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:  "callout",
			Tone:  "success",
			Title: title,
			Text:  msg,
		})
	} else if spelling && !item.IsSentence {
		// Spelling self-test mode: hide the word, show meaning, phonetics, and masked sentence.
		sub := fmt.Sprintf("拼写自测 · 剩余 %d 词 · 已复习 %d 次", dueCount, item.Review.ReviewCount)
		if item.Phonetic != "" {
			sub = "/" + item.Phonetic + "/   ·   " + sub
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:     "heading",
			Title:    "听音 / 看释义拼写单词",
			Subtitle: sub,
		})
		if len(item.Tags) > 0 {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "badges", Badges: item.Tags})
		}
		meaning := item.FullDefinition
		if meaning == "" {
			meaning = item.Translation
		}
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "中文释义", Text: meaning})
		if item.ContextSentence != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "callout",
				Tone:  "info",
				Title: "例句填空",
				Text:  maskWordInSentence(item.ContextSentence, item.Word),
			})
		}
		if item.Note != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "个人助记", Text: item.Note})
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: "buttons",
			Buttons: []pluginsdk.ViewButton{
				{ID: "review:play", Title: "朗读发音", Icon: "volume", Tone: "primary", Shortcut: "Ctrl+P"},
				{ID: "review:reveal", Title: "看答案", Icon: "book", Tone: "subtle"},
			},
		})
		if spellChecked {
			if spellCorrect {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "callout",
					Tone:  "success",
					Title: "拼写正确：" + item.Word,
					Text:  "点击下方「认识」进入下一个待复习单词。",
				})
			} else {
				blocks = append(blocks, pluginsdk.ViewBlock{
					Kind:  "callout",
					Tone:  "warning",
					Title: "拼写不匹配",
					Text:  fmt.Sprintf("你的输入：%s\n正确拼写：%s", spellLast, item.Word),
				})
			}
		} else if revealed {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind:  "callout",
				Tone:  "info",
				Title: "参考拼写：" + item.Word,
			})
		}
		if spellChecked || revealed {
			blocks = append(blocks, pluginsdk.ViewBlock{
				Kind: "buttons",
				Buttons: []pluginsdk.ViewButton{
					{ID: "review:again", Title: "忘了（明天再见）", Tone: "danger", Shortcut: "1"},
					{ID: "review:hard", Title: "模糊（短间隔）", Shortcut: "2"},
					{ID: "review:good", Title: "认识（拉长间隔）", Icon: "check", Tone: "primary", Shortcut: "3"},
				},
			})
		}
		vm.InlineInputLabel = "拼写输入（按 Enter 校验）"
		vm.InlineInputPlaceholder = "输入对应的英文单词拼写…"
		vm.InlineInputValue = spellLast
		vm.InlineInputSubmitID = "review:spell-check"
		vm.InlineInputSubmitTitle = "校验"
	} else {
		// Flashcard mode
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
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "badges", Badges: item.Tags})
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
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "中文释义", Text: meaning})
			if item.Exchange != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "词形变化", Text: item.Exchange})
			}
			if item.Note != "" {
				blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "个人助记笔记", Text: item.Note})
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
		status = fmt.Sprintf("今日已复习 %d 词 · 连续 %d 天 · 已掌握 %d / %d 词", study.ReviewedToday, study.StreakDays, mastered, total)
	}
	vm.StatusText = status
	vm.Blocks = blocks
	return vm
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
			strings.Contains(strings.ToLower(it.ContextSentence), query) ||
			strings.Contains(strings.ToLower(it.Note), query) {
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

	vm := pluginsdk.ViewModel{
		ViewID:            viewTabNotebook,
		Title:             "生词本管理",
		Layout:            pluginsdk.ViewLayoutListDetail,
		Detachable:        true,
		SearchPlaceholder: "按单词、中文释义、原句或个人笔记筛选（支持 ↑/↓）…",
		SearchValue:       s.notebookQuery,
		Tabs:              tabs,
		ActiveTab:         viewTabNotebook,
		HeaderActions: []pluginsdk.ViewButton{
			{ID: "export:csv", Title: "导出 CSV", Icon: "download", Tone: "subtle"},
			{ID: "export:anki", Title: "Anki TSV", Icon: "download", Tone: "subtle"},
		},
		Items:          items,
		SelectedItemID: selectedID,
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
		blocks = append(blocks, pluginsdk.ViewBlock{Kind: "heading", Title: active.Word, Subtitle: sub})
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
		if active.Note != "" {
			blocks = append(blocks, pluginsdk.ViewBlock{Kind: "section", Title: "个人助记笔记", Text: active.Note, Selectable: true})
		}
		vm.InlineInputLabel = "编辑个人助记笔记（回车保存，同步导出至 CSV / Anki）"
		vm.InlineInputPlaceholder = "写下词根联想、场景备注或标签…"
		vm.InlineInputValue = active.Note
		vm.InlineInputSubmitID = "notebook:save-note"
		vm.InlineInputSubmitTitle = "保存笔记"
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
	vm.StatusText = status
	vm.Blocks = blocks
	return vm
}

func (p *englishPlugin) startAsyncAIWordAnalyze(s *viewSessionState, cfg Config, word string) {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" {
		return
	}
	var cached ai.WordInsight
	if p.cache.Get("ai_word", lower, &cached) {
		p.setSessionStatus(s, "已加载缓存的 AI 深度解析")
		return
	}

	client := p.buildAIClient(cfg)
	if !client.Configured() {
		s.mu.Lock()
		s.aiWordErr = "请先在「设置 → 插件市场 → 英语查词与生词本」填写 AI 大模型 BaseURL、API Key 和模型名（支持 DeepSeek / 硅基流动 / OpenAI / Ollama）。"
		s.mu.Unlock()
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.aiWordCancel != nil {
		s.aiWordCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	s.aiWordCancel = cancel
	s.aiWordLoading = true
	s.aiWordErr = ""
	s.mu.Unlock()

	go func() {
		defer cancel()
		insight, err := client.AnalyzeWord(ctx, lower)
		if ctx.Err() != nil && !errors.Is(err, context.DeadlineExceeded) {
			return
		}
		s.mu.Lock()
		stillSame := !s.closed && s.tab == viewTabDict && s.selectedWord == lower
		if stillSame {
			s.aiWordLoading = false
			if err != nil {
				s.aiWordErr = err.Error()
			} else {
				p.cache.Set("ai_word", lower, insight)
				s.aiWordErr = ""
			}
		}
		s.mu.Unlock()
		if stillSame {
			p.pushSessionView(s, cfg)
		}
	}()
}

func (p *englishPlugin) startAsyncAIPolish(s *viewSessionState, cfg Config) {
	s.mu.Lock()
	in := strings.TrimSpace(s.transInput)
	res := s.transResult
	src, dst := s.transSource, s.transTarget
	s.mu.Unlock()
	if in == "" || res == nil {
		return
	}
	_, targetLang := translate.ResolveLangPair(in, src, dst)
	if res.TargetLang != "" && res.TargetLang != translate.LangAuto {
		targetLang = res.TargetLang
	}
	cacheKey := fmt.Sprintf("%s|%s|%s", cfg.AIModel, targetLang, in)
	var cached ai.PolishResult
	if p.cache.Get("ai_polish", cacheKey, &cached) {
		s.mu.Lock()
		s.aiPolishResult = &cached
		s.aiPolishErr = ""
		s.mu.Unlock()
		return
	}

	client := p.buildAIClient(cfg)
	if !client.Configured() {
		s.mu.Lock()
		s.aiPolishErr = "请先在插件设置中填写 AI 大模型 BaseURL、API Key 和模型名，即可解锁口语/商务/学术多风格润色。"
		s.mu.Unlock()
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.aiPolishCancel != nil {
		s.aiPolishCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	s.aiPolishCancel = cancel
	s.aiPolishLoading = true
	s.aiPolishErr = ""
	s.aiPolishResult = nil
	s.mu.Unlock()

	go func() {
		defer cancel()
		pol, err := client.PolishTranslation(ctx, in, res.Translation, targetLang)
		if ctx.Err() != nil && !errors.Is(err, context.DeadlineExceeded) {
			return
		}
		s.mu.Lock()
		stillSame := !s.closed && s.tab == viewTabTranslate && strings.TrimSpace(s.transInput) == in
		if stillSame {
			s.aiPolishLoading = false
			if err != nil {
				s.aiPolishErr = err.Error()
			} else {
				p.cache.Set("ai_polish", cacheKey, pol)
				s.aiPolishResult = pol
				s.aiPolishErr = ""
			}
		}
		s.mu.Unlock()
		if stillSame {
			p.pushSessionView(s, cfg)
		}
	}()
}

func (p *englishPlugin) startAsyncZhToEnLookup(s *viewSessionState, cfg Config, zhText string, immediate bool) {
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
		if !immediate {
			if err := debounceWait(ctx, p.debounce); err != nil {
				return
			}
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

func (p *englishPlugin) startAsyncDictEnrich(s *viewSessionState, cfg Config, word string, force, immediate bool) {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" || !translate.IsSingleWord(lower) {
		return
	}
	if !force && !cfg.EnableFreeDict {
		return
	}
	if !force && p.cache.IsNegative("freedict", lower) {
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
		if !force && !immediate {
			delay := p.debounce
			if delay <= 0 {
				delay = defaultDebounceDelay
			}
			if err := debounceWait(ctx, delay); err != nil {
				return
			}
		}
		if cfg.EnableFreeDict {
			if fd, err := p.freeDict.Lookup(ctx, lower); err == nil && fd != nil {
				p.cache.Set("freedict", lower, fd)
			} else if err != nil && ctx.Err() == nil {
				p.cache.SetNegative("freedict", lower, 30*time.Minute)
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

func (p *englishPlugin) cachedExtractKeyWords(s *viewSessionState, passage string, limit int) []dict.WordEntry {
	s.mu.Lock()
	if s.kwPassage == passage && s.kwEntries != nil {
		out := s.kwEntries
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()

	kws := p.currentLocalDict().ExtractKeyWords(passage, limit)
	if kws == nil {
		kws = []dict.WordEntry{}
	}
	s.mu.Lock()
	s.kwPassage = passage
	s.kwEntries = kws
	s.mu.Unlock()
	return kws
}

func (p *englishPlugin) startAsyncTranslate(s *viewSessionState, cfg Config, immediate, forceRefresh bool) {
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
	compare := s.transCompare
	if provider == "" {
		provider = cfg.TranslateProvider
	}
	if text == "" {
		s.transLoading = false
		s.transResult = nil
		s.transCompareRes = nil
		s.transCompareErr = ""
		s.transErr = ""
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	from, to := translate.ResolveLangPair(text, srcCode, dstCode)
	cacheKey := fmt.Sprintf("%s|%s|%s|%s", provider, from, to, text)
	var cached translate.RichEntry
	if !forceRefresh && !compare && p.cache.Get("tr", cacheKey, &cached) && cached.Translation != "" {
		cp := cached
		s.mu.Lock()
		if !s.closed && strings.TrimSpace(s.transInput) == text {
			s.transLoading = false
			s.transResult = &cp
			s.transErr = ""
		}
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
		s.mu.Lock()
		if !s.closed && strings.TrimSpace(s.transInput) == text {
			s.transLoading = false
			s.transResult = nil
			s.transCompareRes = nil
			s.transErr = buildErr.Error()
		}
		s.mu.Unlock()
		return
	}

	var cmpTr translate.Translator
	var cmpProvider string
	if compare {
		cmpProvider = secondaryProviderFor(provider)
		cmpCfg := cfg
		cmpCfg.TranslateProvider = cmpProvider
		cmpTr, _ = p.buildTranslator(cmpCfg)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	s.mu.Lock()
	if s.closed || strings.TrimSpace(s.transInput) != text {
		s.mu.Unlock()
		cancel()
		return
	}
	if s.transCancel != nil {
		s.transCancel()
	}
	s.transCancel = cancel
	s.transLoading = true
	s.transResult = nil
	s.transCompareRes = nil
	s.transCompareErr = ""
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

		req := translate.Request{Text: text, From: from, To: to}

		var entry *translate.RichEntry
		var err error
		var cmpEntry *translate.RichEntry
		var cmpErr error

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			var c translate.RichEntry
			if !forceRefresh && p.cache.Get("tr", cacheKey, &c) && c.Translation != "" {
				entry = &c
				return
			}
			if streamer, ok := tr.(interface {
				TranslateStream(context.Context, translate.Request, func(string)) (*translate.RichEntry, error)
			}); ok && !compare {
				entry, err = streamer.TranslateStream(ctx, req, func(partial string) {
					if partial == "" || ctx.Err() != nil {
						return
					}
					s.mu.Lock()
					if s.closed || strings.TrimSpace(s.transInput) != text {
						s.mu.Unlock()
						return
					}
					s.transResult = &translate.RichEntry{
						Query:        text,
						IsSentence:   !translate.IsSingleWord(text),
						DetectedLang: from,
						TargetLang:   to,
						Translation:  partial,
						Source:       "AI 翻译（生成中…）",
					}
					s.transErr = ""
					s.mu.Unlock()
					p.pushSessionView(s, cfg)
				})
			} else {
				entry, err = tr.Translate(ctx, req)
			}
		}()

		if compare && cmpTr != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				cmpKey := fmt.Sprintf("%s|%s|%s|%s", cmpProvider, from, to, text)
				var c translate.RichEntry
				if !forceRefresh && p.cache.Get("tr", cmpKey, &c) && c.Translation != "" {
					cmpEntry = &c
					return
				}
				cmpEntry, cmpErr = cmpTr.Translate(ctx, req)
				if cmpErr == nil && cmpEntry != nil {
					if cmpEntry.TargetLang == "" {
						cmpEntry.TargetLang = to
					}
					p.cache.Set("tr", cmpKey, cmpEntry)
				}
			}()
		}
		wg.Wait()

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
		if compare {
			if cmpErr != nil {
				s.transCompareErr = cmpErr.Error()
				s.transCompareRes = nil
			} else {
				s.transCompareRes = cmpEntry
				s.transCompareErr = ""
			}
		}
		s.mu.Unlock()

		p.pushSessionView(s, cfg)
	}()
}

func secondaryProviderFor(primary string) string {
	switch strings.ToLower(strings.TrimSpace(primary)) {
	case "auto", "edge_free":
		return "google_gtx"
	default:
		return "auto"
	}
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

func (p *englishPlugin) firstWordExample(word string) string {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" {
		return ""
	}
	var aiInsight ai.WordInsight
	if p.cache.Get("ai_word", lower, &aiInsight) && len(aiInsight.Examples) > 0 {
		return aiInsight.Examples[0].EN
	}
	var az translate.RichEntry
	if p.cache.Get("azuredict", lower, &az) && len(az.Examples) > 0 {
		return az.Examples[0].EN
	}
	var fd dict.FreeDictEntry
	if p.cache.Get("freedict", lower, &fd) && len(fd.Examples) > 0 {
		return fd.Examples[0]
	}
	return ""
}

func (p *englishPlugin) playerLabel() string {
	if p.player == nil {
		return "免费语音"
	}
	if lbl := p.player.ActiveLabel(); lbl != "" {
		return lbl
	}
	return "免费语音"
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
	if p.state != nil {
		p.state.RecordStudyReview()
	}
	s.mu.Lock()
	s.reviewRevealed = false
	s.reviewWordID = ""
	s.spellChecked = false
	s.spellCorrect = false
	s.spellLastInput = ""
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

func maskWordInSentence(sentence, word string) string {
	w := strings.TrimSpace(word)
	if w == "" || sentence == "" {
		return sentence
	}
	lowerSent := strings.ToLower(sentence)
	lowerWord := strings.ToLower(w)
	var b strings.Builder
	i := 0
	for i < len(sentence) {
		if strings.HasPrefix(lowerSent[i:], lowerWord) {
			end := i + len(lowerWord)
			// Extend mask over inflected suffix letters (e.g., implemented / implementing).
			for end < len(sentence) && ((sentence[end] >= 'a' && sentence[end] <= 'z') || (sentence[end] >= 'A' && sentence[end] <= 'Z')) {
				end++
			}
			b.WriteString("_____")
			i = end
			continue
		}
		b.WriteByte(sentence[i])
		i++
	}
	return b.String()
}
