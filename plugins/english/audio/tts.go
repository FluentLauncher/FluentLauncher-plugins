package audio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SpeakRequest describes a pronunciation or multi-language TTS playback request.
type SpeakRequest struct {
	Text        string  // Word or sentence to pronounce
	Lang        string  // Canonical language code: en, zh-Hans, zh-Hant, ja, ko, fr, de, es, ru
	Accent      string  // Optional accent for English: "us" or "uk"
	Speed       float64 // Playback speed multiplier: 0.5 ~ 1.5 (default 1.0)
	AudioURL    string  // Optional pre-fetched MP3 URL (e.g. Free Dictionary)
	ProviderKey string  // Optional cache namespace distinguishing custom TTS provider/voice
}

// TTSProvider synthesizes speech audio as MP3 bytes.
// This interface is designed so v1.3 can plug in third-party / AI TTS engines
// (such as OpenAI TTS, Azure Neural TTS, FishAudio, ElevenLabs, etc.) cleanly.
type TTSProvider interface {
	Name() string
	SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error)
}

// YoudaoVoiceProvider fetches clear MP3 pronunciations from dict.youdao.com (China-accessible).
// Supports English US/UK accents and Japanese/Korean/French.
type YoudaoVoiceProvider struct {
	BaseURL string
	Client  *http.Client
}

func NewYoudaoVoiceProvider() *YoudaoVoiceProvider {
	return &YoudaoVoiceProvider{
		BaseURL: "https://dict.youdao.com/dictvoice",
		Client:  &http.Client{Timeout: 6 * time.Second},
	}
}

func (y *YoudaoVoiceProvider) Name() string { return "youdao_voice" }

func (y *YoudaoVoiceProvider) BuildURL(req SpeakRequest) (string, bool) {
	text := truncateTTS(req.Text, 240)
	if text == "" {
		return "", false
	}
	base := y.BaseURL
	if base == "" {
		base = "https://dict.youdao.com/dictvoice"
	}
	q := url.Values{}
	q.Set("audio", text)
	switch strings.ToLower(strings.TrimSpace(req.Lang)) {
	case "", "en", "en-us", "en-gb":
		if strings.EqualFold(req.Accent, "uk") {
			q.Set("type", "1")
		} else {
			q.Set("type", "2")
		}
	case "ja", "jp":
		q.Set("le", "jap")
	case "ko", "kr":
		q.Set("le", "ko")
	case "fr":
		q.Set("le", "fr")
	default:
		return "", false
	}
	return base + "?" + q.Encode(), true
}

func (y *YoudaoVoiceProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	endpoint, ok := y.BuildURL(req)
	if !ok {
		return nil, errors.New("youdao voice does not support this language")
	}
	return fetchMP3(ctx, y.Client, endpoint)
}

// GoogleTTSProvider fetches free multi-language MP3 audio covering all 9 supported languages.
type GoogleTTSProvider struct {
	BaseURL string
	Client  *http.Client
}

func NewGoogleTTSProvider() *GoogleTTSProvider {
	return &GoogleTTSProvider{
		BaseURL: "https://translate.googleapis.com/translate_tts",
		Client:  &http.Client{Timeout: 6 * time.Second},
	}
}

func (g *GoogleTTSProvider) Name() string { return "google_tts" }

func (g *GoogleTTSProvider) BuildURL(req SpeakRequest) (string, bool) {
	text := truncateTTS(req.Text, 180)
	if text == "" {
		return "", false
	}
	base := g.BaseURL
	if base == "" {
		base = "https://translate.googleapis.com/translate_tts"
	}
	tl := googleTTSLang(req.Lang, req.Accent)
	q := url.Values{}
	q.Set("ie", "UTF-8")
	q.Set("client", "tw-ob")
	q.Set("tl", tl)
	q.Set("q", text)
	return base + "?" + q.Encode(), true
}

func (g *GoogleTTSProvider) SynthesizeMP3(ctx context.Context, req SpeakRequest) ([]byte, error) {
	endpoint, ok := g.BuildURL(req)
	if !ok {
		return nil, errors.New("empty text for google tts")
	}
	return fetchMP3(ctx, g.Client, endpoint)
}

func googleTTSLang(lang, accent string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh-hans":
		return "zh-CN"
	case "zh-tw", "zh-hant":
		return "zh-TW"
	case "ja":
		return "ja"
	case "ko":
		return "ko"
	case "fr":
		return "fr"
	case "de":
		return "de"
	case "es":
		return "es"
	case "ru":
		return "ru"
	default:
		if strings.EqualFold(accent, "uk") {
			return "en-GB"
		}
		return "en-US"
	}
}

func windowsCulturePrefix(lang, accent string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh-hans":
		return "zh-CN"
	case "zh-tw", "zh-hant":
		return "zh-TW"
	case "ja":
		return "ja"
	case "ko":
		return "ko"
	case "fr":
		return "fr"
	case "de":
		return "de"
	case "es":
		return "es"
	case "ru":
		return "ru"
	default:
		if strings.EqualFold(accent, "uk") {
			return "en-GB"
		}
		return "en"
	}
}

func fetchMP3(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 6 * time.Second}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("audio HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if len(data) < 256 {
		return nil, errors.New("audio payload too small")
	}
	return data, nil
}

func truncateTTS(s string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(cleaned)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return cleaned
}

func cacheKeyForSpeak(req SpeakRequest) string {
	speedStr := fmt.Sprintf("%.2f", normalizeSpeed(req.Speed))
	raw := strings.Join([]string{
		strings.ToLower(strings.TrimSpace(req.ProviderKey)),
		strings.ToLower(strings.TrimSpace(req.Lang)),
		strings.ToLower(strings.TrimSpace(req.Accent)),
		speedStr,
		strings.TrimSpace(req.AudioURL),
		truncateTTS(req.Text, 240),
	}, "\x00")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func normalizeSpeed(s float64) float64 {
	if s <= 0 {
		return 1.0
	}
	if s < 0.5 {
		return 0.5
	}
	if s > 1.5 {
		return 1.5
	}
	return s
}
