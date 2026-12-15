//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

type handler struct{ desktop *desktop }

type menuEntry struct{ id, title, subtitle string }

var entries = []menuEntry{
	{"region", "区域截图", "拖选并调整 · Enter 复制 / Ctrl+S 保存 / P 贴图 / Esc 取消"},
	{"region-pin", "区域截图并原地贴图", "确认后原位覆盖 · 默认阴影 · 点击后方向键微调"},
	{"delay-3", "延时 3 秒截图", "倒计时结束后冻结画面再拖选 · 用来截右键菜单、悬停提示 · 再次执行或点击倒计时取消"},
	{"delay-5", "延时 5 秒截图", "倒计时结束后冻结画面再拖选 · 用来截右键菜单、悬停提示 · 再次执行或点击倒计时取消"},
	{"ocr", "区域文字识别", "拖选后 Enter 识别文字并复制 · 使用 Windows 自带的识别，不联网"},
	{"pin-clipboard", "贴出剪贴板图片", "把剪贴板里的图片作为贴图显示在鼠标所在的显示器中央"},
	{"screen", "当前显示器截图", "复制鼠标所在显示器的画面，默认包含已有贴图"},
	{"all", "所有显示器截图", "复制整个虚拟桌面，默认包含已有贴图"},
	{"quick-save", "所有显示器截图并快速保存", "保存到系统图片文件夹下的 FluentLauncher"},
	{"folder", "打开截图保存目录", "打开系统图片文件夹下的 FluentLauncher"},
	{"record", "区域录制", "拖选后录制实时画面 · MP4 可带声音，或 GIF · 保存到系统视频文件夹下的 FluentLauncher"},
	{"record-screen", "当前显示器录制", "录制鼠标所在显示器 · 工具栏不会出现在画面中"},
	{"record-stop", "停止录制", "保存正在进行的录制；尚未开始时取消"},
	{"record-folder", "打开录制保存目录", "打开系统视频文件夹下的 FluentLauncher"},
	{"show", "显示全部贴图", "恢复之前隐藏的图片"},
	{"hide", "隐藏全部贴图", "仅隐藏，图片继续保留在内存"},
	{"close", "关闭全部贴图", "释放所有贴图，不保留历史"},
	{"settings", "截图与贴图设置", "截图、贴图阴影、窗口吸附、录屏参数与标注默认样式；配置自动保存"},
}

func (h handler) Query(ctx context.Context, q pluginsdk.Query) ([]pluginsdk.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lang := langZhHans
	if h.desktop != nil {
		lang = h.desktop.currentSettingsLang()
	}
	cp := getShotUICopy(lang)
	filter := strings.ToLower(strings.TrimSpace(q.Text))
	var result []pluginsdk.Result
	for _, entry := range entries {
		title, subtitle := entry.title, entry.subtitle
		if loc, ok := cp.Entries[entry.id]; ok {
			title, subtitle = loc[0], loc[1]
		}
		haystack := strings.ToLower(title + " " + entry.title + " " + entry.id + " " + subtitle)
		if filter != "" && !strings.Contains(haystack, filter) {
			continue
		}
		result = append(result, pluginsdk.Result{ID: entry.id, Title: title, Subtitle: subtitle,
			Actions: []pluginsdk.Action{{ID: entry.id, Title: title, Kind: pluginsdk.KindInvoke}}})
	}
	if q.MaxResults > 0 && len(result) > q.MaxResults {
		result = result[:q.MaxResults]
	}
	return result, nil
}

func (h handler) Execute(ctx context.Context, req pluginsdk.ExecuteRequest) error {
	if req.ResultID != req.ActionID {
		return errors.New("截图动作与结果不匹配")
	}
	return h.execute(ctx, req.ActionID, true)
}

func (h handler) ExecuteCommand(ctx context.Context, req pluginsdk.ExecuteCommandRequest) error {
	return h.execute(ctx, req.CommandID, false)
}

func (h handler) HasActivity(context.Context) (bool, error) {
	return h.desktop.active.Load() != 0 || h.desktop.capturing.Load(), nil
}

func (h handler) execute(ctx context.Context, id string, waitSurface bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Keep old user bindings compatible; new captures enter scrolling from the toolbar.
	valid := id == "scroll-auto" || id == "scroll-manual"
	for _, entry := range entries {
		if entry.id == id {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("未知截图命令：%s", id)
	}
	if id == "region" || id == "region-pin" || id == "screen" || id == "all" || id == "quick-save" || id == "record" || id == "ocr" || id == "record-screen" || id == "scroll-auto" || id == "scroll-manual" {
		if !h.desktop.capturing.CompareAndSwap(false, true) {
			return errors.New("已有截图正在进行，请先完成或取消")
		}
		if err := h.desktop.post(func() { h.desktop.startCapture(id, waitSurface) }); err != nil {
			h.desktop.capturing.Store(false)
			return err
		}
		return nil
	}
	if seconds := delaySeconds[id]; seconds > 0 {
		return h.desktop.post(func() { h.desktop.toggleDelay(seconds) })
	}
	if id == "settings" {
		if host := h.desktop.currentHost(); host != nil && host.Supports("view.open", 1) {
			if err := pluginsdk.OpenHostView(ctx, host, viewIDSettings, nil, true); err == nil {
				return nil
			}
		}
	}
	return h.desktop.post(func() { h.desktop.command(id) })
}

func main() {
	runtime.LockOSThread()
	d, err := newDesktop()
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		if err := pluginsdk.ServeFromManifest(handler{d}); err != nil {
			log.Print(err)
		}
		_ = d.post(d.shutdown)
	}()
	d.run()
}
