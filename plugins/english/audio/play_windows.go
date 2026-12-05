//go:build windows

package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm           = windows.NewLazySystemDLL("winmm.dll")
	procMciSendStrW = winmm.NewProc("mciSendStringW")
)

// Player manages non-blocking pronunciation playback:
// 1. Pre-resolved AudioURL (cached as MP3)
// 2. Pluggable online TTSProviders (Youdao US/UK/CJK -> Google multi-language -> future AI TTS)
// 3. Language-matched Windows System.Speech offline fallback
type Player struct {
	mu           sync.Mutex
	cacheDir     string
	cancel       context.CancelFunc
	providers    []TTSProvider
	useOnline    bool
	providerKey  string
	defaultSpeed float64
	activeLabel  string
}

// NewPlayer creates a Windows audio Player storing cached MP3s under cacheDir/audio.
func NewPlayer(cacheDir string) *Player {
	p := &Player{
		cacheDir: strings.TrimSpace(cacheDir),
	}
	p.Configure(TTSConfig{Provider: "auto", Speed: 1.0})
	return p
}

// Configure updates the active TTS provider chain, cache namespace, and default speed.
func (p *Player) Configure(cfg TTSConfig) {
	providers, useOnline, label := BuildTTSProviders(cfg)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.providers = providers
	p.useOnline = useOnline
	p.providerKey = cfg.CacheNamespace()
	p.defaultSpeed = normalizeSpeed(cfg.Speed)
	p.activeLabel = label
}

// ActiveLabel describes the currently configured speech source for UI feedback.
func (p *Player) ActiveLabel() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.activeLabel
}

// SetProviders replaces the pluggable TTSProvider chain (used by v1.3 AI TTS integration and tests).
func (p *Player) SetProviders(providers ...TTSProvider) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.providers = append([]TTSProvider(nil), providers...)
}

// SetCacheDir updates the audio cache directory.
func (p *Player) SetCacheDir(cacheDir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cacheDir = strings.TrimSpace(cacheDir)
}

// PlayAsync is a convenience wrapper around SpeakAsync for English words/sentences.
func (p *Player) PlayAsync(text, audioURL string) error {
	return p.SpeakAsync(SpeakRequest{
		Text:     text,
		Lang:     "en",
		AudioURL: audioURL,
	})
}

// SpeakAsync plays pronunciation asynchronously, canceling any in-flight playback first.
func (p *Player) SpeakAsync(req SpeakRequest) error {
	req.Text = strings.TrimSpace(req.Text)
	req.AudioURL = strings.TrimSpace(req.AudioURL)
	if req.Text == "" && req.AudioURL == "" {
		return errors.New("没有可朗读的内容")
	}

	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	p.cancel = cancel
	cacheDir := p.cacheDir
	providers := append([]TTSProvider(nil), p.providers...)
	useOnline := p.useOnline
	if req.ProviderKey == "" {
		req.ProviderKey = p.providerKey
	}
	if req.Speed <= 0 {
		req.Speed = p.defaultSpeed
	}
	p.mu.Unlock()

	go func() {
		defer cancel()
		if useOnline {
			if path, err := resolveOrSynthesizeMP3(ctx, cacheDir, req, providers); err == nil && path != "" {
				if err := playMP3WithMCI(ctx, path); err == nil {
					return
				}
			}
		}
		if req.Text != "" && ctx.Err() == nil {
			_ = speakWithWindowsTTS(ctx, req.Text, windowsCulturePrefix(req.Lang, req.Accent), req.Speed)
		}
	}()
	return nil
}

func resolveOrSynthesizeMP3(ctx context.Context, cacheDir string, req SpeakRequest, providers []TTSProvider) (string, error) {
	if cacheDir == "" {
		cacheDir = os.TempDir()
	}
	audioDir := filepath.Join(cacheDir, "audio")
	if err := os.MkdirAll(audioDir, 0755); err != nil {
		return "", err
	}

	target := filepath.Join(audioDir, cacheKeyForSpeak(req)+".mp3")
	if info, err := os.Stat(target); err == nil && info.Size() > 256 {
		return target, nil
	}

	var data []byte
	var err error
	if strings.HasPrefix(req.AudioURL, "http://") || strings.HasPrefix(req.AudioURL, "https://") {
		data, err = fetchMP3(ctx, nil, req.AudioURL)
	}
	if len(data) == 0 && req.Text != "" {
		for _, prov := range providers {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			d, perr := prov.SynthesizeMP3(ctx, req)
			if perr == nil && len(d) >= 256 {
				data = d
				err = nil
				break
			}
			err = perr
		}
	}
	if len(data) < 256 {
		if err == nil {
			err = errors.New("未获取到有效音频")
		}
		return "", err
	}

	tmp, err := os.CreateTemp(audioDir, "mp3-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return target, nil
}

var mciMu sync.Mutex

func playMP3WithMCI(ctx context.Context, path string) error {
	mciMu.Lock()
	defer mciMu.Unlock()

	alias := "fl_english_audio"
	_ = mciCommand("close " + alias)

	openCmd := fmt.Sprintf(`open "%s" type mpegvideo alias %s`, path, alias)
	if err := mciCommand(openCmd); err != nil {
		return err
	}
	defer mciCommand("close " + alias)

	if err := mciCommand("play " + alias); err != nil {
		return err
	}

	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = mciCommand("stop " + alias)
			return ctx.Err()
		case <-ticker.C:
			status, err := mciQuery("status " + alias + " mode")
			if err != nil || strings.EqualFold(status, "stopped") || status == "" {
				return nil
			}
		}
	}
}

func mciCommand(cmd string) error {
	_, err := mciQuery(cmd)
	return err
}

func mciQuery(cmd string) (string, error) {
	ptr, err := windows.UTF16PtrFromString(cmd)
	if err != nil {
		return "", err
	}
	var buf [256]uint16
	r1, _, _ := procMciSendStrW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
	)
	if r1 != 0 {
		return "", fmt.Errorf("mciSendStringW error code %d", r1)
	}
	return strings.TrimSpace(windows.UTF16ToString(buf[:])), nil
}

func speakWithWindowsTTS(ctx context.Context, text, culturePrefix string, speed float64) error {
	safe := strings.ReplaceAll(text, "\r", " ")
	safe = strings.ReplaceAll(safe, "\n", " ")
	if runes := []rune(safe); len(runes) > 400 {
		safe = string(runes[:400])
	}
	safe = strings.ReplaceAll(safe, "'", "''")
	safeCulture := strings.ReplaceAll(culturePrefix, "'", "")
	// System.Speech Rate is -10..10 (0 is 1.0x).
	rate := int((normalizeSpeed(speed) - 1.0) * 6)
	if rate < -4 {
		rate = -4
	}
	if rate > 4 {
		rate = 4
	}

	script := fmt.Sprintf(
		"Add-Type -AssemblyName System.Speech; "+
			"$s = New-Object System.Speech.Synthesis.SpeechSynthesizer; "+
			"$v = $s.GetInstalledVoices() | Where-Object { $_.Enabled -and $_.VoiceInfo.Culture.Name -like '%s*' } | Select-Object -First 1; "+
			"if ($v) { $s.SelectVoice($v.VoiceInfo.Name) }; "+
			"$s.Rate = %d; $s.Speak('%s'); $s.Dispose()",
		safeCulture, rate, safe,
	)

	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}
