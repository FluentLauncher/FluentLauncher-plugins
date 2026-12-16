//go:build windows

package main

import (
	"image"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
	"golang.org/x/sys/windows"
)

const (
	selWhMouseLL       = 14
	selWmLButtonDown   = 0x0201
	selWmLButtonUp     = 0x0202
	selWmMouseMove     = 0x0200
	selWmPaint         = 0x000F
	selWmEraseBkgnd    = 0x0014
	selWmTimer         = 0x0113
	selWmKeyDown       = 0x0100
	selWmMouseActivate = 0x0021
	selMaNoActivate    = 3 // MA_NOACTIVATE delivers the click without taking focus.
	selWmNCLButtonDown = 0x00A1
	selWmDestroy       = 0x0002
	selWmAppTask       = 0x8000 + 21
	selWmAppDragDone   = 0x8000 + 22

	selTimerBadgeHide = 1
	selTimerCopyHint  = 2

	selWsPopup        = 0x80000000
	selWsVisible      = 0x10000000
	selWsExTopMost    = 0x00000008
	selWsExToolWindow = 0x00000080
	selWsExNoActivate = 0x08000000

	selSwHide       = 0
	selSwShowNA     = 8
	selSwpNoSize    = 0x0001
	selSwpNoMove    = 0x0002
	selSwpNoAct     = 0x0010
	selSwpShowWin   = 0x0040
	selHwndTopMost  = ^uintptr(0)
	selDtWordBreak  = 0x0010
	selDtNoPrefix   = 0x0800
	selDtEndEllips  = 0x8000
	selDtSingleLine = 0x0020
	selDtCenter     = 0x0001
	selDtVCenter    = 0x0004
	selVkEscape     = 0x1B
	selVkControl    = 0x11
	selVkShift      = 0x10
	selVkMenu       = 0x12
	selVkC          = 0x43
	selCfUnicode    = 13
	selGmemMoveable = 0x0002
)

var (
	selUser32   = windows.NewLazySystemDLL("user32.dll")
	selGdi32    = windows.NewLazySystemDLL("gdi32.dll")
	selKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	selDwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	selShell32  = windows.NewLazySystemDLL("shell32.dll")
	selShcore   = windows.NewLazySystemDLL("shcore.dll")

	procSelRegisterClassExW      = selUser32.NewProc("RegisterClassExW")
	procSelSetThreadDpiAwareness = selUser32.NewProc("SetThreadDpiAwarenessContext")
	procSelCreateWindowExW       = selUser32.NewProc("CreateWindowExW")
	procSelDestroyWindow         = selUser32.NewProc("DestroyWindow")
	procSelShowWindow            = selUser32.NewProc("ShowWindow")
	procSelSetWindowPos          = selUser32.NewProc("SetWindowPos")
	procSelMoveWindow            = selUser32.NewProc("MoveWindow")
	procSelInvalidateRect        = selUser32.NewProc("InvalidateRect")
	procSelBeginPaint            = selUser32.NewProc("BeginPaint")
	procSelEndPaint              = selUser32.NewProc("EndPaint")
	procSelGetClientRect         = selUser32.NewProc("GetClientRect")
	procSelGetWindowRect         = selUser32.NewProc("GetWindowRect")
	procSelDefWindowProcW        = selUser32.NewProc("DefWindowProcW")
	procSelGetMessageW           = selUser32.NewProc("GetMessageW")
	procSelTranslateMessage      = selUser32.NewProc("TranslateMessage")
	procSelDispatchMessageW      = selUser32.NewProc("DispatchMessageW")
	procSelPostMessageW          = selUser32.NewProc("PostMessageW")
	procSelPostQuitMessage       = selUser32.NewProc("PostQuitMessage")
	procSelSetTimer              = selUser32.NewProc("SetTimer")
	procSelKillTimer             = selUser32.NewProc("KillTimer")
	procSelSetWindowsHookExW     = selUser32.NewProc("SetWindowsHookExW")
	procSelUnhookWindowsHookEx   = selUser32.NewProc("UnhookWindowsHookEx")
	procSelCallNextHookEx        = selUser32.NewProc("CallNextHookEx")
	procSelWindowFromPoint       = selUser32.NewProc("WindowFromPoint")
	procSelGetWindowThreadPID    = selUser32.NewProc("GetWindowThreadProcessId")
	procSelGetClassNameW         = selUser32.NewProc("GetClassNameW")
	procSelGetCursorPos          = selUser32.NewProc("GetCursorPos")
	procSelMonitorFromPoint      = selUser32.NewProc("MonitorFromPoint")
	procSelGetMonitorInfoW       = selUser32.NewProc("GetMonitorInfoW")
	procSelFillRect              = selUser32.NewProc("FillRect")
	procSelDrawTextW             = selUser32.NewProc("DrawTextW")
	procSelReleaseCapture        = selUser32.NewProc("ReleaseCapture")
	procSelSendMessageW          = selUser32.NewProc("SendMessageW")
	procSelSendInput             = selUser32.NewProc("SendInput")
	procSelGetAsyncKeyState      = selUser32.NewProc("GetAsyncKeyState")
	procSelGetClipSeq            = selUser32.NewProc("GetClipboardSequenceNumber")
	procSelOpenClipboard         = selUser32.NewProc("OpenClipboard")
	procSelCloseClipboard        = selUser32.NewProc("CloseClipboard")
	procSelEmptyClipboard        = selUser32.NewProc("EmptyClipboard")
	procSelGetClipboardData      = selUser32.NewProc("GetClipboardData")
	procSelSetClipboardData      = selUser32.NewProc("SetClipboardData")
	procSelIsClipFmtAvail        = selUser32.NewProc("IsClipboardFormatAvailable")
	procSelLoadCursorW           = selUser32.NewProc("LoadCursorW")
	procSelCreateSolidBrush      = selGdi32.NewProc("CreateSolidBrush")
	procSelCreatePen             = selGdi32.NewProc("CreatePen")
	procSelRoundRect             = selGdi32.NewProc("RoundRect")
	procSelSelectObject          = selGdi32.NewProc("SelectObject")
	procSelDeleteObject          = selGdi32.NewProc("DeleteObject")
	procSelSetBkMode             = selGdi32.NewProc("SetBkMode")
	procSelSetTextColor          = selGdi32.NewProc("SetTextColor")
	procSelCreateFontW           = selGdi32.NewProc("CreateFontW")
	procSelCreateCompatibleDC    = selGdi32.NewProc("CreateCompatibleDC")
	procSelCreateCompatibleBmp   = selGdi32.NewProc("CreateCompatibleBitmap")
	procSelBitBlt                = selGdi32.NewProc("BitBlt")
	procSelDeleteDC              = selGdi32.NewProc("DeleteDC")
	procSelGetModuleHandleW      = selKernel32.NewProc("GetModuleHandleW")
	procSelGlobalAlloc           = selKernel32.NewProc("GlobalAlloc")
	procSelGlobalLock            = selKernel32.NewProc("GlobalLock")
	procSelGlobalUnlock          = selKernel32.NewProc("GlobalUnlock")
	procSelGlobalSize            = selKernel32.NewProc("GlobalSize")
	procSelRtlMoveMemory         = selKernel32.NewProc("RtlMoveMemory")
	procSelReadProcessMemory     = selKernel32.NewProc("ReadProcessMemory")
	procSelGetCurrentProcess     = selKernel32.NewProc("GetCurrentProcess")
	procSelDwmSetWindowAttr      = selDwmapi.NewProc("DwmSetWindowAttribute")
	procSelQueryUserNotifState   = selShell32.NewProc("SHQueryUserNotificationState")
	procSelGetDpiForMonitor      = selShcore.NewProc("GetDpiForMonitor")
)

type selPoint struct{ X, Y int32 }
type selRect struct{ Left, Top, Right, Bottom int32 }
type selMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      selPoint
}
type selWndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}
type selPaintStruct struct {
	Hdc        uintptr
	Erase      int32
	RcPaint    selRect
	Restore    int32
	IncUpdate  int32
	RgbReserve [32]byte
}
type selMonitorInfo struct {
	CbSize    uint32
	RcMonitor selRect
	RcWork    selRect
	DwFlags   uint32
}
type selMSLLHook struct {
	Pt          selPoint
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}
type selKeyInput struct {
	Type uint32
	_    uint32
	Vk   uint16
	Scan uint16
	Fl   uint32
	Time uint32
	Ext  uintptr
	Pad  [8]byte
}

type selectionLookupResult struct {
	Original    string
	Phonetic    string
	Translation string
	Source      string
	Lang        string
	Saved       bool
	Error       string
}

type selectionCallbacks struct {
	onLookup   func(text string, update func(selectionLookupResult))
	onSpeak    func(text, lang string)
	onCopy     func(text string)
	onSave     func(res selectionLookupResult) bool
	onOpenFull func(text string)
}

type hitButton struct {
	id   string
	rect image.Rectangle
}

type screenSelectionController struct {
	mu        sync.Mutex
	tasks     []func()
	ready     chan struct{}
	closed    bool
	enabled   atomic.Bool
	autoPopup atomic.Bool
	selfPID   uint32

	cb          selectionCallbacks
	captureText func() string
	lang        langCode
	theme       pluginsdk.Theme
	msgHwnd     uintptr
	badgeHwnd   uintptr
	cardHwnd    uintptr
	hook        uintptr

	// Mouse tracking inside hook thread.
	downPt     selPoint
	downTime   time.Time
	downActive bool
	lastUpPt   selPoint
	lastUpTime time.Time

	badgeVisible atomic.Bool
	cardVisible  atomic.Bool
	cardPinned   bool
	badgePt      selPoint
	cardPos      selPoint
	cardScale    float64
	lookupSeq    atomic.Uint64

	result     selectionLookupResult
	loading    bool
	copyHint   bool
	buttons    []hitButton
	hoverBtnID string
	dragHeader image.Rectangle
}

var (
	activeSelMu   sync.Mutex
	activeSelCtrl *screenSelectionController

	selHookCB = syscall.NewCallback(func(nCode int32, wParam uintptr, lParam unsafe.Pointer) uintptr {
		activeSelMu.Lock()
		c := activeSelCtrl
		activeSelMu.Unlock()
		if c != nil && nCode >= 0 {
			c.onMouseHook(wParam, (*selMSLLHook)(lParam))
		}
		r, _, _ := procSelCallNextHookEx.Call(0, uintptr(nCode), wParam, uintptr(lParam))
		return r
	})

	selMsgWndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		activeSelMu.Lock()
		c := activeSelCtrl
		activeSelMu.Unlock()
		if c != nil {
			switch msg {
			case selWmAppTask:
				c.drainTasks()
				return 0
			case selWmAppDragDone:
				c.onSelectionGesture(selPoint{X: int32(wParam), Y: int32(lParam)})
				return 0
			case selWmDestroy:
				procSelPostQuitMessage.Call(0)
				return 0
			}
		}
		r, _, _ := procSelDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	})

	selBadgeWndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		activeSelMu.Lock()
		c := activeSelCtrl
		activeSelMu.Unlock()
		if c != nil {
			switch msg {
			case selWmMouseActivate:
				return selMaNoActivate
			case selWmEraseBkgnd:
				return 1
			case selWmPaint:
				c.paintBadge(hwnd)
				return 0
			case selWmLButtonDown:
				c.onBadgeClick()
				return 0
			case selWmTimer:
				if wParam == selTimerBadgeHide {
					c.hideBadge()
				}
				return 0
			}
		}
		r, _, _ := procSelDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	})

	selCardWndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		activeSelMu.Lock()
		c := activeSelCtrl
		activeSelMu.Unlock()
		if c != nil {
			switch msg {
			case selWmMouseActivate:
				return selMaNoActivate
			case selWmEraseBkgnd:
				return 1
			case selWmPaint:
				c.paintCard(hwnd)
				return 0
			case selWmMouseMove:
				x, y := int(int16(lParam&0xFFFF)), int(int16((lParam>>16)&0xFFFF))
				c.onCardHover(x, y)
				return 0
			case selWmLButtonDown:
				x, y := int(int16(lParam&0xFFFF)), int(int16((lParam>>16)&0xFFFF))
				c.onCardClick(hwnd, x, y)
				return 0
			case selWmKeyDown:
				if wParam == selVkEscape {
					c.hideCard()
					return 0
				}
			case selWmTimer:
				if wParam == selTimerCopyHint {
					procSelKillTimer.Call(hwnd, selTimerCopyHint)
					c.mu.Lock()
					c.copyHint = false
					c.mu.Unlock()
					procSelInvalidateRect.Call(hwnd, 0, 0)
					return 0
				}
			}
		}
		r, _, _ := procSelDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	})
)

func defaultSelTheme() pluginsdk.Theme {
	return pluginsdk.Theme{
		Dark:         false,
		Background:   0xFFFFFF,
		Surface:      0xF5F6F8,
		SurfaceHover: 0xE9ECEF,
		Border:       0xDCE0E5,
		Text:         0x18181B,
		TextMuted:    0x64748B,
		Accent:       0x0067C0,
		AccentText:   0xFFFFFF,
		Danger:       0xC42B1C,
		Radius:       10,
	}
}

func newScreenSelectionController(cb selectionCallbacks) *screenSelectionController {
	c := &screenSelectionController{
		ready:       make(chan struct{}),
		selfPID:     windows.GetCurrentProcessId(),
		cb:          cb,
		captureText: captureSelectedTextSafe,
		lang:        langZhHans,
		theme:       defaultSelTheme(),
		cardScale:   1.0,
	}
	activeSelMu.Lock()
	activeSelCtrl = c
	activeSelMu.Unlock()
	go c.runLoop()
	<-c.ready
	return c
}

func (c *screenSelectionController) SetConfig(enabled, autoPopup bool) {
	c.enabled.Store(enabled)
	c.autoPopup.Store(autoPopup)
	c.post(func() {
		if enabled {
			c.installHook()
		} else {
			c.uninstallHook()
			c.hideBadge()
		}
	})
}

func (c *screenSelectionController) SetTheme(theme pluginsdk.Theme) {
	c.mu.Lock()
	c.theme = theme
	c.mu.Unlock()
	c.post(func() {
		if c.badgeVisible.Load() && c.badgeHwnd != 0 {
			procSelInvalidateRect.Call(c.badgeHwnd, 0, 0)
		}
		if c.cardVisible.Load() && c.cardHwnd != 0 {
			procSelInvalidateRect.Call(c.cardHwnd, 0, 0)
		}
	})
}

func (c *screenSelectionController) SetLang(lang langCode) {
	c.mu.Lock()
	c.lang = lang
	c.mu.Unlock()
	c.post(func() {
		if c.badgeVisible.Load() && c.badgeHwnd != 0 {
			procSelInvalidateRect.Call(c.badgeHwnd, 0, 0)
		}
		if c.cardVisible.Load() && c.cardHwnd != 0 {
			procSelInvalidateRect.Call(c.cardHwnd, 0, 0)
		}
	})
}

func (c *screenSelectionController) HasActiveWindow() bool {
	return c.enabled.Load() || c.badgeVisible.Load() || c.cardVisible.Load()
}

func (c *screenSelectionController) ShowForText(text string, x, y int, hasPos bool) {
	cleaned := normalizeClipboardText(text)
	if cleaned == "" {
		return
	}
	c.post(func() {
		pt := selPoint{X: int32(x), Y: int32(y)}
		if !hasPos {
			procSelGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		}
		c.hideBadge()
		c.openCardForText(cleaned, pt)
	})
}

func (c *screenSelectionController) Close() {
	c.enqueue(func() {
		c.uninstallHook()
		if c.badgeHwnd != 0 {
			procSelDestroyWindow.Call(c.badgeHwnd)
			c.badgeHwnd = 0
		}
		if c.cardHwnd != 0 {
			procSelDestroyWindow.Call(c.cardHwnd)
			c.cardHwnd = 0
		}
		if c.msgHwnd != 0 {
			procSelDestroyWindow.Call(c.msgHwnd)
			c.msgHwnd = 0
		}
	}, true)
}

func (c *screenSelectionController) post(fn func()) {
	c.enqueue(fn, false)
}

func (c *screenSelectionController) enqueue(fn func(), closing bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = closing
	c.tasks = append(c.tasks, fn)
	hwnd := c.msgHwnd
	c.mu.Unlock()
	if hwnd != 0 {
		procSelPostMessageW.Call(hwnd, selWmAppTask, 0, 0)
	}
}

func (c *screenSelectionController) drainTasks() {
	for {
		c.mu.Lock()
		if len(c.tasks) == 0 {
			c.mu.Unlock()
			return
		}
		fn := c.tasks[0]
		c.tasks = c.tasks[1:]
		c.mu.Unlock()
		fn()
	}
}

func (c *screenSelectionController) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// WH_MOUSE_LL reports physical screen coordinates. Create both popups and
	// run WindowFromPoint on the same per-monitor aware thread as the hook.
	previous, _, _ := procSelSetThreadDpiAwareness.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	if previous != 0 {
		defer procSelSetThreadDpiAwareness.Call(previous)
	}

	hInst, _, _ := procSelGetModuleHandleW.Call(0)
	arrow, _, _ := procSelLoadCursorW.Call(0, 32512) // IDC_ARROW
	hand, _, _ := procSelLoadCursorW.Call(0, 32649)  // IDC_HAND

	registerClass := func(name string, wndProc, cursor uintptr) *uint16 {
		cls, _ := windows.UTF16PtrFromString(name)
		wc := selWndClassEx{
			Size:      uint32(unsafe.Sizeof(selWndClassEx{})),
			WndProc:   wndProc,
			Instance:  hInst,
			Cursor:    cursor,
			ClassName: cls,
		}
		procSelRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		return cls
	}

	msgCls := registerClass("FLEnglishSelMsg", selMsgWndProc, arrow)
	badgeCls := registerClass("FLEnglishSelBadge", selBadgeWndProc, hand)
	cardCls := registerClass("FLEnglishSelCard", selCardWndProc, arrow)

	hwndMsg, _, _ := procSelCreateWindowExW.Call(0, uintptr(unsafe.Pointer(msgCls)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, hInst, 0)
	hwndBadge, _, _ := procSelCreateWindowExW.Call(
		selWsExTopMost|selWsExToolWindow|selWsExNoActivate,
		uintptr(unsafe.Pointer(badgeCls)), 0, selWsPopup,
		0, 0, 36, 36, 0, 0, hInst, 0,
	)
	hwndCard, _, _ := procSelCreateWindowExW.Call(
		selWsExTopMost|selWsExToolWindow|selWsExNoActivate,
		uintptr(unsafe.Pointer(cardCls)), 0, selWsPopup,
		0, 0, 380, 230, 0, 0, hInst, 0,
	)
	applyWin11Rounded(hwndBadge)
	applyWin11Rounded(hwndCard)

	c.mu.Lock()
	c.msgHwnd = hwndMsg
	c.badgeHwnd = hwndBadge
	c.cardHwnd = hwndCard
	c.mu.Unlock()

	if c.enabled.Load() {
		c.installHook()
	}
	close(c.ready)

	var m selMsg
	for {
		r, _, _ := procSelGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procSelTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procSelDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	c.uninstallHook()
}

func applyWin11Rounded(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	// DWMWA_WINDOW_CORNER_PREFERENCE = 33, DWMWCP_ROUND = 2
	pref := uint32(2)
	procSelDwmSetWindowAttr.Call(hwnd, 33, uintptr(unsafe.Pointer(&pref)), unsafe.Sizeof(pref))
}

func (c *screenSelectionController) installHook() {
	if c.hook != 0 {
		return
	}
	h, _, _ := procSelSetWindowsHookExW.Call(selWhMouseLL, selHookCB, 0, 0)
	c.hook = h
}

func (c *screenSelectionController) uninstallHook() {
	if c.hook != 0 {
		procSelUnhookWindowsHookEx.Call(c.hook)
		c.hook = 0
	}
}

func (c *screenSelectionController) isOwnPoint(pt selPoint) bool {
	hwnd, _, _ := procSelWindowFromPoint.Call(uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32)
	if hwnd == 0 {
		return false
	}
	var pid uint32
	procSelGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid == c.selfPID
}

func isIgnoredTargetWindow(pt selPoint) bool {
	hwnd, _, _ := procSelWindowFromPoint.Call(uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32)
	if hwnd == 0 {
		return true
	}
	var buf [64]uint16
	n, _, _ := procSelGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return false
	}
	cls := windows.UTF16ToString(buf[:n])
	switch cls {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Progman", "WorkerW", "MSTaskListWClass", "TrayNotifyWnd":
		return true
	}
	return false
}

func isFullscreenExclusive() bool {
	var state uint32
	hr, _, _ := procSelQueryUserNotifState.Call(uintptr(unsafe.Pointer(&state)))
	if hr != 0 {
		return false
	}
	return state == 2 || state == 3 || state == 4
}

func (c *screenSelectionController) onMouseHook(wParam uintptr, ms *selMSLLHook) {
	if ms == nil || !c.enabled.Load() {
		return
	}
	switch wParam {
	case selWmLButtonDown:
		if c.isOwnPoint(ms.Pt) {
			c.downActive = false
			return
		}
		if c.badgeVisible.Load() {
			c.post(c.hideBadge)
		}
		if c.cardVisible.Load() {
			c.post(func() {
				if !c.cardPinned {
					c.hideCard()
				}
			})
		}
		c.downPt = ms.Pt
		c.downTime = time.Now()
		c.downActive = true

	case selWmLButtonUp:
		if !c.downActive {
			return
		}
		c.downActive = false
		if c.isOwnPoint(ms.Pt) || isFullscreenExclusive() || isIgnoredTargetWindow(ms.Pt) {
			return
		}
		dx := float64(ms.Pt.X - c.downPt.X)
		dy := float64(ms.Pt.Y - c.downPt.Y)
		dist := math.Hypot(dx, dy)
		elapsed := time.Since(c.downTime)

		isDragSelect := dist >= 12 && elapsed >= 60*time.Millisecond && elapsed <= 8*time.Second
		isDoubleClick := dist < 8 && time.Since(c.lastUpTime) <= 450*time.Millisecond &&
			math.Hypot(float64(ms.Pt.X-c.lastUpPt.X), float64(ms.Pt.Y-c.lastUpPt.Y)) <= 8
		c.lastUpPt = ms.Pt
		c.lastUpTime = time.Now()

		if isDragSelect || isDoubleClick {
			if c.msgHwnd != 0 {
				procSelPostMessageW.Call(c.msgHwnd, selWmAppDragDone, uintptr(uint32(ms.Pt.X)), uintptr(uint32(ms.Pt.Y)))
			}
		}
	}
}

func (c *screenSelectionController) onSelectionGesture(pt selPoint) {
	if !c.enabled.Load() {
		return
	}
	if c.autoPopup.Load() {
		go c.captureAndTranslate(pt)
		return
	}
	c.showBadge(pt)
}

func monitorWorkAndScale(pt selPoint) (selRect, float64) {
	hmon, _, _ := procSelMonitorFromPoint.Call(uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, 2)
	work := selRect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	scale := 1.0
	if hmon != 0 {
		var mi selMonitorInfo
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procSelGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			work = mi.RcWork
		}
		var dx, dy uint32
		if r, _, _ := procSelGetDpiForMonitor.Call(hmon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r == 0 && dx > 0 {
			scale = float64(dx) / 96.0
		}
	}
	return work, scale
}

func (c *screenSelectionController) showBadge(pt selPoint) {
	if c.badgeHwnd == 0 {
		return
	}
	work, scale := monitorWorkAndScale(pt)
	size := int32(math.Round(34 * scale))
	gap := int32(math.Round(6 * scale))
	x := pt.X + gap
	y := pt.Y + gap
	if x+size > work.Right-8 {
		x = pt.X - size - gap
	}
	if y+size > work.Bottom-8 {
		y = pt.Y - size - gap
	}
	if x < work.Left+4 {
		x = work.Left + 4
	}
	if y < work.Top+4 {
		y = work.Top + 4
	}
	c.badgePt = pt
	procSelMoveWindow.Call(c.badgeHwnd, uintptr(x), uintptr(y), uintptr(size), uintptr(size), 1)
	procSelSetWindowPos.Call(c.badgeHwnd, selHwndTopMost, uintptr(x), uintptr(y), uintptr(size), uintptr(size), selSwpNoAct|selSwpShowWin)
	procSelShowWindow.Call(c.badgeHwnd, selSwShowNA)
	procSelInvalidateRect.Call(c.badgeHwnd, 0, 0)
	c.badgeVisible.Store(true)
	procSelSetTimer.Call(c.badgeHwnd, selTimerBadgeHide, 3500, 0)
}

func (c *screenSelectionController) hideBadge() {
	if c.badgeHwnd != 0 {
		procSelKillTimer.Call(c.badgeHwnd, selTimerBadgeHide)
		procSelShowWindow.Call(c.badgeHwnd, selSwHide)
	}
	c.badgeVisible.Store(false)
}

func (c *screenSelectionController) onBadgeClick() {
	pt := c.badgePt
	c.hideBadge()
	go c.captureAndTranslate(pt)
}

func (c *screenSelectionController) captureAndTranslate(pt selPoint) {
	text := c.captureText()
	cleaned := normalizeClipboardText(text)
	if cleaned == "" {
		return
	}
	c.post(func() {
		c.openCardForText(cleaned, pt)
	})
}

func (c *screenSelectionController) openCardForText(text string, pt selPoint) {
	if c.cardHwnd == 0 {
		return
	}
	work, scale := monitorWorkAndScale(pt)
	w := int32(math.Round(390 * scale))
	h := int32(math.Round(240 * scale))
	x := pt.X + int32(math.Round(12*scale))
	y := pt.Y + int32(math.Round(18*scale))
	if x+w > work.Right-12 {
		x = work.Right - w - 12
	}
	if y+h > work.Bottom-12 {
		y = pt.Y - h - int32(math.Round(14*scale))
	}
	if x < work.Left+12 {
		x = work.Left + 12
	}
	if y < work.Top+12 {
		y = work.Top + 12
	}

	seq := c.lookupSeq.Add(1)
	c.mu.Lock()
	c.cardPos = selPoint{X: x, Y: y}
	c.cardScale = scale
	c.loading = true
	c.copyHint = false
	c.result = selectionLookupResult{Original: text}
	c.mu.Unlock()

	procSelMoveWindow.Call(c.cardHwnd, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 1)
	procSelSetWindowPos.Call(c.cardHwnd, selHwndTopMost, uintptr(x), uintptr(y), uintptr(w), uintptr(h), selSwpNoAct|selSwpShowWin)
	procSelShowWindow.Call(c.cardHwnd, selSwShowNA)
	procSelInvalidateRect.Call(c.cardHwnd, 0, 0)
	c.cardVisible.Store(true)

	if c.cb.onLookup != nil {
		go c.cb.onLookup(text, func(res selectionLookupResult) {
			if c.lookupSeq.Load() != seq {
				return
			}
			c.post(func() {
				if c.lookupSeq.Load() != seq {
					return
				}
				c.mu.Lock()
				c.result = res
				c.loading = false
				c.mu.Unlock()
				if c.cardVisible.Load() && c.cardHwnd != 0 {
					procSelInvalidateRect.Call(c.cardHwnd, 0, 0)
				}
			})
		})
	}
}

func (c *screenSelectionController) hideCard() {
	c.lookupSeq.Add(1)
	if c.cardHwnd != 0 {
		procSelKillTimer.Call(c.cardHwnd, selTimerCopyHint)
		procSelShowWindow.Call(c.cardHwnd, selSwHide)
	}
	c.cardVisible.Store(false)
	c.cardPinned = false
}

func rgbToColorRef(rgb uint32) uintptr {
	r := (rgb >> 16) & 0xFF
	g := (rgb >> 8) & 0xFF
	b := rgb & 0xFF
	return uintptr(r | (g << 8) | (b << 16))
}

func createSelFont(px int32, bold bool) uintptr {
	weight := uintptr(400)
	if bold {
		weight = 600
	}
	face, _ := windows.UTF16PtrFromString("Segoe UI")
	f, _, _ := procSelCreateFontW.Call(
		uintptr(uint32(-px)), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(face)),
	)
	return f
}

func drawSelText(hdc uintptr, text string, rc selRect, color uint32, font uintptr, flags uintptr) {
	if text == "" {
		return
	}
	oldFont, _, _ := procSelSelectObject.Call(hdc, font)
	procSelSetBkMode.Call(hdc, 1) // TRANSPARENT
	procSelSetTextColor.Call(hdc, rgbToColorRef(color))
	u16 := windows.StringToUTF16(text)
	procSelDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&rc)), flags)
	procSelSelectObject.Call(hdc, oldFont)
}

func fillRoundBox(hdc uintptr, rc selRect, fillRGB, borderRGB uint32, radius int32) {
	brush, _, _ := procSelCreateSolidBrush.Call(rgbToColorRef(fillRGB))
	pen, _, _ := procSelCreatePen.Call(0, 1, rgbToColorRef(borderRGB))
	oldBrush, _, _ := procSelSelectObject.Call(hdc, brush)
	oldPen, _, _ := procSelSelectObject.Call(hdc, pen)
	procSelRoundRect.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom), uintptr(radius*2), uintptr(radius*2))
	procSelSelectObject.Call(hdc, oldBrush)
	procSelSelectObject.Call(hdc, oldPen)
	procSelDeleteObject.Call(brush)
	procSelDeleteObject.Call(pen)
}

func (c *screenSelectionController) paintBadge(hwnd uintptr) {
	var ps selPaintStruct
	hdc, _, _ := procSelBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procSelEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc selRect
	procSelGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	c.mu.Lock()
	theme := c.theme
	lang := c.lang
	c.mu.Unlock()

	fillRoundBox(hdc, rc, theme.Accent, theme.Accent, 8)
	glyph := "译"
	if lang == langEn {
		glyph = "T"
	} else if lang == langZhHant {
		glyph = "譯"
	}
	font := createSelFont(int32(float64(rc.Bottom-rc.Top)*0.52), true)
	defer procSelDeleteObject.Call(font)
	drawSelText(hdc, glyph, rc, theme.AccentText, font, selDtCenter|selDtVCenter|selDtSingleLine|selDtNoPrefix)
}

type cardLabels struct {
	loading  string
	speak    string
	copy     string
	copied   string
	save     string
	saved    string
	detail   string
	pin      string
	pinned   string
	closeTip string
}

func selCardLabels(lang langCode) cardLabels {
	switch lang {
	case langEn:
		return cardLabels{
			loading: "Translating…",
			speak:   "Speak",
			copy:    "Copy",
			copied:  "Copied",
			save:    "Save",
			saved:   "Saved",
			detail:  "Details",
			pin:     "Pin",
			pinned:  "Pinned",
		}
	case langZhHant:
		return cardLabels{
			loading: "正在翻譯…",
			speak:   "朗讀",
			copy:    "複製",
			copied:  "已複製",
			save:    "生詞本",
			saved:   "已收藏",
			detail:  "詳情",
			pin:     "釘選",
			pinned:  "已釘選",
		}
	default:
		return cardLabels{
			loading: "正在翻译…",
			speak:   "朗读",
			copy:    "复制",
			copied:  "已复制",
			save:    "生词本",
			saved:   "已收藏",
			detail:  "详情",
			pin:     "置顶",
			pinned:  "已置顶",
		}
	}
}

func (c *screenSelectionController) paintCard(hwnd uintptr) {
	var ps selPaintStruct
	hdc, _, _ := procSelBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procSelEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc selRect
	procSelGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := rc.Right-rc.Left, rc.Bottom-rc.Top
	if w <= 0 || h <= 0 {
		return
	}

	// Double-buffer to avoid flicker.
	memDC, _, _ := procSelCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procSelCreateCompatibleBmp.Call(hdc, uintptr(w), uintptr(h))
	oldBmp, _, _ := procSelSelectObject.Call(memDC, bmp)
	defer func() {
		procSelSelectObject.Call(memDC, oldBmp)
		procSelDeleteObject.Call(bmp)
		procSelDeleteDC.Call(memDC)
	}()

	c.mu.Lock()
	theme := c.theme
	lang := c.lang
	res := c.result
	loading := c.loading
	copyHint := c.copyHint
	hoverID := c.hoverBtnID
	pinned := c.cardPinned
	scale := c.cardScale
	c.mu.Unlock()
	if scale <= 0 {
		scale = 1
	}
	sc := func(v float64) int32 { return int32(math.Round(v * scale)) }
	lbl := selCardLabels(lang)

	bgBrush, _, _ := procSelCreateSolidBrush.Call(rgbToColorRef(theme.Background))
	procSelFillRect.Call(memDC, uintptr(unsafe.Pointer(&rc)), bgBrush)
	procSelDeleteObject.Call(bgBrush)
	fillRoundBox(memDC, rc, theme.Background, theme.Border, sc(10))

	pad := sc(14)
	headerH := sc(38)
	footerH := sc(42)

	fontTitle := createSelFont(sc(15), true)
	fontBody := createSelFont(sc(14), false)
	fontSmall := createSelFont(sc(12), false)
	defer procSelDeleteObject.Call(fontTitle)
	defer procSelDeleteObject.Call(fontBody)
	defer procSelDeleteObject.Call(fontSmall)

	// Header buttons (Pin + Close).
	btnH := sc(24)
	closeW := sc(26)
	pinW := sc(52)
	closeRc := selRect{Left: w - pad - closeW, Top: sc(8), Right: w - pad, Bottom: sc(8) + btnH}
	pinRc := selRect{Left: closeRc.Left - sc(6) - pinW, Top: sc(8), Right: closeRc.Left - sc(6), Bottom: sc(8) + btnH}

	titleText := res.Original
	if res.Phonetic != "" {
		titleText += "  /" + res.Phonetic + "/"
	}
	titleRc := selRect{Left: pad, Top: sc(10), Right: pinRc.Left - sc(8), Bottom: headerH}
	drawSelText(memDC, titleText, titleRc, theme.Text, fontTitle, selDtSingleLine|selDtVCenter|selDtEndEllips|selDtNoPrefix)

	// Draw Pin & Close.
	pinBg := theme.Surface
	pinFg := theme.TextMuted
	if pinned {
		pinBg = theme.Accent
		pinFg = theme.AccentText
	} else if hoverID == "pin" {
		pinBg = theme.SurfaceHover
		pinFg = theme.Text
	}
	fillRoundBox(memDC, pinRc, pinBg, theme.Border, sc(5))
	pinText := lbl.pin
	if pinned {
		pinText = lbl.pinned
	}
	drawSelText(memDC, pinText, pinRc, pinFg, fontSmall, selDtCenter|selDtVCenter|selDtSingleLine|selDtNoPrefix)

	closeBg := theme.Surface
	closeFg := theme.TextMuted
	if hoverID == "close" {
		closeBg = theme.Danger
		closeFg = theme.AccentText
	}
	fillRoundBox(memDC, closeRc, closeBg, theme.Border, sc(5))
	drawSelText(memDC, "✕", closeRc, closeFg, fontSmall, selDtCenter|selDtVCenter|selDtSingleLine|selDtNoPrefix)

	// Divider line.
	divRc := selRect{Left: pad, Top: headerH, Right: w - pad, Bottom: headerH + 1}
	divBrush, _, _ := procSelCreateSolidBrush.Call(rgbToColorRef(theme.Border))
	procSelFillRect.Call(memDC, uintptr(unsafe.Pointer(&divRc)), divBrush)
	procSelDeleteObject.Call(divBrush)

	// Body text (translation / error / loading).
	bodyRc := selRect{Left: pad, Top: headerH + sc(10), Right: w - pad, Bottom: h - footerH - sc(22)}
	bodyText := res.Translation
	bodyColor := theme.Text
	if bodyText == "" {
		if res.Error != "" {
			bodyText = res.Error
			bodyColor = theme.Danger
		} else if loading {
			bodyText = lbl.loading
			bodyColor = theme.TextMuted
		}
	}
	drawSelText(memDC, bodyText, bodyRc, bodyColor, fontBody, selDtWordBreak|selDtNoPrefix)

	if res.Source != "" {
		srcRc := selRect{Left: pad, Top: h - footerH - sc(20), Right: w - pad, Bottom: h - footerH - sc(4)}
		drawSelText(memDC, res.Source, srcRc, theme.TextMuted, fontSmall, selDtSingleLine|selDtEndEllips|selDtNoPrefix)
	}

	// Footer action buttons.
	copyLabel := lbl.copy
	if copyHint {
		copyLabel = lbl.copied
	}
	saveLabel := lbl.save
	if res.Saved {
		saveLabel = lbl.saved
	}
	specs := []struct {
		id    string
		label string
	}{
		{"speak", lbl.speak},
		{"copy", copyLabel},
		{"save", saveLabel},
		{"detail", lbl.detail},
	}

	buttons := []hitButton{
		{id: "pin", rect: image.Rect(int(pinRc.Left), int(pinRc.Top), int(pinRc.Right), int(pinRc.Bottom))},
		{id: "close", rect: image.Rect(int(closeRc.Left), int(closeRc.Top), int(closeRc.Right), int(closeRc.Bottom))},
	}

	gap := sc(8)
	availW := w - pad*2 - gap*int32(len(specs)-1)
	eachW := availW / int32(len(specs))
	btnTop := h - footerH + sc(6)
	btnBot := h - sc(10)
	curX := pad
	for _, sp := range specs {
		brc := selRect{Left: curX, Top: btnTop, Right: curX + eachW, Bottom: btnBot}
		bg := theme.Surface
		fg := theme.Text
		if sp.id == "save" && res.Saved {
			bg = theme.Accent
			fg = theme.AccentText
		} else if hoverID == sp.id {
			bg = theme.SurfaceHover
		}
		fillRoundBox(memDC, brc, bg, theme.Border, sc(6))
		drawSelText(memDC, sp.label, brc, fg, fontSmall, selDtCenter|selDtVCenter|selDtSingleLine|selDtNoPrefix)
		buttons = append(buttons, hitButton{
			id:   sp.id,
			rect: image.Rect(int(brc.Left), int(brc.Top), int(brc.Right), int(brc.Bottom)),
		})
		curX += eachW + gap
	}

	c.mu.Lock()
	c.buttons = buttons
	c.dragHeader = image.Rect(0, 0, int(pinRc.Left), int(headerH))
	c.mu.Unlock()

	procSelBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020) // SRCCOPY
}

func (c *screenSelectionController) onCardHover(x, y int) {
	pt := image.Pt(x, y)
	c.mu.Lock()
	found := ""
	for _, b := range c.buttons {
		if pt.In(b.rect) {
			found = b.id
			break
		}
	}
	changed := found != c.hoverBtnID
	c.hoverBtnID = found
	c.mu.Unlock()
	if changed && c.cardHwnd != 0 {
		procSelInvalidateRect.Call(c.cardHwnd, 0, 0)
	}
}

func (c *screenSelectionController) onCardClick(hwnd uintptr, x, y int) {
	pt := image.Pt(x, y)
	c.mu.Lock()
	clicked := ""
	for _, b := range c.buttons {
		if pt.In(b.rect) {
			clicked = b.id
			break
		}
	}
	inDrag := clicked == "" && pt.In(c.dragHeader)
	res := c.result
	c.mu.Unlock()

	if inDrag {
		procSelReleaseCapture.Call()
		procSelSendMessageW.Call(hwnd, selWmNCLButtonDown, 2, 0) // HTCAPTION
		return
	}

	switch clicked {
	case "close":
		c.hideCard()
	case "pin":
		c.cardPinned = !c.cardPinned
		procSelInvalidateRect.Call(hwnd, 0, 0)
	case "speak":
		if c.cb.onSpeak != nil && res.Original != "" {
			lang := res.Lang
			if lang == "" {
				lang = "en"
			}
			go c.cb.onSpeak(res.Original, lang)
		}
	case "copy":
		toCopy := strings.TrimSpace(res.Translation)
		if toCopy == "" {
			toCopy = res.Original
		}
		if toCopy != "" {
			if c.cb.onCopy != nil {
				go c.cb.onCopy(toCopy)
			} else {
				writeWinClipboardText(toCopy)
			}
			c.mu.Lock()
			c.copyHint = true
			c.mu.Unlock()
			procSelSetTimer.Call(hwnd, selTimerCopyHint, 1200, 0)
			procSelInvalidateRect.Call(hwnd, 0, 0)
		}
	case "save":
		if c.cb.onSave != nil && res.Original != "" {
			go func(snapshot selectionLookupResult) {
				saved := c.cb.onSave(snapshot)
				c.post(func() {
					c.mu.Lock()
					c.result.Saved = saved
					c.mu.Unlock()
					if c.cardVisible.Load() && c.cardHwnd != 0 {
						procSelInvalidateRect.Call(c.cardHwnd, 0, 0)
					}
				})
			}(res)
		}
	case "detail":
		text := res.Original
		c.hideCard()
		if c.cb.onOpenFull != nil && text != "" {
			go c.cb.onOpenFull(text)
		}
	}
}

// captureSelectedTextSafe copies the foreground window's current selection via
// Ctrl+C while backing up and restoring any previous plain-text clipboard content.
func captureSelectedTextSafe() string {
	prevText, hadText := readWinClipboardText()
	beforeSeq, _, _ := procSelGetClipSeq.Call()

	sendCtrlC()

	deadline := time.Now().Add(260 * time.Millisecond)
	changed := false
	for time.Now().Before(deadline) {
		seq, _, _ := procSelGetClipSeq.Call()
		if seq != beforeSeq {
			changed = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !changed {
		return ""
	}
	captured, ok := readWinClipboardText()
	if hadText && prevText != captured {
		go func(orig string) {
			time.Sleep(30 * time.Millisecond)
			writeWinClipboardText(orig)
		}(prevText)
	}
	if !ok {
		return ""
	}
	return captured
}

func sendCtrlC() {
	// Release any held Alt/Shift before synthesizing Ctrl+C.
	var inputs []selKeyInput
	if state, _, _ := procSelGetAsyncKeyState.Call(selVkMenu); state&0x8000 != 0 {
		inputs = append(inputs, selKeyInput{Type: 1, Vk: selVkMenu, Fl: 2})
	}
	if state, _, _ := procSelGetAsyncKeyState.Call(selVkShift); state&0x8000 != 0 {
		inputs = append(inputs, selKeyInput{Type: 1, Vk: selVkShift, Fl: 2})
	}
	inputs = append(inputs,
		selKeyInput{Type: 1, Vk: selVkControl, Fl: 0},
		selKeyInput{Type: 1, Vk: selVkC, Fl: 0},
		selKeyInput{Type: 1, Vk: selVkC, Fl: 2},
		selKeyInput{Type: 1, Vk: selVkControl, Fl: 2},
	)
	procSelSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(selKeyInput{}))
}

func readWinClipboardText() (string, bool) {
	if avail, _, _ := procSelIsClipFmtAvail.Call(selCfUnicode); avail == 0 {
		return "", false
	}
	opened := false
	for range 5 {
		if ok, _, _ := procSelOpenClipboard.Call(0); ok != 0 {
			opened = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !opened {
		return "", false
	}
	defer procSelCloseClipboard.Call()
	handle, _, _ := procSelGetClipboardData.Call(selCfUnicode)
	if handle == 0 {
		return "", false
	}
	locked, _, _ := procSelGlobalLock.Call(handle)
	if locked == 0 {
		return "", false
	}
	defer procSelGlobalUnlock.Call(handle)
	size, _, _ := procSelGlobalSize.Call(handle)
	if size < 2 {
		return "", false
	}
	if size > 256*1024 {
		size = 256 * 1024
	}
	buf := make([]uint16, size/2)
	var read uintptr
	curProc, _, _ := procSelGetCurrentProcess.Call()
	ok, _, _ := procSelReadProcessMemory.Call(curProc, locked, uintptr(unsafe.Pointer(&buf[0])), size, uintptr(unsafe.Pointer(&read)))
	if ok == 0 || read < 2 {
		return "", false
	}
	return windows.UTF16ToString(buf[:read/2]), true
}

func writeWinClipboardText(text string) {
	u16 := windows.StringToUTF16(text)
	bytesLen := uintptr(len(u16) * 2)
	opened := false
	for range 5 {
		if ok, _, _ := procSelOpenClipboard.Call(0); ok != 0 {
			opened = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !opened {
		return
	}
	defer procSelCloseClipboard.Call()
	procSelEmptyClipboard.Call()
	mem, _, _ := procSelGlobalAlloc.Call(selGmemMoveable, bytesLen)
	if mem == 0 {
		return
	}
	ptr, _, _ := procSelGlobalLock.Call(mem)
	if ptr == 0 {
		return
	}
	procSelRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&u16[0])), bytesLen)
	procSelGlobalUnlock.Call(mem)
	procSelSetClipboardData.Call(selCfUnicode, mem)
}
