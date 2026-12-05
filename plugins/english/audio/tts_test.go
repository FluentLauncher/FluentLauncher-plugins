package audio

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTTSProviderURLBuildersAndCaching(t *testing.T) {
	yd := NewYoudaoVoiceProvider()
	usURL, ok := yd.BuildURL(SpeakRequest{Text: "implement", Lang: "en", Accent: "us"})
	if !ok || !strings.Contains(usURL, "type=2") {
		t.Fatalf("unexpected US URL: %q (ok=%v)", usURL, ok)
	}
	ukURL, ok := yd.BuildURL(SpeakRequest{Text: "implement", Lang: "en", Accent: "uk"})
	if !ok || !strings.Contains(ukURL, "type=1") {
		t.Fatalf("unexpected UK URL: %q (ok=%v)", ukURL, ok)
	}
	jaURL, ok := yd.BuildURL(SpeakRequest{Text: "こんにちは", Lang: "ja"})
	if !ok || !strings.Contains(jaURL, "le=jap") {
		t.Fatalf("unexpected JA URL: %q (ok=%v)", jaURL, ok)
	}
	if _, ok := yd.BuildURL(SpeakRequest{Text: "Привет", Lang: "ru"}); ok {
		t.Fatal("expected youdao voice to reject unsupported ru so Google TTS handles it")
	}

	gt := NewGoogleTTSProvider()
	ruURL, ok := gt.BuildURL(SpeakRequest{Text: "Привет", Lang: "ru"})
	if !ok || !strings.Contains(ruURL, "tl=ru") {
		t.Fatalf("unexpected Google RU URL: %q", ruURL)
	}

	// Verify MP3 synthesis fallback chain and disk caching.
	fakeMP3 := bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x00}, 128)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(fakeMP3)
	}))
	defer srv.Close()

	mockGoogle := &GoogleTTSProvider{BaseURL: srv.URL, Client: srv.Client()}
	dir := t.TempDir()
	path, err := resolveOrSynthesizeMP3(context.Background(), dir, SpeakRequest{
		Text: "Привет",
		Lang: "ru",
	}, []TTSProvider{yd, mockGoogle})
	if err != nil {
		t.Fatalf("resolveOrSynthesizeMP3 failed: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, fakeMP3) {
		t.Fatalf("cached MP3 mismatch: err=%v len=%d", err, len(saved))
	}
}

func TestThirdPartyAndAITTSProviders(t *testing.T) {
	fakeMP3 := bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x00}, 128)

	// 1. OpenAI-compatible TTS (/v1/audio/speech)
	oaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" || r.Header.Get("Authorization") != "Bearer sk-test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(fakeMP3)
	}))
	defer oaSrv.Close()

	oa := NewOpenAICompatTTSProvider(oaSrv.URL, "sk-test", "tts-1", "nova")
	oa.Client = oaSrv.Client()
	data, err := oa.SynthesizeMP3(context.Background(), SpeakRequest{Text: "Hello", Lang: "en", Speed: 0.8})
	if err != nil || len(data) != len(fakeMP3) {
		t.Fatalf("OpenAICompatTTS failed: len=%d err=%v", len(data), err)
	}

	// 2. Azure Neural TTS SSML construction and POST
	azSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Ocp-Apim-Subscription-Key") != "az-key" || r.Header.Get("Content-Type") != "application/ssml+xml" {
			http.Error(w, "bad headers", http.StatusBadRequest)
			return
		}
		_, _ = w.Write(fakeMP3)
	}))
	defer azSrv.Close()

	az := NewAzureNeuralTTSProvider("az-key", "eastasia", azSrv.URL, "")
	az.Client = azSrv.Client()
	ssml, err := az.BuildSSML(SpeakRequest{Text: "A & B", Lang: "ja", Speed: 0.8})
	if err != nil || !strings.Contains(ssml, "ja-JP-NanamiNeural") || !strings.Contains(ssml, "A &amp; B") || !strings.Contains(ssml, "-20%") {
		t.Fatalf("unexpected SSML: %q err=%v", ssml, err)
	}
	if data, err := az.SynthesizeMP3(context.Background(), SpeakRequest{Text: "こんにちは", Lang: "ja"}); err != nil || len(data) != len(fakeMP3) {
		t.Fatalf("AzureNeuralTTS failed: len=%d err=%v", len(data), err)
	}

	// 3. FishAudio TTS
	fishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tts" || r.Header.Get("Authorization") != "Bearer fish-key" {
			http.Error(w, "bad fish auth", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(fakeMP3)
	}))
	defer fishSrv.Close()

	fish := NewFishAudioTTSProvider(fishSrv.URL, "fish-key", "ref-123")
	fish.Client = fishSrv.Client()
	if data, err := fish.SynthesizeMP3(context.Background(), SpeakRequest{Text: "Hello", Lang: "en"}); err != nil || len(data) != len(fakeMP3) {
		t.Fatalf("FishAudioTTS failed: len=%d err=%v", len(data), err)
	}

	// 4. Missing key gracefully falls back to free chain.
	providers, useOnline, label := BuildTTSProviders(TTSConfig{Provider: "openai_compat"})
	if !useOnline || len(providers) < 2 || !strings.Contains(label, "自动回退") {
		t.Fatalf("expected graceful fallback chain, got len=%d useOnline=%v label=%q", len(providers), useOnline, label)
	}

	// 5. System offline mode skips online providers.
	providers, useOnline, _ = BuildTTSProviders(TTSConfig{Provider: "system"})
	if useOnline || len(providers) != 0 {
		t.Fatalf("expected offline system mode, got len=%d useOnline=%v", len(providers), useOnline)
	}
}
