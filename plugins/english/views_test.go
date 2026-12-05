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

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/dict"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type viewAwareHost struct {
	*fakeHost
	viewMu    sync.Mutex
	opened    []pluginsdk.OpenViewAction
	updates   []pluginsdk.ViewModel
	updateCh  chan pluginsdk.ViewModel
	clipboard string
}

func newViewAwareHost(t *testing.T) *viewAwareHost {
	t.Helper()
	fh := newFakeHost(t)
	fh.cfg.Services = append(fh.cfg.Services,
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
