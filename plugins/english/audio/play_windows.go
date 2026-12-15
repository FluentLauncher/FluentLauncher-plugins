//go:build windows

package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	procCoInitEx     = ole32.NewProc("CoInitializeEx")
	procCoUninit     = ole32.NewProc("CoUninitialize")
	procCoCreateInst = ole32.NewProc("CoCreateInstance")

	clsidSpVoice = windows.GUID{Data1: 0x96749377, Data2: 0x3391, Data3: 0x11D2, Data4: [8]byte{0x9E, 0xE3, 0x00, 0xC0, 0x4F, 0x79, 0x73, 0x96}}
	iidSpVoice   = windows.GUID{Data1: 0x6C44DF74, Data2: 0x72B9, Data3: 0x4992, Data4: [8]byte{0xA1, 0xEC, 0xEF, 0x99, 0x6E, 0x04, 0x22, 0xD4}}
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

// TestSpeak validates the configured custom TTS provider (without falling back
// to free endpoints) and plays the synthesized sample when successful.
func (p *Player) TestSpeak(ctx context.Context, cfg TTSConfig, req SpeakRequest) error {
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		return errors.New("没有可朗读的内容")
	}
	p.Configure(cfg)
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" || provider == "auto" || provider == "system" {
		return p.SpeakAsync(req)
	}
	primary, err := BuildPrimaryTTSProvider(cfg)
	if err != nil {
		return err
	}
	if primary == nil {
		return p.SpeakAsync(req)
	}
	data, err := primary.SynthesizeMP3(ctx, req)
	if err != nil {
		return err
	}
	p.mu.Lock()
	cacheDir := p.cacheDir
	p.mu.Unlock()
	path, err := writeAudioCache(cacheDir, req, data)
	if err != nil {
		return err
	}
	go func() {
		playCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = playMP3WithMCI(playCtx, path)
	}()
	return nil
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

func audioExtension(data []byte) string {
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return ".wav"
	}
	return ".mp3"
}

func writeAudioCache(cacheDir string, req SpeakRequest, data []byte) (string, error) {
	if cacheDir == "" {
		cacheDir = os.TempDir()
	}
	audioDir := filepath.Join(cacheDir, "audio")
	if err := os.MkdirAll(audioDir, 0755); err != nil {
		return "", err
	}
	ext := audioExtension(data)
	target := filepath.Join(audioDir, cacheKeyForSpeak(req)+ext)
	tmp, err := os.CreateTemp(audioDir, "audio-*.tmp")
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
	_ = os.Remove(target)
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return target, nil
}

func resolveOrSynthesizeMP3(ctx context.Context, cacheDir string, req SpeakRequest, providers []TTSProvider) (string, error) {
	if cacheDir == "" {
		cacheDir = os.TempDir()
	}
	audioDir := filepath.Join(cacheDir, "audio")
	if err := os.MkdirAll(audioDir, 0755); err != nil {
		return "", err
	}

	baseKey := cacheKeyForSpeak(req)
	for _, ext := range []string{".mp3", ".wav"} {
		candidate := filepath.Join(audioDir, baseKey+ext)
		if info, err := os.Stat(candidate); err == nil && info.Size() > 256 {
			return candidate, nil
		}
	}

	var data []byte
	var err error
	if strings.HasPrefix(req.AudioURL, "http://") || strings.HasPrefix(req.AudioURL, "https://") {
		// Bound external AudioURL (e.g. overseas FreeDict CDN) so slow endpoints quickly fall back to fast TTS providers.
		urlCtx, urlCancel := context.WithTimeout(ctx, 1800*time.Millisecond)
		data, err = fetchMP3(urlCtx, nil, req.AudioURL)
		urlCancel()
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
	return writeAudioCache(cacheDir, req, data)
}

var mciMu sync.Mutex

func playMP3WithMCI(ctx context.Context, path string) error {
	mciMu.Lock()
	defer mciMu.Unlock()

	alias := "fl_english_audio"
	_ = mciCommand("close " + alias)

	mciType := "mpegvideo"
	if strings.EqualFold(filepath.Ext(path), ".wav") {
		mciType = "waveaudio"
	}
	openCmd := fmt.Sprintf(`open "%s" type %s alias %s`, path, mciType, alias)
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
	if err := speakWithSAPI(ctx, text, culturePrefix, speed); err == nil {
		return nil
	}
	return speakWithPowerShellTTS(ctx, text, culturePrefix, speed)
}

func speakWithSAPI(ctx context.Context, text, culturePrefix string, speed float64) error {
	safe := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(text))
	if safe == "" {
		return nil
	}
	if runes := []rune(safe); len(runes) > 400 {
		safe = string(runes[:400])
	}
	rate := int((normalizeSpeed(speed) - 1.0) * 6)
	if rate < -4 {
		rate = -4
	}
	if rate > 4 {
		rate = 4
	}

	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hrInit, _, _ := procCoInitEx.Call(0, 2) // COINIT_APARTMENTTHREADED
		if int32(hrInit) >= 0 {
			defer procCoUninit.Call()
		}

		var voice unsafe.Pointer
		hr, _, _ := procCoCreateInst.Call(
			uintptr(unsafe.Pointer(&clsidSpVoice)),
			0,
			23, // CLSCTX_ALL
			uintptr(unsafe.Pointer(&iidSpVoice)),
			uintptr(unsafe.Pointer(&voice)),
		)
		if int32(hr) < 0 || voice == nil {
			errCh <- fmt.Errorf("CoCreateInstance ISpVoice failed: 0x%x", uint32(hr))
			return
		}
		vtable := *(*[40]uintptr)(*(*unsafe.Pointer)(voice))
		defer syscall.SyscallN(vtable[2], uintptr(voice)) // IUnknown::Release

		// ISpVoice::SetRate (vtable slot 28)
		_, _, _ = syscall.SyscallN(vtable[28], uintptr(voice), uintptr(int32(rate)))

		// Wrap with SAPI XML lang tag when a culture prefix is specified.
		payload := safe
		flags := uintptr(1 | 16) // SPF_ASYNC | SPF_IS_NOT_XML
		if langID := sapiLangID(culturePrefix); langID != "" {
			escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(safe)
			payload = fmt.Sprintf(`<lang langid="%s">%s</lang>`, langID, escaped)
			flags = uintptr(1 | 8) // SPF_ASYNC | SPF_IS_XML
		}
		textPtr, err := windows.UTF16PtrFromString(payload)
		if err != nil {
			errCh <- err
			return
		}
		// ISpVoice::Speak (vtable slot 20)
		hrSpeak, _, _ := syscall.SyscallN(vtable[20], uintptr(voice), uintptr(unsafe.Pointer(textPtr)), flags, 0)
		if int32(hrSpeak) < 0 {
			errCh <- fmt.Errorf("ISpVoice::Speak failed: 0x%x", uint32(hrSpeak))
			return
		}
		// Poll WaitUntilDone (vtable slot 32) in 80ms slices so cancellation stops audio immediately.
		for {
			if ctx.Err() != nil {
				// SPF_ASYNC | SPF_PURGEBEFORESPEAK stops playback immediately.
				_, _, _ = syscall.SyscallN(vtable[20], uintptr(voice), 0, 1|2, 0)
				errCh <- ctx.Err()
				return
			}
			hrWait, _, _ := syscall.SyscallN(vtable[32], uintptr(voice), 80)
			if hrWait == 0 { // S_OK: playback finished
				errCh <- nil
				return
			}
		}
	}()

	return <-errCh
}

func sapiLangID(culturePrefix string) string {
	low := strings.ToLower(strings.TrimSpace(culturePrefix))
	switch {
	case strings.HasPrefix(low, "zh"):
		return "804"
	case strings.HasPrefix(low, "en-gb"):
		return "809"
	case strings.HasPrefix(low, "en"):
		return "409"
	case strings.HasPrefix(low, "ja"):
		return "411"
	case strings.HasPrefix(low, "ko"):
		return "412"
	case strings.HasPrefix(low, "fr"):
		return "40c"
	case strings.HasPrefix(low, "de"):
		return "407"
	case strings.HasPrefix(low, "es"):
		return "40a"
	default:
		return ""
	}
}

func speakWithPowerShellTTS(ctx context.Context, text, culturePrefix string, speed float64) error {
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
