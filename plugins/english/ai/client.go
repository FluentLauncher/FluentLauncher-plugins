package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
)

// Config holds OpenAI Chat Completions compatible API settings.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
}

// WordInsight holds structured AI learning notes for a single English word.
type WordInsight struct {
	Word     string                      `json:"word"`
	Mnemonic string                      `json:"mnemonic"`
	Synonyms string                      `json:"synonyms"`
	Examples []translate.ExampleSentence `json:"examples,omitempty"`
	Model    string                      `json:"model,omitempty"`
}

// PolishResult holds 3 tone/register rewrites of a translation.
type PolishResult struct {
	Casual       string `json:"casual"`
	Professional string `json:"professional"`
	Academic     string `json:"academic"`
	Model        string `json:"model,omitempty"`
}

// Client talks to any OpenAI-compatible /v1/chat/completions endpoint using stdlib HTTP.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

func NewClient(cfg Config) *Client {
	return &Client{
		BaseURL: strings.TrimSpace(cfg.BaseURL),
		APIKey:  strings.TrimSpace(cfg.APIKey),
		Model:   strings.TrimSpace(cfg.Model),
		HTTP:    translate.SharedHTTPClient(25 * time.Second),
	}
}

// Configured reports whether minimum settings are present to call the AI endpoint.
func (c *Client) Configured() bool {
	if c == nil || c.BaseURL == "" || c.Model == "" {
		return false
	}
	low := strings.ToLower(c.BaseURL)
	isLocal := strings.HasPrefix(low, "http://127.0.0.1") ||
		strings.HasPrefix(low, "http://localhost") ||
		strings.HasPrefix(low, "http://[::1]")
	return c.APIKey != "" || isLocal
}

func (c *Client) Endpoint() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if strings.HasSuffix(strings.ToLower(base), "/chat/completions") {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

func (c *Client) Name() string { return "ai_llm" }

// Translate implements translate.Translator so AI LLM can be selected directly as a translation engine.
func (c *Client) Translate(ctx context.Context, req translate.Request) (*translate.RichEntry, error) {
	return c.TranslateStream(ctx, req, nil)
}

// TranslateStream translates text via OpenAI-compatible SSE streaming when onPartial is non-nil,
// falling back transparently to non-streaming JSON responses if the endpoint ignores stream=true.
func (c *Client) TranslateStream(ctx context.Context, req translate.Request, onPartial func(string)) (*translate.RichEntry, error) {
	if !c.Configured() {
		return nil, &translate.MissingCredentialsError{
			Provider: "AI 大模型翻译",
			Hint:     "请在插件设置中填写 AI BaseURL、AI API Key 与模型名（如 deepseek-chat / gpt-4o-mini）。",
		}
	}
	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = translate.DetectDirection(req.Text)
	}
	targetName := translate.LangLabel(to)
	systemPrompt := fmt.Sprintf("You are a professional translator. Translate the user's text naturally and accurately into %s. Return ONLY the translated text without explanations or quotes.", targetName)

	var (
		content string
		err     error
	)
	if onPartial != nil {
		content, err = c.chatStream(ctx, systemPrompt, req.Text, 0.2, onPartial)
	} else {
		content, err = c.chat(ctx, systemPrompt, req.Text, 0.2)
	}
	if err != nil {
		return nil, err
	}
	cleaned := strings.TrimSpace(strings.Trim(content, `"`))
	return &translate.RichEntry{
		Query:        req.Text,
		IsSentence:   !translate.IsSingleWord(req.Text),
		DetectedLang: from,
		TargetLang:   to,
		Translation:  cleaned,
		Source:       "AI 翻译 (" + c.Model + ")",
	}, nil
}

// AnalyzeWord asks the LLM for concise Chinese etymology/mnemonic, synonym comparisons, and 2 bilingual examples.
func (c *Client) AnalyzeWord(ctx context.Context, word string) (*WordInsight, error) {
	if !c.Configured() {
		return nil, errors.New("请先在插件设置中配置 AI BaseURL、API Key 和模型名（支持 DeepSeek / 硅基流动 / OpenAI / Ollama）")
	}
	w := strings.TrimSpace(word)
	if w == "" {
		return nil, errors.New("单词不能为空")
	}
	systemPrompt := `You are an expert English vocabulary coach for Chinese learners. Respond with STRICT JSON only (no markdown fences) matching:
{"mnemonic":"词根词缀拆解与记忆方法（简体中文，简洁有力）","synonyms":"2-3个高频近义词的细微语境辨析（简体中文，分点）","examples":[{"en":"practical sentence 1","zh":"地道中文译文1"},{"en":"practical sentence 2","zh":"地道中文译文2"}]}`
	userPrompt := fmt.Sprintf("请深度解析英语单词：%s", w)

	content, err := c.chat(ctx, systemPrompt, userPrompt, 0.3)
	if err != nil {
		return nil, err
	}
	return ParseWordInsight(w, c.Model, content), nil
}

// PolishTranslation asks the LLM for casual, professional, and academic style rewrites.
func (c *Client) PolishTranslation(ctx context.Context, source, currentTranslation, targetLang string) (*PolishResult, error) {
	if !c.Configured() {
		return nil, errors.New("请先在插件设置中配置 AI BaseURL、API Key 和模型名")
	}
	targetName := translate.LangLabel(targetLang)
	systemPrompt := fmt.Sprintf(`You are a native %s writing coach. Rewrite the text into 3 distinct natural styles in %s. Respond with STRICT JSON only (no markdown fences):
{"casual":"自然口语表达","professional":"商务/职场得体表达","academic":"书面/学术严谨表达"}`, targetName, targetName)
	userPrompt := fmt.Sprintf("原文：%s\n参考译文：%s", strings.TrimSpace(source), strings.TrimSpace(currentTranslation))

	content, err := c.chat(ctx, systemPrompt, userPrompt, 0.4)
	if err != nil {
		return nil, err
	}
	return ParsePolishResult(c.Model, content), nil
}

func (c *Client) chatStream(ctx context.Context, systemPrompt, userPrompt string, temperature float64, onPartial func(string)) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"model":       c.Model,
		"temperature": temperature,
		"stream":      true,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	if err != nil {
		return "", err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream, application/json")
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return "", parseOpenAIError(resp.StatusCode, body)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "text/event-stream") {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return "", err
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return "", fmt.Errorf("解析 AI 响应失败: %w", err)
		}
		if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
			return "", errors.New("AI 返回了空内容")
		}
		return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
	}

	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 2<<20))
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	var acc strings.Builder
	var lastEmit time.Time
	for scanner.Scan() {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil || len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta.Content
		if delta == "" {
			delta = chunk.Choices[0].Message.Content
		}
		if delta == "" {
			continue
		}
		acc.WriteString(delta)
		if onPartial != nil && (lastEmit.IsZero() || time.Since(lastEmit) >= 120*time.Millisecond) {
			lastEmit = time.Now()
			onPartial(strings.TrimSpace(strings.Trim(acc.String(), `"`)))
		}
	}
	if err := scanner.Err(); err != nil && acc.Len() == 0 {
		return "", err
	}
	result := strings.TrimSpace(acc.String())
	if result == "" {
		return "", errors.New("AI 返回了空内容")
	}
	return result, nil
}

func (c *Client) chat(ctx context.Context, systemPrompt, userPrompt string, temperature float64) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"model":       c.Model,
		"temperature": temperature,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	if err != nil {
		return "", err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", parseOpenAIError(resp.StatusCode, body)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("解析 AI 响应失败: %w", err)
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", errors.New("AI 返回了空内容")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

// ParseWordInsight parses strict or markdown-fenced JSON into WordInsight with plain-text fallback.
func ParseWordInsight(word, model, content string) *WordInsight {
	cleaned := extractJSONBlock(content)
	var out WordInsight
	if json.Unmarshal([]byte(cleaned), &out) == nil && (out.Mnemonic != "" || out.Synonyms != "" || len(out.Examples) > 0) {
		out.Word = word
		out.Model = model
		return &out
	}
	return &WordInsight{
		Word:     word,
		Mnemonic: strings.TrimSpace(content),
		Model:    model,
	}
}

// ParsePolishResult parses strict or markdown-fenced JSON into PolishResult with plain-text fallback.
func ParsePolishResult(model, content string) *PolishResult {
	cleaned := extractJSONBlock(content)
	var out PolishResult
	if json.Unmarshal([]byte(cleaned), &out) == nil && (out.Casual != "" || out.Professional != "" || out.Academic != "") {
		out.Model = model
		return &out
	}
	return &PolishResult{
		Professional: strings.TrimSpace(content),
		Model:        model,
	}
}

func extractJSONBlock(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	if start := strings.Index(s, "{"); start >= 0 {
		if end := strings.LastIndex(s, "}"); end > start {
			return s[start : end+1]
		}
	}
	return s
}

func parseOpenAIError(status int, body []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && strings.TrimSpace(e.Error.Message) != "" {
		return fmt.Errorf("AI 接口错误 (HTTP %d): %s", status, strings.TrimSpace(e.Error.Message))
	}
	return fmt.Errorf("AI 接口请求失败 (HTTP %d)", status)
}
