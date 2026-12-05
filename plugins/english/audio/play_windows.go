//go:build windows

package audio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	winmm            = windows.NewLazySystemDLL("winmm.dll")
	procMciSendStrW  = winmm.NewProc("mciSendStringW")
)

// Player manages non-blocking pronunciation playback (cached MP3 first, Windows SAPI TTS fallback).
type Player struct {
	mu       sync.Mutex
	cacheDir string
	cancel   context.CancelFunc
	client   *http.Client
}

// NewPlayer creates a Windows audio Player storing cached MP3s under cacheDir/audio.
func NewPlayer(cacheDir string) *Player {
	return &Player{
		cacheDir: strings.TrimSpace(cacheDir),
		client:   &http.Client{Timeout: 8 * time.Second},
	}
}

// SetCacheDir updates the audio cache directory.
func (p *Player) SetCacheDir(cacheDir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cacheDir = strings.TrimSpace(cacheDir)
}

// PlayAsync starts playing audioURL (downloaded & cached as MP3) or falls back to Windows TTS for text.
// Any ongoing playback is canceled before starting the new one so audio does not overlap.
func (p *Player) PlayAsync(text, audioURL string) error {
	text = strings.TrimSpace(text)
	audioURL = strings.TrimSpace(audioURL)
	if text == "" && audioURL == "" {
		return errors.New("没有可朗读的内容")
	}

	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	p.cancel = cancel
	cacheDir := p.cacheDir
	p.mu.Unlock()

	go func() {
		defer cancel()
		if audioURL != "" {
			if path, err := p.ensureCachedAudio(ctx, cacheDir, audioURL); err == nil {
				if err := playMP3WithMCI(ctx, path); err == nil {
					return
				}
			}
		}
		if text != "" && ctx.Err() == nil {
			_ = speakWithWindowsTTS(ctx, text)
		}
	}()
	return nil
}

func (p *Player) ensureCachedAudio(ctx context.Context, cacheDir, audioURL string) (string, error) {
	if !strings.HasPrefix(audioURL, "http://") && !strings.HasPrefix(audioURL, "https://") {
		return "", errors.New("不支持的音频 URL")
	}
	if cacheDir == "" {
		cacheDir = os.TempDir()
	}
	audioDir := filepath.Join(cacheDir, "audio")
	if err := os.MkdirAll(audioDir, 0755); err != nil {
		return "", err
	}

	sum := sha256.Sum256([]byte(audioURL))
	target := filepath.Join(audioDir, hex.EncodeToString(sum[:12])+".mp3")
	if info, err := os.Stat(target); err == nil && info.Size() > 128 {
		return target, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, audioURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "FluentLauncher-EnglishPlugin/1.0")

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("音频下载失败 (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if len(data) < 128 {
		return "", errors.New("音频文件过小")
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

func speakWithWindowsTTS(ctx context.Context, text string) error {
	// Sanitize text for single-quoted PowerShell literal to avoid any injection.
	safe := strings.ReplaceAll(text, "\r", " ")
	safe = strings.ReplaceAll(safe, "\n", " ")
	if runes := []rune(safe); len(runes) > 400 {
		safe = string(runes[:400])
	}
	safe = strings.ReplaceAll(safe, "'", "''")

	script := fmt.Sprintf(
		"Add-Type -AssemblyName System.Speech; "+
			"$s = New-Object System.Speech.Synthesis.SpeechSynthesizer; "+
			"$s.Rate = 0; $s.Speak('%s'); $s.Dispose()",
		safe,
	)

	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}
