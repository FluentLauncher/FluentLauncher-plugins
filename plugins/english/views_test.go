package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/ai"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/dict"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type viewAwareHost struct {
	*fakeHost
	viewMu        sync.Mutex
	opened        []pluginsdk.OpenViewAction
	updates       []pluginsdk.ViewModel
	updateCh      chan pluginsdk.ViewModel
	clipboard     string
	selectionText string
}

func newViewAwareHost(t *testing.T) *viewAwareHost {
	t.Helper()
	fh := newFakeHost(t)
	fh.cfg.Services = append(fh.cfg.Services,
		pluginsdk.HostService{Name: "context.selection", Version: 1},
		pluginsdk.HostService{Name: "shell.open", Version: 1},
		pluginsdk.HostService{Name: "view.open", Version: 1},
		pluginsdk.HostService{Name: "view.update", Version: 1},
		pluginsdk.HostService{Name: "view.close", Version: 1},
	)
	return &viewAwareHost{
		fakeHost: fh,
		updateCh: make(chan pluginsdk.ViewModel, 16),
	}
}

func (h *viewAwareHost) Call(ctx context.Context, method string, params any, result any) error {
	switch method {
	case "view.open":
		raw, _ := json.Marshal(params)
		var req pluginsdk.OpenViewAction
		_ = json.Unmarshal(raw, &req)
		h.viewMu.Lock()
		h.opened = append(h.opened, req)
		h.viewMu.Unlock()
		return nil
	case "view.update":
		raw, _ := json.Marshal(params)
		var req struct {
			SessionID string              `json:"sessionId"`
			View      pluginsdk.ViewModel `json:"view"`
		}
		_ = json.Unmarshal(raw, &req)
		h.viewMu.Lock()
		h.updates = append(h.updates, req.View)
		h.viewMu.Unlock()
		select {
		case h.updateCh <- req.View:
		default:
		}
		return nil
	case "view.close":
		return nil
	case "clipboard.writeText":
		raw, _ := json.Marshal(params)
		var req struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &req)
		h.viewMu.Lock()
		h.clipboard = req.Text
		h.viewMu.Unlock()
		return nil
	case "shell.open":
		return nil
	case "context.selection":
		h.viewMu.Lock()
		txt := h.selectionText
		h.viewMu.Unlock()
		raw, _ := json.Marshal(map[string]string{"text": txt})
		return json.Unmarshal(raw, result)
	default:
		return h.fakeHost.Call(ctx, method, params, result)
	}
}

func TestViewsDictAsyncEnrichAndFlashcardReview(t *testing.T) {
	p, _ := newTestPlugin(t)
	vh := newViewAwareHost(t)
	p.SetHost(vh)

	// Mock Free Dictionary API for async enrichment push.
	fdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"word":"implement","phonetics":[{"text":"/ˈɪmpləmənt/","audio":"https://example.com/implement-us.mp3"}],"meanings":[{"partOfSpeech":"verb","definitions":[{"definition":"Put into effect.","example":"We will implement the view layer."}]}]}]`))
	}))
	defer fdSrv.Close()
	p.freeDict = &dict.FreeDictClient{BaseURL: fdSrv.URL, Client: fdSrv.Client()}

	// 1. Open dict view for "implement" -> instant local definitions + async FreeDict push.
	vm, err := p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-dict",
		ViewID:    viewTabDict,
		Params:    map[string]string{"word": "implement"},
	})
	if err != nil {
		t.Fatalf("OpenView dict failed: %v", err)
	}
	if vm.Layout != pluginsdk.ViewLayoutListDetail || vm.SelectedItemID != "implement" || !vm.Detachable {
		t.Fatalf("unexpected dict ViewModel: %+v", vm)
	}

	// Wait for async view.update carrying Free Dictionary example sentence.
	select {
	case pushed := <-vh.updateCh:
		foundExample := false
		for _, b := range pushed.Blocks {
			if strings.Contains(b.Text, "We will implement the view layer.") {
				foundExample = true
			}
		}
		if !foundExample {
			t.Fatalf("expected async pushed example in blocks: %+v", pushed.Blocks)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async FreeDict view.update")
	}

	// 2. Click Save in view (no window close).
	res, err := p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-dict",
		ViewID:    viewTabDict,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "dict:save",
	})
	if err != nil || res.Close || res.View == nil {
		t.Fatalf("dict:save event failed: res=%+v err=%v", res, err)
	}
	if !p.store.Contains("implement") {
		t.Fatal("expected 'implement' saved via view action")
	}

	// 3. Switch to Review tab -> flashcard hidden initially -> reveal -> grade Good.
	res, err = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-dict",
		ViewID:    viewTabDict,
		Type:      pluginsdk.ViewEventTab,
		TargetID:  viewTabReview,
	})
	if err != nil || res.View == nil || res.View.Layout != pluginsdk.ViewLayoutCard {
		t.Fatalf("switch to review tab failed: %+v err=%v", res, err)
	}

	// Reveal answer via review:reveal.
	res, err = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-dict",
		ViewID:    viewTabReview,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "review:reveal",
	})
	if err != nil || res.View == nil {
		t.Fatalf("review:reveal failed: %v", err)
	}
	hasMeaning := false
	for _, b := range res.View.Blocks {
		if b.Title == "中文释义" && strings.Contains(b.Text, "实施") {
			hasMeaning = true
		}
	}
	if !hasMeaning {
		t.Fatalf("expected Chinese meaning after reveal, got blocks: %+v", res.View.Blocks)
	}

	// Grade Good (SM-2) -> queue becomes empty and shows completion callout.
	res, err = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-dict",
		ViewID:    viewTabReview,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "review:good",
	})
	if err != nil || res.View == nil {
		t.Fatalf("review:good failed: %v", err)
	}
	_, due := p.store.Stats(p.now())
	if due != 0 {
		t.Fatalf("expected 0 due after grading good, got %d", due)
	}

	// 4. CloseView cleans up session.
	if err := p.CloseView(context.Background(), pluginsdk.ViewCloseRequest{SessionID: "s-dict"}); err != nil {
		t.Fatalf("CloseView failed: %v", err)
	}
}

func TestViewsTranslateAsyncPushAndCommands(t *testing.T) {
	p, _ := newTestPlugin(t)
	vh := newViewAwareHost(t)
	p.SetHost(vh)
	p.debounce = 10 * time.Millisecond

	p.translatorFactory = func(cfg Config) (translate.Translator, error) {
		return &mockTranslator{
			fn: func(_ context.Context, req translate.Request) (*translate.RichEntry, error) {
				return &translate.RichEntry{
					Query:       req.Text,
					IsSentence:  true,
					Translation: "异步翻译结果已送达",
					Source:      "Bing 免费翻译",
				}, nil
			},
		}, nil
	}

	// Open translate view with initial text -> immediately returns loading view, pushes result async.
	vm, err := p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-trans",
		ViewID:    viewTabTranslate,
		Params:    map[string]string{"text": "Async translation works cleanly."},
	})
	if err != nil {
		t.Fatalf("OpenView translate failed: %v", err)
	}
	if vm.Layout != pluginsdk.ViewLayoutSplitIO {
		t.Fatalf("expected split-io layout, got %s", vm.Layout)
	}

	select {
	case pushed := <-vh.updateCh:
		found := false
		for _, b := range pushed.Blocks {
			if strings.Contains(b.Text, "异步翻译结果已送达") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected translated text in pushed blocks: %+v", pushed.Blocks)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async translate view.update")
	}

	// Global command open-workspace opens detached native window.
	if err := p.ExecuteCommand(context.Background(), pluginsdk.ExecuteCommandRequest{CommandID: "open-workspace"}); err != nil {
		t.Fatalf("open-workspace command failed: %v", err)
	}
	vh.viewMu.Lock()
	if len(vh.opened) != 1 || !vh.opened[0].Detached || vh.opened[0].ViewID != viewTabDict {
		t.Fatalf("expected detached dict view open, got %+v", vh.opened)
	}
	vh.viewMu.Unlock()
}

func TestV12ZhToEnLookupKeyWordsHistoryAndPrefs(t *testing.T) {
	p, _ := newTestPlugin(t)
	vh := newViewAwareHost(t)
	p.SetHost(vh)
	p.debounce = 5 * time.Millisecond

	p.translatorFactory = func(cfg Config) (translate.Translator, error) {
		return &mockTranslator{
			fn: func(_ context.Context, req translate.Request) (*translate.RichEntry, error) {
				if req.From == translate.LangZhHans && req.To == translate.LangEn {
					return &translate.RichEntry{
						Query:        req.Text,
						DetectedLang: translate.LangZhHans,
						TargetLang:   translate.LangEn,
						Translation:  "implement",
						Definitions: []translate.POSDefinition{
							{POS: "v.", Meanings: []string{"implement", "imply"}},
						},
						Source: "Bing 免费翻译",
					}, nil
				}
				return &translate.RichEntry{
					Query:        req.Text,
					IsSentence:   true,
					DetectedLang: translate.LangEn,
					TargetLang:   req.To,
					Translation:  "私たちは新しい実装を完了しました。",
					Source:       "Bing 免费翻译",
				}, nil
			},
		}, nil
	}

	// 1. Online Chinese-to-English reverse lookup in dict tab populates English candidates.
	_, err := p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-zh",
		ViewID:    viewTabDict,
		Params:    map[string]string{"word": "实现"},
	})
	if err != nil {
		t.Fatalf("OpenView zh lookup failed: %v", err)
	}
	select {
	case pushed := <-vh.updateCh:
		if len(pushed.Items) == 0 || pushed.Items[0].ID != "implement" {
			t.Fatalf("expected 'implement' candidate from zh-to-en lookup, got %+v", pushed.Items)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for zh-to-en reverse lookup push")
	}

	// 2. Repeated lookups show a compact count badge on the heading instead of a heavy callout.
	p.state.RecordLookup("word", "implement", "实施")
	p.state.RecordLookup("word", "implement", "实施")
	p.state.RecordLookup("word", "implement", "实施")
	remVM, err := p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-rem",
		ViewID:    viewTabDict,
		Params:    map[string]string{"word": "implement"},
	})
	if err != nil {
		t.Fatalf("OpenView reminder failed: %v", err)
	}
	hasCountBadge := false
	for _, b := range remVM.Blocks {
		if b.Kind == "callout" && strings.Contains(b.Title, "查询过") {
			t.Fatalf("did not expect heavy lookup reminder callout, got %+v", b)
		}
		if b.Kind == "heading" && len(b.Badges) > 0 && strings.HasSuffix(b.Badges[0], "次") && strings.Contains(b.Muted, "查询过") {
			hasCountBadge = true
		}
	}
	if !hasCountBadge {
		t.Fatalf("expected compact lookup count badge on heading, got %+v", remVM.Blocks)
	}

	// 3. Multi-language dropdown preference persistence + passage keyword one-click save.
	_, err = p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-multi",
		ViewID:    viewTabTranslate,
		Params:    map[string]string{"text": "We implemented the implementation cleanly.", "target": "ja"},
	})
	if err != nil {
		t.Fatalf("OpenView multi-lang translate failed: %v", err)
	}
	select {
	case pushed := <-vh.updateCh:
		hasSelectable := false
		hasKwBtn := false
		for _, b := range pushed.Blocks {
			if b.Kind == "section" && b.Selectable && strings.Contains(b.Text, "実装") {
				hasSelectable = true
			}
			for _, btn := range b.Buttons {
				if btn.ID == "trans:save-kw:implement" {
					hasKwBtn = true
				}
			}
		}
		if !hasSelectable || !hasKwBtn {
			t.Fatalf("expected selectable translation + keyword button, got blocks: %+v", pushed.Blocks)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for multi-lang translate push")
	}

	// Click extracted keyword button -> saves word with passage as ContextSentence.
	if _, err := p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-multi",
		ViewID:    viewTabTranslate,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "trans:save-kw:implement",
	}); err != nil {
		t.Fatalf("save-kw failed: %v", err)
	}
	saved, ok := p.store.Get("implement")
	if !ok || !strings.Contains(saved.ContextSentence, "We implemented the implementation cleanly.") {
		t.Fatalf("expected keyword saved with passage context, ok=%v item=%+v", ok, saved)
	}

	// Change target dropdown -> persists in userStateStore.
	if _, err := p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-multi",
		ViewID:    viewTabTranslate,
		Type:      pluginsdk.ViewEventDropdown,
		TargetID:  "target",
		Value:     "한국어",
	}); err != nil {
		t.Fatalf("target dropdown failed: %v", err)
	}
	select {
	case <-vh.updateCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dropdown re-translate push")
	}
	if p.state.Prefs().TargetLang != translate.LangKo {
		t.Fatalf("expected persisted target lang ko, got %q", p.state.Prefs().TargetLang)
	}
}

func TestV13AIInsightPolishCompareSpellingNotesAndSelection(t *testing.T) {
	p, _ := newTestPlugin(t)
	vh := newViewAwareHost(t)
	p.SetHost(vh)
	p.debounce = 5 * time.Millisecond

	// Mock OpenAI-compatible AI server
	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		userMsg := ""
		if len(req.Messages) > 1 {
			userMsg = req.Messages[1].Content
		}
		content := `{"casual":"Let's ship it.","professional":"We will deploy it.","academic":"Deployment will proceed."}`
		if strings.Contains(userMsg, "深度解析") {
			content = `{"mnemonic":"im+ple+ment => 落实执行","synonyms":"implement vs execute","examples":[{"en":"Implement the plan.","zh":"落实计划。"}]}`
		}
		resp, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": content}},
			},
		})
		_, _ = w.Write(resp)
	}))
	defer aiSrv.Close()

	p.aiClientFactory = func(Config) *ai.Client {
		c := ai.NewClient(ai.Config{BaseURL: aiSrv.URL, APIKey: "k", Model: "mock-llm"})
		c.HTTP = aiSrv.Client()
		return c
	}
	p.translatorFactory = func(cfg Config) (translate.Translator, error) {
		return &mockTranslator{
			fn: func(_ context.Context, req translate.Request) (*translate.RichEntry, error) {
				return &translate.RichEntry{
					Query:        req.Text,
					IsSentence:   true,
					DetectedLang: translate.LangZhHans,
					TargetLang:   translate.LangEn,
					Translation:  "Translated by " + cfg.TranslateProvider,
					Source:       cfg.TranslateProvider,
				}, nil
			},
		}, nil
	}

	// 1. AI Word Analyze + apply mnemonic into vocab note
	_, _ = p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-ai-word",
		ViewID:    viewTabDict,
		Params:    map[string]string{"word": "implement"},
	})
	if _, err := p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-ai-word",
		ViewID:    viewTabDict,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "dict:ai-analyze",
	}); err != nil {
		t.Fatalf("dict:ai-analyze failed: %v", err)
	}
	select {
	case pushed := <-vh.updateCh:
		found := false
		for _, b := range pushed.Blocks {
			if strings.Contains(b.Text, "落实执行") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected AI mnemonic block, got %+v", pushed.Blocks)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AI word analyze push")
	}

	if _, err := p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-ai-word",
		ViewID:    viewTabDict,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "dict:apply-ai-note",
	}); err != nil {
		t.Fatalf("dict:apply-ai-note failed: %v", err)
	}
	savedItem, ok := p.store.Get("implement")
	if !ok || !strings.Contains(savedItem.Note, "落实执行") {
		t.Fatalf("expected AI mnemonic saved to note, ok=%v item=%+v", ok, savedItem)
	}

	// 2. Multi-engine compare + AI multi-style polish
	_, _ = p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-cmp",
		ViewID:    viewTabTranslate,
		Params:    map[string]string{"text": "我们下周上线", "target": "en"},
	})
	// Drain initial translate push
	<-vh.updateCh

	// Enable compare mode -> triggers primary + secondary concurrently
	_, _ = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-cmp",
		ViewID:    viewTabTranslate,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "trans:toggle-compare",
	})
	select {
	case pushed := <-vh.updateCh:
		hasCmp := false
		for _, b := range pushed.Blocks {
			if strings.Contains(b.Title, "对比译文") && strings.Contains(b.Text, "google_gtx") {
				hasCmp = true
			}
		}
		if !hasCmp {
			t.Fatalf("expected side-by-side compare block, got %+v", pushed.Blocks)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for compare push")
	}

	// Trigger AI polish
	_, _ = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-cmp",
		ViewID:    viewTabTranslate,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "trans:ai-polish",
	})
	select {
	case pushed := <-vh.updateCh:
		hasCasual, hasPro := false, false
		for _, b := range pushed.Blocks {
			if strings.Contains(b.Text, "Let's ship it.") {
				hasCasual = true
			}
			if strings.Contains(b.Text, "We will deploy it.") {
				hasPro = true
			}
		}
		if !hasCasual || !hasPro {
			t.Fatalf("expected AI polish blocks, got %+v", pushed.Blocks)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AI polish push")
	}

	// 3. Spelling review mode + InlineInput check + study streak increment
	_, _ = p.OpenView(context.Background(), pluginsdk.ViewOpenRequest{
		SessionID: "s-spell",
		ViewID:    viewTabReview,
	})
	res, _ := p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-spell",
		ViewID:    viewTabReview,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "review:toggle-mode",
	})
	if res.View == nil || res.View.InlineInputSubmitID != "review:spell-check" {
		t.Fatalf("expected spelling mode InlineInput, got %+v", res.View)
	}
	res, _ = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-spell",
		ViewID:    viewTabReview,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "review:spell-check",
		Value:     "IMPLEMENT",
	})
	if res.View == nil || !strings.Contains(res.View.StatusText, "拼写完全正确") {
		t.Fatalf("expected spelling correct status, got %+v", res.View)
	}
	_, _ = p.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s-spell",
		ViewID:    viewTabReview,
		Type:      pluginsdk.ViewEventAction,
		TargetID:  "review:good",
	})
	if st := p.state.Study(); st.ReviewedToday != 1 || st.StreakDays != 1 {
		t.Fatalf("expected 1 review today / 1 day streak, got %+v", st)
	}

	// 4. Global lookup-selection command routes word to dict view and sentence to translate view.
	vh.selectionText = "implement"
	if err := p.ExecuteCommand(context.Background(), pluginsdk.ExecuteCommandRequest{CommandID: "lookup-selection"}); err != nil {
		t.Fatalf("lookup-selection word failed: %v", err)
	}
	vh.selectionText = "We will implement this feature."
	if err := p.ExecuteCommand(context.Background(), pluginsdk.ExecuteCommandRequest{CommandID: "lookup-selection"}); err != nil {
		t.Fatalf("lookup-selection sentence failed: %v", err)
	}
	vh.viewMu.Lock()
	if len(vh.opened) < 2 || vh.opened[0].ViewID != viewTabDict || vh.opened[1].ViewID != viewTabTranslate {
		t.Fatalf("unexpected lookup-selection opens: %+v", vh.opened)
	}
	vh.viewMu.Unlock()

	// 5. Verify sentence masking helper.
	if masked := maskWordInSentence("We implemented the implement tool.", "implement"); masked != "We _____ the _____ tool." {
		t.Fatalf("unexpected maskWordInSentence: %q", masked)
	}
}
