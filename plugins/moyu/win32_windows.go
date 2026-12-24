//go:build windows

package main

import (
	"image"
	"math"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32Mod   = windows.NewLazySystemDLL("user32.dll")
	gdi32Mod    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32Mod = windows.NewLazySystemDLL("kernel32.dll")
	dwmapiMod   = windows.NewLazySystemDLL("dwmapi.dll")
	shell32Mod  = windows.NewLazySystemDLL("shell32.dll")
	uxthemeMod  = windows.NewLazySystemDLL("uxtheme.dll")

	winProcCache sync.Map
)

type winProcKey struct {
	dll  *windows.LazyDLL
	name string
}

func winCall(dll *windows.LazyDLL, name string, args ...uintptr) uintptr {
	key := winProcKey{dll: dll, name: name}
	var p *windows.LazyProc
	if cached, ok := winProcCache.Load(key); ok {
		p = cached.(*windows.LazyProc)
	} else {
		p = dll.NewProc(name)
		if p.Find() != nil {
			winProcCache.Store(key, (*windows.LazyProc)(nil))
			return 0
		}
		winProcCache.Store(key, p)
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

type trackMouseEventStruct struct {
	Size      uint32
	Flags     uint32
	HwndTrack uintptr
	HoverTime uint32
}

type appBarData struct {
	CBSize          uint32
	HWnd            uintptr
	CallbackMessage uint32
	Edge            uint32
	Rect            winRect
	LParam          uintptr
}

const (
	wsChild         = 0x40000000
	wsClipSiblings  = 0x04000000
	wsPopup         = 0x80000000
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000

	gwlStyle    = ^uintptr(15) // -16
	gwlExStyle  = ^uintptr(19) // -20
	hwndTop     = uintptr(0)
	hwndTopmost = ^uintptr(0) // -1
	gwChild     = 5

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040
	swHide          = 0
	swShowNA        = 8

	wmDestroy        = 0x0002
	wmSettingChange  = 0x001A
	wmDisplayChange  = 0x007E
	wmTimer          = 0x0113
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmMouseWheel     = 0x020A
	wmCaptureChanged = 0x0215
	wmMouseLeave     = 0x02A3
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000

	tmeLeave = 0x00000002

	wdaNone               = 0x00000000
	wdaExcludeFromCapture = 0x00000011

	mfString       = 0x0000
	mfSeparator    = 0x0800
	mfChecked      = 0x0008
	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNonotify    = 0x0080

	monitorDefaultPrim = 1
	monitorDefaultNear = 2

	qnsRunningD3D   = 3 // QUNS_RUNNING_D3D_FULL_SCREEN
	qnsPresentation = 4 // QUNS_PRESENTATION_MODE

	abmGetState = 0x00000004
	absAutoHide = 0x00000001
)

func uiScaleForWindow(hwnd uintptr) float64 {
	if hwnd != 0 {
		if dpi := winCall(user32Mod, "GetDpiForWindow", hwnd); dpi >= 96 {
			return float64(dpi) / 96.0
		}
	}
	return 1.0
}

func dip(n int, scale float64) int {
	return int(math.Round(float64(n) * scale))
}

func setWindowDisplayAffinity(hwnd uintptr, exclude bool) {
	if hwnd == 0 {
		return
	}
	affinity := uintptr(wdaNone)
	if exclude {
		affinity = uintptr(wdaExcludeFromCapture)
	}
	winCall(user32Mod, "SetWindowDisplayAffinity", hwnd, affinity)
}

func setWindowExStyleBit(hwnd uintptr, bit uintptr, enable bool) {
	if hwnd == 0 {
		return
	}
	ex := winCall(user32Mod, "GetWindowLongPtrW", hwnd, gwlExStyle)
	if enable {
		ex |= bit
	} else {
		ex &^= bit
	}
	winCall(user32Mod, "SetWindowLongPtrW", hwnd, gwlExStyle, ex)
}

func configureLayeredDWM(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	const (
		dwmwaUseImmersiveDarkMode   = 20
		dwmwaWindowCornerPreference = 33
		dwmwcpDoNotRound            = 1
	)
	d := uint32(0)
	if dark {
		d = 1
	}
	winCall(dwmapiMod, "DwmSetWindowAttribute", hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&d)), 4)
	winCall(user32Mod, "SetWindowRgn", hwnd, 0, 0)
	// Per-pixel alpha handles crisp anti-aliased rounded corners without DWM clipping artifacts.
	noRound := uint32(dwmwcpDoNotRound)
	winCall(dwmapiMod, "DwmSetWindowAttribute", hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&noRound)), 4)
}

func setNativeMenuTheme(dark bool) {
	p := uxthemeMod.NewProc("#135")
	if p.Find() == nil {
		mode := uintptr(3) // ForceLight
		if dark {
			mode = 2 // ForceDark
		}
		_, _, _ = p.Call(mode)
	}
	flush := uxthemeMod.NewProc("#136")
	if flush.Find() == nil {
		_, _, _ = flush.Call()
	}
}

func trackMouseLeave(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	tme := trackMouseEventStruct{
		Size:      uint32(unsafe.Sizeof(trackMouseEventStruct{})),
		Flags:     tmeLeave,
		HwndTrack: hwnd,
	}
	winCall(user32Mod, "TrackMouseEvent", uintptr(unsafe.Pointer(&tme)))
}

func isWindow(hwnd uintptr) bool {
	return hwnd != 0 && winCall(user32Mod, "IsWindow", hwnd) != 0
}

func isWindowVisible(hwnd uintptr) bool {
	return hwnd != 0 && winCall(user32Mod, "IsWindowVisible", hwnd) != 0
}

func cursorPos() image.Point {
	var pt winPoint
	winCall(user32Mod, "GetCursorPos", uintptr(unsafe.Pointer(&pt)))
	return image.Pt(int(pt.X), int(pt.Y))
}

func windowScreenRect(hwnd uintptr) image.Rectangle {
	if hwnd == 0 {
		return image.Rectangle{}
	}
	var wr winRect
	if winCall(user32Mod, "GetWindowRect", hwnd, uintptr(unsafe.Pointer(&wr))) == 0 {
		return image.Rectangle{}
	}
	return wr.rect()
}

func workAreaForWindow(hwnd uintptr) image.Rectangle {
	var mon uintptr
	if hwnd != 0 {
		mon = winCall(user32Mod, "MonitorFromWindow", hwnd, monitorDefaultNear)
	}
	if mon == 0 {
		pt := winPoint{0, 0}
		mon = winCall(user32Mod, "MonitorFromPoint", uintptr(*(*uint64)(unsafe.Pointer(&pt))), monitorDefaultPrim)
	}
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if winCall(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) != 0 {
		return mi.Work.rect()
	}
	return image.Rect(0, 0, 1920, 1040)
}

func workAreaForRect(r image.Rectangle) image.Rectangle {
	wr := winRect{
		Left:   int32(r.Min.X),
		Top:    int32(r.Min.Y),
		Right:  int32(r.Max.X),
		Bottom: int32(r.Max.Y),
	}
	mon := winCall(user32Mod, "MonitorFromRect", uintptr(unsafe.Pointer(&wr)), monitorDefaultNear)
	if mon == 0 {
		return workAreaForWindow(0)
	}
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if winCall(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) != 0 {
		return mi.Work.rect()
	}
	return image.Rect(0, 0, 1920, 1040)
}

func isIgnoredShellClass(cls string) bool {
	return cls == "Progman" || cls == "WorkerW" || cls == "Shell_TrayWnd" || cls == "Shell_SecondaryTrayWnd"
}

func getWindowProcessName(hwnd uintptr) string {
	var pid uint32
	winCall(user32Mod, "GetWindowThreadProcessId", hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, 512)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil || size == 0 {
		return ""
	}
	full := windows.UTF16ToString(buf[:size])
	return filepath.Base(full)
}

func getWindowTitle(hwnd uintptr) string {
	var buf [256]uint16
	n := winCall(user32Mod, "GetWindowTextW", hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func getForegroundAppInfo(ignore ...uintptr) (exeName, title string, isFullscreen bool, valid bool) {
	var state uint32
	if winCall(shell32Mod, "SHQueryUserNotificationState", uintptr(unsafe.Pointer(&state))) == 0 {
		if state == qnsRunningD3D || state == qnsPresentation {
			return "", "", true, true
		}
	}
	fg := winCall(user32Mod, "GetForegroundWindow")
	if fg == 0 {
		return "", "", false, false
	}
	for _, ig := range ignore {
		if ig != 0 && fg == ig {
			return "", "", false, false
		}
	}
	var clsBuf [64]uint16
	if n := winCall(user32Mod, "GetClassNameW", fg, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf))); n > 0 {
		if isIgnoredShellClass(windows.UTF16ToString(clsBuf[:n])) {
			return "", "", false, false
		}
	}
	var wr winRect
	if winCall(user32Mod, "GetWindowRect", fg, uintptr(unsafe.Pointer(&wr))) != 0 {
		mon := winCall(user32Mod, "MonitorFromWindow", fg, monitorDefaultNear)
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if winCall(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) != 0 {
			wRect := wr.rect()
			mRect := mi.Monitor.rect()
			isFullscreen = wRect.Min.X <= mRect.Min.X && wRect.Min.Y <= mRect.Min.Y &&
				wRect.Max.X >= mRect.Max.X && wRect.Max.Y >= mRect.Max.Y
		}
	}
	exeName = getWindowProcessName(fg)
	title = getWindowTitle(fg)
	return exeName, title, isFullscreen, true
}

// taskbarLayout holds the Windows 11 primary taskbar bounds and theme state.
type taskbarLayout struct {
	hwnd       uintptr
	barRect    image.Rectangle
	trayRect   image.Rectangle
	scale      float64
	dark       bool
	autoHidden bool
	valid      bool
}

var (
	taskbarPrefMu       sync.Mutex
	taskbarPrefAt       time.Time
	taskbarPrefDark     = true
	taskbarPrefAutoHide bool
	taskbarPrefAutoHwnd uintptr
)

func invalidateTaskbarPrefCache() {
	taskbarPrefMu.Lock()
	taskbarPrefAt = time.Time{}
	taskbarPrefMu.Unlock()
}

func readTaskbarPrefs(hwnd uintptr) (dark, autoHide bool) {
	now := time.Now()
	taskbarPrefMu.Lock()
	if !taskbarPrefAt.IsZero() && taskbarPrefAutoHwnd == hwnd && now.Sub(taskbarPrefAt) < 5*time.Second {
		dark, autoHide = taskbarPrefDark, taskbarPrefAutoHide
		taskbarPrefMu.Unlock()
		return dark, autoHide
	}
	taskbarPrefMu.Unlock()

	dark = true
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("SystemUsesLightTheme"); err == nil {
			dark = v == 0
		}
		_ = k.Close()
	}
	abd := appBarData{CBSize: uint32(unsafe.Sizeof(appBarData{})), HWnd: hwnd}
	state := winCall(shell32Mod, "SHAppBarMessage", abmGetState, uintptr(unsafe.Pointer(&abd)))
	autoHide = (state & absAutoHide) != 0

	taskbarPrefMu.Lock()
	taskbarPrefAt = now
	taskbarPrefAutoHwnd = hwnd
	taskbarPrefDark = dark
	taskbarPrefAutoHide = autoHide
	taskbarPrefMu.Unlock()
	return dark, autoHide
}

func probeTaskbar() taskbarLayout {
	var out taskbarLayout
	clsTray, _ := windows.UTF16PtrFromString("Shell_TrayWnd")
	hwnd := winCall(user32Mod, "FindWindowW", uintptr(unsafe.Pointer(clsTray)), 0)
	if hwnd == 0 {
		return out
	}
	out.hwnd = hwnd
	var br winRect
	if winCall(user32Mod, "GetWindowRect", hwnd, uintptr(unsafe.Pointer(&br))) == 0 {
		return out
	}
	out.barRect = br.rect()
	if out.barRect.Dx() <= 0 || out.barRect.Dy() <= 0 {
		return out
	}
	out.scale = uiScaleForWindow(hwnd)
	out.valid = true

	var autoHide bool
	out.dark, autoHide = readTaskbarPrefs(hwnd)

	clsNotify, _ := windows.UTF16PtrFromString("TrayNotifyWnd")
	notifyHwnd := winCall(user32Mod, "FindWindowExW", hwnd, 0, uintptr(unsafe.Pointer(clsNotify)), 0)
	if notifyHwnd != 0 {
		var nr winRect
		if winCall(user32Mod, "GetWindowRect", notifyHwnd, uintptr(unsafe.Pointer(&nr))) != 0 {
			out.trayRect = nr.rect()
		}
	}

	if autoHide {
		mon := winCall(user32Mod, "MonitorFromWindow", hwnd, monitorDefaultNear)
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if winCall(user32Mod, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi))) != 0 {
			mRect := mi.Monitor.rect()
			if out.barRect.Min.Y >= mRect.Max.Y-4 {
				out.autoHidden = true
			}
		}
	}
	return out
}

func computeTaskbarWidgetRect(tb taskbarLayout, width, height, offsetX int) image.Rectangle {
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

// attachToTaskbar reparents hwnd as a WS_CHILD | WS_EX_LAYERED child of Shell_TrayWnd
// so it shares the taskbar's DWM band and stays visible on window switches.
func attachToTaskbar(hwnd, trayHwnd uintptr) bool {
	if hwnd == 0 || trayHwnd == 0 {
		return false
	}
	style := winCall(user32Mod, "GetWindowLongPtrW", hwnd, gwlStyle)
	style &^= wsPopup
	style |= wsChild | wsClipSiblings
	winCall(user32Mod, "SetWindowLongPtrW", hwnd, gwlStyle, style)

	ex := winCall(user32Mod, "GetWindowLongPtrW", hwnd, gwlExStyle)
	ex &^= wsExTopmost
	ex |= wsExLayered | wsExToolWindow | wsExNoActivate
	winCall(user32Mod, "SetWindowLongPtrW", hwnd, gwlExStyle, ex)

	return winCall(user32Mod, "SetParent", hwnd, trayHwnd) != 0
}

func detachFromTaskbar(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	winCall(user32Mod, "SetParent", hwnd, 0)
	style := winCall(user32Mod, "GetWindowLongPtrW", hwnd, gwlStyle)
	style &^= wsChild | wsClipSiblings
	style |= wsPopup
	winCall(user32Mod, "SetWindowLongPtrW", hwnd, gwlStyle, style)
}

// ensureTopTaskbarChild keeps hwnd above Windows 11's XAML DesktopWindowContentBridge sibling.
func ensureTopTaskbarChild(hwnd, trayHwnd uintptr) {
	if hwnd == 0 || trayHwnd == 0 {
		return
	}
	if winCall(user32Mod, "GetWindow", trayHwnd, gwChild) != hwnd {
		winCall(user32Mod, "SetWindowPos", hwnd, hwndTop, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}
