//go:build windows

package main

import (
	"image"
	"math"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32Mod  = windows.NewLazySystemDLL("user32.dll")
	gdi32Mod   = windows.NewLazySystemDLL("gdi32.dll")
	dwmapiMod  = windows.NewLazySystemDLL("dwmapi.dll")
	shell32Mod = windows.NewLazySystemDLL("shell32.dll")
	uxthemeMod = windows.NewLazySystemDLL("uxtheme.dll")

	procCache sync.Map
)

type procKey struct {
	dll  *windows.LazyDLL
	name string
}

func call(dll *windows.LazyDLL, name string, args ...uintptr) uintptr {
	key := procKey{dll: dll, name: name}
	var p *windows.LazyProc
	if cached, ok := procCache.Load(key); ok {
		p = cached.(*windows.LazyProc)
	} else {
		p = dll.NewProc(name)
		if p.Find() != nil {
			procCache.Store(key, (*windows.LazyProc)(nil))
			return 0
		}
		procCache.Store(key, p)
	}
	if p == nil {
		return 0
	}
	r0, _, _ := p.Call(args...)
	return r0
}

type winPoint struct {
	X, Y int32
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

func (r winRect) rect() image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

type winMsg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
	Private uint32
}

type wndClassExW struct {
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

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

const (
	wsChild              = 0x40000000
	wsClipSiblings       = 0x04000000
	wsPopup              = 0x80000000
	wsVisible            = 0x10000000
	wsExTopmost          = 0x00000008
	wsExTransparent      = 0x00000020
	wsExToolWindow       = 0x00000080
	wsExLayered          = 0x00080000
	wsExNoActivate       = 0x08000000
	gwlStyle             = ^uintptr(15) // -16
	gwlExStyle           = ^uintptr(19) // -20
	hwndTop              = uintptr(0)
	hwndTopmost          = ^uintptr(0) // -1
	gwChild              = 5
	swpNoSize            = 0x0001
	swpNoMove            = 0x0002
	swpNoZOrder          = 0x0004
	swpNoActivate        = 0x0010
	swpFrameChanged      = 0x0020
	swpShowWindow        = 0x0040
	swpHideWindow        = 0x0080
	swHide               = 0
	swShowNA             = 8
	wmDestroy            = 0x0002
	wmLButtonDown        = 0x0201
	wmLButtonUp          = 0x0202
	wmLButtonDblClk      = 0x0203
	wmMouseMove          = 0x0200
	wmRButtonUp          = 0x0205
	wmTimer              = 0x0113
	wmDisplayChange      = 0x007E
	wmSettingChange      = 0x001A
	wmDpiChanged         = 0x02E0
	wmApp                = 0x8000
	mfString             = 0x0000
	mfSeparator          = 0x0800
	mfChecked            = 0x0008
	tpmRightButton       = 0x0002
	tpmReturnCmd         = 0x0100
	tpmNonotify          = 0x0080
	monitorDefaultNear   = 2
	monitorDefaultPrim   = 1
	qnsBusy              = 2 // QUNS_BUSY (fullscreen)
	qnsRunningD3D        = 3 // QUNS_RUNNING_D3D_FULL_SCREEN
	qnsPresentation      = 4 // QUNS_PRESENTATION_MODE
	abmGetState          = 0x00000004
	absAutoHide          = 0x00000001
)

func rgbToColorRef(rgb uint32) uintptr {
	return uintptr((rgb&255)<<16 | (rgb & 0xFF00) | (rgb>>16)&255)
}

func uiScaleForWindow(hwnd uintptr) float64 {
	if hwnd != 0 {
		if dpi := call(user32Mod, "GetDpiForWindow", hwnd); dpi >= 96 {
			return float64(dpi) / 96.0
		}
	}
	return 1.0
}

func dip(n int, scale float64) int {
	return int(math.Round(float64(n) * scale))
}

func defaultPluginTheme() pluginsdk.Theme {
	op := float32(0.75)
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

func effectiveOpacity(t pluginsdk.Theme, cfg Config) float64 {
	if !cfg.FollowHostTheme {
		return clampFloat(cfg.Opacity, 0.15, 1.0)
	}
	if t.Opacity != nil && !math.IsNaN(float64(*t.Opacity)) {
		return clampFloat(float64(*t.Opacity), 0.15, 1.0)
	}
	return clampFloat(cfg.Opacity, 0.15, 1.0)
}

// applyWindowMaterial applies Windows 11 Acrylic blur with hardware-rounded DWM corners,
// or disables backdrop and clears any GDI window region so UpdateLayeredWindow renders
// smooth per-pixel anti-aliased rounded corners without 1-bit HRGN staircase clipping.
func applyWindowMaterial(hwnd uintptr, w, h, radius int, t pluginsdk.Theme, cfg Config) string {
	if hwnd == 0 {
		return "none"
	}
	const (
		dwmwaUseImmersiveDarkMode   = 20
		dwmwaWindowCornerPreference = 33
		dwmwaBorderColor            = 34
		dwmwcpDoNotRound            = 1
		dwmwcpRound                 = 2
		dwmColorNone                = 0xFFFFFFFE
	)
	dark := uint32(0)
	if t.Dark {
		dark = 1
	}
	call(dwmapiMod, "DwmSetWindowAttribute", hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&dark)), 4)

	// Clear any GDI clip region: 1-bit HRGN disables Win11 DWM corner rounding on Acrylic
	// and causes jagged edges on non-Acrylic UpdateLayeredWindow cards.
	call(user32Mod, "SetWindowRgn", hwnd, 0, 0)

	policy := struct{ State, Flags, Gradient, Animation uint32 }{}
	attr := struct {
		Attribute int32
		Data      unsafe.Pointer
		Size      uintptr
	}{19, unsafe.Pointer(&policy), unsafe.Sizeof(policy)}

	proc := user32Mod.NewProc("SetWindowCompositionAttribute")
	hasSWCA := proc.Find() == nil
	if hasSWCA {
		// Reset previous composition attribute first.
		_, _, _ = syscall.SyscallN(proc.Addr(), hwnd, uintptr(unsafe.Pointer(&attr)))
	}

	if cfg.FollowHostTheme && t.Backdrop == "acrylic" && hasSWCA {
		corner := uint32(dwmwcpRound)
		call(dwmapiMod, "DwmSetWindowAttribute", hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), 4)
		borderNone := uint32(dwmColorNone)
		call(dwmapiMod, "DwmSetWindowAttribute", hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&borderNone)), 4)

		op := effectiveOpacity(t, cfg)
		alphaByte := uint32(max(12, int(op*255+0.5)))
		policy.State = 4 // ACCENT_ENABLE_ACRYLICBLURBEHIND
		policy.Flags = 2
		policy.Gradient = alphaByte<<24 | uint32(rgbToColorRef(t.Background))
		if r0, _, _ := syscall.SyscallN(proc.Addr(), hwnd, uintptr(unsafe.Pointer(&attr))); r0 != 0 {
			return "acrylic"
		}
	}

	// Non-acrylic layered windows paint their own anti-aliased rounded corners via per-pixel alpha.
	noRound := uint32(dwmwcpDoNotRound)
	call(dwmapiMod, "DwmSetWindowAttribute", hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&noRound)), 4)
	return "none"
}

func setNativeMenuTheme(dark bool) {
	// uxtheme ordinal 135: SetPreferredAppMode (1 = AllowDark, 2 = ForceDark, 3 = ForceLight)
	p := uxthemeMod.NewProc("#135")
	if p.Find() == nil {
		mode := uintptr(3)
		if dark {
			mode = 2
		}
		_, _, _ = p.Call(mode)
	}
	flush := uxthemeMod.NewProc("#136")
	if flush.Find() == nil {
		_, _, _ = flush.Call()
	}
}

func workAreaForWindow(hwnd uintptr) image.Rectangle {
	var mon uintptr
	if hwnd != 0 {
		mon = call(user32Mod, "MonitorFromWindow", hwnd, monitorDefaultNear)
	}
	if mon == 0 {
		pt := winPoint{0, 0}
		mon = call(user32Mod, "MonitorFromPoint", uintptr(*(*uint64)(unsafe.Pointer(&pt))), monitorDefaultPrim)
	}
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if call(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) != 0 {
		return mi.Work.rect()
	}
	return image.Rect(0, 0, 1920, 1040)
}

func isFullscreenActive(ignoreA, ignoreB uintptr) bool {
	var state uint32
	if call(shell32Mod, "SHQueryUserNotificationState", uintptr(unsafe.Pointer(&state))) == 0 {
		if state == qnsRunningD3D || state == qnsPresentation {
			return true
		}
	}
	fg := call(user32Mod, "GetForegroundWindow")
	if fg == 0 || fg == ignoreA || fg == ignoreB {
		return false
	}
	// Ignore desktop & shell taskbar windows.
	var clsBuf [64]uint16
	n := call(user32Mod, "GetClassNameW", fg, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	if n > 0 {
		cls := windows.UTF16ToString(clsBuf[:n])
		if cls == "Progman" || cls == "WorkerW" || cls == "Shell_TrayWnd" || cls == "Shell_SecondaryTrayWnd" {
			return false
		}
	}
	var wr winRect
	if call(user32Mod, "GetWindowRect", fg, uintptr(unsafe.Pointer(&wr))) == 0 {
		return false
	}
	mon := call(user32Mod, "MonitorFromWindow", fg, monitorDefaultNear)
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if call(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) == 0 {
		return false
	}
	wRect := wr.rect()
	mRect := mi.Monitor.rect()
	return wRect.Min.X <= mRect.Min.X && wRect.Min.Y <= mRect.Min.Y &&
		wRect.Max.X >= mRect.Max.X && wRect.Max.Y >= mRect.Max.Y
}

// taskbarLayout holds the Windows 11 primary taskbar bounds and theme state.
type taskbarLayout struct {
	hwnd        uintptr
	barRect     image.Rectangle
	trayRect    image.Rectangle
	scale       float64
	centered    bool
	dark        bool
	autoHidden  bool
	valid       bool
}

type appBarData struct {
	CBSize           uint32
	HWnd             uintptr
	CallbackMessage  uint32
	Edge             uint32
	Rect             winRect
	LParam           uintptr
}

var (
	taskbarPrefMu        sync.Mutex
	taskbarPrefAt        time.Time
	taskbarPrefDark      = true
	taskbarPrefCentered  = true
	taskbarPrefAutoHide  bool
	taskbarPrefAutoHwnd  uintptr
)

func invalidateTaskbarPrefCache() {
	taskbarPrefMu.Lock()
	taskbarPrefAt = time.Time{}
	taskbarPrefMu.Unlock()
}

func readTaskbarPrefs(hwnd uintptr) (dark, centered, autoHide bool) {
	now := time.Now()
	taskbarPrefMu.Lock()
	if !taskbarPrefAt.IsZero() && taskbarPrefAutoHwnd == hwnd && now.Sub(taskbarPrefAt) < 5*time.Second {
		dark, centered, autoHide = taskbarPrefDark, taskbarPrefCentered, taskbarPrefAutoHide
		taskbarPrefMu.Unlock()
		return dark, centered, autoHide
	}
	taskbarPrefMu.Unlock()

	dark = true
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("SystemUsesLightTheme"); err == nil {
			dark = v == 0
		}
		_ = k.Close()
	}
	centered = true
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("TaskbarAl"); err == nil {
			centered = v != 0
		}
		_ = k.Close()
	}
	abd := appBarData{CBSize: uint32(unsafe.Sizeof(appBarData{})), HWnd: hwnd}
	state := call(shell32Mod, "SHAppBarMessage", abmGetState, uintptr(unsafe.Pointer(&abd)))
	autoHide = (state & absAutoHide) != 0

	taskbarPrefMu.Lock()
	taskbarPrefAt = now
	taskbarPrefAutoHwnd = hwnd
	taskbarPrefDark = dark
	taskbarPrefCentered = centered
	taskbarPrefAutoHide = autoHide
	taskbarPrefMu.Unlock()
	return dark, centered, autoHide
}

func probeTaskbar() taskbarLayout {
	var out taskbarLayout
	clsTray, _ := windows.UTF16PtrFromString("Shell_TrayWnd")
	hwnd := call(user32Mod, "FindWindowW", uintptr(unsafe.Pointer(clsTray)), 0)
	if hwnd == 0 {
		return out
	}
	out.hwnd = hwnd
	var br winRect
	if call(user32Mod, "GetWindowRect", hwnd, uintptr(unsafe.Pointer(&br))) == 0 {
		return out
	}
	out.barRect = br.rect()
	if out.barRect.Dx() <= 0 || out.barRect.Dy() <= 0 {
		return out
	}
	out.scale = uiScaleForWindow(hwnd)
	out.valid = true

	var autoHide bool
	out.dark, out.centered, autoHide = readTaskbarPrefs(hwnd)

	// Find TrayNotifyWnd on the right side of the taskbar.
	clsNotify, _ := windows.UTF16PtrFromString("TrayNotifyWnd")
	notifyHwnd := call(user32Mod, "FindWindowExW", hwnd, 0, uintptr(unsafe.Pointer(clsNotify)), 0)
	if notifyHwnd != 0 {
		var nr winRect
		if call(user32Mod, "GetWindowRect", notifyHwnd, uintptr(unsafe.Pointer(&nr))) != 0 {
			out.trayRect = nr.rect()
		}
	}

	// Check if taskbar is auto-hidden and currently off-screen.
	if autoHide {
		mon := call(user32Mod, "MonitorFromWindow", hwnd, monitorDefaultNear)
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if call(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) != 0 {
			mRect := mi.Monitor.rect()
			// If bottom taskbar's top edge is nearly off the monitor bottom, it's collapsed.
			if out.barRect.Min.Y >= mRect.Max.Y-4 {
				out.autoHidden = true
			}
		}
	}
	return out
}

func computeTaskbarWidgetRect(tb taskbarLayout, width, height, offsetX int) image.Rectangle {
	// Default: place cleanly to the left of TrayNotifyWnd (system tray / clock area).
	margin := dip(8, tb.scale)
	var x int
	if tb.trayRect.Dx() > 0 && tb.trayRect.Min.X > tb.barRect.Min.X {
		x = tb.trayRect.Min.X - width - margin
	} else {
		x = tb.barRect.Max.X - width - dip(180, tb.scale)
	}
	x += dip(offsetX, tb.scale)
	minX := tb.barRect.Min.X + dip(4, tb.scale)
	maxX := tb.barRect.Max.X - width - dip(4, tb.scale)
	if maxX < minX {
		maxX = minX
	}
	if x < minX {
		x = minX
	}
	if x > maxX {
		x = maxX
	}
	y := tb.barRect.Min.Y + (tb.barRect.Dy()-height)/2
	return image.Rect(x, y, x+width, y+height)
}

func setWindowExStyleBit(hwnd uintptr, bit uintptr, enable bool) {
	if hwnd == 0 {
		return
	}
	ex := call(user32Mod, "GetWindowLongPtrW", hwnd, gwlExStyle)
	if enable {
		ex |= bit
	} else {
		ex &^= bit
	}
	call(user32Mod, "SetWindowLongPtrW", hwnd, gwlExStyle, ex)
}

func isWindow(hwnd uintptr) bool {
	return hwnd != 0 && call(user32Mod, "IsWindow", hwnd) != 0
}

func isWindowVisible(hwnd uintptr) bool {
	return hwnd != 0 && call(user32Mod, "IsWindowVisible", hwnd) != 0
}

func cursorPos() image.Point {
	var pt winPoint
	call(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
	return image.Pt(int(pt.X), int(pt.Y))
}

func windowScreenRect(hwnd uintptr) image.Rectangle {
	if hwnd == 0 {
		return image.Rectangle{}
	}
	var wr winRect
	if call(user32Mod, "GetWindowRect", hwnd, uintptr(unsafe.Pointer(&wr))) == 0 {
		return image.Rectangle{}
	}
	return wr.rect()
}

// attachToTaskbar reparents hwnd as a WS_CHILD | WS_EX_LAYERED child of Shell_TrayWnd
// so it shares the taskbar's exact DWM band and never drops behind it on window switches.
func attachToTaskbar(hwnd, trayHwnd uintptr) bool {
	if hwnd == 0 || trayHwnd == 0 {
		return false
	}
	style := call(user32Mod, "GetWindowLongPtrW", hwnd, gwlStyle)
	style &^= wsPopup
	style |= wsChild | wsClipSiblings
	call(user32Mod, "SetWindowLongPtrW", hwnd, gwlStyle, style)

	ex := call(user32Mod, "GetWindowLongPtrW", hwnd, gwlExStyle)
	ex &^= wsExTopmost
	ex |= wsExLayered | wsExToolWindow | wsExNoActivate
	call(user32Mod, "SetWindowLongPtrW", hwnd, gwlExStyle, ex)

	if call(user32Mod, "SetParent", hwnd, trayHwnd) == 0 {
		return false
	}
	return true
}

func detachFromTaskbar(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	call(user32Mod, "SetParent", hwnd, 0)
	style := call(user32Mod, "GetWindowLongPtrW", hwnd, gwlStyle)
	style &^= wsChild | wsClipSiblings
	style |= wsPopup
	call(user32Mod, "SetWindowLongPtrW", hwnd, gwlStyle, style)
}

// ensureTopTaskbarChild keeps hwnd above Windows 11's XAML DesktopWindowContentBridge sibling.
func ensureTopTaskbarChild(hwnd, trayHwnd uintptr) {
	if hwnd == 0 || trayHwnd == 0 {
		return
	}
	if call(user32Mod, "GetWindow", trayHwnd, gwChild) != hwnd {
		call(user32Mod, "SetWindowPos", hwnd, hwndTop, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

func computeFlyoutPos(anchor image.Rectangle, w, h int, work image.Rectangle, scale float64) image.Point {
	gap := dip(8, scale)
	x := anchor.Min.X + (anchor.Dx()-w)/2
	y := anchor.Min.Y - h - gap
	if y < work.Min.Y {
		// Taskbar at top of screen: open below anchor instead.
		y = anchor.Max.Y + gap
	}
	if x < work.Min.X+dip(6, scale) {
		x = work.Min.X + dip(6, scale)
	}
	if x+w > work.Max.X-dip(6, scale) {
		x = work.Max.X - w - dip(6, scale)
	}
	if y+h > work.Max.Y {
		y = work.Max.Y - h
	}
	if y < work.Min.Y {
		y = work.Min.Y
	}
	return image.Pt(x, y)
}
