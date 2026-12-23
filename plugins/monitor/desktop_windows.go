//go:build windows

package main

import (
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
	"golang.org/x/sys/windows"
)

const (
	timerTickID             = 1
	timerWatchID            = 2
	msgRunTask              = wmApp + 11
	menuCmdOpenDashboard    = 1001
	menuCmdStyleCard        = 1002
	menuCmdStyleCompact     = 1003
	menuCmdStyleGraph       = 1004
	menuCmdToggleFloat      = 1005
	menuCmdToggleTaskbar    = 1006
	menuCmdToggleHover      = 1007
	menuCmdToggleLock       = 1008
	menuCmdToggleClick      = 1009
	menuCmdToggleFS         = 1010
	menuCmdHideAll          = 1011
	menuCmdOpenTaskMgr      = 1012
	menuCmdOpenSettings     = 1013
)

type desktopCallbacks struct {
	onSettingToggle func(key string, value any)
	onSettingsBatch func(updates map[string]any)
	onOpenView      func(hwnd uintptr, viewID string)
	onOpenTaskMgr   func()
	onSampleTick    func(snap Snapshot)
}

type desktopUI struct {
	mu          sync.Mutex
	tasks       []func()
	pendingCfg  *Config
	ready       chan struct{}
	closed      atomic.Bool
	hInst       uintptr
	className   *uint16
	msgHwnd     uintptr
	floatHwnd   uintptr
	taskbarHwnd uintptr
	flyoutHwnd  uintptr

	floatSurf        *layeredSurface
	taskbarSurf      *layeredSurface
	flyoutSurf       *layeredSurface
	floatPos         image.Point
	floatHasPos      bool
	floatSize        image.Point
	floatMat         string
	flyoutMat        string
	flyoutVisible    bool
	hoverSince       time.Time
	leaveSince       time.Time
	attachedTrayHwnd uintptr
	taskbarRect      image.Rectangle
	taskbarMsgID     uint32

	dragging   bool
	dragOffset image.Point

	cfg       Config
	theme     pluginsdk.Theme
	lang      langCode
	dataDir   string
	collector *Collector
	cb        desktopCallbacks
	gp        *gdiplusSession

	activeFlag   atomic.Bool
	hasViews     atomic.Bool
	wantsProcs   atomic.Bool
	sampling     atomic.Bool
	watchRunning bool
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
		lang:      defaultSystemLang(),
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

func (d *desktopUI) SetWantsProcs(v bool) {
	d.wantsProcs.Store(v)
}

func (d *desktopUI) SetLang(lang langCode) {
	d.post(func() {
		if d.lang != lang {
			d.lang = lang
			d.syncWindows(false)
		}
	})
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
	if d == nil || d.closed.Load() {
		return
	}
	cp := cfg
	d.mu.Lock()
	needPost := d.pendingCfg == nil
	d.pendingCfg = &cp
	hwnd := d.msgHwnd
	d.mu.Unlock()
	if needPost && hwnd != 0 {
		call(user32Mod, "PostMessageW", hwnd, msgRunTask, 0, 0)
	}
}

func (d *desktopUI) syncWatchTimer() {
	if d.msgHwnd == 0 {
		return
	}
	want := d.cfg.ShowTaskbar
	if want && !d.watchRunning {
		call(user32Mod, "SetTimer", d.msgHwnd, timerWatchID, 100, 0)
		d.watchRunning = true
	} else if !want && d.watchRunning {
		call(user32Mod, "KillTimer", d.msgHwnd, timerWatchID)
		d.watchRunning = false
	}
}

func (d *desktopUI) applyConfigOnLoop(cfg Config) {
	prevInterval := d.cfg.RefreshMs
	d.cfg = cfg
	d.activeFlag.Store(cfg.ShowFloat || cfg.ShowTaskbar)
	if prevInterval != cfg.RefreshMs && d.msgHwnd != 0 {
		call(user32Mod, "SetTimer", d.msgHwnd, timerTickID, uintptr(max(250, cfg.RefreshMs)), 0)
	}
	d.syncWatchTimer()
	if !cfg.ShowTaskbar || !cfg.TaskbarHoverFlyout {
		d.hideFlyout()
	}
	d.syncWindows(true)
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

	call(user32Mod, "SetProcessDpiAwarenessContext", ^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)

	d.gp = startGdiplus()
	defer func() {
		if d.floatSurf != nil {
			d.floatSurf.close()
		}
		if d.taskbarSurf != nil {
			d.taskbarSurf.close()
		}
		if d.flyoutSurf != nil {
			d.flyoutSurf.close()
		}
		if d.flyoutHwnd != 0 {
			call(user32Mod, "DestroyWindow", d.flyoutHwnd)
		}
		d.destroyTaskbarWindow()
		if d.floatHwnd != 0 {
			call(user32Mod, "DestroyWindow", d.floatHwnd)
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
	d.hInst = hInst
	d.className = className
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

	titleMsg, _ := windows.UTF16PtrFromString("FLMonitorCtrl")
	d.msgHwnd = call(user32Mod, "CreateWindowExW",
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleMsg)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0,
	)

	titleFloat, _ := windows.UTF16PtrFromString("FLMonitorFloat")
	d.floatHwnd = call(user32Mod, "CreateWindowExW",
		wsExTopmost|wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleFloat)),
		wsPopup,
		0, 0, 220, 140, 0, 0, hInst, 0,
	)

	titleFly, _ := windows.UTF16PtrFromString("FLMonitorFlyout")
	d.flyoutHwnd = call(user32Mod, "CreateWindowExW",
		wsExTopmost|wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(titleFly)),
		wsPopup,
		0, 0, 270, 240, 0, 0, hInst, 0,
	)

	d.activeFlag.Store(d.cfg.ShowFloat || d.cfg.ShowTaskbar)
	call(user32Mod, "SetTimer", d.msgHwnd, timerTickID, uintptr(max(250, d.cfg.RefreshMs)), 0)
	// Fast 100ms watchdog only runs while ShowTaskbar is enabled.
	d.syncWatchTimer()
	close(d.ready)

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
	pendingCfg := d.pendingCfg
	d.pendingCfg = nil
	d.mu.Unlock()
	for _, fn := range batch {
		fn()
	}
	if pendingCfg != nil {
		d.applyConfigOnLoop(*pendingCfg)
	}
}

func (d *desktopUI) onWatchTick() {
	if !d.cfg.ShowTaskbar || !isWindowVisible(d.taskbarHwnd) {
		if d.flyoutVisible {
			d.hideFlyout()
		}
		return
	}
	// Keep our WS_CHILD taskbar window cleanly above Win11's XAML DesktopWindowContentBridge.
	if d.attachedTrayHwnd != 0 {
		ensureTopTaskbarChild(d.taskbarHwnd, d.attachedTrayHwnd)
	}
	if !d.cfg.TaskbarHoverFlyout {
		if d.flyoutVisible {
			d.hideFlyout()
		}
		return
	}

	now := time.Now()
	pt := cursorPos()
	tbRect := windowScreenRect(d.taskbarHwnd)
	inTB := !tbRect.Empty() && pt.In(tbRect)
	inFly := false
	if d.flyoutVisible {
		fr := windowScreenRect(d.flyoutHwnd)
		// Allow a 10px vertical bridge between taskbar strip and flyout so moving cursor up never flickers.
		frBridge := image.Rect(fr.Min.X, fr.Min.Y, fr.Max.X, fr.Max.Y+14)
		inFly = !fr.Empty() && pt.In(frBridge)
	}

	if inTB || inFly {
		d.leaveSince = time.Time{}
		if !d.flyoutVisible {
			if d.hoverSince.IsZero() {
				d.hoverSince = now
			} else if now.Sub(d.hoverSince) >= 240*time.Millisecond {
				snap, _, _, _ := d.collector.Latest(d.cfg, d.cfg.FlyoutShowProcs)
				d.paintFlyout(snap, tbRect, true)
			}
		}
	} else {
		d.hoverSince = time.Time{}
		if d.flyoutVisible {
			if d.leaveSince.IsZero() {
				d.leaveSince = now
			} else if now.Sub(d.leaveSince) >= 220*time.Millisecond {
				d.hideFlyout()
			}
		}
	}
}

func (d *desktopUI) onTimerTick() {
	wantFloat := d.cfg.ShowFloat
	wantTaskbar := d.cfg.ShowTaskbar
	wantViews := d.hasViews.Load()
	wantProcs := d.wantsProcs.Load() || (d.flyoutVisible && d.cfg.FlyoutShowProcs)
	if !wantFloat && !wantTaskbar && !wantViews {
		d.hideWidget(d.floatHwnd)
		d.hideTaskbar()
		d.hideFlyout()
		return
	}
	if !d.sampling.CompareAndSwap(false, true) {
		return
	}
	cfg := d.cfg
	go func() {
		defer d.sampling.Store(false)
		snap, hist := d.collector.Sample(cfg, wantProcs)
		cpuHist := hist.CPU.Slice()
		gpuHist := hist.GPU.Slice()
		netHist := hist.NetDown.Slice()
		if d.cb.onSampleTick != nil {
			d.cb.onSampleTick(snap)
		}
		if d.closed.Load() {
			return
		}
		d.post(func() {
			d.applySample(snap, cpuHist, gpuHist, netHist)
		})
	}()
}

func (d *desktopUI) applySample(snap Snapshot, cpuHist, gpuHist, netHist []float64) {
	wantFloat := d.cfg.ShowFloat
	wantTaskbar := d.cfg.ShowTaskbar
	if !wantFloat && !wantTaskbar {
		d.hideWidget(d.floatHwnd)
		d.hideTaskbar()
		d.hideFlyout()
		return
	}
	if d.cfg.HideOnFullscreen && isFullscreenActive(d.floatHwnd, d.taskbarHwnd) {
		d.hideWidget(d.floatHwnd)
		d.hideTaskbar()
		d.hideFlyout()
		return
	}

	if wantFloat {
		d.paintFloat(snap, cpuHist, gpuHist, netHist, false)
	} else {
		d.hideWidget(d.floatHwnd)
	}

	if wantTaskbar {
		d.paintTaskbar(snap)
	} else {
		d.hideTaskbar()
		d.hideFlyout()
	}

	if d.flyoutVisible {
		tbRect := windowScreenRect(d.taskbarHwnd)
		if !tbRect.Empty() {
			d.paintFlyout(snap, tbRect, false)
		}
	}
}

func (d *desktopUI) syncWindows(forceMaterial bool) {
	if !d.cfg.ShowFloat {
		d.hideWidget(d.floatHwnd)
	}
	if !d.cfg.ShowTaskbar {
		d.hideTaskbar()
		d.hideFlyout()
	}
	if !d.cfg.ShowFloat && !d.cfg.ShowTaskbar {
		return
	}
	snap, cpuH, gpuH, netH := d.collector.Latest(d.cfg, d.flyoutVisible && d.cfg.FlyoutShowProcs)
	if d.cfg.HideOnFullscreen && isFullscreenActive(d.floatHwnd, d.taskbarHwnd) {
		d.hideWidget(d.floatHwnd)
		d.hideTaskbar()
		d.hideFlyout()
		return
	}
	if d.cfg.ShowFloat {
		d.paintFloat(snap, cpuH, gpuH, netH, forceMaterial)
	}
	if d.cfg.ShowTaskbar {
		d.paintTaskbar(snap)
	}
	if d.flyoutVisible {
		tbRect := windowScreenRect(d.taskbarHwnd)
		if !tbRect.Empty() {
			d.paintFlyout(snap, tbRect, forceMaterial)
		}
	}
}

func (d *desktopUI) hideWidget(hwnd uintptr) {
	if isWindowVisible(hwnd) {
		call(user32Mod, "ShowWindow", hwnd, swHide)
	}
}

func (d *desktopUI) createTaskbarWindow() uintptr {
	if d.className == nil {
		return 0
	}
	titleTB, _ := windows.UTF16PtrFromString("FLMonitorTaskbar")
	d.taskbarHwnd = call(user32Mod, "CreateWindowExW",
		wsExToolWindow|wsExLayered|wsExNoActivate,
		uintptr(unsafe.Pointer(d.className)), uintptr(unsafe.Pointer(titleTB)),
		wsPopup,
		0, 0, 150, 40, 0, 0, d.hInst, 0,
	)
	return d.taskbarHwnd
}

// destroyTaskbarWindow tears down the layered taskbar child HWND cleanly.
// Reusing the same WS_EX_LAYERED HWND across SetParent(0) -> SetParent(Shell_TrayWnd)
// drops its DWM composition visual on Windows 11 while leaving User32 hit-testing active.
func (d *desktopUI) destroyTaskbarWindow() {
	hwnd := d.taskbarHwnd
	d.taskbarHwnd = 0
	wasAttached := d.attachedTrayHwnd != 0
	d.attachedTrayHwnd = 0
	if hwnd != 0 && isWindow(hwnd) {
		d.hideWidget(hwnd)
		if wasAttached {
			detachFromTaskbar(hwnd)
		}
		call(user32Mod, "DestroyWindow", hwnd)
	}
	if d.taskbarSurf != nil {
		d.taskbarSurf.close()
		d.taskbarSurf = nil
	}
}

func (d *desktopUI) hideTaskbar() {
	d.destroyTaskbarWindow()
}

func (d *desktopUI) hideFlyout() {
	d.flyoutVisible = false
	d.hoverSince = time.Time{}
	d.leaveSince = time.Time{}
	d.hideWidget(d.flyoutHwnd)
}

func (d *desktopUI) paintFloat(snap Snapshot, cpuH, gpuH, netH []float64, forceMaterial bool) {
	if d.floatHwnd == 0 {
		return
	}
	scale := uiScaleForWindow(d.floatHwnd)
	str := getStrings(d.lang)
	sz := measureFloatSize(d.cfg, snap, scale, str)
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

	renderFloatSurface(d.floatSurf, d.cfg, d.theme, d.floatMat, snap, cpuH, gpuH, netH, scale, str)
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
	tb := probeTaskbar()
	if !tb.valid || tb.autoHidden {
		if d.taskbarHwnd != 0 {
			d.hideWidget(d.taskbarHwnd)
		}
		return
	}

	// Recreate a fresh HWND if the previous one was destroyed or belonged to a different Shell_TrayWnd.
	if d.taskbarHwnd != 0 && (!isWindow(d.taskbarHwnd) || (d.attachedTrayHwnd != 0 && d.attachedTrayHwnd != tb.hwnd)) {
		d.destroyTaskbarWindow()
	}
	if d.taskbarHwnd == 0 {
		if d.createTaskbarWindow() == 0 {
			return
		}
	}

	// Attach as a real WS_CHILD | WS_EX_LAYERED child of Shell_TrayWnd so it never drops behind the taskbar.
	newlyAttached := false
	if d.attachedTrayHwnd != tb.hwnd {
		if attachToTaskbar(d.taskbarHwnd, tb.hwnd) {
			d.attachedTrayHwnd = tb.hwnd
			newlyAttached = true
		}
	}

	w, h := measureTaskbarSize(d.cfg, tb, snap)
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

	if d.attachedTrayHwnd == tb.hwnd {
		// Parent-client coordinates inside Shell_TrayWnd.
		relX := rect.Min.X - tb.barRect.Min.X
		relY := rect.Min.Y - tb.barRect.Min.Y
		wasVisible := isWindowVisible(d.taskbarHwnd)
		call(user32Mod, "SetWindowPos", d.taskbarHwnd, hwndTop,
			uintptr(relX), uintptr(relY), uintptr(w), uintptr(h),
			swpNoActivate|swpFrameChanged,
		)
		d.taskbarSurf.presentInPlace(d.taskbarHwnd)
		if !wasVisible {
			call(user32Mod, "ShowWindow", d.taskbarHwnd, swShowNA)
			if newlyAttached {
				d.taskbarSurf.presentInPlace(d.taskbarHwnd)
			}
		}
		ensureTopTaskbarChild(d.taskbarHwnd, tb.hwnd)
	} else {
		// Fallback if SetParent was rejected by OS policy.
		d.taskbarSurf.present(d.taskbarHwnd, rect.Min)
		if !isWindowVisible(d.taskbarHwnd) {
			call(user32Mod, "ShowWindow", d.taskbarHwnd, swShowNA)
		}
		call(user32Mod, "SetWindowPos", d.taskbarHwnd, hwndTopmost,
			uintptr(rect.Min.X), uintptr(rect.Min.Y), uintptr(w), uintptr(h),
			swpNoActivate|swpShowWindow,
		)
	}
}

func (d *desktopUI) paintFlyout(snap Snapshot, tbRect image.Rectangle, forceMaterial bool) {
	if d.flyoutHwnd == 0 {
		return
	}
	scale := uiScaleForWindow(d.taskbarHwnd)
	str := getStrings(d.lang)
	sz := measureFlyoutSize(d.cfg, snap, scale, str)
	resized := d.flyoutSurf == nil || d.flyoutSurf.w != sz.w || d.flyoutSurf.h != sz.h
	if resized {
		if d.flyoutSurf != nil {
			d.flyoutSurf.close()
		}
		s, err := newLayeredSurface(sz.w, sz.h)
		if err != nil {
			return
		}
		d.flyoutSurf = s
	}

	work := workAreaForWindow(d.taskbarHwnd)
	pos := computeFlyoutPos(tbRect, sz.w, sz.h, work, scale)

	if resized || forceMaterial || !d.flyoutVisible {
		radius := dip(int(max(8, d.theme.Radius)), scale)
		d.flyoutMat = applyWindowMaterial(d.flyoutHwnd, sz.w, sz.h, radius, d.theme, d.cfg)
	}

	renderFlyoutSurface(d.flyoutSurf, d.cfg, d.theme, d.flyoutMat, snap, scale, str)
	d.flyoutSurf.present(d.flyoutHwnd, pos)
	d.flyoutVisible = true
	if !isWindowVisible(d.flyoutHwnd) {
		call(user32Mod, "ShowWindow", d.flyoutHwnd, swShowNA)
	}
	call(user32Mod, "SetWindowPos", d.flyoutHwnd, hwndTopmost,
		uintptr(pos.X), uintptr(pos.Y), uintptr(sz.w), uintptr(sz.h),
		swpNoActivate|swpShowWindow,
	)
}

func (d *desktopUI) showContextMenu(hwnd uintptr) {
	d.hideFlyout()
	setNativeMenuTheme(d.theme.Dark)
	menu := call(user32Mod, "CreatePopupMenu")
	if menu == 0 {
		return
	}
	defer call(user32Mod, "DestroyMenu", menu)

	str := getStrings(d.lang)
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

	appendItem(menuCmdOpenDashboard, str.MenuDashboard, false)
	appendItem(menuCmdOpenSettings, str.MenuSettings, false)
	appendItem(menuCmdOpenTaskMgr, str.MenuTaskMgr, false)
	appendSep()
	appendItem(menuCmdStyleCard, str.MenuStyleCard, d.cfg.FloatStyle == StyleCard)
	appendItem(menuCmdStyleCompact, str.MenuStyleCompact, d.cfg.FloatStyle == StyleCompact)
	appendItem(menuCmdStyleGraph, str.MenuStyleGraph, d.cfg.FloatStyle == StyleGraph)
	appendSep()
	appendItem(menuCmdToggleFloat, str.MenuShowFloat, d.cfg.ShowFloat)
	appendItem(menuCmdToggleTaskbar, str.MenuShowTaskbar, d.cfg.ShowTaskbar)
	appendItem(menuCmdToggleHover, str.MenuTaskbarHover, d.cfg.TaskbarHoverFlyout)
	appendSep()
	appendItem(menuCmdToggleLock, str.MenuLockPos, d.cfg.LockPosition)
	appendItem(menuCmdToggleClick, str.MenuClickThrough, d.cfg.ClickThrough)
	appendItem(menuCmdToggleFS, str.MenuHideFullscreen, d.cfg.HideOnFullscreen)
	appendSep()
	appendItem(menuCmdHideAll, str.MenuHideAll, false)

	var pt winPoint
	call(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
	// For a WS_CHILD taskbar window, anchor TrackPopupMenuEx to msgHwnd so focus returns cleanly.
	owner := hwnd
	if hwnd == d.taskbarHwnd && d.msgHwnd != 0 {
		owner = d.msgHwnd
	}
	call(user32Mod, "SetForegroundWindow", owner)
	cmd := call(user32Mod, "TrackPopupMenuEx", menu, tpmRightButton|tpmReturnCmd|tpmNonotify, uintptr(pt.X), uintptr(pt.Y), owner, 0)

	// Pass the visible widget, not the hidden owner used by taskbar menus.
	d.handleMenuCommand(hwnd, cmd)
}

func (d *desktopUI) handleMenuCommand(hwnd, cmd uintptr) {
	notifySetting := func(key string, val any) {
		if d.cb.onSettingToggle != nil {
			go d.cb.onSettingToggle(key, val)
		}
	}

	switch cmd {
	case menuCmdOpenDashboard:
		if d.cb.onOpenView != nil {
			go d.cb.onOpenView(hwnd, viewIDDashboard)
		}
	case menuCmdOpenSettings:
		if d.cb.onOpenView != nil {
			go d.cb.onOpenView(hwnd, viewIDSettings)
		}
	case menuCmdOpenTaskMgr:
		if d.cb.onOpenTaskMgr != nil {
			go d.cb.onOpenTaskMgr()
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
		d.syncWatchTimer()
		d.syncWindows(true)
		notifySetting("showTaskbar", d.cfg.ShowTaskbar)
	case menuCmdToggleHover:
		d.cfg.TaskbarHoverFlyout = !d.cfg.TaskbarHoverFlyout
		if !d.cfg.TaskbarHoverFlyout {
			d.hideFlyout()
		}
		notifySetting("taskbarHoverFlyout", d.cfg.TaskbarHoverFlyout)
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
	case menuCmdHideAll:
		d.cfg.ShowFloat = false
		d.cfg.ShowTaskbar = false
		d.activeFlag.Store(false)
		d.syncWatchTimer()
		d.syncWindows(false)
		if d.cb.onSettingsBatch != nil {
			go d.cb.onSettingsBatch(map[string]any{
				"showFloat":   false,
				"showTaskbar": false,
			})
		} else {
			notifySetting("showFloat", false)
			notifySetting("showTaskbar", false)
		}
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
		invalidateTaskbarPrefCache()
		d.destroyTaskbarWindow()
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
		} else if wParam == timerWatchID {
			d.onWatchTick()
		}
		return 0
	case wmDisplayChange, wmSettingChange, wmDpiChanged:
		invalidateTaskbarPrefCache()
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
			st := loadPlacementState(d.dataDir)
			st.HasPosition = true
			st.X = d.floatPos.X
			st.Y = d.floatPos.Y
			savePlacementState(d.dataDir, st)
		}
		return 0
	case wmLButtonDblClk:
		d.handleMenuCommand(hwnd, menuCmdOpenDashboard)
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
			call(user32Mod, "KillTimer", hwnd, timerTickID)
			call(user32Mod, "KillTimer", hwnd, timerWatchID)
			call(user32Mod, "PostQuitMessage", 0)
		}
		return 0
	}
	return call(user32Mod, "DefWindowProcW", hwnd, uintptr(msg), wParam, lParam)
}
