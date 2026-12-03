//go:build windows

package main

import (
	"errors"
	"image"
	"math"
	"strconv"

	"golang.org/x/sys/windows"
)

// Marks drawn while recording live in a layered window over the region. It
// is deliberately not excluded from capture: what is drawn is recorded.
// Without a tool the window is click-through; with one it takes the mouse
// but never the keyboard focus of the recorded application.

var recordMarkTools = []recordItem{
	{id: "rect", icon: "rect", hint: "矩形标注 · 再点一次或右键退出", width: 32},
	{id: "pen", icon: "pen", hint: "画笔 · 再点一次或右键退出", width: 32},
	{id: "arrow", icon: "arrow", hint: "箭头 · 再点一次或右键退出", width: 32},
	{id: "number", icon: "number", hint: "序号 · 点击画面依次标 1、2、3", width: 32},
}

func isMarkTool(id string) bool {
	for _, tool := range recordMarkTools {
		if tool.id == id {
			return true
		}
	}
	return false
}

func (w *recordWindow) selectTool(id string) {
	if w.tool == id {
		id = ""
	}
	w.tool, w.draft = id, nil
	w.syncMarks()
}

func (w *recordWindow) undoMark() {
	if len(w.marks) > 0 {
		w.marks = w.marks[:len(w.marks)-1]
	}
	w.syncMarks()
}

func (w *recordWindow) closeMarks() {
	if w.overlay != 0 {
		call(user32, "DestroyWindow", w.overlay)
		w.overlay = 0
	}
	w.markSurface.close()
	w.markSurface, w.tool, w.draft = nil, "", nil
}

// syncMarks shows, hides and repaints the overlay after any change.
func (w *recordWindow) syncMarks() {
	invalidate(w.hwnd)
	if w.tool == "" && len(w.marks) == 0 && w.draft == nil {
		if w.overlay != 0 {
			call(user32, "ShowWindow", w.overlay, 0)
		}
		return
	}
	if w.overlay == 0 {
		w.overlay = w.d.createWindow("FLScreenshotMarks", "录制标注", wsExTopmost|wsExToolwindow|wsExLayered|wsExNoactivate|wsExTransparent, w.d.controller, w.region)
		if w.overlay != 0 {
			var err error
			if w.markSurface, err = newDIBSurface(0, w.region.Size()); err != nil {
				call(user32, "DestroyWindow", w.overlay)
				w.overlay = 0
			}
		}
		if w.overlay == 0 {
			w.tool = ""
			w.d.report(w.hwnd, errors.New("无法创建录制标注层"))
			return
		}
	}
	style := call(user32, "GetWindowLongPtrW", w.overlay, coord(-20)) | wsExTransparent
	if w.tool != "" {
		style &^= wsExTransparent
	}
	call(user32, "SetWindowLongPtrW", w.overlay, coord(-20), style)
	w.renderMarks()
	windowAt(w.overlay, w.region, false)
	windowAt(w.hwnd, w.bounds, false) // the bar stays above the marks
}

// renderMarks presents anti-aliased marks with per-pixel premultiplied alpha.
// While a tool is active, empty pixels keep the faintest alpha so the window
// receives mouse input without visibly darkening the recorded area.
func (w *recordWindow) renderMarks() {
	s := w.markSurface
	if w.overlay == 0 || s == nil {
		return
	}
	bounds := image.Rectangle{Max: s.size}
	n := s.size.X * s.size.Y * 4
	if len(w.markPixels) != n {
		w.markPixels = make([]byte, n)
	}
	pix := w.markPixels
	clear(pix)
	if w.tool != "" {
		for i := 3; i < n; i += 4 {
			pix[i] = 1
		}
	}
	surf := &pixelSurface{pix: pix, stride: s.size.X * 4, bounds: bounds, bgra: true, premul: true}
	hasNumbers := false
	for _, m := range w.marks {
		m.drawPixels(surf, bounds, nil, image.Point{})
		if m.kind == "number" {
			hasNumbers = true
		}
	}
	if w.draft != nil {
		w.draft.drawPixels(surf, bounds, nil, image.Point{})
		if w.draft.kind == "number" {
			hasNumbers = true
		}
	}
	if windows.WriteProcessMemory(windows.CurrentProcess(), s.address, &pix[0], uintptr(n), nil) != nil {
		return
	}
	if hasNumbers {
		// GDI DrawTextW clears the alpha byte on touched pixels; restore A=255
		// strictly inside the opaque badge interior while keeping AA edges intact.
		for _, m := range w.marks {
			if m.kind == "number" {
				m.drawTextDC(s.dc, nil, image.Point{})
			}
		}
		if w.draft != nil && w.draft.kind == "number" {
			w.draft.drawTextDC(s.dc, nil, image.Point{})
		}
		call(gdi32, "GdiFlush")
		if windows.ReadProcessMemory(windows.CurrentProcess(), s.address, &pix[0], uintptr(n), nil) != nil {
			return
		}
		fixNumberAlpha := func(m annotation) {
			if m.kind != "number" || len(m.points) == 0 {
				return
			}
			a := m.points[0]
			inner := float64(max(11, m.width*4)) - 1.5
			cx, cy := float64(a.X)+0.5, float64(a.Y)+0.5
			x0 := max(0, int(math.Floor(cx-inner)))
			x1 := min(s.size.X-1, int(math.Ceil(cx+inner)))
			y0 := max(0, int(math.Floor(cy-inner)))
			y1 := min(s.size.Y-1, int(math.Ceil(cy+inner)))
			for y := y0; y <= y1; y++ {
				dy := float64(y) + 0.5 - cy
				for x := x0; x <= x1; x++ {
					if math.Hypot(float64(x)+0.5-cx, dy) <= inner {
						pix[(y*s.size.X+x)*4+3] = 255
					}
				}
			}
		}
		for _, m := range w.marks {
			fixNumberAlpha(m)
		}
		if w.draft != nil {
			fixNumberAlpha(*w.draft)
		}
		if windows.WriteProcessMemory(windows.CurrentProcess(), s.address, &pix[0], uintptr(n), nil) != nil {
			return
		}
	}
	screen := call(user32, "GetDC", 0)
	defer call(user32, "ReleaseDC", 0, screen)
	dest, size, src := point{int32(w.region.Min.X), int32(w.region.Min.Y)}, point{int32(s.size.X), int32(s.size.Y)}, point{}
	blend := [4]byte{0, 0, 255, 1}
	call(user32, "UpdateLayeredWindow", w.overlay, screen, ptr(&dest), ptr(&size), s.dc, ptr(&src), 0, ptr(&blend), 2)
}

func (w *recordWindow) markPoint(lparam uintptr) image.Point {
	p, size := mousePoint(lparam), w.region.Size()
	return image.Pt(max(0, min(p.X, size.X-1)), max(0, min(p.Y, size.Y-1)))
}

func (w *recordWindow) handleMarks(msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case 0x0014:
		return 1
	case wmPaint:
		var ps paintStruct
		call(user32, "BeginPaint", w.overlay, ptr(&ps))
		call(user32, "EndPaint", w.overlay, ptr(&ps))
		return 0
	case 0x0021:
		return 3 // MA_NOACTIVATE: the recorded application keeps the keyboard
	case 0x0020:
		if w.tool != "" {
			call(user32, "SetCursor", call(user32, "LoadCursorW", 0, 32515)) // IDC_CROSS
			return 1
		}
	case wmLButtonDown:
		if w.tool == "" || w.state == recordSaving {
			return 0
		}
		p := w.markPoint(lparam)
		ink := annotation{kind: w.tool, color: w.d.theme.Danger, width: 3}
		if w.tool == "number" {
			count := 1
			for _, m := range w.marks {
				if m.kind == "number" {
					count++
				}
			}
			ink.points, ink.text = []image.Point{p}, strconv.Itoa(count)
			w.marks = append(w.marks, ink)
			w.syncMarks()
			return 0
		}
		if w.tool == "pen" {
			ink.points = []image.Point{p}
		} else {
			ink.points = []image.Point{p, p}
		}
		w.draft = &ink
		call(user32, "SetCapture", w.overlay)
		return 0
	case wmMouseMove:
		if w.draft != nil {
			p := w.markPoint(lparam)
			if w.draft.kind != "pen" {
				if p == w.draft.points[1] {
					return 0
				}
				w.draft.points[1] = p
			} else if p != w.draft.points[len(w.draft.points)-1] {
				w.draft.points = append(w.draft.points, p)
			} else {
				return 0
			}
			w.renderMarks()
		}
		return 0
	case wmLButtonUp:
		if w.draft != nil {
			p := w.markPoint(lparam)
			if w.draft.kind == "pen" {
				if p != w.draft.points[len(w.draft.points)-1] {
					w.draft.points = append(w.draft.points, p)
				}
			} else {
				w.draft.points[1] = p
			}
			m := *w.draft
			w.draft = nil
			call(user32, "ReleaseCapture")
			if m.points[0] != m.points[len(m.points)-1] || (m.kind == "pen" && len(m.points) > 1) {
				w.marks = append(w.marks, m)
			}
			w.syncMarks()
		}
		return 0
	case wmRButtonUp:
		w.selectTool(w.tool)
		return 0
	case 0x0215: // WM_CAPTURECHANGED
		if w.draft != nil {
			w.draft = nil
			w.renderMarks()
		}
		return 0
	}
	return call(user32, "DefWindowProcW", w.overlay, msg, wparam, lparam)
}
