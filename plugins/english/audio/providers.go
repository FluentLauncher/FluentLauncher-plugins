package audio

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// TTSConfig configures the active speech synthesis provider chain.
type TTSConfig struct {
	Provider    string  // auto, dashscope, openai_compat, elevenlabs, minimax, azure_tts, fish_audio, system
	BaseURL     string
	APIKey      string
	Model       string
	Voice       string
	Speed       float64
	AzureRegion string
}

// CacheNamespace returns a stable key differentiating cache entries across providers/voices.
func (c TTSConfig) CacheNamespace() string {
	p := strings.ToLower(strings.TrimSpace(c.Provider))
	if p == "" || p == "auto" {
		return "auto"
	}
	return fmt.Sprintf("%s|%s|%s", p, strings.TrimSpace(c.Model), strings.TrimSpace(c.Voice))
}

// BuildTTSProviders constructs the ordered TTSProvider fallback chain from config.
// Returns (providers, useOnlineAudio, activeLabel).
func BuildTTSProviders(cfg TTSConfig) ([]TTSProvider, bool, string) {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	freeChain := []TTSProvider{
		NewYoudaoVoiceProvider(),
		NewGoogleTTSProvider(),
	}

	switch provider {
	case "system":
		return nil, false, "系统离线语音"
	case "dashscope":
		if strings.TrimSpace(cfg.APIKey) != "" {
			p := NewDashScopeTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice)
			label := "阿里云百炼语音"
			if p.Voice != "" {
				label += " (" + p.Voice + ")"
			}
			return append([]TTSProvider{p}, freeChain...), true, label
		}
		return freeChain, true, "免费语音（百炼 TTS 缺少 API Key，已自动回退）"
	case "openai_compat":
		if strings.TrimSpace(cfg.BaseURL) != "" && (strings.TrimSpace(cfg.APIKey) != "" || isLocalEndpoint(cfg.BaseURL)) {
			p := NewOpenAICompatTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice)
			label := "AI 语音"
			if cfg.Voice != "" {
				label += " (" + cfg.Voice + ")"
			}
			return append([]TTSProvider{p}, freeChain...), true, label
		}
		return freeChain, true, "免费语音（AI TTS 未配置完整，已自动回退）"
	case "elevenlabs":
		if strings.TrimSpace(cfg.APIKey) != "" {
			p := NewElevenLabsTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice)
			return append([]TTSProvider{p}, freeChain...), true, "ElevenLabs 语音"
		}
		return freeChain, true, "免费语音（ElevenLabs 缺少 API Key，已自动回退）"
	case "minimax":
		if strings.TrimSpace(cfg.APIKey) != "" {
			p := NewMiniMaxTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice)
			return append([]TTSProvider{p}, freeChain...), true, "MiniMax 语音"
		}
		return freeChain, true, "免费语音（MiniMax 缺少 API Key，已自动回退）"
	case "azure_tts":
		if strings.TrimSpace(cfg.APIKey) != "" && (strings.TrimSpace(cfg.BaseURL) != "" || strings.TrimSpace(cfg.AzureRegion) != "") {
			p := NewAzureNeuralTTSProvider(cfg.APIKey, cfg.AzureRegion, cfg.BaseURL, cfg.Voice)
			return append([]TTSProvider{p}, freeChain...), true, "Azure Neural 语音"
		}
		return freeChain, true, "免费语音（Azure TTS 缺少密钥或区域，已自动回退）"
	case "fish_audio":
		if strings.TrimSpace(cfg.APIKey) != "" {
			p := NewFishAudioTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Voice)
			return append([]TTSProvider{p}, freeChain...), true, "FishAudio 语音"
		}
		return freeChain, true, "免费语音（FishAudio 缺少密钥，已自动回退）"
	default:
		return freeChain, true, "免费语音"
	}
}

// BuildPrimaryTTSProvider returns only the explicitly configured custom TTS provider
// (without free fallbacks) so settings connectivity tests surface real API errors.
func BuildPrimaryTTSProvider(cfg TTSConfig) (TTSProvider, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "dashscope":
		if strings.TrimSpace(cfg.APIKey) == "" {
			return nil, errors.New("请填写阿里云百炼 API Key (DASHSCOPE_API_KEY)")
		}
		return NewDashScopeTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice), nil
	case "openai_compat":
		if strings.TrimSpace(cfg.BaseURL) == "" {
			return nil, errors.New("请填写 OpenAI 兼容 TTS Base URL")
		}
		if strings.TrimSpace(cfg.APIKey) == "" && !isLocalEndpoint(cfg.BaseURL) {
			return nil, errors.New("请填写 TTS API Key")
		}
		return NewOpenAICompatTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice), nil
	case "elevenlabs":
		if strings.TrimSpace(cfg.APIKey) == "" {
			return nil, errors.New("请填写 ElevenLabs API Key")
		}
		return NewElevenLabsTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice), nil
	case "minimax":
		if strings.TrimSpace(cfg.APIKey) == "" {
			return nil, errors.New("请填写 MiniMax API Key")
		}
		return NewMiniMaxTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Voice), nil
	case "azure_tts":
		if strings.TrimSpace(cfg.APIKey) == "" {
			return nil, errors.New("请填写 Azure Speech Key")
		}
		if strings.TrimSpace(cfg.AzureRegion) == "" && strings.TrimSpace(cfg.BaseURL) == "" {
			return nil, errors.New("请填写 Azure 区域（如 eastasia）")
		}
		return NewAzureNeuralTTSProvider(cfg.APIKey, cfg.AzureRegion, cfg.BaseURL, cfg.Voice), nil
	case "fish_audio":
		if strings.TrimSpace(cfg.APIKey) == "" {
			return nil, errors.New("请填写 FishAudio API Key")
		}
		return NewFishAudioTTSProvider(cfg.BaseURL, cfg.APIKey, cfg.Voice), nil
	default:
		return nil, nil
	}
}

func isLocalEndpoint(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(low, "http://127.0.0.1") ||
		strings.HasPrefix(low, "http://localhost") ||
		strings.HasPrefix(low, "http://[::1]")
}

// OpenAICompatTTSProvider calls any OpenAI /v1/audio/speech compatible endpoint
// (OpenAI tts-1/gpt-4o-mini-tts, SiliconFlow CosyVoice, local Kokoro, etc.).
type OpenAICompatTTSProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	Voice   string
	Client  *http.Client
}

func NewOpenAICompatTTSProvider(baseURL, apiKey, model, voice string) *OpenAICompatTTSProvider {
	if strings.TrimSpace(model) == "" {
		model = "tts-1"
	}
	if strings.TrimSpace(voice) == "" {
		voice = "alloy"
	}
	return &OpenAICompatTTSProvider{
		BaseURL: strings.TrimSpace(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Model:   strings.TrimSpace(model),
		Voice:   strings.TrimSpace(voice),
		Client:  &http.Client{Timeout: 8 * time.Second},
	}
}

func (o *OpenAICompatTTSProvider) Name() string { return "openai_compat" }

func (o *OpenAICompatTTSProvider) Endpoint() string {
	base := strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	if strings.HasSuffix(strings.ToLower(base), "/audio/speech") {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + "/audio/speech"
	}
	return base + "/v1/audio/speech"
}

func (o *OpenAICompatTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	text := truncateTTS(req.Text, 500)
	if text == "" {
		return nil, errors.New("empty speech input")
	}
	payload, err := json.Marshal(map[string]any{
		"model":           o.Model,
		"input":           text,
		"voice":           o.Voice,
		"response_format": "mp3",
		"speed":           normalizeSpeed(req.Speed),
	})
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	return doAudioPost(o.Client, httpReq)
}

// AzureNeuralTTSProvider calls Microsoft Azure Cognitive Services Speech REST API (SSML -> MP3).
type AzureNeuralTTSProvider struct {
	SubscriptionKey string
	Region          string
	BaseURL         string
	Voice           string
	Client          *http.Client
}

func NewAzureNeuralTTSProvider(key, region, baseURL, voice string) *AzureNeuralTTSProvider {
	return &AzureNeuralTTSProvider{
		SubscriptionKey: strings.TrimSpace(key),
		Region:          strings.TrimSpace(region),
		BaseURL:         strings.TrimSpace(baseURL),
		Voice:           strings.TrimSpace(voice),
		Client:          &http.Client{Timeout: 8 * time.Second},
	}
}

func (a *AzureNeuralTTSProvider) Name() string { return "azure_tts" }

func (a *AzureNeuralTTSProvider) Endpoint() string {
	if a.BaseURL != "" {
		return strings.TrimRight(a.BaseURL, "/")
	}
	region := a.Region
	if region == "" {
		region = "eastasia"
	}
	return fmt.Sprintf("https://%s.tts.speech.microsoft.com/cognitiveservices/v1", region)
}

// BuildSSML constructs an XML-escaped SSML payload with voice and prosody rate.
func (a *AzureNeuralTTSProvider) BuildSSML(req SpeakRequest) (string, error) {
	text := truncateTTS(req.Text, 500)
	if text == "" {
		return "", errors.New("empty speech input")
	}
	voice, xmlLang := a.resolveVoiceAndLang(req.Lang, req.Accent)
	var esc bytes.Buffer
	if err := xml.EscapeText(&esc, []byte(text)); err != nil {
		return "", err
	}
	pct := int(math.Round((normalizeSpeed(req.Speed) - 1.0) * 100))
	rate := fmt.Sprintf("%+d%%", pct)
	return fmt.Sprintf(
		`<speak version='1.0' xml:lang='%s'><voice xml:lang='%s' name='%s'><prosody rate='%s'>%s</prosody></voice></speak>`,
		xmlLang, xmlLang, voice, rate, esc.String(),
	), nil
}

func (a *AzureNeuralTTSProvider) resolveVoiceAndLang(lang, accent string) (voice, xmlLang string) {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh-hans":
		voice, xmlLang = "zh-CN-XiaoxiaoNeural", "zh-CN"
	case "zh-tw", "zh-hant":
		voice, xmlLang = "zh-TW-HsiaoChenNeural", "zh-TW"
	case "ja":
		voice, xmlLang = "ja-JP-NanamiNeural", "ja-JP"
	case "ko":
		voice, xmlLang = "ko-KR-SunHiNeural", "ko-KR"
	case "fr":
		voice, xmlLang = "fr-FR-DeniseNeural", "fr-FR"
	case "de":
		voice, xmlLang = "de-DE-KatjaNeural", "de-DE"
	case "es":
		voice, xmlLang = "es-ES-ElviraNeural", "es-ES"
	case "ru":
		voice, xmlLang = "ru-RU-SvetlanaNeural", "ru-RU"
	default:
		if strings.EqualFold(accent, "uk") {
			voice, xmlLang = "en-GB-SoniaNeural", "en-GB"
		} else {
			voice, xmlLang = "en-US-JennyNeural", "en-US"
		}
	}
	if a.Voice != "" {
		voice = a.Voice
	}
	return voice, xmlLang
}

func (a *AzureNeuralTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	ssml, err := a.BuildSSML(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Endpoint(), strings.NewReader(ssml))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Ocp-Apim-Subscription-Key", a.SubscriptionKey)
	httpReq.Header.Set("Content-Type", "application/ssml+xml")
	httpReq.Header.Set("X-Microsoft-OutputFormat", "audio-16khz-128kbitrate-mono-mp3")
	httpReq.Header.Set("User-Agent", "FluentLauncher-EnglishPlugin/1.3")
	return doAudioPost(a.Client, httpReq)
}

// FishAudioTTSProvider calls the FishAudio TTS API (/v1/tts).
type FishAudioTTSProvider struct {
	BaseURL     string
	APIKey      string
	ReferenceID string
	Client      *http.Client
}

func NewFishAudioTTSProvider(baseURL, apiKey, referenceID string) *FishAudioTTSProvider {
	return &FishAudioTTSProvider{
		BaseURL:     strings.TrimSpace(baseURL),
		APIKey:      strings.TrimSpace(apiKey),
		ReferenceID: strings.TrimSpace(referenceID),
		Client:      &http.Client{Timeout: 8 * time.Second},
	}
}

func (f *FishAudioTTSProvider) Name() string { return "fish_audio" }

func (f *FishAudioTTSProvider) Endpoint() string {
	base := strings.TrimRight(strings.TrimSpace(f.BaseURL), "/")
	if base == "" {
		return "https://api.fish.audio/v1/tts"
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1/tts") {
		return base
	}
	return base + "/v1/tts"
}

func (f *FishAudioTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	text := truncateTTS(req.Text, 500)
	if text == "" {
		return nil, errors.New("empty speech input")
	}
	body := map[string]any{
		"text":   text,
		"format": "mp3",
	}
	if f.ReferenceID != "" {
		body["reference_id"] = f.ReferenceID
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+f.APIKey)
	return doAudioPost(f.Client, httpReq)
}

// DashScopeTTSProvider calls Alibaba Cloud Bailian (DashScope) Qwen-TTS / SpeechSynthesizer REST API.
// Works out of the box with just an API Key (defaults to Beijing region qwen3-tts-flash + Cherry voice),
// and also supports Singapore international endpoint or custom workspace endpoints.
type DashScopeTTSProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	Voice   string
	Client  *http.Client
}

const defaultDashScopeTTSEndpoint = "https://dashscope.aliyuncs.com/api/v1/services/aigc/multimodal-generation/generation"

func NewDashScopeTTSProvider(baseURL, apiKey, model, voice string) *DashScopeTTSProvider {
	model = strings.TrimSpace(model)
	if model == "" {
		model = "qwen3-tts-flash"
	}
	voice = strings.TrimSpace(voice)
	if voice == "" {
		voice = "Cherry"
	}
	return &DashScopeTTSProvider{
		BaseURL: strings.TrimSpace(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Model:   model,
		Voice:   voice,
		Client:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (d *DashScopeTTSProvider) Name() string { return "dashscope" }

func (d *DashScopeTTSProvider) Endpoint() string {
	base := strings.TrimRight(strings.TrimSpace(d.BaseURL), "/")
	if base == "" {
		return defaultDashScopeTTSEndpoint
	}
	low := strings.ToLower(base)
	if strings.HasSuffix(low, "/generation") || strings.HasSuffix(low, "/speechsynthesizer") {
		return base
	}
	if strings.HasSuffix(low, "/api/v1") {
		return base + "/services/aigc/multimodal-generation/generation"
	}
	return base + "/api/v1/services/aigc/multimodal-generation/generation"
}

func dashScopeLangType(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "en", "en-us", "en-gb":
		return "English"
	case "zh", "zh-cn", "zh-hans", "zh-tw", "zh-hant":
		return "Chinese"
	case "ja", "jp":
		return "Japanese"
	case "ko", "kr":
		return "Korean"
	case "fr":
		return "French"
	case "de":
		return "German"
	case "es":
		return "Spanish"
	case "ru":
		return "Russian"
	default:
		return "Auto"
	}
}

func (d *DashScopeTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	text := truncateTTS(req.Text, 550)
	if text == "" {
		return nil, errors.New("empty speech input")
	}
	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	payload, err := json.Marshal(map[string]any{
		"model": d.Model,
		"input": map[string]any{
			"text":          text,
			"voice":         d.Voice,
			"language_type": dashScopeLangType(req.Lang),
		},
	})
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+d.APIKey)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Output  struct {
			Audio struct {
				URL  string `json:"url"`
				Data string `json:"data"`
			} `json:"audio"`
		} `json:"output"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("百炼 TTS HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("百炼 TTS 响应解析失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK || parsed.Code != "" {
		msg := strings.TrimSpace(parsed.Message)
		if msg == "" {
			msg = parsed.Code
		}
		return nil, fmt.Errorf("百炼 TTS 错误 (%d): %s", resp.StatusCode, msg)
	}
	if b64 := strings.TrimSpace(parsed.Output.Audio.Data); b64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err == nil && len(decoded) >= 256 {
			return decoded, nil
		}
	}
	audioURL := strings.TrimSpace(parsed.Output.Audio.URL)
	if audioURL == "" {
		return nil, errors.New("百炼 TTS 未返回音频数据或链接")
	}
	return fetchMP3(ctx, client, audioURL)
}

// ElevenLabsTTSProvider calls ElevenLabs Text-to-Speech API (/v1/text-to-speech/{voice_id}).
type ElevenLabsTTSProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	VoiceID string
	Client  *http.Client
}

func NewElevenLabsTTSProvider(baseURL, apiKey, model, voiceID string) *ElevenLabsTTSProvider {
	model = strings.TrimSpace(model)
	if model == "" {
		model = "eleven_multilingual_v2"
	}
	voiceID = strings.TrimSpace(voiceID)
	if voiceID == "" {
		voiceID = "21m00Tcm4TlvDq8ikWAM" // Rachel
	}
	return &ElevenLabsTTSProvider{
		BaseURL: strings.TrimSpace(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Model:   model,
		VoiceID: voiceID,
		Client:  &http.Client{Timeout: 12 * time.Second},
	}
}

func (e *ElevenLabsTTSProvider) Name() string { return "elevenlabs" }

func (e *ElevenLabsTTSProvider) Endpoint() string {
	base := strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")
	if base == "" {
		base = "https://api.elevenlabs.io"
	}
	if strings.Contains(strings.ToLower(base), "/text-to-speech/") {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + "/text-to-speech/" + e.VoiceID
	}
	return base + "/v1/text-to-speech/" + e.VoiceID
}

func (e *ElevenLabsTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	text := truncateTTS(req.Text, 500)
	if text == "" {
		return nil, errors.New("empty speech input")
	}
	payload, err := json.Marshal(map[string]any{
		"text":     text,
		"model_id": e.Model,
	})
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "audio/mpeg")
	httpReq.Header.Set("xi-api-key", e.APIKey)
	return doAudioPost(e.Client, httpReq)
}

// MiniMaxTTSProvider calls MiniMax Speech T2A v2 API (/v1/t2a_v2).
type MiniMaxTTSProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	Voice   string
	Client  *http.Client
}

func NewMiniMaxTTSProvider(baseURL, apiKey, model, voice string) *MiniMaxTTSProvider {
	model = strings.TrimSpace(model)
	if model == "" {
		model = "speech-02-turbo"
	}
	return &MiniMaxTTSProvider{
		BaseURL: strings.TrimSpace(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Model:   model,
		Voice:   strings.TrimSpace(voice),
		Client:  &http.Client{Timeout: 12 * time.Second},
	}
}

func (m *MiniMaxTTSProvider) Name() string { return "minimax" }

func (m *MiniMaxTTSProvider) Endpoint() string {
	base := strings.TrimRight(strings.TrimSpace(m.BaseURL), "/")
	if base == "" {
		return "https://api.minimaxi.com/v1/t2a_v2"
	}
	low := strings.ToLower(base)
	if strings.HasSuffix(low, "/t2a_v2") {
		return base
	}
	if strings.HasSuffix(low, "/v1") {
		return base + "/t2a_v2"
	}
	return base + "/v1/t2a_v2"
}

func (m *MiniMaxTTSProvider) resolveVoice(lang string) string {
	if m.Voice != "" {
		return m.Voice
	}
	low := strings.ToLower(strings.TrimSpace(lang))
	if strings.HasPrefix(low, "zh") {
		return "female-shaonv"
	}
	return "English_expressive_narrator"
}

func (m *MiniMaxTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	text := truncateTTS(req.Text, 500)
	if text == "" {
		return nil, errors.New("empty speech input")
	}
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	payload, err := json.Marshal(map[string]any{
		"model":  m.Model,
		"text":   text,
		"stream": false,
		"voice_setting": map[string]any{
			"voice_id": m.resolveVoice(req.Lang),
			"speed":    normalizeSpeed(req.Speed),
			"vol":      1.0,
			"pitch":    0,
		},
		"audio_setting": map[string]any{
			"sample_rate": 32000,
			"bitrate":     128000,
			"format":      "mp3",
			"channel":     1,
		},
	})
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Endpoint(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+m.APIKey)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		BaseResp struct {
			StatusCode int    `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
		Data struct {
			Audio string `json:"audio"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("MiniMax TTS 响应解析失败 (%d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || parsed.BaseResp.StatusCode != 0 {
		return nil, fmt.Errorf("MiniMax TTS 错误 (%d): %s", parsed.BaseResp.StatusCode, parsed.BaseResp.StatusMsg)
	}
	raw, err := hex.DecodeString(strings.TrimSpace(parsed.Data.Audio))
	if err != nil || len(raw) < 256 {
		return nil, errors.New("MiniMax TTS 返回的音频数据无效")
	}
	return raw, nil
}

func doAudioPost(client *http.Client, req *http.Request) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TTS HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if len(data) < 256 {
		return nil, errors.New("TTS audio payload too small")
	}
	return data, nil
}
