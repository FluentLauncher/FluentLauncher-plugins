package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
)

func TestAIClientAnalyzePolishAndTranslate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		userMsg := ""
		if len(req.Messages) > 1 {
			userMsg = req.Messages[1].Content
		}

		var content string
		switch {
		case strings.Contains(userMsg, "深度解析"):
			content = "```json\n{\"mnemonic\":\"im-(进入)+ple-(满)+-ment => 填满使其落实\",\"synonyms\":\"implement 侧重落地执行；execute 侧重按指令执行\",\"examples\":[{\"en\":\"We will implement the plan.\",\"zh\":\"我们将落实这项计划。\"}]}\n```"
		case strings.Contains(userMsg, "参考译文"):
			content = `{"casual":"Let's ship this next week.","professional":"We plan to deploy this feature next week.","academic":"The proposed mechanism will be deployed in the forthcoming iteration."}`
		default:
			content = "We plan to launch this architecture next week."
		}

		resp, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": content}},
			},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	client := NewClient(Config{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		Model:   "deepseek-chat",
	})
	client.HTTP = srv.Client()

	if !client.Configured() {
		t.Fatal("expected client configured")
	}

	// 1. AnalyzeWord with markdown-fenced JSON parsing.
	insight, err := client.AnalyzeWord(context.Background(), "implement")
	if err != nil {
		t.Fatalf("AnalyzeWord failed: %v", err)
	}
	if !strings.Contains(insight.Mnemonic, "落实") || !strings.Contains(insight.Synonyms, "execute") || len(insight.Examples) != 1 {
		t.Fatalf("unexpected insight: %+v", insight)
	}

	// 2. PolishTranslation.
	polish, err := client.PolishTranslation(context.Background(), "我们下周上线", "We launch next week", translate.LangEn)
	if err != nil {
		t.Fatalf("PolishTranslation failed: %v", err)
	}
	if !strings.Contains(polish.Casual, "ship") || !strings.Contains(polish.Professional, "deploy") || !strings.Contains(polish.Academic, "forthcoming") {
		t.Fatalf("unexpected polish result: %+v", polish)
	}

	// 3. Translate via Translator interface.
	trEntry, err := client.Translate(context.Background(), translate.Request{
		Text: "我们计划下周推出这个架构。",
		From: translate.LangZhHans,
		To:   translate.LangEn,
	})
	if err != nil || !strings.Contains(trEntry.Translation, "architecture") {
		t.Fatalf("AI Translate failed: entry=%+v err=%v", trEntry, err)
	}
}

func TestAIClientTranslateStreamSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"world!\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	client := NewClient(Config{BaseURL: srv.URL, APIKey: "k", Model: "test-stream"})
	client.HTTP = srv.Client()

	var partials []string
	entry, err := client.TranslateStream(context.Background(), translate.Request{
		Text: "你好世界",
		From: translate.LangZhHans,
		To:   translate.LangEn,
	}, func(p string) {
		partials = append(partials, p)
	})
	if err != nil {
		t.Fatalf("TranslateStream failed: %v", err)
	}
	if entry.Translation != "Hello world!" {
		t.Fatalf("Translation = %q, want %q", entry.Translation, "Hello world!")
	}
	if len(partials) == 0 {
		t.Fatal("expected at least one partial callback from SSE stream")
	}
}
