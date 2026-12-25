//go:build windows

package main

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
	"golang.org/x/sys/windows"
)

const (
	moyuTimerWatchID   = 1
	moyuTimerMeetingID = 2
	moyuTimerFadeID    = 3
	moyuMsgRunTask     = wmApp + 21

	moyuMenuBossHide         = 2001
	moyuMenuNextPage         = 2002
	moyuMenuPrevPage         = 2003
	moyuMenuNextChapter      = 2015
	moyuMenuPrevChapter      = 2016
	moyuMenuOpenReaderTOC    = 2017
	moyuMenuModeReader       = 2004
	moyuMenuModeCountdown    = 2005
	moyuMenuModeFeed         = 2006
	moyuMenuStyleTransparent = 2007
	moyuMenuStyleCodeLog     = 2008
	moyuMenuStyleCard        = 2009
	moyuMenuToggleClick      = 2010
	moyuMenuToggleLock       = 2011
	moyuMenuToggleTaskbar    = 2012
	moyuMenuOpenHub          = 2013
	moyuMenuOpenSettings     = 2014
)

type placementState struct {
	HasPosition bool `json:"hasPosition"`
	X           int  `json:"x"`
	Y           int  `json:"y"`
}

func loadPlacementState(dataDir string) placementState {
	if dataDir == "" {
		return placementState{}
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "placement.json"))
	if err != nil {
		return placementState{}
	}
	var st placementState
	if err := json.Unmarshal(data, &st); err != nil {
		return placementState{}
	}
	return st
}

func savePlacementState(dataDir string, st placementState) {
	if dataDir == "" {
		return
	}
	_ = os.MkdirAll(dataDir, 0o755)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	dst := filepath.Join(dataDir, "placement.json")
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, dst)
	}
}

var meetingProcessNames = map[string]bool{
	"teams.exe":     true,
	"ms-teams.exe":  true,
	"zoom.exe":      true,
	"wemeetapp.exe": true,
	"dingtalk.exe":  true,
	"feishu.exe":    true,
	"obs64.exe":     true,
	"obs32.exe":     true,
	"bandicam.exe":  true,
	"sharex.exe":    true,
}

var meetingTitleKeywords = []string{
	"meeting", "会议", "會議",
	"share", "sharing", "共享", "投屏",
	"screen", "presentation", "演示",
	"record", "recording", "录制", "錄製",
	"call", "通话", "通話",
	"webinar", "live", "直播", "stream",
}

func isMeetingProcessName(exeName string) bool {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(exeName)))
	return meetingProcessNames[base]
}

func isMeetingWindowTitle(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return false
	}
	for _, kw := range meetingTitleKeywords {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

func shouldAutoHideForForeground(exeName, title string, isFullscreen bool) (hidden bool, reason string) {
	if isFullscreen {
		if isMeetingProcessName(exeName) {
			return true, "meeting_fullscreen"
		}
		return true, "fullscreen"
	}
	if isMeetingProcessName(exeName) && isMeetingWindowTitle(title) {
		return true, "meeting"
	}
	return false, ""
}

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

type moyuDesktopUI struct {
	mu      sync.Mutex
	tasks   []func()
	ready   chan struct{}
	closed  atomic.Bool
	hInst   uintptr
	clsName *uint16

	msgHwnd     uintptr
	floatHwnd   uintptr
	taskbarHwnd uintptr

	floatSurf        *layeredSurface
	taskbarSurf      *layeredSurface
	floatPos         image.Point
	floatHasPos      bool
	floatSize        image.Point
	attachedTrayHwnd uintptr
	taskbarMsgID     uint32

	dragging   bool
	dragOffset image.Point

	hovered        bool
	trackingLeave  bool
	currentOpacity float64
	targetOpacity  float64

	watchRunning   bool
	meetingRunning bool
	fadeRunning    bool

	cfg     Config
	theme   pluginsdk.Theme
	lang    langCode
	dataDir string
	content DesktopContent
	cb      DesktopCallbacks
	gp      *gdiplusSession

	activeFlag atomic.Bool
	hasViews   atomic.Bool
	bossHidden atomic.Bool
	autoHidden atomic.Bool
}

var globalMoyuDesktop atomic.Pointer[moyuDesktopUI]

func newDesktopController(cb DesktopCallbacks) DesktopController {
	cfg := DefaultConfig()
	d := &moyuDesktopUI{
		ready:          make(chan struct{}),
		cfg:            cfg,
		theme:          defaultPluginTheme(),
		lang:           defaultSystemLang(),
		currentOpacity: computeTargetOpacity(cfg, false),
		targetOpacity:  computeTargetOpacity(cfg, false),
		cb:             cb,
	}
	go d.runLoop()
	<-d.ready
	return d
}

func (d *moyuDesktopUI) post(fn func()) {
	if d == nil || d.closed.Load() {
		return
	}
	d.mu.Lock()
	d.tasks = append(d.tasks, fn)
	hwnd := d.msgHwnd
	d.mu.Unlock()
	if hwnd != 0 {
		winCall(user32Mod, "PostMessageW", hwnd, moyuMsgRunTask, 0, 0)
	}
}

func (d *moyuDesktopUI) updateActiveFlag() {
	d.activeFlag.Store(d.cfg.ShowFloat || d.cfg.ShowTaskbar)
}

func (d *moyuDesktopUI) ApplyConfig(cfg Config) {
	cp := cfg.Normalize()
	d.post(func() {
		prev := d.cfg
		d.cfg = cp
		d.updateActiveFlag()
		if prev.ExcludeFromCapture != cp.ExcludeFromCapture {
			setWindowDisplayAffinity(d.floatHwnd, cp.ExcludeFromCapture)
			setWindowDisplayAffinity(d.taskbarHwnd, cp.ExcludeFromCapture)
		}
		if !cp.AutoHideMeeting && d.autoHidden.Load() {
			d.setAutoHiddenState(false, "")
		}
		d.syncTimers()
		d.updateFadeTarget(false)
		d.syncWindows(true)
	})
}

func (d *moyuDesktopUI) SetTheme(theme pluginsdk.Theme) {
	d.post(func() {
		d.theme = theme
		configureLayeredDWM(d.floatHwnd, theme.Dark)
		d.syncWindows(true)
	})
}

func (d *moyuDesktopUI) SetLang(lang langCode) {
	d.post(func() {
		if d.lang != lang {
			d.lang = lang
			d.syncWindows(true)
		}
	})
}

func (d *moyuDesktopUI) SetDataDir(dir string) {
	d.post(func() {
		d.dataDir = dir
		if !d.floatHasPos {
			st := loadPlacementState(dir)
			if st.HasPosition {
				d.floatPos = image.Pt(st.X, st.Y)
				d.floatHasPos = true
			}
		}
		d.syncWindows(false)
	})
}

func (d *moyuDesktopUI) SetContent(content DesktopContent) {
	d.post(func() {
		d.content = content
		d.syncWindows(false)
	})
}

func (d *moyuDesktopUI) SetBossHidden(hidden bool) {
	if d == nil {
		return
	}
	d.bossHidden.Store(hidden)
	d.post(func() {
		if hidden {
			d.dragging = false
			d.hovered = false
			d.hideFloat()
			d.destroyTaskbarWindow()
			d.syncTimers()
			return
		}
		d.syncTimers()
		if d.cfg.AutoHideMeeting {
			d.checkMeetingAutoHide()
		}
		d.syncWindows(true)
	})
}

func (d *moyuDesktopUI) SetHasViews(v bool) {
	if d == nil {
		return
	}
	d.hasViews.Store(v)
}

func (d *moyuDesktopUI) HasActivity() bool {
	if d == nil {
		return false
	}
	return d.activeFlag.Load() || d.bossHidden.Load() || d.hasViews.Load()
}

func (d *moyuDesktopUI) IsBossHidden() bool {
	if d == nil {
		return false
	}
	return d.bossHidden.Load()
}

func (d *moyuDesktopUI) IsAutoHidden() bool {
	if d == nil {
		return false
	}
	return d.autoHidden.Load()
}

func (d *moyuDesktopUI) Close() {
	if d == nil || !d.closed.CompareAndSwap(false, true) {
		return
	}
	d.mu.Lock()
	hwnd := d.msgHwnd
	d.mu.Unlock()
	if hwnd != 0 {
		winCall(user32Mod, "PostMessageW", hwnd, wmDestroy, 0, 0)
	}
}

func (d *moyuDesktopUI) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	winCall(user32Mod, "SetProcessDpiAwarenessContext", ^uintptr(3)) // PER_MONITOR_AWARE_V2

	d.gp = startGdiplus()
	defer func() {
		if d.floatSurf != nil {
			d.floatSurf.close()
			d.floatSurf = nil
		}
		d.destroyTaskbarWindow()
		if d.floatHwnd != 0 {
			winCall(user32Mod, "DestroyWindow", d.floatHwnd)
			d.floatHwnd = 0
		}
		if d.gp != nil {
			d.gp.close()
			d.gp = nil
		}
		globalMoyuDesktop.CompareAndSwap(d, nil)
	}()

	globalMoyuDesktop.Store(d)

	hInst := winCall(kernel32Mod, "GetModuleHandleW", 0)
	className, _ := windows.UTF16PtrFromString("FluentLauncherMoyuWnd")
	d.hInst = hInst
	d.clsName = className
	wndProc := syscall.NewCallback(moyuWndProc)
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0008, // CS_DBLCLKS
		WndProc:   wndProc,
		Instance:  hInst,
		Cursor:    winCall(user32Mod, "LoadCursorW", 0, 32512), // IDC_ARROW
		ClassName: className,
	}
	winCall(user32Mod, "RegisterClassExW", uintptr(unsafe.Pointer(&wc)))

	tbCreatedStr, _ := windows.UTF16PtrFromString("TaskbarCreated")
	d.taskbarMsgID = uint32(winCall(user32Mod, "RegisterWindowMessageW", uintptr(unsafe.Pointer(tbCreatedStr))))

	titleMsg, _ := windows.UTF16PtrFromString("FLMoyuCtrl")
	d.msgHwnd = winCall(user32Mod, "CreateWindowExW",
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleMsg)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0,
	)

	titleFloat, _ := windows.UTF16PtrFromString("FLMoyuFloat")
	d.floatHwnd = winCall(user32Mod, "CreateWindowExW",
		wsExTopmost|wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleFloat)),
		wsPopup,
		0, 0, 480, 36, 0, 0, hInst, 0,
	)
	configureLayeredDWM(d.floatHwnd, d.theme.Dark)
	setWindowDisplayAffinity(d.floatHwnd, d.cfg.ExcludeFromCapture)

	d.updateActiveFlag()
	d.syncTimers()
	close(d.ready)

	var msg winMsg
	for {
		r := winCall(user32Mod, "GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		winCall(user32Mod, "TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		winCall(user32Mod, "DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}

func (d *moyuDesktopUI) drainTasks() {
	d.mu.Lock()
	batch := d.tasks
	d.tasks = nil
	d.mu.Unlock()
	for _, fn := range batch {
		fn()
	}
}

func (d *moyuDesktopUI) syncTimers() {
	if d.msgHwnd == 0 {
		return
	}
	active := !d.bossHidden.Load() && (d.cfg.ShowFloat || d.cfg.ShowTaskbar)
	wantWatch := active && (d.cfg.ShowTaskbar || (d.cfg.ShowFloat && d.cfg.FadeOnLeave))
	if wantWatch && !d.watchRunning {
		winCall(user32Mod, "SetTimer", d.msgHwnd, moyuTimerWatchID, 150, 0)
		d.watchRunning = true
	} else if !wantWatch && d.watchRunning {
		winCall(user32Mod, "KillTimer", d.msgHwnd, moyuTimerWatchID)
		d.watchRunning = false
	}

	wantMeeting := active && d.cfg.AutoHideMeeting
	if wantMeeting && !d.meetingRunning {
		winCall(user32Mod, "SetTimer", d.msgHwnd, moyuTimerMeetingID, 600, 0)
		d.meetingRunning = true
	} else if !wantMeeting && d.meetingRunning {
		winCall(user32Mod, "KillTimer", d.msgHwnd, moyuTimerMeetingID)
		d.meetingRunning = false
	}
}

func (d *moyuDesktopUI) startFadeTimer() {
	if d.msgHwnd == 0 || d.fadeRunning {
		return
	}
	winCall(user32Mod, "SetTimer", d.msgHwnd, moyuTimerFadeID, 40, 0)
	d.fadeRunning = true
}

func (d *moyuDesktopUI) stopFadeTimer() {
	if d.msgHwnd == 0 || !d.fadeRunning {
		return
	}
	winCall(user32Mod, "KillTimer", d.msgHwnd, moyuTimerFadeID)
	d.fadeRunning = false
}

func (d *moyuDesktopUI) updateFadeTarget(instant bool) {
	target := computeTargetOpacity(d.cfg, d.hovered || d.dragging)
	d.targetOpacity = target
	if instant || d.floatHwnd == 0 || !isWindowVisible(d.floatHwnd) {
		d.currentOpacity = target
		d.stopFadeTimer()
		if d.floatSurf != nil && d.floatHwnd != 0 && isWindowVisible(d.floatHwnd) {
			d.floatSurf.presentWithAlpha(d.floatHwnd, d.floatPos, opacityToByte(d.currentOpacity))
		}
		return
	}
	if d.currentOpacity != target {
		d.startFadeTimer()
	}
}

func (d *moyuDesktopUI) onFadeTick() {
	next, done := stepOpacity(d.currentOpacity, d.targetOpacity)
	d.currentOpacity = next
	if d.floatSurf != nil && d.floatHwnd != 0 && !d.bossHidden.Load() && !d.autoHidden.Load() && d.cfg.ShowFloat {
		d.floatSurf.presentWithAlpha(d.floatHwnd, d.floatPos, opacityToByte(d.currentOpacity))
	}
	if done {
		d.stopFadeTimer()
	}
}

func (d *moyuDesktopUI) onWatchTick() {
	if d.bossHidden.Load() {
		return
	}
	if d.cfg.ShowTaskbar && d.attachedTrayHwnd != 0 && isWindowVisible(d.taskbarHwnd) {
		ensureTopTaskbarChild(d.taskbarHwnd, d.attachedTrayHwnd)
	}
	if d.cfg.ShowFloat && d.cfg.FadeOnLeave && !d.autoHidden.Load() && !d.dragging && d.floatHwnd != 0 && isWindow(d.floatHwnd) {
		pt := cursorPos()
		r := windowScreenRect(d.floatHwnd)
		inside := !r.Empty() && pt.In(r)
		if inside != d.hovered {
			d.hovered = inside
			d.updateFadeTarget(false)
		}
	}
}

func (d *moyuDesktopUI) setAutoHiddenState(hidden bool, reason string) {
	prev := d.autoHidden.Swap(hidden)
	if prev == hidden {
		return
	}
	if hidden {
		d.dragging = false
		d.hideFloat()
		d.destroyTaskbarWindow()
	} else if !d.bossHidden.Load() {
		d.syncWindows(false)
	}
	if d.cb.OnAutoHideChange != nil {
		go d.cb.OnAutoHideChange(hidden, reason)
	}
}

func (d *moyuDesktopUI) checkMeetingAutoHide() {
	if !d.cfg.AutoHideMeeting || d.bossHidden.Load() {
		if d.autoHidden.Load() {
			d.setAutoHiddenState(false, "")
		}
		return
	}
	exe, title, full, valid := getForegroundAppInfo(d.floatHwnd, d.taskbarHwnd, d.msgHwnd)
	if !valid {
		return
	}
	hide, reason := shouldAutoHideForForeground(exe, title, full)
	d.setAutoHiddenState(hide, reason)
}

func (d *moyuDesktopUI) hideFloat() {
	d.trackingLeave = false
	d.stopFadeTimer()
	if isWindowVisible(d.floatHwnd) {
		winCall(user32Mod, "ShowWindow", d.floatHwnd, swHide)
	}
}

func (d *moyuDesktopUI) createTaskbarWindow() uintptr {
	if d.clsName == nil {
		return 0
	}
	titleTB, _ := windows.UTF16PtrFromString("FLMoyuTaskbar")
	d.taskbarHwnd = winCall(user32Mod, "CreateWindowExW",
		wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(d.clsName)), uintptr(unsafe.Pointer(titleTB)),
		wsPopup,
		0, 0, 240, 36, 0, 0, d.hInst, 0,
	)
	setWindowDisplayAffinity(d.taskbarHwnd, d.cfg.ExcludeFromCapture)
	return d.taskbarHwnd
}

// destroyTaskbarWindow tears down the layered taskbar child cleanly to avoid Win11
// DWM composition visual loss across SetParent round-trips.
func (d *moyuDesktopUI) destroyTaskbarWindow() {
	hwnd := d.taskbarHwnd
	d.taskbarHwnd = 0
	wasAttached := d.attachedTrayHwnd != 0
	d.attachedTrayHwnd = 0
	if hwnd != 0 && isWindow(hwnd) {
		if isWindowVisible(hwnd) {
			winCall(user32Mod, "ShowWindow", hwnd, swHide)
		}
		if wasAttached {
			detachFromTaskbar(hwnd)
		}
		winCall(user32Mod, "DestroyWindow", hwnd)
	}
	if d.taskbarSurf != nil {
		d.taskbarSurf.close()
		d.taskbarSurf = nil
	}
}

func (d *moyuDesktopUI) syncWindows(force bool) {
	if d.bossHidden.Load() || d.autoHidden.Load() {
		d.hideFloat()
		d.destroyTaskbarWindow()
		return
	}
	if d.cfg.ShowFloat {
		d.paintFloat(force)
	} else {
		d.hideFloat()
	}
	if d.cfg.ShowTaskbar {
		d.paintTaskbar()
	} else {
		d.destroyTaskbarWindow()
	}
}

func (d *moyuDesktopUI) paintFloat(forceAffinity bool) {
	if d.floatHwnd == 0 {
		return
	}
	scale := uiScaleForWindow(d.floatHwnd)
	sz := measureFloatSize(d.cfg, scale)
	resized := d.floatSurf == nil || d.floatSurf.w != sz.w || d.floatSurf.h != sz.h
	if resized {
		if d.floatSurf != nil {
			d.floatSurf.close()
		}
		s, err := newLayeredSurface(sz.w, sz.h)
		if err != nil {
			return
		}
		d.floatSurf = s
		d.floatSize = image.Pt(sz.w, sz.h)
	}

	if !d.floatHasPos {
		work := workAreaForWindow(d.floatHwnd)
		margin := dip(24, scale)
		d.floatPos = image.Pt(work.Max.X-sz.w-margin, work.Max.Y-sz.h-margin)
		d.floatHasPos = true
	} else if !d.dragging {
		curRect := image.Rect(d.floatPos.X, d.floatPos.Y, d.floatPos.X+sz.w, d.floatPos.Y+sz.h)
		work := workAreaForRect(curRect)
		d.floatPos = clampToWorkArea(d.floatPos, sz.w, sz.h, work)
	}

	setWindowExStyleBit(d.floatHwnd, wsExTransparent, d.cfg.ClickThrough)
	if resized || forceAffinity {
		setWindowDisplayAffinity(d.floatHwnd, d.cfg.ExcludeFromCapture)
	}

	d.targetOpacity = computeTargetOpacity(d.cfg, d.hovered || d.dragging)
	if !isWindowVisible(d.floatHwnd) {
		d.currentOpacity = d.targetOpacity
	}

	renderFloatSurface(d.floatSurf, d.cfg, d.theme, d.lang, d.content, scale)
	d.floatSurf.presentWithAlpha(d.floatHwnd, d.floatPos, opacityToByte(d.currentOpacity))
	if !isWindowVisible(d.floatHwnd) {
		winCall(user32Mod, "ShowWindow", d.floatHwnd, swShowNA)
	}
	winCall(user32Mod, "SetWindowPos", d.floatHwnd, hwndTopmost,
		uintptr(d.floatPos.X), uintptr(d.floatPos.Y), uintptr(sz.w), uintptr(sz.h),
		swpNoActivate|swpShowWindow,
	)
}

func (d *moyuDesktopUI) paintTaskbar() {
	tb := probeTaskbar()
	if !tb.valid || tb.autoHidden {
		if d.taskbarHwnd != 0 && isWindowVisible(d.taskbarHwnd) {
			winCall(user32Mod, "ShowWindow", d.taskbarHwnd, swHide)
		}
		return
	}

	if d.taskbarHwnd != 0 && (!isWindow(d.taskbarHwnd) || (d.attachedTrayHwnd != 0 && d.attachedTrayHwnd != tb.hwnd)) {
		d.destroyTaskbarWindow()
	}
	if d.taskbarHwnd == 0 {
		if d.createTaskbarWindow() == 0 {
			return
		}
	}

	newlyAttached := false
	if d.attachedTrayHwnd != tb.hwnd {
		if attachToTaskbar(d.taskbarHwnd, tb.hwnd) {
			d.attachedTrayHwnd = tb.hwnd
			newlyAttached = true
		}
	}
	setWindowDisplayAffinity(d.taskbarHwnd, d.cfg.ExcludeFromCapture)

	w, h := measureTaskbarSize(d.cfg, tb)
	if d.taskbarSurf == nil || d.taskbarSurf.w != w || d.taskbarSurf.h != h {
		if d.taskbarSurf != nil {
			d.taskbarSurf.close()
		}
		s, err := newLayeredSurface(w, h)
		if err != nil {
			return
		}
		d.taskbarSurf = s
	}

	rect := computeTaskbarWidgetRect(tb, w, h, d.cfg.TaskbarOffsetX)
	renderTaskbarSurface(d.taskbarSurf, d.cfg, tb, d.lang, d.content)

	if d.attachedTrayHwnd == tb.hwnd {
		relX := rect.Min.X - tb.barRect.Min.X
		relY := rect.Min.Y - tb.barRect.Min.Y
		wasVisible := isWindowVisible(d.taskbarHwnd)
		winCall(user32Mod, "SetWindowPos", d.taskbarHwnd, hwndTop,
			uintptr(relX), uintptr(relY), uintptr(w), uintptr(h),
			swpNoActivate|swpFrameChanged,
		)
		d.taskbarSurf.presentInPlace(d.taskbarHwnd, 255)
		if !wasVisible {
			winCall(user32Mod, "ShowWindow", d.taskbarHwnd, swShowNA)
			if newlyAttached {
				d.taskbarSurf.presentInPlace(d.taskbarHwnd, 255)
			}
		}
		ensureTopTaskbarChild(d.taskbarHwnd, tb.hwnd)
	} else {
		d.taskbarSurf.presentWithAlpha(d.taskbarHwnd, rect.Min, 255)
		if !isWindowVisible(d.taskbarHwnd) {
			winCall(user32Mod, "ShowWindow", d.taskbarHwnd, swShowNA)
		}
		winCall(user32Mod, "SetWindowPos", d.taskbarHwnd, hwndTopmost,
			uintptr(rect.Min.X), uintptr(rect.Min.Y), uintptr(w), uintptr(h),
			swpNoActivate|swpShowWindow,
		)
	}
}

func (d *moyuDesktopUI) showContextMenu(hwnd uintptr) {
	setNativeMenuTheme(d.theme.Dark)
	menu := winCall(user32Mod, "CreatePopupMenu")
	if menu == 0 {
		return
	}
	defer winCall(user32Mod, "DestroyMenu", menu)

	appendItem := func(id uintptr, label string, checked bool) {
		flags := uintptr(mfString)
		if checked {
			flags |= mfChecked
		}
		u16, _ := windows.UTF16PtrFromString(label)
		winCall(user32Mod, "AppendMenuW", menu, flags, id, uintptr(unsafe.Pointer(u16)))
	}
	appendSep := func() {
		winCall(user32Mod, "AppendMenuW", menu, mfSeparator, 0, 0)
	}

	l := d.lang
	appendItem(moyuMenuBossHide, tr(l, "老板键隐身", "老闆鍵隱身", "Boss Key Hide"), false)
	appendSep()
	appendItem(moyuMenuNextPage, tr(l, "下一行", "下一行", "Next Line"), false)
	appendItem(moyuMenuPrevPage, tr(l, "上一行", "上一行", "Previous Line"), false)
	appendItem(moyuMenuNextChapter, tr(l, "下一章", "下一章", "Next Chapter"), false)
	appendItem(moyuMenuPrevChapter, tr(l, "上一章", "上一章", "Previous Chapter"), false)
	appendItem(moyuMenuOpenReaderTOC, tr(l, "章节目录与跳转", "章節目錄與跳轉", "Chapters & Jump"), false)
	appendSep()
	appendItem(moyuMenuModeReader, tr(l, "模式：小说阅读", "模式：小說閱讀", "Mode: Reader"), d.cfg.FloatMode == floatModeReader)
	appendItem(moyuMenuModeCountdown, tr(l, "模式：倒计时", "模式：倒數計時", "Mode: Countdown"), d.cfg.FloatMode == floatModeCountdown)
	appendItem(moyuMenuModeFeed, tr(l, "模式：热榜", "模式：熱榜", "Mode: Feeds"), d.cfg.FloatMode == floatModeFeed)
	appendSep()
	appendItem(moyuMenuStyleTransparent, tr(l, "皮肤：极简透明", "皮膚：極簡透明", "Style: Transparent"), d.cfg.FloatStyle == floatStyleTransparent)
	appendItem(moyuMenuStyleCodeLog, tr(l, "皮肤：代码日志", "皮膚：代碼日誌", "Style: Code Log"), d.cfg.FloatStyle == floatStyleCodeLog)
	appendItem(moyuMenuStyleCard, tr(l, "皮肤：主题卡片", "皮膚：主題卡片", "Style: Card"), d.cfg.FloatStyle == floatStyleCard)
	appendSep()
	appendItem(moyuMenuToggleClick, tr(l, "鼠标穿透", "滑鼠穿透", "Click-Through"), d.cfg.ClickThrough)
	appendItem(moyuMenuToggleLock, tr(l, "锁定位置", "鎖定位置", "Lock Position"), d.cfg.LockPosition)
	appendItem(moyuMenuToggleTaskbar, tr(l, "任务栏内嵌", "工作列內嵌", "Taskbar Embed"), d.cfg.ShowTaskbar)
	appendSep()
	appendItem(moyuMenuOpenHub, tr(l, "打开摸鱼面板", "開啟摸魚面板", "Open Moyu Hub"), false)
	appendItem(moyuMenuOpenSettings, tr(l, "打开设置", "開啟設定", "Open Settings"), false)

	var pt winPoint
	winCall(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
	owner := hwnd
	if hwnd == d.taskbarHwnd && d.msgHwnd != 0 {
		owner = d.msgHwnd
	}
	winCall(user32Mod, "SetForegroundWindow", owner)
	cmd := winCall(user32Mod, "TrackPopupMenuEx", menu, tpmRightButton|tpmReturnCmd|tpmNonotify, uintptr(pt.X), uintptr(pt.Y), owner, 0)
	d.handleMenuCommand(hwnd, cmd)
}

func (d *moyuDesktopUI) handleMenuCommand(hwnd, cmd uintptr) {
	notifySetting := func(key string, val any) {
		if d.cb.OnToggleSetting != nil {
			go d.cb.OnToggleSetting(key, val)
		}
	}

	switch cmd {
	case moyuMenuBossHide:
		if d.cb.OnBossKey != nil {
			go d.cb.OnBossKey()
		} else {
			d.SetBossHidden(true)
		}
	case moyuMenuNextPage:
		if d.cb.OnNextPage != nil {
			go d.cb.OnNextPage()
		}
	case moyuMenuPrevPage:
		if d.cb.OnPrevPage != nil {
			go d.cb.OnPrevPage()
		}
	case moyuMenuNextChapter:
		if d.cb.OnNextChapter != nil {
			go d.cb.OnNextChapter()
		}
	case moyuMenuPrevChapter:
		if d.cb.OnPrevChapter != nil {
			go d.cb.OnPrevChapter()
		}
	case moyuMenuOpenReaderTOC:
		if d.cb.OnOpenReaderTOC != nil {
			go d.cb.OnOpenReaderTOC(hwnd)
		}
	case moyuMenuModeReader:
		d.cfg.FloatMode = floatModeReader
		notifySetting("floatMode", floatModeReader)
	case moyuMenuModeCountdown:
		d.cfg.FloatMode = floatModeCountdown
		notifySetting("floatMode", floatModeCountdown)
	case moyuMenuModeFeed:
		d.cfg.FloatMode = floatModeFeed
		notifySetting("floatMode", floatModeFeed)
	case moyuMenuStyleTransparent:
		d.cfg.FloatStyle = floatStyleTransparent
		d.syncWindows(true)
		notifySetting("floatStyle", floatStyleTransparent)
	case moyuMenuStyleCodeLog:
		d.cfg.FloatStyle = floatStyleCodeLog
		d.syncWindows(true)
		notifySetting("floatStyle", floatStyleCodeLog)
	case moyuMenuStyleCard:
		d.cfg.FloatStyle = floatStyleCard
		d.syncWindows(true)
		notifySetting("floatStyle", floatStyleCard)
	case moyuMenuToggleClick:
		d.cfg.ClickThrough = !d.cfg.ClickThrough
		d.syncWindows(false)
		notifySetting("clickThrough", d.cfg.ClickThrough)
	case moyuMenuToggleLock:
		d.cfg.LockPosition = !d.cfg.LockPosition
		notifySetting("lockPosition", d.cfg.LockPosition)
	case moyuMenuToggleTaskbar:
		d.cfg.ShowTaskbar = !d.cfg.ShowTaskbar
		d.updateActiveFlag()
		d.syncTimers()
		d.syncWindows(true)
		notifySetting("showTaskbar", d.cfg.ShowTaskbar)
	case moyuMenuOpenHub:
		if d.cb.OnOpenView != nil {
			go d.cb.OnOpenView(hwnd, viewIDHub)
		}
	case moyuMenuOpenSettings:
		if d.cb.OnOpenView != nil {
			go d.cb.OnOpenView(hwnd, viewIDSettings)
		}
	}
}

func moyuWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	d := globalMoyuDesktop.Load()
	if d == nil {
		return winCall(user32Mod, "DefWindowProcW", hwnd, uintptr(msg), wParam, lParam)
	}

	if d.taskbarMsgID != 0 && msg == d.taskbarMsgID {
		invalidateTaskbarPrefCache()
		d.destroyTaskbarWindow()
		d.syncWindows(true)
		return 0
	}

	switch msg {
	case moyuMsgRunTask:
		d.drainTasks()
		return 0
	case wmTimer:
		switch wParam {
		case moyuTimerWatchID:
			d.onWatchTick()
		case moyuTimerMeetingID:
			d.checkMeetingAutoHide()
		case moyuTimerFadeID:
			d.onFadeTick()
		}
		return 0
	case wmDisplayChange, wmSettingChange, wmDpiChanged:
		invalidateTaskbarPrefCache()
		d.syncWindows(true)
		return 0
	case wmLButtonDown:
		if hwnd == d.floatHwnd && !d.cfg.LockPosition && !d.cfg.ClickThrough {
			pt := cursorPos()
			d.dragging = true
			d.dragOffset = image.Pt(pt.X-d.floatPos.X, pt.Y-d.floatPos.Y)
			winCall(user32Mod, "SetCapture", hwnd)
		}
		return 0
	case wmMouseMove:
		if hwnd == d.floatHwnd {
			if !d.trackingLeave {
				trackMouseLeave(hwnd)
				d.trackingLeave = true
			}
			if !d.hovered {
				d.hovered = true
				d.updateFadeTarget(false)
			}
			if d.dragging {
				pt := cursorPos()
				next := image.Pt(pt.X-d.dragOffset.X, pt.Y-d.dragOffset.Y)
				curRect := image.Rect(next.X, next.Y, next.X+d.floatSize.X, next.Y+d.floatSize.Y)
				work := workAreaForRect(curRect)
				d.floatPos = clampToWorkArea(next, d.floatSize.X, d.floatSize.Y, work)
				if d.floatSurf != nil {
					d.floatSurf.presentWithAlpha(hwnd, d.floatPos, opacityToByte(d.currentOpacity))
				}
				winCall(user32Mod, "SetWindowPos", hwnd, hwndTopmost,
					uintptr(d.floatPos.X), uintptr(d.floatPos.Y), 0, 0,
					swpNoSize|swpNoActivate,
				)
			}
		}
		return 0
	case wmMouseLeave:
		if hwnd == d.floatHwnd {
			d.trackingLeave = false
			if !d.dragging && d.hovered {
				d.hovered = false
				d.updateFadeTarget(false)
			}
		}
		return 0
	case wmLButtonUp:
		if hwnd == d.floatHwnd && d.dragging {
			d.dragging = false
			winCall(user32Mod, "ReleaseCapture")
			st := placementState{
				HasPosition: true,
				X:           d.floatPos.X,
				Y:           d.floatPos.Y,
			}
			savePlacementState(d.dataDir, st)
		}
		return 0
	case wmCaptureChanged:
		if hwnd == d.floatHwnd && d.dragging {
			d.dragging = false
		}
		return 0
	case wmMouseWheel:
		delta := int16(uint16(wParam >> 16))
		if delta > 0 && d.cb.OnPrevPage != nil {
			go d.cb.OnPrevPage()
		} else if delta < 0 && d.cb.OnNextPage != nil {
			go d.cb.OnNextPage()
		}
		return 0
	case wmLButtonDblClk:
		if d.cb.OnOpenView != nil {
			go d.cb.OnOpenView(hwnd, viewIDHub)
		}
		return 0
	case wmRButtonUp:
		d.showContextMenu(hwnd)
		return 0
	case wmDestroy:
		if hwnd == d.taskbarHwnd {
			d.taskbarHwnd = 0
			d.attachedTrayHwnd = 0
		}
		if hwnd == d.msgHwnd {
			winCall(user32Mod, "KillTimer", hwnd, moyuTimerWatchID)
			winCall(user32Mod, "KillTimer", hwnd, moyuTimerMeetingID)
			winCall(user32Mod, "KillTimer", hwnd, moyuTimerFadeID)
			winCall(user32Mod, "PostQuitMessage", 0)
		}
		return 0
	}
	return winCall(user32Mod, "DefWindowProcW", hwnd, uintptr(msg), wParam, lParam)
}
