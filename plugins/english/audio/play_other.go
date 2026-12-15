//go:build !windows

package audio

import (
	"context"
	"errors"
)

// Player is a no-op fallback on non-Windows platforms.
type Player struct{}

func NewPlayer(string) *Player              { return &Player{} }
func (*Player) SetCacheDir(string)          {}
func (*Player) SetProviders(...TTSProvider) {}
func (*Player) Configure(TTSConfig)         {}
func (*Player) ActiveLabel() string         { return "不可用" }
func (*Player) PlayAsync(string, string) error {
	return errors.New("当前系统不支持 Windows 本地发音播放")
}
func (*Player) SpeakAsync(SpeakRequest) error {
	return errors.New("当前系统不支持 Windows 本地发音播放")
}
func (*Player) TestSpeak(context.Context, TTSConfig, SpeakRequest) error {
	return errors.New("当前系统不支持 Windows 本地发音播放")
}
