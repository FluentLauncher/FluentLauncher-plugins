//go:build windows

package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	viewIDSettings = "settings"

	stabCapture    = "capture"
	stabRecording  = "recording"
	stabAnnotation = "annotation"
)

var defaultAnnotationSwatches = []string{
	"#EF4444",
	"#F97316",
	"#FACC15",
	"#22C55E",
	"#3B82F6",
	"#A855F7",
	"#18181B",
	"#FFFFFF",
}

type langCode string

const (
	langZhHans langCode = "zh-Hans"
	langZhHant langCode = "zh-Hant"
	langEn     langCode = "en"
)

func parseSettingsLocale(locale string) langCode {
	low := strings.ToLower(strings.TrimSpace(locale))
	switch {
	case strings.HasPrefix(low, "en"):
		return langEn
	case strings.Contains(low, "hant") || strings.Contains(low, "tw") || strings.Contains(low, "hk") || strings.Contains(low, "mo"):
		return langZhHant
	default:
		return langZhHans
	}
}

type settingsSession struct {
	tab       string
	statusMsg string
	statusErr bool
}

type settingsStore struct {
	mu       sync.Mutex
	host     pluginsdk.Host
	sessions map[string]*settingsSession
}

type screenshotSettingsCopy struct {
	Title         string
	TabCapture    string
	TabRecording  string
	TabAnnotation string
	StatusLive    string
	ResetAll      string
	ResetDone     string

	CaptureGroup     string
	IncludePins      string
	IncludePinsDesc  string
	NewPinShadow     string
	NewPinShadowDesc string
	SnapWindows      string
	SnapWindowsDesc  string
	SnapElements     string
	SnapElementsDesc string
	OpenShotFolder   string

	RecordGroup      string
	RecFormat        string
	RecFormatDesc    string
	RecFormatMP4     string
	RecFormatGIF     string
	RecScale         string
	RecScaleDesc     string
	RecCursor        string
	RecCursorDesc    string
	RecCountdown     string
	RecCountdownDesc string
	RecMP4FPS        string
	RecMP4MaxMin     string
	RecMP4MaxMinDesc string
	RecMP4MinUnit    string
	RecSysAudio      string
	RecSysAudioDesc  string
	RecSysVolume     string
	RecMic           string
	RecMicDesc       string
	RecMicVolume     string
	RecGIFFPS        string
	RecGIFMaxSec     string
	RecGIFMaxSecDesc string
	RecGIFHint       string
	OpenRecordFolder string

	AnnGroup        string
	AnnColor        string
	AnnColorDesc    string
	AnnColorAuto    string
	AnnStroke       string
	AnnStrokeDesc   string
	AnnHint         string
	SaveFailedFmt   string
}

func getScreenshotSettingsCopy(lang langCode) screenshotSettingsCopy {
	switch lang {
	case langEn:
		return screenshotSettingsCopy{
			Title:         "Screenshot & Pin Settings",
			TabCapture:    "Capture & Pin",
			TabRecording:  "Recording",
			TabAnnotation: "Annotation",
			StatusLive:    "Changes save and apply immediately",
			ResetAll:      "Reset Defaults",
			ResetDone:     "Restored default settings",

			CaptureGroup:     "Capture & Pin Behavior",
			IncludePins:      "Include Existing Pins in Capture",
			IncludePinsDesc:  "Keep pinned images visible when starting a new screenshot",
			NewPinShadow:     "Drop Shadow on New Pins",
			NewPinShadowDesc: "Display a subtle window shadow under newly pinned images",
			SnapWindows:      "Snap Selection to Windows",
			SnapWindowsDesc:  "Automatically highlight and snap to desktop window bounds",
			SnapElements:     "Snap to UI Elements Inside Windows",
			SnapElementsDesc: "Use UI Automation to detect controls and panels inside windows",
			OpenShotFolder:   "Open Screenshots Folder",

			RecordGroup:      "Screen Recording Defaults",
			RecFormat:        "Recording Format",
			RecFormatDesc:    "MP4 (H.264) supports audio tracks; GIF is ideal for short clips",
			RecFormatMP4:     "MP4 Video (H.264)",
			RecFormatGIF:     "Animated GIF",
			RecScale:         "Output Resolution Scale",
			RecScaleDesc:     "Scale captured physical pixels to reduce file size",
			RecCursor:        "Include Mouse Cursor",
			RecCursorDesc:    "Capture the live cursor in recorded video or GIF",
			RecCountdown:     "3-Second Countdown",
			RecCountdownDesc: "Show a 3-2-1 countdown before recording starts",
			RecMP4FPS:        "MP4 Frame Rate",
			RecMP4MaxMin:     "MP4 Max Duration",
			RecMP4MaxMinDesc: "Auto-stop recording after this duration (1–240 min)",
			RecMP4MinUnit:    " min",
			RecSysAudio:      "Record System Audio",
			RecSysAudioDesc:  "Capture desktop playback via WASAPI loopback",
			RecSysVolume:     "System Audio Volume",
			RecMic:           "Record Microphone",
			RecMicDesc:       "Mix default microphone input into MP4 audio",
			RecMicVolume:     "Microphone Volume",
			RecGIFFPS:        "GIF Frame Rate",
			RecGIFMaxSec:     "GIF Max Duration",
			RecGIFMaxSecDesc: "Auto-stop GIF recording after this duration (5–600 s)",
			RecGIFHint:       "GIF recordings do not include audio. Switch to MP4 to record system audio or microphone.",
			OpenRecordFolder: "Open Recordings Folder",

			AnnGroup:      "Default Annotation Style",
			AnnColor:      "Default Ink Color",
			AnnColorDesc:  "Hex color for new annotations; clear to use built-in red",
			AnnColorAuto:  "Default",
			AnnStroke:     "Default Stroke Width",
			AnnStrokeDesc: "Line thickness in pixels (0 uses built-in default)",
			AnnHint:       "Changing color or stroke width on the capture toolbar also updates these defaults automatically.",
			SaveFailedFmt: "Failed to save settings: %s",
		}
	case langZhHant:
		return screenshotSettingsCopy{
			Title:         "截圖與貼圖設定",
			TabCapture:    "截圖與貼圖",
			TabRecording:  "錄影設定",
			TabAnnotation: "標註預設",
			StatusLive:    "修改即時生效並自動儲存",
			ResetAll:      "恢復預設值",
			ResetDone:     "已恢復全部預設設定",

			CaptureGroup:     "截圖與貼圖行為",
			IncludePins:      "再次截圖時包含貼圖",
			IncludePinsDesc:  "開始新截圖時保留畫面上已有的貼圖視窗",
			NewPinShadow:     "新貼圖顯示陰影",
			NewPinShadowDesc: "建立新貼圖時預設啟用柔和視窗陰影",
			SnapWindows:      "截圖時自動吸附視窗",
			SnapWindowsDesc:  "移動游標時自動偵測並貼齊桌面視窗邊界",
			SnapElements:     "吸附到視窗內的介面元素",
			SnapElementsDesc: "透過系統介面偵測視窗內部的按鈕、面板與區域",
			OpenShotFolder:   "開啟截圖儲存目錄",

			RecordGroup:      "錄屏預設參數",
			RecFormat:        "預設錄製格式",
			RecFormatDesc:    "MP4 (H.264) 支援錄製系統聲音與麥克風；GIF 適合短片段分享",
			RecFormatMP4:     "MP4 影片 (H.264)",
			RecFormatGIF:     "GIF 動圖",
			RecScale:         "畫面輸出縮放",
			RecScaleDesc:     "按比例縮放輸出解析度以控制檔案大小",
			RecCursor:        "錄製時包含滑鼠指標",
			RecCursorDesc:    "在錄製畫面中顯示滑鼠游標",
			RecCountdown:     "錄製前倒數 3 秒",
			RecCountdownDesc: "點擊開始後先顯示 3-2-1 倒數計時",
			RecMP4FPS:        "MP4 影格率",
			RecMP4MaxMin:     "MP4 最長錄製時長",
			RecMP4MaxMinDesc: "達到上限後自動停止並儲存（1~240 分鐘）",
			RecMP4MinUnit:    " 分鐘",
			RecSysAudio:      "錄製系統聲音",
			RecSysAudioDesc:  "透過 WASAPI 迴路錄製電腦播放音訊",
			RecSysVolume:     "系統聲音音量",
			RecMic:           "錄製麥克風",
			RecMicDesc:       "將預設麥克風輸入混入 MP4 音軌",
			RecMicVolume:     "麥克風音量",
			RecGIFFPS:        "GIF 影格率",
			RecGIFMaxSec:     "GIF 最長錄製時長",
			RecGIFMaxSecDesc: "達到上限後自動停止並儲存（5~600 秒）",
			RecGIFHint:       "GIF 格式不包含音訊；如需錄製系統聲音或麥克風，請切換為 MP4 格式。",
			OpenRecordFolder: "開啟錄製儲存目錄",

			AnnGroup:      "標註預設樣式",
			AnnColor:      "預設畫筆顏色",
			AnnColorDesc:  "新標註預設使用的顏色；清空可恢復內建紅色",
			AnnColorAuto:  "預設",
			AnnStroke:     "預設線條粗細",
			AnnStrokeDesc: "標註線條像素寬度（0 表示使用內建預設）",
			AnnHint:       "在截圖工具列中切換顏色或粗細時，也會自動同步更新此處的預設樣式。",
			SaveFailedFmt: "儲存設定失敗：%s",
		}
	default:
		return screenshotSettingsCopy{
			Title:         "截图与贴图设置",
			TabCapture:    "截图与贴图",
			TabRecording:  "录屏设置",
			TabAnnotation: "标注默认",
			StatusLive:    "修改即时生效并自动保存",
			ResetAll:      "恢复默认设置",
			ResetDone:     "已恢复全部默认设置",

			CaptureGroup:     "截图与贴图行为",
			IncludePins:      "再次截图时包含贴图",
			IncludePinsDesc:  "发起新截图时保留桌面上已经贴出的图片",
			NewPinShadow:     "新贴图显示阴影",
			NewPinShadowDesc: "创建新贴图时默认开启柔和窗口阴影",
			SnapWindows:      "截图时自动吸附窗口",
			SnapWindowsDesc:  "移动光标时自动识别并对齐桌面窗口边界",
			SnapElements:     "吸附到窗口内的界面元素",
			SnapElementsDesc: "通过系统 UI 自动化识别窗口内部的控件与面板区域",
			OpenShotFolder:   "打开截图保存目录",

			RecordGroup:      "录屏默认参数",
			RecFormat:        "默认录制格式",
			RecFormatDesc:    "MP4 (H.264) 支持系统声音与麦克风；GIF 适合轻量动图分享",
			RecFormatMP4:     "MP4 视频 (H.264)",
			RecFormatGIF:     "GIF 动图",
			RecScale:         "画面输出缩放",
			RecScaleDesc:     "按比例缩放录制分辨率以控制文件体积",
			RecCursor:        "录制时包含鼠标指针",
			RecCursorDesc:    "在录制画面中保留鼠标光标",
			RecCountdown:     "录制前倒计时 3 秒",
			RecCountdownDesc: "开始录制前显示 3-2-1 准备倒计时",
			RecMP4FPS:        "MP4 帧率",
			RecMP4MaxMin:     "MP4 最大录制时长",
			RecMP4MaxMinDesc: "达到上限后自动停止并保存（1~240 分钟）",
			RecMP4MinUnit:    " 分钟",
			RecSysAudio:      "录制系统声音",
			RecSysAudioDesc:  "通过 WASAPI 回路采集电脑播放声音",
			RecSysVolume:     "系统声音音量",
			RecMic:           "录制麦克风",
			RecMicDesc:       "将默认麦克风输入混入 MP4 音轨",
			RecMicVolume:     "麦克风音量",
			RecGIFFPS:        "GIF 帧率",
			RecGIFMaxSec:     "GIF 最大录制时长",
			RecGIFMaxSecDesc: "达到上限后自动停止并保存（5~600 秒）",
			RecGIFHint:       "GIF 格式不包含音频；如需录制系统声音或麦克风，请切换为 MP4 格式。",
			OpenRecordFolder: "打开录制保存目录",

			AnnGroup:      "标注默认样式",
			AnnColor:      "默认画笔颜色",
			AnnColorDesc:  "新标注默认使用的颜色；清空恢复内置默认红色",
			AnnColorAuto:  "默认",
			AnnStroke:     "默认线条粗细",
			AnnStrokeDesc: "标注线条像素宽度（0 表示使用内置默认）",
			AnnHint:       "在截图工具条中切换颜色或线条粗细时，也会自动同步记住这里的默认样式。",
			SaveFailedFmt: "保存设置失败：%s",
		}
	}
}

func (d *desktop) currentHost() pluginsdk.Host {
	if d == nil {
		return nil
	}
	d.settings.mu.Lock()
	defer d.settings.mu.Unlock()
	return d.settings.host
}

func (d *desktop) currentSettingsLang() langCode {
	host := d.currentHost()
	if host == nil {
		return langZhHans
	}
	return parseSettingsLocale(host.Configuration().Locale)
}

func (d *desktop) readPreferences() preferences {
	if d == nil {
		return defaultPreferences()
	}
	if d.controller != 0 {
		ch := make(chan preferences, 1)
		if err := d.post(func() { ch <- clonePreferences(d.preferences) }); err == nil {
			return <-ch
		}
	}
	d.settings.mu.Lock()
	defer d.settings.mu.Unlock()
	return clonePreferences(d.preferences)
}

func (d *desktop) mutatePreferences(fn func(*preferences)) (preferences, error) {
	if d == nil {
		p := defaultPreferences()
		fn(&p)
		return p, nil
	}
	if d.controller != 0 {
		type result struct {
			p   preferences
			err error
		}
		ch := make(chan result, 1)
		err := d.post(func() {
			prev := clonePreferences(d.preferences)
			next := clonePreferences(d.preferences)
			fn(&next)
			next.Recording = next.Recording.normalized()
			next.Annotation = next.Annotation.normalized()
			if saveErr := savePreferences(next); saveErr != nil {
				d.preferences = prev
				ch <- result{p: prev, err: saveErr}
				return
			}
			d.preferences = next
			ch <- result{p: clonePreferences(next)}
		})
		if err != nil {
			return d.readPreferences(), err
		}
		res := <-ch
		return res.p, res.err
	}

	d.settings.mu.Lock()
	defer d.settings.mu.Unlock()
	prev := clonePreferences(d.preferences)
	next := clonePreferences(d.preferences)
	fn(&next)
	next.Recording = next.Recording.normalized()
	next.Annotation = next.Annotation.normalized()
	if saveErr := savePreferences(next); saveErr != nil {
		d.preferences = prev
		return prev, saveErr
	}
	d.preferences = next
	return clonePreferences(next), nil
}

func clonePreferences(p preferences) preferences {
	out := p
	if p.Annotation.Color != nil {
		c := *p.Annotation.Color
		out.Annotation.Color = &c
	}
	if len(p.Annotation.CustomColors) > 0 {
		out.Annotation.CustomColors = append([]uint32(nil), p.Annotation.CustomColors...)
	}
	return out
}

// SetHost implements pluginsdk.HostAware.
func (h handler) SetHost(host pluginsdk.Host) {
	if h.desktop == nil {
		return
	}
	h.desktop.settings.mu.Lock()
	h.desktop.settings.host = host
	h.desktop.settings.mu.Unlock()
}

// OpenView implements pluginsdk.ViewHandler.
func (h handler) OpenView(ctx context.Context, req pluginsdk.ViewOpenRequest) (pluginsdk.ViewModel, error) {
	if err := ctx.Err(); err != nil {
		return pluginsdk.ViewModel{}, err
	}
	if req.ViewID != viewIDSettings {
		return pluginsdk.ViewModel{}, fmt.Errorf("unknown view: %s", req.ViewID)
	}
	d := h.desktop
	d.settings.mu.Lock()
	if d.settings.sessions == nil {
		d.settings.sessions = map[string]*settingsSession{}
	}
	sess, ok := d.settings.sessions[req.SessionID]
	if !ok {
		sess = &settingsSession{tab: stabCapture}
		d.settings.sessions[req.SessionID] = sess
	}
	if tab := strings.TrimSpace(req.Params["tab"]); tab == stabCapture || tab == stabRecording || tab == stabAnnotation {
		sess.tab = tab
	}
	sess.statusMsg = ""
	sess.statusErr = false
	snap := *sess
	d.settings.mu.Unlock()

	prefs := d.readPreferences()
	return d.buildSettingsViewModel(snap, prefs), nil
}

// HandleViewEvent implements pluginsdk.ViewHandler.
func (h handler) HandleViewEvent(ctx context.Context, ev pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	if err := ctx.Err(); err != nil {
		return pluginsdk.ViewEventResult{}, err
	}
	d := h.desktop
	d.settings.mu.Lock()
	if d.settings.sessions == nil {
		d.settings.sessions = map[string]*settingsSession{}
	}
	sess := d.settings.sessions[ev.SessionID]
	if sess == nil {
		d.settings.mu.Unlock()
		return pluginsdk.ViewEventResult{Close: true}, nil
	}
	d.settings.mu.Unlock()

	cp := getScreenshotSettingsCopy(d.currentSettingsLang())
	prefs := d.readPreferences()

	switch ev.Type {
	case pluginsdk.ViewEventTab:
		d.settings.mu.Lock()
		if ev.TargetID == stabCapture || ev.TargetID == stabRecording || ev.TargetID == stabAnnotation {
			sess.tab = ev.TargetID
		}
		sess.statusMsg = ""
		sess.statusErr = false
		snap := *sess
		d.settings.mu.Unlock()
		vm := d.buildSettingsViewModel(snap, prefs)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventChange:
		nextPrefs, err := d.applySettingsChange(ev.TargetID, ev.Value)
		d.settings.mu.Lock()
		if err != nil {
			sess.statusMsg = fmt.Sprintf(cp.SaveFailedFmt, err.Error())
			sess.statusErr = true
		} else {
			sess.statusMsg = ""
			sess.statusErr = false
		}
		snap := *sess
		d.settings.mu.Unlock()
		vm := d.buildSettingsViewModel(snap, nextPrefs)
		return pluginsdk.ViewEventResult{View: &vm}, nil

	case pluginsdk.ViewEventAction:
		switch ev.TargetID {
		case "open_screenshot_dir":
			if d.controller != 0 {
				_ = d.post(func() { d.command("folder") })
			}
		case "open_record_dir":
			if d.controller != 0 {
				_ = d.post(func() { d.command("record-folder") })
			}
		case "reset_all":
			nextPrefs, err := d.mutatePreferences(func(p *preferences) {
				*p = defaultPreferences()
			})
			prefs = nextPrefs
			d.settings.mu.Lock()
			if err != nil {
				sess.statusMsg = fmt.Sprintf(cp.SaveFailedFmt, err.Error())
				sess.statusErr = true
			} else {
				sess.statusMsg = cp.ResetDone
				sess.statusErr = false
			}
			snap := *sess
			d.settings.mu.Unlock()
			vm := d.buildSettingsViewModel(snap, prefs)
			return pluginsdk.ViewEventResult{View: &vm}, nil
		}
	}

	d.settings.mu.Lock()
	snap := *sess
	d.settings.mu.Unlock()
	vm := d.buildSettingsViewModel(snap, prefs)
	return pluginsdk.ViewEventResult{View: &vm}, nil
}

// CloseView implements pluginsdk.ViewHandler.
func (h handler) CloseView(_ context.Context, req pluginsdk.ViewCloseRequest) error {
	if h.desktop == nil {
		return nil
	}
	h.desktop.settings.mu.Lock()
	delete(h.desktop.settings.sessions, req.SessionID)
	h.desktop.settings.mu.Unlock()
	return nil
}

func (d *desktop) applySettingsChange(targetID, value string) (preferences, error) {
	v := strings.TrimSpace(value)
	parseBool := func() (bool, bool) {
		b, err := strconv.ParseBool(v)
		return b, err == nil
	}
	parseInt := func() (int, bool) {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, false
		}
		return int(math.Round(f)), true
	}

	changed := false
	next, err := d.mutatePreferences(func(p *preferences) {
		switch targetID {
		case "includePins":
			if b, ok := parseBool(); ok {
				p.IncludePins = b
				changed = true
			}
		case "newPinShadow":
			if b, ok := parseBool(); ok {
				p.NewPinShadow = b
				changed = true
			}
		case "snapWindows":
			if b, ok := parseBool(); ok {
				p.SnapWindows = b
				changed = true
			}
		case "snapElements":
			if b, ok := parseBool(); ok {
				p.SnapElements = b
				changed = true
			}
		case "recFormat":
			if v == "mp4" || v == "gif" {
				p.Recording.Format = v
				changed = true
			}
		case "recScale":
			if n, ok := parseInt(); ok && slices.Contains(scaleOptions, n) {
				p.Recording.Scale = n
				changed = true
			}
		case "recCursor":
			if b, ok := parseBool(); ok {
				p.Recording.Cursor = b
				changed = true
			}
		case "recCountdown":
			if b, ok := parseBool(); ok {
				p.Recording.Countdown = b
				changed = true
			}
		case "recMP4FPS":
			if n, ok := parseInt(); ok && slices.Contains(mp4FPSOptions, n) {
				p.Recording.MP4FPS = n
				changed = true
			}
		case "recMP4MaxMinutes":
			if n, ok := parseInt(); ok {
				if n < 1 {
					n = 1
				}
				if n > 240 {
					n = 240
				}
				p.Recording.MP4MaxSeconds = n * 60
				changed = true
			}
		case "recSystemAudio":
			if b, ok := parseBool(); ok {
				p.Recording.SystemAudio = b
				changed = true
			}
		case "recSystemVolume":
			if n, ok := parseInt(); ok {
				p.Recording.SystemVolume = max(0, min(n, 100))
				changed = true
			}
		case "recMicrophone":
			if b, ok := parseBool(); ok {
				p.Recording.Microphone = b
				changed = true
			}
		case "recMicVolume":
			if n, ok := parseInt(); ok {
				p.Recording.MicVolume = max(0, min(n, 100))
				changed = true
			}
		case "recGIFFPS":
			if n, ok := parseInt(); ok && slices.Contains(gifFPSOptions, n) {
				p.Recording.GIFFPS = n
				changed = true
			}
		case "recGIFMaxSeconds":
			if n, ok := parseInt(); ok {
				p.Recording.GIFMaxSeconds = max(5, min(n, 600))
				changed = true
			}
		case "annColor":
			if v == "" {
				p.Annotation.Color = nil
				changed = true
			} else if rgb, ok := parseHexColor(v); ok {
				c := rgb & 0xffffff
				p.Annotation.Color = &c
				changed = true
			}
		case "annStrokeWidth":
			if n, ok := parseInt(); ok {
				p.Annotation.StrokeWidth = max(0, min(n, 24))
				changed = true
			}
		}
	})
	if !changed && err == nil {
		return next, nil
	}
	return next, err
}

func (d *desktop) buildSettingsViewModel(sess settingsSession, prefs preferences) pluginsdk.ViewModel {
	cp := getScreenshotSettingsCopy(d.currentSettingsLang())
	activeTab := sess.tab
	if activeTab == "" {
		activeTab = stabCapture
	}

	tabs := []pluginsdk.ViewTab{
		{ID: stabCapture, Title: cp.TabCapture},
		{ID: stabRecording, Title: cp.TabRecording},
		{ID: stabAnnotation, Title: cp.TabAnnotation},
	}

	var blocks []pluginsdk.ViewBlock
	switch activeTab {
	case stabCapture:
		blocks = buildCaptureSettingsBlocks(prefs, cp)
	case stabRecording:
		blocks = buildRecordingSettingsBlocks(prefs, cp)
	case stabAnnotation:
		blocks = buildAnnotationSettingsBlocks(prefs, cp)
	}

	if sess.statusMsg != "" {
		tone := "success"
		if sess.statusErr {
			tone = "danger"
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: tone,
			Text: sess.statusMsg,
		})
	}

	return pluginsdk.ViewModel{
		ViewID:     viewIDSettings,
		Title:      cp.Title,
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		Tabs:       tabs,
		ActiveTab:  activeTab,
		Blocks:     blocks,
		StatusText: cp.StatusLive,
		FooterActions: []pluginsdk.ViewButton{
			{ID: "reset_all", Title: cp.ResetAll, Tone: "subtle"},
		},
	}
}

func buildCaptureSettingsBlocks(prefs preferences, cp screenshotSettingsCopy) []pluginsdk.ViewBlock {
	children := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "includePins",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.IncludePins,
				Description: cp.IncludePinsDesc,
				BoolValue:   prefs.IncludePins,
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "newPinShadow",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.NewPinShadow,
				Description: cp.NewPinShadowDesc,
				BoolValue:   prefs.NewPinShadow,
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "snapWindows",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.SnapWindows,
				Description: cp.SnapWindowsDesc,
				BoolValue:   prefs.SnapWindows,
			},
		},
	}

	if prefs.SnapWindows {
		children = append(children, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "snapElements",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.SnapElements,
				Description: cp.SnapElementsDesc,
				BoolValue:   prefs.SnapElements,
			},
		})
	}

	return []pluginsdk.ViewBlock{
		{
			Kind:     pluginsdk.BlockGrid,
			ID:       "shot_capture_grid",
			Title:    cp.CaptureGroup,
			Columns:  2,
			Children: children,
		},
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "open_screenshot_dir", Title: cp.OpenShotFolder, Icon: "external", Tone: "subtle"},
			},
		},
	}
}

func buildRecordingSettingsBlocks(prefs preferences, cp screenshotSettingsCopy) []pluginsdk.ViewBlock {
	rec := prefs.Recording
	children := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "recFormat",
				Kind:        pluginsdk.ControlSelect,
				Title:       cp.RecFormat,
				Description: cp.RecFormatDesc,
				TextValue:   rec.Format,
				Options: []pluginsdk.ViewControlOption{
					{Value: "mp4", Label: cp.RecFormatMP4},
					{Value: "gif", Label: cp.RecFormatGIF},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "recScale",
				Kind:        pluginsdk.ControlSelect,
				Title:       cp.RecScale,
				Description: cp.RecScaleDesc,
				TextValue:   strconv.Itoa(rec.Scale),
				Options: []pluginsdk.ViewControlOption{
					{Value: "100", Label: "100%"},
					{Value: "75", Label: "75%"},
					{Value: "50", Label: "50%"},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "recCursor",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.RecCursor,
				Description: cp.RecCursorDesc,
				BoolValue:   rec.Cursor,
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "recCountdown",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.RecCountdown,
				Description: cp.RecCountdownDesc,
				BoolValue:   rec.Countdown,
			},
		},
	}

	var extra []pluginsdk.ViewBlock
	if rec.mp4() {
		maxMin := max(1, (rec.MP4MaxSeconds+30)/60)
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:        "recMP4FPS",
					Kind:      pluginsdk.ControlSelect,
					Title:     cp.RecMP4FPS,
					TextValue: strconv.Itoa(rec.MP4FPS),
					Options: []pluginsdk.ViewControlOption{
						{Value: "15", Label: "15 FPS"},
						{Value: "30", Label: "30 FPS"},
						{Value: "60", Label: "60 FPS"},
					},
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "recMP4MaxMinutes",
					Kind:        pluginsdk.ControlNumber,
					Title:       cp.RecMP4MaxMin,
					Description: cp.RecMP4MaxMinDesc,
					NumberValue: float64(maxMin),
					Min:         pluginsdk.Float64(1),
					Max:         pluginsdk.Float64(240),
					Step:        pluginsdk.Float64(1),
					Unit:        cp.RecMP4MinUnit,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "recSystemAudio",
					Kind:        pluginsdk.ControlSwitch,
					Title:       cp.RecSysAudio,
					Description: cp.RecSysAudioDesc,
					BoolValue:   rec.SystemAudio,
				},
			},
		)
		if rec.SystemAudio {
			children = append(children, pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "recSystemVolume",
					Kind:        pluginsdk.ControlSlider,
					Title:       cp.RecSysVolume,
					NumberValue: float64(rec.SystemVolume),
					Min:         pluginsdk.Float64(0),
					Max:         pluginsdk.Float64(100),
					Step:        pluginsdk.Float64(5),
					Unit:        "%",
				},
			})
		}
		children = append(children, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "recMicrophone",
				Kind:        pluginsdk.ControlSwitch,
				Title:       cp.RecMic,
				Description: cp.RecMicDesc,
				BoolValue:   rec.Microphone,
			},
		})
		if rec.Microphone {
			children = append(children, pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "recMicVolume",
					Kind:        pluginsdk.ControlSlider,
					Title:       cp.RecMicVolume,
					NumberValue: float64(rec.MicVolume),
					Min:         pluginsdk.Float64(0),
					Max:         pluginsdk.Float64(100),
					Step:        pluginsdk.Float64(5),
					Unit:        "%",
				},
			})
		}
	} else {
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:        "recGIFFPS",
					Kind:      pluginsdk.ControlSelect,
					Title:     cp.RecGIFFPS,
					TextValue: strconv.Itoa(rec.GIFFPS),
					Options: []pluginsdk.ViewControlOption{
						{Value: "10", Label: "10 FPS"},
						{Value: "15", Label: "15 FPS"},
						{Value: "20", Label: "20 FPS"},
					},
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "recGIFMaxSeconds",
					Kind:        pluginsdk.ControlSlider,
					Title:       cp.RecGIFMaxSec,
					Description: cp.RecGIFMaxSecDesc,
					NumberValue: float64(rec.GIFMaxSeconds),
					Min:         pluginsdk.Float64(5),
					Max:         pluginsdk.Float64(600),
					Step:        pluginsdk.Float64(5),
					Unit:        "s",
				},
			},
		)
		extra = append(extra, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.RecGIFHint,
		})
	}

	blocks := []pluginsdk.ViewBlock{
		{
			Kind:     pluginsdk.BlockGrid,
			ID:       "shot_record_grid",
			Title:    cp.RecordGroup,
			Columns:  2,
			Children: children,
		},
	}
	blocks = append(blocks, extra...)
	blocks = append(blocks, pluginsdk.ViewBlock{
		Kind: pluginsdk.BlockButtons,
		Buttons: []pluginsdk.ViewButton{
			{ID: "open_record_dir", Title: cp.OpenRecordFolder, Icon: "external", Tone: "subtle"},
		},
	})
	return blocks
}

func buildAnnotationSettingsBlocks(prefs preferences, cp screenshotSettingsCopy) []pluginsdk.ViewBlock {
	colorText := ""
	if prefs.Annotation.Color != nil {
		colorText = formatHexColor(*prefs.Annotation.Color)
	}
	swatches := append([]string(nil), defaultAnnotationSwatches...)
	for _, custom := range prefs.Annotation.CustomColors {
		hex := formatHexColor(custom)
		if !slices.Contains(swatches, hex) {
			swatches = append(swatches, hex)
		}
	}

	return []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "shot_annotation_grid",
			Title:   cp.AnnGroup,
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "annColor",
						Kind:        pluginsdk.ControlColor,
						Title:       cp.AnnColor,
						Description: cp.AnnColorDesc,
						TextValue:   colorText,
						Placeholder: cp.AnnColorAuto,
						Swatches:    swatches,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "annStrokeWidth",
						Kind:        pluginsdk.ControlSlider,
						Title:       cp.AnnStroke,
						Description: cp.AnnStrokeDesc,
						NumberValue: float64(prefs.Annotation.StrokeWidth),
						Min:         pluginsdk.Float64(0),
						Max:         pluginsdk.Float64(24),
						Step:        pluginsdk.Float64(1),
						Unit:        "px",
					},
				},
			},
		},
		{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.AnnHint,
		},
	}
}
