package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const pluginID = "official.english"

// Config holds the runtime settings loaded from the host's settings.get service.
type Config struct {
	TranslateProvider string
	APIKeyID          string
	APIKeySecret      string
	AzureRegion       string
	EnableFreeDict    bool
	DailyReviewLimit  int
}

func defaultConfig() Config {
	return Config{
		TranslateProvider: "auto",
		EnableFreeDict:    true,
		DailyReviewLimit:  15,
	}
}

func (c Config) normalized() Config {
	switch strings.ToLower(strings.TrimSpace(c.TranslateProvider)) {
	case "auto", "edge_free", "google_gtx", "baidu", "tencent", "azure", "off":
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
	return c
}

func loadConfigFromHost(ctx context.Context, host pluginsdk.Host) Config {
	cfg := defaultConfig()
	if host == nil || !host.Supports("settings.get", 1) {
		return cfg
	}

	var resp struct {
		Values struct {
			TranslateProvider *string  `json:"translateProvider"`
			APIKeyID          *string  `json:"apiKeyId"`
			APIKeySecret      *string  `json:"apiKeySecret"`
			AzureRegion       *string  `json:"azureRegion"`
			EnableFreeDict    *bool    `json:"enableFreeDict"`
			DailyReviewLimit  *float64 `json:"dailyReviewLimit"`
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
