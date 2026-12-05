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
