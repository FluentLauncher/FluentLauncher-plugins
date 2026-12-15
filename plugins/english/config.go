package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/ai"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/audio"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const pluginID = "official.english"

// Config holds the runtime settings loaded from the host's settings.get / secrets.get services.
type Config struct {
	TranslateProvider     string
	APIKeyID              string
	APIKeySecret          string
	AzureRegion           string
	EnableFreeDict        bool
	DailyReviewLimit      int
	EnableScreenSelection bool
	SelectionAutoPopup    bool

	// Extensible TTS settings
	TTSProvider string
	TTSBaseURL  string
	TTSAPIKey   string
	TTSModel    string
	TTSVoice    string
	TTSSpeed    float64

	// Optional OpenAI-compatible AI LLM settings
	AIBaseURL string
	AIAPIKey  string
	AIModel   string
}

func defaultConfig() Config {
	return Config{
		TranslateProvider:     "auto",
		EnableFreeDict:        true,
		DailyReviewLimit:      15,
		EnableScreenSelection: true,
		SelectionAutoPopup:    false,
		TTSProvider:           "auto",
		TTSSpeed:              1.0,
	}
}

func (c Config) normalized() Config {
	switch strings.ToLower(strings.TrimSpace(c.TranslateProvider)) {
	case "auto", "edge_free", "google_gtx", "baidu", "tencent", "azure", "ai_llm", "off":
		c.TranslateProvider = strings.ToLower(strings.TrimSpace(c.TranslateProvider))
	default:
		c.TranslateProvider = "auto"
	}
	c.APIKeyID = strings.TrimSpace(c.APIKeyID)
	c.APIKeySecret = strings.TrimSpace(c.APIKeySecret)
	c.AzureRegion = strings.TrimSpace(c.AzureRegion)
	if c.DailyReviewLimit < 5 {
		c.DailyReviewLimit = 5
	}
	if c.DailyReviewLimit > 50 {
		c.DailyReviewLimit = 50
	}

	switch strings.ToLower(strings.TrimSpace(c.TTSProvider)) {
	case "auto", "dashscope", "openai_compat", "elevenlabs", "minimax", "azure_tts", "fish_audio", "system":
		c.TTSProvider = strings.ToLower(strings.TrimSpace(c.TTSProvider))
	default:
		c.TTSProvider = "auto"
	}
	c.TTSBaseURL = strings.TrimSpace(c.TTSBaseURL)
	c.TTSAPIKey = strings.TrimSpace(c.TTSAPIKey)
	c.TTSModel = strings.TrimSpace(c.TTSModel)
	c.TTSVoice = strings.TrimSpace(c.TTSVoice)
	if c.TTSSpeed <= 0 {
		c.TTSSpeed = 1.0
	}
	if c.TTSSpeed < 0.5 {
		c.TTSSpeed = 0.5
	}
	if c.TTSSpeed > 1.5 {
		c.TTSSpeed = 1.5
	}

	c.AIBaseURL = strings.TrimSpace(c.AIBaseURL)
	c.AIAPIKey = strings.TrimSpace(c.AIAPIKey)
	c.AIModel = strings.TrimSpace(c.AIModel)
	return c
}

func (c Config) TTSConfig() audio.TTSConfig {
	return audio.TTSConfig{
		Provider:    c.TTSProvider,
		BaseURL:     c.TTSBaseURL,
		APIKey:      c.TTSAPIKey,
		Model:       c.TTSModel,
		Voice:       c.TTSVoice,
		Speed:       c.TTSSpeed,
		AzureRegion: c.AzureRegion,
	}
}

func (c Config) AIConfig() ai.Config {
	return ai.Config{
		BaseURL: c.AIBaseURL,
		APIKey:  c.AIAPIKey,
		Model:   c.AIModel,
	}
}

func loadConfigFromHost(ctx context.Context, host pluginsdk.Host) Config {
	cfg := defaultConfig()
	if host == nil || !host.Supports("settings.get", 1) {
		return cfg
	}

	var resp struct {
		Values struct {
			TranslateProvider     *string  `json:"translateProvider"`
			APIKeyID              *string  `json:"apiKeyId"`
			APIKeySecret          *string  `json:"apiKeySecret"`
			AzureRegion           *string  `json:"azureRegion"`
			EnableFreeDict        *bool    `json:"enableFreeDict"`
			DailyReviewLimit      *float64 `json:"dailyReviewLimit"`
			EnableScreenSelection *bool    `json:"enableScreenSelection"`
			SelectionAutoPopup    *bool    `json:"selectionAutoPopup"`

			TTSProvider *string  `json:"ttsProvider"`
			TTSBaseURL  *string  `json:"ttsBaseURL"`
			TTSAPIKey   *string  `json:"ttsApiKey"`
			TTSModel    *string  `json:"ttsModel"`
			TTSVoice    *string  `json:"ttsVoice"`
			TTSSpeed    *float64 `json:"ttsSpeed"`

			AIBaseURL *string `json:"aiBaseURL"`
			AIAPIKey  *string `json:"aiApiKey"`
			AIModel   *string `json:"aiModel"`
		} `json:"values"`
	}
	if err := host.Call(ctx, "settings.get", nil, &resp); err != nil {
		return cfg
	}
	if resp.Values.TranslateProvider != nil {
		cfg.TranslateProvider = *resp.Values.TranslateProvider
	}
	if resp.Values.APIKeyID != nil {
		cfg.APIKeyID = *resp.Values.APIKeyID
	}
	if resp.Values.APIKeySecret != nil {
		cfg.APIKeySecret = *resp.Values.APIKeySecret
	}
	if resp.Values.AzureRegion != nil {
		cfg.AzureRegion = *resp.Values.AzureRegion
	}
	if resp.Values.EnableFreeDict != nil {
		cfg.EnableFreeDict = *resp.Values.EnableFreeDict
	}
	if resp.Values.DailyReviewLimit != nil {
		cfg.DailyReviewLimit = int(*resp.Values.DailyReviewLimit)
	}
	if resp.Values.EnableScreenSelection != nil {
		cfg.EnableScreenSelection = *resp.Values.EnableScreenSelection
	}
	if resp.Values.SelectionAutoPopup != nil {
		cfg.SelectionAutoPopup = *resp.Values.SelectionAutoPopup
	}
	if resp.Values.TTSProvider != nil {
		cfg.TTSProvider = *resp.Values.TTSProvider
	}
	if resp.Values.TTSBaseURL != nil {
		cfg.TTSBaseURL = *resp.Values.TTSBaseURL
	}
	if resp.Values.TTSAPIKey != nil {
		cfg.TTSAPIKey = *resp.Values.TTSAPIKey
	}
	if resp.Values.TTSModel != nil {
		cfg.TTSModel = *resp.Values.TTSModel
	}
	if resp.Values.TTSVoice != nil {
		cfg.TTSVoice = *resp.Values.TTSVoice
	}
	if resp.Values.TTSSpeed != nil {
		cfg.TTSSpeed = *resp.Values.TTSSpeed
	}
	if resp.Values.AIBaseURL != nil {
		cfg.AIBaseURL = *resp.Values.AIBaseURL
	}
	if resp.Values.AIAPIKey != nil {
		cfg.AIAPIKey = *resp.Values.AIAPIKey
	}
	if resp.Values.AIModel != nil {
		cfg.AIModel = *resp.Values.AIModel
	}
	// Prefer DPAPI-encrypted secrets when available on newer hosts, while
	// transparently preserving legacy plaintext values from config.json.
	if host.Supports("secrets.get", 1) {
		if v, ok, err := pluginsdk.GetSecret(ctx, host, "apiKeySecret"); err == nil && ok && v != "" {
			cfg.APIKeySecret = v
		}
		if v, ok, err := pluginsdk.GetSecret(ctx, host, "ttsApiKey"); err == nil && ok && v != "" {
			cfg.TTSAPIKey = v
		}
		if v, ok, err := pluginsdk.GetSecret(ctx, host, "aiApiKey"); err == nil && ok && v != "" {
			cfg.AIAPIKey = v
		}
	}
	return cfg.normalized()
}

func fallbackDataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		base = dir
	}
	return filepath.Join(base, "FluentLauncher", "plugin-data", pluginID)
}

func fallbackCacheDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		base = dir
	}
	return filepath.Join(base, "FluentLauncher", "cache", "plugins", pluginID)
}
