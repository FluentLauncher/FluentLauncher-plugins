package audio

import (
	"bytes"
	"context"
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
	Provider    string  // auto, openai_compat, azure_tts, fish_audio, system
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
