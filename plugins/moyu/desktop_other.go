//go:build !windows

package main

import (
	"sync"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func defaultPluginTheme() pluginsdk.Theme {
	op := float32(0.82)
	return pluginsdk.Theme{
		Dark:         true,
		Background:   0x202020,
		Surface:      0x2B2B2B,
		SurfaceHover: 0x353535,
		Border:       0x404040,
		Text:         0xF3F3F3,
		TextMuted:    0xA6A6A6,
		Accent:       0x4CC2FF,
		AccentText:   0x101010,
		Danger:       0xFF6B6B,
		Inverse:      0xF3F3F3,
		InverseText:  0x181818,
		Radius:       10,
		Spacing:      6,
		Opacity:      &op,
		Backdrop:     "acrylic",
	}
}

type desktopStub struct {
	mu         sync.Mutex
	cfg        Config
	theme      pluginsdk.Theme
	lang       langCode
	dataDir    string
	content    DesktopContent
	bossHidden bool
	autoHidden bool
	hasViews   bool
	cb         DesktopCallbacks
}

func newDesktopController(cb DesktopCallbacks) DesktopController {
	return &desktopStub{
		cfg:   DefaultConfig(),
		theme: defaultPluginTheme(),
		lang:  defaultSystemLang(),
		cb:    cb,
	}
}

func (s *desktopStub) ApplyConfig(cfg Config) {
	s.mu.Lock()
	s.cfg = cfg.Normalize()
	s.mu.Unlock()
}

func (s *desktopStub) SetTheme(theme pluginsdk.Theme) {
	s.mu.Lock()
	s.theme = theme
	s.mu.Unlock()
}

func (s *desktopStub) SetLang(lang langCode) {
	s.mu.Lock()
	s.lang = lang
	s.mu.Unlock()
}

func (s *desktopStub) SetDataDir(dir string) {
	s.mu.Lock()
	s.dataDir = dir
	s.mu.Unlock()
}

func (s *desktopStub) SetContent(content DesktopContent) {
	s.mu.Lock()
	s.content = content
	s.mu.Unlock()
}

func (s *desktopStub) SetBossHidden(hidden bool) {
	s.mu.Lock()
	s.bossHidden = hidden
	s.mu.Unlock()
}

func (s *desktopStub) SetHasViews(v bool) {
	s.mu.Lock()
	s.hasViews = v
	s.mu.Unlock()
}

func (s *desktopStub) HasActivity() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.ShowFloat || s.cfg.ShowTaskbar || s.bossHidden || s.hasViews
}

func (s *desktopStub) IsBossHidden() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bossHidden
}

func (s *desktopStub) IsAutoHidden() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoHidden
}

func (s *desktopStub) Close() {}
