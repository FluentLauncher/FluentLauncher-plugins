//go:build windows

package main

import (
	"errors"
	"image"
	"image/draw"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
	"golang.org/x/sys/windows"
)

type desktop struct {
	controller  uintptr
	uiThread    uint32
	jobs        chan func()
	done        chan struct{}
	active      atomic.Int32
	capturing   atomic.Bool
	pins        map[uintptr]*pinWindow
	pinOrder    []uintptr // back to front, preserved while hidden or excluded from capture
	selection   *selectionWindow
	scrolling   *scrollWindow
	recording   *recordWindow
	delaying    *delayWindow
	preferences preferences
	settings    settingsStore
	theme       pluginsdk.Theme
	popups      map[uintptr]*popupWindow
	menuRoot    *popupWindow
	tempDir     string
	onError     func(error)                                // controlled native tests can inspect errors without a modal dialog
	captureLong func(image.Rectangle) (*image.RGBA, error) // nil uses the desktop; native QA may render its own controlled target
	// Tests replace the recorded frames and the output folder; empty uses the desktop and the Videos folder.
	recordSource func(region image.Rectangle, out image.Point) (frameSource, error)
	recordDir    string
	recordAudio  func(loopback bool) (audioSource, error)
	// Tests replace the recognizer and both directions of the user's clipboard.
	ocr         func(*image.RGBA) (string, error)
	textOut     func(string) error
	imageOut    func(*image.RGBA) error
	pastedImage func() (*image.RGBA, error)
	// Tests replace the capture that follows a delay; nil captures the desktop.
	captureAfterDelay func()
}

func (d *desktop) recognize(img *image.RGBA) (string, error) {
	if d.ocr != nil {
		return d.ocr(img)
	}
	return recognizeTextWithLang(img, d.readPreferences().OCRLanguage)
}

func (d *desktop) writeText(text string) error {
	if d.textOut != nil {
		return d.textOut(text)
	}
	return copyText(d.controller, text)
}

// pinClipboard shows the picture on the clipboard as a pin on the monitor
// under the pointer. Reading and decoding stay off the GUI thread.
func (d *desktop) pinClipboard() {
	monitor := currentMonitor(cursorPoint())
	d.active.Add(1)
	go func() {
		var img *image.RGBA
		var err error
		if d.pastedImage != nil {
			img, err = d.pastedImage()
		} else {
			img, err = readClipboardImage(d.controller)
		}
		_ = d.post(func() {
			defer d.active.Add(-1)
			if err == nil {
				shown := pastedPinBounds(img.Rect.Size(), monitor)
				_, err = d.openPinAt(img, image.Rectangle{Min: shown.Min, Max: shown.Min.Add(img.Rect.Size())}, shown)
			}
			d.report(d.controller, err)
		})
	}()
}

// Accessed only on the locked GUI thread, including synchronous Win32 callbacks.
var gui *desktop

func newDesktop() (*desktop, error) {
	call(user32, "SetProcessDpiAwarenessContext", ^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	call(ole32, "OleInitialize", 0)
	d := &desktop{jobs: make(chan func(), 64), done: make(chan struct{}), pins: make(map[uintptr]*pinWindow), preferences: loadPreferences(), theme: defaultTheme(), popups: make(map[uintptr]*popupWindow)}
	d.uiThread = windows.GetCurrentThreadId()
	gui = d
	callback := windows.NewCallback(windowProcedure)
	for _, name := range []string{"FLScreenshotController", "FLScreenshotSelection", "FLScreenshotPin", "FLScreenshotShadow", "FLScreenshotMenu", "FLScreenshotLong", "FLScreenshotOutline", "FLScreenshotRecord", "FLScreenshotMarks", "FLScreenshotDelay"} {
		wc := wndClass{Size: uint32(unsafe.Sizeof(wndClass{})), Style: 0x0008, Proc: callback,
			Instance: call(kernel32, "GetModuleHandleW", 0), Cursor: call(user32, "LoadCursorW", 0, 32512), Name: u16(name)}
		if call(user32, "RegisterClassExW", ptr(&wc)) == 0 {
			existing := wndClass{Size: uint32(unsafe.Sizeof(wndClass{}))}
			if call(user32, "GetClassInfoExW", wc.Instance, ptr(wc.Name), ptr(&existing)) == 0 {
				return nil, errors.New("无法注册截图窗口")
			}
		}
	}
	d.controller = d.createWindow("FLScreenshotController", "FluentLauncher 截图", 0, 0, image.Rect(0, 0, 1, 1))
	if d.controller == 0 {
		return nil, errors.New("无法创建截图控制窗口")
	}
	return d, nil
}

func (d *desktop) createWindow(class, title string, exstyle, owner uintptr, bounds image.Rectangle) uintptr {
	hwnd := call(user32, "CreateWindowExW", exstyle, ptr(u16(class)), ptr(u16(title)), wsPopup,
		coord(bounds.Min.X), coord(bounds.Min.Y), bounds.Dx(), bounds.Dy(), owner, 0, call(kernel32, "GetModuleHandleW", 0), 0)
	if hwnd != 0 {
		disabled := uint32(1)
		call(dwmapi, "DwmSetWindowAttribute", hwnd, 3, ptr(&disabled), 4)
	}
	return hwnd
}

func (d *desktop) post(fn func()) error {
	select {
	case <-d.done:
		return errors.New("截图插件已关闭")
	default:
	}
	select {
	case d.jobs <- fn:
		if call(user32, "PostMessageW", d.controller, wmApp, 0, 0) == 0 {
			return errors.New("无法发送截图窗口消息")
		}
		return nil
	case <-d.done:
		return errors.New("截图插件已关闭")
	default:
		return errors.New("截图操作过多，请稍后重试")
	}
}

func (d *desktop) run() {
	defer call(ole32, "OleUninitialize")
	var msg message
	for {
		r := int32(call(user32, "GetMessageW", ptr(&msg), 0, 0, 0))
		if r <= 0 {
			break
		}
		call(user32, "TranslateMessage", ptr(&msg))
		call(user32, "DispatchMessageW", ptr(&msg))
	}
}

func windowProcedure(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	d := gui
	if d == nil {
		return call(user32, "DefWindowProcW", hwnd, msg, wparam, lparam)
	}
	if hwnd == d.controller && msg == wmApp {
		for {
			select {
			case job := <-d.jobs:
				job()
			default:
				return 0
			}
		}
	}
	if s := d.selection; s != nil && hwnd == s.hwnd {
		return s.handle(msg, wparam, lparam)
	}
	if s := d.scrolling; s != nil && hwnd == s.hwnd {
		return s.handle(msg, wparam, lparam)
	}
	if s := d.scrolling; s != nil && hwnd == s.outline {
		return s.paintSourceFrame(msg, wparam, lparam)
	}
	if w := d.recording; w != nil && hwnd == w.hwnd {
		return w.handle(msg, wparam, lparam)
	}
	if w := d.recording; w != nil && hwnd == w.overlay {
		return w.handleMarks(msg, wparam, lparam)
	}
	if w := d.recording; w != nil && hwnd == w.outline {
		return outlineMessage(hwnd, w.region, w.drawOutline, msg, wparam, lparam)
	}
	if w := d.delaying; w != nil && hwnd == w.hwnd {
		return w.handle(msg, wparam, lparam)
	}
	if p := d.popups[hwnd]; p != nil {
		return p.handle(msg, wparam, lparam)
	}
	if p := d.pins[hwnd]; p != nil {
		return p.handle(msg, wparam, lparam)
	}
	return call(user32, "DefWindowProcW", hwnd, msg, wparam, lparam)
}

func (d *desktop) shutdown() {
	select {
	case <-d.done:
		return
	default:
		close(d.done)
	}
	if d.selection != nil {
		d.selection.close()
	}
	if d.delaying != nil {
		d.delaying.cancel()
	}
	if d.scrolling != nil {
		d.scrolling.close(true)
	}
	if d.recording != nil {
		d.recording.close(false) // complete a running recording instead of losing it
	}
	d.closeMenu()
	for _, p := range d.pins {
		p.close()
	}
	if d.tempDir != "" {
		if err := os.RemoveAll(d.tempDir); err != nil {
			log.Print("cleanup screenshot exports: ", err)
		}
	}
	call(user32, "DestroyWindow", d.controller)
	call(user32, "PostQuitMessage", 0)
}

func (d *desktop) report(owner uintptr, err error) {
	if err == nil {
		return
	}
	log.Print(err)
	if d.onError != nil {
		d.onError(err)
		return
	}
	call(user32, "MessageBoxW", owner, ptr(u16(err.Error())), ptr(u16("截图与贴图")), 0x10|0x40000)
}

func (d *desktop) command(id string) {
	switch id {
	case "show", "hide":
		for _, hwnd := range d.pinOrder {
			p := d.pins[hwnd]
			p.state.Hidden = id == "hide"
			p.syncWindow()
		}
	case "close":
		for _, p := range d.pins {
			p.close()
		}
	case "settings":
		d.settingsMenu()
	case "pin-clipboard":
		d.pinClipboard()
	case "record-stop":
		if d.recording != nil {
			d.recording.stop()
		}
	case "folder", "record-folder":
		prefs := d.readPreferences()
		d.active.Add(1)
		go func() {
			var (
				dir string
				err error
			)
			if id == "record-folder" {
				dir, err = resolveSaveDir(prefs.RecordSaveDir, recordingDirectory)
			} else {
				dir, err = resolveSaveDir(prefs.SaveDir, screenshotDirectory)
			}
			if err == nil {
				err = os.MkdirAll(dir, 0755)
			}
			if err == nil && call(shell32, "ShellExecuteW", 0, ptr(u16("open")), ptr(u16(dir)), 0, 0, 1) <= 32 {
				err = errors.New("无法打开保存目录")
			}
			_ = d.post(func() { defer d.active.Add(-1); d.report(d.controller, err) })
		}()
	}
}

func (d *desktop) startCapture(id string, waitSurface bool) {
	if d.selection != nil {
		d.capturing.Store(false)
		return
	}
	d.closeMenu()
	originalFocus := call(user32, "GetForegroundWindow")
	if id == "record-screen" {
		// The live screen is recorded; no frozen snapshot or selection is needed.
		if !d.startRecording(currentMonitor(cursorPoint()), originalFocus) && d.recording == nil {
			d.capturing.Store(false)
		}
		return
	}
	bounds := virtualBounds()
	if id == "screen" {
		bounds = currentMonitor(cursorPoint())
	}
	excludePins := !d.preferences.IncludePins
	if excludePins {
		for _, p := range d.pins {
			call(user32, "ShowWindow", p.hwnd, 0)
			call(user32, "ShowWindow", p.shadow, 0)
		}
	}
	// When invoked from the search bar or after a countdown, let DWM finish
	// hiding transient surfaces (launcher panel, countdown pill, or excluded
	// pins) before copying the physical desktop. Global hotkeys capture
	// immediately when no transient window needs to vanish.
	go func() {
		if waitSurface || (excludePins && len(d.pins) > 0) {
			time.Sleep(100 * time.Millisecond)
		}
		call(dwmapi, "DwmFlush")
		// Enumerate snap windows concurrently with screen capture so selection opens faster.
		snapCh := make(chan []snapTarget, 1)
		go func() { snapCh <- snapTargets() }()
		img, err := captureScreen(bounds)
		targets := <-snapCh
		_ = d.post(func() {
			if excludePins {
				for _, hwnd := range d.pinOrder {
					p := d.pins[hwnd]
					p.syncWindow()
				}
			}
			if err != nil {
				defer d.capturing.Store(false)
				d.report(d.controller, err)
				return
			}
			if id == "region" || id == "region-pin" || id == "record" || id == "ocr" || id == "scroll-auto" || id == "scroll-manual" {
				if err := d.openSelection(img, bounds, id == "region-pin", originalFocus); err != nil {
					d.capturing.Store(false)
					d.report(d.controller, err)
				}
				if d.selection != nil {
					d.selection.preferRecord, d.selection.preferOCR, d.selection.snaps = id == "record", id == "ocr", targets
					if d.preferences.SnapWindows && d.preferences.SnapElements && len(targets) > 0 {
						d.active.Add(1)
						go d.refineSnaps(d.selection, append([]snapTarget(nil), targets...), cursorPoint())
					}
					invalidate(d.selection.hwnd)
				}
				return
			}
			d.outputImage(img, bounds, id == "quick-save", func(err error) {
				defer d.capturing.Store(false)
				if err != nil {
					_, pinErr := d.openPin(img, bounds)
					d.report(d.controller, errors.Join(err, pinErr))
				}
			})
		})
	}()
}

func (d *desktop) outputImage(img *image.RGBA, bounds image.Rectangle, quickSave bool, complete func(error)) {
	prefs := d.readPreferences()
	d.active.Add(1)
	go func() {
		var err error
		if quickSave {
			var dir string
			dir, err = resolveSaveDir(prefs.SaveDir, screenshotDirectory)
			if err == nil {
				err = os.MkdirAll(dir, 0755)
			}
			if err == nil {
				name := formatScreenshotFilename(prefs.FilenameTemplate, prefs.ImageFormat, time.Now())
				err = saveImage(filepath.Join(dir, name), img, prefs.ImageFormat, prefs.JPEGQuality, true)
			}
		} else if d.imageOut != nil {
			err = d.imageOut(img)
		} else {
			err = copyImage(d.controller, img)
		}
		_ = d.post(func() { defer d.active.Add(-1); complete(err) })
	}()
}

func crop(img *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

func (d *desktop) saveAs(owner uintptr, img *image.RGBA, complete func(error, bool)) {
	prefs := d.readPreferences()
	path, err := chooseSavePathWithPrefs(owner, prefs)
	if err != nil || path == "" {
		complete(err, false)
		return
	}
	d.active.Add(1)
	go func() {
		err := saveImage(path, img, prefs.ImageFormat, prefs.JPEGQuality, false)
		_ = d.post(func() { defer d.active.Add(-1); complete(err, err == nil) })
	}()
}

func (d *desktop) settingsMenu() {
	cp := getShotUICopy(d.currentSettingsLang())
	d.showMenu(d.controller, cursorPoint(), []menuItem{
		{ID: 1, Label: cp.SetMenuIncludePins, Checked: d.preferences.IncludePins},
		{ID: 2, Label: cp.SetMenuShadow, Checked: d.preferences.NewPinShadow},
		{ID: 3, Label: cp.SetMenuCursor, Checked: d.preferences.Recording.Cursor},
		{ID: 4, Label: cp.SetMenuCountdown, Checked: d.preferences.Recording.Countdown},
		{ID: 5, Label: cp.SetMenuSnapWin, Checked: d.preferences.SnapWindows},
		{ID: 6, Label: cp.SetMenuSnapElem, Checked: d.preferences.SnapElements, Disabled: !d.preferences.SnapWindows},
	}, func(id int) {
		previous := d.preferences
		switch id {
		case 1:
			d.preferences.IncludePins = !d.preferences.IncludePins
		case 2:
			d.preferences.NewPinShadow = !d.preferences.NewPinShadow
		case 3:
			d.preferences.Recording.Cursor = !d.preferences.Recording.Cursor
		case 4:
			d.preferences.Recording.Countdown = !d.preferences.Recording.Countdown
		case 5:
			d.preferences.SnapWindows = !d.preferences.SnapWindows
		case 6:
			d.preferences.SnapElements = !d.preferences.SnapElements
		}
		if err := savePreferences(d.preferences); err != nil {
			d.preferences = previous
			d.report(d.controller, err)
		}
	})
}
