//go:build windows

package main

import (
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
	"golang.org/x/sys/windows"
)

const (
	timerTickID          = 1
	msgRunTask           = wmApp + 11
	menuCmdOpenDashboard = 1001
	menuCmdStyleCard     = 1002
	menuCmdStyleCompact  = 1003
	menuCmdStyleGraph    = 1004
	menuCmdToggleFloat   = 1005
	menuCmdToggleTaskbar = 1006
	menuCmdToggleLock    = 1007
	menuCmdToggleClick     = 1008
	menuCmdToggleFS        = 1009
	menuCmdHideAll         = 1010
	menuCmdInstallDriver   = 1011
	menuCmdUninstallDriver = 1012
)

type desktopCallbacks struct {
	onSettingToggle   func(key string, value any)
	onOpenDashboard   func()
	onSampleTick      func(snap Snapshot)
	onInstallDriver   func()
	onUninstallDriver func()
}

type desktopUI struct {
	mu          sync.Mutex
	tasks       []func()
	ready       chan struct{}
	closed      atomic.Bool
	threadID    uint32
	msgHwnd     uintptr
	floatHwnd   uintptr
	taskbarHwnd uintptr

	floatSurf    *layeredSurface
	taskbarSurf  *layeredSurface
	floatPos     image.Point
	floatHasPos  bool
	floatSize    image.Point
	floatMat     string
	taskbarRect  image.Rectangle
	taskbarMsgID uint32

	dragging   bool
	dragOffset image.Point

	cfg       Config
	theme     pluginsdk.Theme
	dataDir   string
	collector *Collector
	cb        desktopCallbacks
	gp        *gdiplusSession

	activeFlag atomic.Bool
	hasViews   atomic.Bool
}

var (
	globalDesktopMu sync.Mutex
	globalDesktop   *desktopUI
)

func newDesktopUI(collector *Collector, cb desktopCallbacks) *desktopUI {
	d := &desktopUI{
		ready:     make(chan struct{}),
		cfg:       DefaultConfig(),
		theme:     defaultPluginTheme(),
		collector: collector,
		cb:        cb,
	}
	go d.runLoop()
	<-d.ready
	return d
}

func (d *desktopUI) post(fn func()) {
	if d == nil || d.closed.Load() {
		return
	}
	d.mu.Lock()
	d.tasks = append(d.tasks, fn)
	hwnd := d.msgHwnd
	d.mu.Unlock()
	if hwnd != 0 {
		call(user32Mod, "PostMessageW", hwnd, msgRunTask, 0, 0)
	}
}

func (d *desktopUI) HasActivity() bool {
	return d.activeFlag.Load() || d.hasViews.Load()
}

func (d *desktopUI) SetHasViews(v bool) {
	d.hasViews.Store(v)
}

func (d *desktopUI) SetDataDir(dir string) {
	d.post(func() {
		d.dataDir = dir
		if !d.floatHasPos {
			st := loadPlacementState(dir)
			if st.HasPosition {
				d.floatPos = image.Pt(st.X, st.Y)
				d.floatHasPos = true
			}
		}
		d.syncWindows(true)
	})
}

func (d *desktopUI) ApplyConfig(cfg Config) {
	d.post(func() {
		prevInterval := d.cfg.RefreshMs
		d.cfg = cfg
		d.activeFlag.Store(cfg.ShowFloat || cfg.ShowTaskbar)
		if prevInterval != cfg.RefreshMs && d.msgHwnd != 0 {
			call(user32Mod, "SetTimer", d.msgHwnd, timerTickID, uintptr(max(250, cfg.RefreshMs)), 0)
		}
		d.syncWindows(true)
	})
}

func (d *desktopUI) ApplyTheme(t pluginsdk.Theme) {
	d.post(func() {
		d.theme = t
		d.syncWindows(true)
	})
}

func (d *desktopUI) Close() {
	if d == nil || !d.closed.CompareAndSwap(false, true) {
		return
	}
	d.mu.Lock()
	hwnd := d.msgHwnd
	d.mu.Unlock()
	if hwnd != 0 {
		call(user32Mod, "PostMessageW", hwnd, wmDestroy, 0, 0)
	}
}

func (d *desktopUI) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Ensure per-monitor DPI awareness V2 so coordinates & fonts stay razor sharp.
	call(user32Mod, "SetProcessDpiAwarenessContext", ^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)

	d.gp = startGdiplus()
	defer func() {
		if d.floatSurf != nil {
			d.floatSurf.close()
		}
		if d.taskbarSurf != nil {
			d.taskbarSurf.close()
		}
		if d.floatHwnd != 0 {
			call(user32Mod, "DestroyWindow", d.floatHwnd)
		}
		if d.taskbarHwnd != 0 {
			call(user32Mod, "DestroyWindow", d.taskbarHwnd)
		}
		if d.gp != nil {
			d.gp.close()
		}
	}()

	globalDesktopMu.Lock()
	globalDesktop = d
	globalDesktopMu.Unlock()

	hInst := call(kernel32Mod, "GetModuleHandleW", 0)
	className, _ := windows.UTF16PtrFromString("FluentLauncherMonitorWnd")
	wndProc := syscall.NewCallback(monitorWndProc)
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0008, // CS_DBLCLKS
		WndProc:   wndProc,
		Instance:  hInst,
		Cursor:    call(user32Mod, "LoadCursorW", 0, 32512), // IDC_ARROW
		ClassName: className,
	}
	call(user32Mod, "RegisterClassExW", uintptr(unsafe.Pointer(&wc)))

	tbCreatedStr, _ := windows.UTF16PtrFromString("TaskbarCreated")
	d.taskbarMsgID = uint32(call(user32Mod, "RegisterWindowMessageW", uintptr(unsafe.Pointer(tbCreatedStr))))

	// Message-only controller window.
	titleMsg, _ := windows.UTF16PtrFromString("FLMonitorCtrl")
	d.msgHwnd = call(user32Mod, "CreateWindowExW",
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleMsg)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0,
	)

	// Floating transparent window.
	titleFloat, _ := windows.UTF16PtrFromString("FLMonitorFloat")
	d.floatHwnd = call(user32Mod, "CreateWindowExW",
		wsExTopmost|wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleFloat)),
		wsPopup,
		0, 0, 220, 140, 0, 0, hInst, 0,
	)

	// Taskbar embedded transparent window.
	titleTB, _ := windows.UTF16PtrFromString("FLMonitorTaskbar")
	d.taskbarHwnd = call(user32Mod, "CreateWindowExW",
		wsExTopmost|wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleTB)),
		wsPopup,
		0, 0, 150, 40, 0, 0, hInst, 0,
	)

	d.activeFlag.Store(d.cfg.ShowFloat || d.cfg.ShowTaskbar)
	call(user32Mod, "SetTimer", d.msgHwnd, timerTickID, uintptr(max(250, d.cfg.RefreshMs)), 0)
	close(d.ready)

	// Initial warm-up sample so first paint shows real numbers quickly.
	d.onTimerTick()

	var msg winMsg
	for {
		r := call(user32Mod, "GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		call(user32Mod, "TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		call(user32Mod, "DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}

func (d *desktopUI) drainTasks() {
	d.mu.Lock()
	batch := d.tasks
	d.tasks = nil
	d.mu.Unlock()
	for _, fn := range batch {
		fn()
	}
}

func (d *desktopUI) onTimerTick() {
	wantFloat := d.cfg.ShowFloat
	wantTaskbar := d.cfg.ShowTaskbar
	wantViews := d.hasViews.Load()
	if !wantFloat && !wantTaskbar && !wantViews {
		d.hideWidget(d.floatHwnd)
		d.hideWidget(d.taskbarHwnd)
		return
	}

	snap, hist := d.collector.Sample(d.cfg, wantViews)
	if d.cb.onSampleTick != nil {
		d.cb.onSampleTick(snap)
	}

	if d.cfg.HideOnFullscreen && isFullscreenActive(d.floatHwnd, d.taskbarHwnd) {
		d.hideWidget(d.floatHwnd)
		d.hideWidget(d.taskbarHwnd)
		return
	}

	if wantFloat {
		d.paintFloat(snap, hist.CPU.Slice(), hist.GPU.Slice(), hist.NetDown.Slice(), false)
	} else {
		d.hideWidget(d.floatHwnd)
	}

	if wantTaskbar {
		d.paintTaskbar(snap)
	} else {
		d.hideWidget(d.taskbarHwnd)
	}
}

func (d *desktopUI) syncWindows(forceMaterial bool) {
	if !d.cfg.ShowFloat {
		d.hideWidget(d.floatHwnd)
	}
	if !d.cfg.ShowTaskbar {
		d.hideWidget(d.taskbarHwnd)
	}
	if !d.cfg.ShowFloat && !d.cfg.ShowTaskbar {
		return
	}
	snap, cpuH, gpuH, netH := d.collector.Latest(d.cfg, false)
	if d.cfg.HideOnFullscreen && isFullscreenActive(d.floatHwnd, d.taskbarHwnd) {
		d.hideWidget(d.floatHwnd)
		d.hideWidget(d.taskbarHwnd)
		return
	}
	if d.cfg.ShowFloat {
		d.paintFloat(snap, cpuH, gpuH, netH, forceMaterial)
	}
	if d.cfg.ShowTaskbar {
		d.paintTaskbar(snap)
	}
}

func (d *desktopUI) hideWidget(hwnd uintptr) {
	if isWindowVisible(hwnd) {
		call(user32Mod, "ShowWindow", hwnd, swHide)
	}
}

func (d *desktopUI) paintFloat(snap Snapshot, cpuH, gpuH, netH []float64, forceMaterial bool) {
	if d.floatHwnd == 0 {
		return
	}
	scale := uiScaleForWindow(d.floatHwnd)
	sz := measureFloatSize(d.cfg, snap, scale)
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

	work := workAreaForWindow(d.floatHwnd)
	if !d.floatHasPos {
		margin := dip(20, scale)
		d.floatPos = image.Pt(work.Max.X-sz.w-margin, work.Max.Y-sz.h-margin)
		d.floatHasPos = true
	} else if !d.dragging {
		d.floatPos = clampToWorkArea(d.floatPos, sz.w, sz.h, work)
	}

	setWindowExStyleBit(d.floatHwnd, wsExTransparent, d.cfg.ClickThrough)

	if resized || forceMaterial {
		radius := dip(int(max(6, d.theme.Radius)), scale)
		if d.cfg.FloatStyle == StyleCompact {
			radius = sz.h / 2
		}
		d.floatMat = applyWindowMaterial(d.floatHwnd, sz.w, sz.h, radius, d.theme, d.cfg)
	}

	renderFloatSurface(d.floatSurf, d.cfg, d.theme, d.floatMat, snap, cpuH, gpuH, netH, scale)
	d.floatSurf.present(d.floatHwnd, d.floatPos)
	if !isWindowVisible(d.floatHwnd) {
		call(user32Mod, "ShowWindow", d.floatHwnd, swShowNA)
	}
	call(user32Mod, "SetWindowPos", d.floatHwnd, hwndTopmost,
		uintptr(d.floatPos.X), uintptr(d.floatPos.Y), uintptr(sz.w), uintptr(sz.h),
		swpNoActivate|swpShowWindow,
	)
}

func (d *desktopUI) paintTaskbar(snap Snapshot) {
	if d.taskbarHwnd == 0 {
		return
	}
	tb := probeTaskbar()
	if !tb.valid || tb.autoHidden {
		d.hideWidget(d.taskbarHwnd)
		return
	}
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
	d.taskbarRect = rect
	renderTaskbarSurface(d.taskbarSurf, d.cfg, tb, snap)
	d.taskbarSurf.present(d.taskbarHwnd, rect.Min)
	if !isWindowVisible(d.taskbarHwnd) {
		call(user32Mod, "ShowWindow", d.taskbarHwnd, swShowNA)
	}
	// Keep anchored above the taskbar without stealing focus.
	call(user32Mod, "SetWindowPos", d.taskbarHwnd, hwndTopmost,
		uintptr(rect.Min.X), uintptr(rect.Min.Y), uintptr(w), uintptr(h),
		swpNoActivate|swpShowWindow,
	)
}

func (d *desktopUI) showContextMenu(hwnd uintptr) {
	setNativeMenuTheme(d.theme.Dark)
	menu := call(user32Mod, "CreatePopupMenu")
	if menu == 0 {
		return
	}
	defer call(user32Mod, "DestroyMenu", menu)

	appendItem := func(id uintptr, label string, checked bool) {
		flags := uintptr(mfString)
		if checked {
			flags |= mfChecked
		}
		u16, _ := windows.UTF16PtrFromString(label)
		call(user32Mod, "AppendMenuW", menu, flags, id, uintptr(unsafe.Pointer(u16)))
	}
	appendSep := func() {
		call(user32Mod, "AppendMenuW", menu, mfSeparator, 0, 0)
	}

	appendItem(menuCmdOpenDashboard, "打开任务管理器", false)
	appendSep()
	appendItem(menuCmdStyleCard, "风格：现代卡片", d.cfg.FloatStyle == StyleCard)
	appendItem(menuCmdStyleCompact, "风格：极简胶囊", d.cfg.FloatStyle == StyleCompact)
	appendItem(menuCmdStyleGraph, "风格：折线仪表", d.cfg.FloatStyle == StyleGraph)
	appendSep()
	appendItem(menuCmdToggleFloat, "显示桌面悬浮窗", d.cfg.ShowFloat)
	appendItem(menuCmdToggleTaskbar, "内嵌到任务栏", d.cfg.ShowTaskbar)
	appendSep()
	appendItem(menuCmdToggleLock, "锁定悬浮窗位置", d.cfg.LockPosition)
	appendItem(menuCmdToggleClick, "悬浮窗鼠标穿透", d.cfg.ClickThrough)
	appendItem(menuCmdToggleFS, "全屏应用时自动隐藏", d.cfg.HideOnFullscreen)
	appendSep()
	snap, _, _, _ := d.collector.Latest(d.cfg, false)
	if !snap.Temp.PawnIOActive {
		appendItem(menuCmdInstallDriver, "一键安装 CPU 温度驱动 (PawnIO)...", false)
	} else {
		appendItem(menuCmdUninstallDriver, "卸载 CPU 温度驱动 (PawnIO)...", false)
	}
	appendSep()
	appendItem(menuCmdHideAll, "隐藏全部监控", false)

	var pt winPoint
	call(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
	call(user32Mod, "SetForegroundWindow", hwnd)
	cmd := call(user32Mod, "TrackPopupMenuEx", menu, tpmRightButton|tpmReturnCmd|tpmNonotify, uintptr(pt.X), uintptr(pt.Y), hwnd, 0)

	notifySetting := func(key string, val any) {
		if d.cb.onSettingToggle != nil {
			go d.cb.onSettingToggle(key, val)
		}
	}

	switch cmd {
	case menuCmdOpenDashboard:
		if d.cb.onOpenDashboard != nil {
			go d.cb.onOpenDashboard()
		}
	case menuCmdStyleCard:
		d.cfg.FloatStyle = StyleCard
		d.syncWindows(true)
		notifySetting("floatStyle", StyleCard)
	case menuCmdStyleCompact:
		d.cfg.FloatStyle = StyleCompact
		d.syncWindows(true)
		notifySetting("floatStyle", StyleCompact)
	case menuCmdStyleGraph:
		d.cfg.FloatStyle = StyleGraph
		d.syncWindows(true)
		notifySetting("floatStyle", StyleGraph)
	case menuCmdToggleFloat:
		d.cfg.ShowFloat = !d.cfg.ShowFloat
		d.activeFlag.Store(d.cfg.ShowFloat || d.cfg.ShowTaskbar)
		d.syncWindows(true)
		notifySetting("showFloat", d.cfg.ShowFloat)
	case menuCmdToggleTaskbar:
		d.cfg.ShowTaskbar = !d.cfg.ShowTaskbar
		d.activeFlag.Store(d.cfg.ShowFloat || d.cfg.ShowTaskbar)
		d.syncWindows(true)
		notifySetting("showTaskbar", d.cfg.ShowTaskbar)
	case menuCmdToggleLock:
		d.cfg.LockPosition = !d.cfg.LockPosition
		d.syncWindows(false)
		notifySetting("lockPosition", d.cfg.LockPosition)
	case menuCmdToggleClick:
		d.cfg.ClickThrough = !d.cfg.ClickThrough
		d.syncWindows(false)
		notifySetting("clickThrough", d.cfg.ClickThrough)
	case menuCmdToggleFS:
		d.cfg.HideOnFullscreen = !d.cfg.HideOnFullscreen
		d.syncWindows(false)
		notifySetting("hideOnFullscreen", d.cfg.HideOnFullscreen)
	case menuCmdInstallDriver:
		if d.cb.onInstallDriver != nil {
			go d.cb.onInstallDriver()
		}
	case menuCmdUninstallDriver:
		if d.cb.onUninstallDriver != nil {
			go d.cb.onUninstallDriver()
		}
	case menuCmdHideAll:
		d.cfg.ShowFloat = false
		d.cfg.ShowTaskbar = false
		d.activeFlag.Store(false)
		d.syncWindows(false)
		notifySetting("showFloat", false)
		notifySetting("showTaskbar", false)
	}
}

func monitorWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	globalDesktopMu.Lock()
	d := globalDesktop
	globalDesktopMu.Unlock()
	if d == nil {
		return call(user32Mod, "DefWindowProcW", hwnd, uintptr(msg), wParam, lParam)
	}

	if d.taskbarMsgID != 0 && msg == d.taskbarMsgID {
		// Explorer restarted; reposition taskbar widget after a short beat.
		d.syncWindows(true)
		return 0
	}

	switch msg {
	case msgRunTask:
		d.drainTasks()
		return 0
	case wmTimer:
		if wParam == timerTickID {
			d.onTimerTick()
		}
		return 0
	case wmDisplayChange, wmSettingChange, wmDpiChanged:
		d.syncWindows(true)
		return 0
	case wmLButtonDown:
		if hwnd == d.floatHwnd && !d.cfg.LockPosition && !d.cfg.ClickThrough {
			var pt winPoint
			call(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
			d.dragging = true
			d.dragOffset = image.Pt(int(pt.X)-d.floatPos.X, int(pt.Y)-d.floatPos.Y)
			call(user32Mod, "SetCapture", hwnd)
		}
		return 0
	case wmMouseMove:
		if hwnd == d.floatHwnd && d.dragging {
			var pt winPoint
			call(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
			next := image.Pt(int(pt.X)-d.dragOffset.X, int(pt.Y)-d.dragOffset.Y)
			work := workAreaForWindow(hwnd)
			d.floatPos = clampToWorkArea(next, d.floatSize.X, d.floatSize.Y, work)
			if d.floatSurf != nil {
				d.floatSurf.present(hwnd, d.floatPos)
			}
			call(user32Mod, "SetWindowPos", hwnd, hwndTopmost,
				uintptr(d.floatPos.X), uintptr(d.floatPos.Y), 0, 0,
				swpNoSize|swpNoActivate,
			)
		}
		return 0
	case wmLButtonUp:
		if hwnd == d.floatHwnd && d.dragging {
			d.dragging = false
			call(user32Mod, "ReleaseCapture")
			savePlacementState(d.dataDir, WindowPlacementState{
				HasPosition: true,
				X:           d.floatPos.X,
				Y:           d.floatPos.Y,
			})
		}
		return 0
	case wmLButtonDblClk:
		if d.cb.onOpenDashboard != nil {
			go d.cb.onOpenDashboard()
		}
		return 0
	case wmRButtonUp:
		d.showContextMenu(hwnd)
		return 0
	case wmDestroy:
		if hwnd == d.msgHwnd {
			call(user32Mod, "KillTimer", hwnd, timerTickID)
			call(user32Mod, "PostQuitMessage", 0)
		}
		return 0
	}
	return call(user32Mod, "DefWindowProcW", hwnd, uintptr(msg), wParam, lParam)
}
