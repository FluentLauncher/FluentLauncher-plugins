//go:build windows

package main

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const maxMarkHistory = 64

func (m annotation) needsTextDC() bool {
	return m.kind == "text" || m.kind == "number"
}

func (m annotation) drawPixels(surf *pixelSurface, clip image.Rectangle, source *image.RGBA, offset image.Point) {
	if surf == nil || len(m.points) == 0 {
		return
	}
	clip = clip.Intersect(surf.bounds)
	if clip.Empty() {
		return
	}
	a := m.points[0].Sub(offset)
	b := m.points[len(m.points)-1].Sub(offset)
	r := orderedRect(a, b)
	switch m.kind {
	case "rect":
		drawAARectFrame(surf, clip, r, m.width, m.color)
	case "ellipse":
		strokeAAEllipse(surf, clip, r, m.width, m.color)
	case "line":
		ax, ay, bx, by := alignAxisSegment(a, b, m.width)
		drawAASegment(surf, clip, ax, ay, bx, by, float64(max(1, m.width)), m.color)
	case "arrow":
		drawAAArrow(surf, clip, a, b, m.width, m.color)
	case "pen":
		drawAAPen(surf, clip, m.points, offset, m.width, m.color)
	case "highlighter":
		drawHighlighter(surf, clip, m.points, offset, m.width, m.color)
	case "mosaic":
		drawMosaic(surf, clip, source, orderedRect(m.points[0], m.points[len(m.points)-1]), offset, max(8, m.width*4))
	case "blur":
		drawGaussianBlur(surf, clip, source, orderedRect(m.points[0], m.points[len(m.points)-1]), offset, max(4, m.width*2+2))
	case "number":
		radius := float64(max(11, m.width*4))
		fillAACircle(surf, clip, float64(a.X)+0.5, float64(a.Y)+0.5, radius, m.color)
	}
}

func (m annotation) drawTextDC(dc uintptr, source *image.RGBA, offset image.Point) {
	if dc == 0 || len(m.points) == 0 {
		return
	}
	a := m.points[0].Sub(offset)
	switch m.kind {
	case "number":
		radius := max(11, m.width*4)
		// Unsmoothed glyphs keep exact contrast inside the badge.
		font := logFont{Height: -int32(radius * 5 / 4), Weight: 700, Quality: 3}
		face, _ := windows.UTF16FromString("Segoe UI")
		copy(font.Face[:], face)
		h := call(gdi32, "CreateFontIndirectW", ptr(&font))
		old := call(gdi32, "SelectObject", dc, h)
		label := uint32(0xffffff)
		if (m.color>>16&255)*3+(m.color>>8&255)*6+m.color&255 > 1600 {
			label = 0
		}
		call(gdi32, "SetBkMode", dc, 1)
		call(gdi32, "SetTextColor", dc, rgbRef(label))
		wr := winRect(image.Rect(a.X-radius, a.Y-radius, a.X+radius+1, a.Y+radius+1))
		call(user32, "DrawTextW", dc, ptr(u16(m.text)), ^uintptr(0), ptr(&wr), 0x01|0x04|0x20|0x800)
		call(gdi32, "SelectObject", dc, old)
		call(gdi32, "DeleteObject", h)
	case "text":
		height := m.fontHeight
		if height == 0 {
			height = max(18, m.width*6)
		}
		font := logFont{Height: -int32(height), Weight: 400, Quality: 5}
		face, _ := windows.UTF16FromString("Segoe UI")
		copy(font.Face[:], face)
		h := call(gdi32, "CreateFontIndirectW", ptr(&font))
		old := call(gdi32, "SelectObject", dc, h)
		call(gdi32, "SetBkMode", dc, 1)
		call(gdi32, "SetTextColor", dc, rgbRef(m.color))
		maxX, maxY := a.X+4096, a.Y+4096
		if source != nil {
			maxX = source.Rect.Max.X - offset.X
			maxY = source.Rect.Max.Y - offset.Y
		}
		wr := winRect(image.Rect(a.X, a.Y, maxX, maxY))
		call(user32, "DrawTextW", dc, ptr(u16(m.text)), ^uintptr(0), ptr(&wr), 0x800|0x10)
		call(gdi32, "SelectObject", dc, old)
		call(gdi32, "DeleteObject", h)
	}
}

func (m annotation) measureTextRect(maxWidth int) image.Rectangle {
	if m.kind != "text" || len(m.points) == 0 {
		return image.Rectangle{}
	}
	a := m.points[0]
	height := m.fontHeight
	if height == 0 {
		height = max(18, m.width*6)
	}
	dc := call(gdi32, "CreateCompatibleDC", 0)
	if dc == 0 {
		return m.bounds(image.Rectangle{})
	}
	defer call(gdi32, "DeleteDC", dc)
	font := logFont{Height: -int32(height), Weight: 400, Quality: 5}
	face, _ := windows.UTF16FromString("Segoe UI")
	copy(font.Face[:], face)
	h := call(gdi32, "CreateFontIndirectW", ptr(&font))
	old := call(gdi32, "SelectObject", dc, h)
	defer func() {
		call(gdi32, "SelectObject", dc, old)
		call(gdi32, "DeleteObject", h)
	}()
	if maxWidth <= 0 {
		maxWidth = 4096
	}
	wr := winRect(image.Rect(a.X, a.Y, a.X+maxWidth, a.Y+4096))
	call(user32, "DrawTextW", dc, ptr(u16(m.text)), ^uintptr(0), ptr(&wr), 0x400|0x800|0x10)
	r := wr.image()
	if r.Dx() < 16 {
		r.Max.X = r.Min.X + 16
	}
	if r.Dy() < height {
		r.Max.Y = r.Min.Y + height
	}
	return r
}

func (m annotation) draw(dc uintptr, source *image.RGBA, offset image.Point) {
	if len(m.points) == 0 {
		return
	}
	if m.needsTextDC() {
		m.drawTextDC(dc, source, offset)
	}
}

func renderAnnotations(source *image.RGBA, marks []annotation) (*image.RGBA, error) {
	if len(marks) == 0 {
		return source, nil
	}
	hasText := false
	for _, m := range marks {
		if m.needsTextDC() {
			hasText = true
			break
		}
	}
	w, h := source.Rect.Dx(), source.Rect.Dy()
	if !hasText {
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			srcRow := source.Pix[(y)*source.Stride : (y)*source.Stride+w*4]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w*4]
			copy(dstRow, srcRow)
		}
		surf := rgbaSurface(out)
		clip := out.Bounds()
		for _, m := range marks {
			m.drawPixels(surf, clip, source, source.Rect.Min)
		}
		return out, nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	header := bitmapHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	bmp := call(gdi32, "CreateDIBSection", 0, ptr(&header), 0, ptr(&bits), 0, 0)
	if bmp == 0 || bits == nil {
		if bmp != 0 {
			call(gdi32, "DeleteObject", bmp)
		}
		return nil, fmt.Errorf("无法创建截图标注位图")
	}
	defer call(gdi32, "DeleteObject", bmp)
	dc := call(gdi32, "CreateCompatibleDC", 0)
	old := call(gdi32, "SelectObject", dc, bmp)
	defer func() { call(gdi32, "SelectObject", dc, old); call(gdi32, "DeleteDC", dc) }()

	pix := unsafe.Slice((*byte)(bits), w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := source.RGBAAt(source.Rect.Min.X+x, source.Rect.Min.Y+y)
			o := (y*w + x) * 4
			pix[o], pix[o+1], pix[o+2], pix[o+3] = c.B, c.G, c.R, 255
		}
	}
	surf := &pixelSurface{pix: pix, stride: w * 4, bounds: image.Rect(0, 0, w, h), bgra: true}
	clip := surf.bounds
	gdiDirty := false
	for _, m := range marks {
		if gdiDirty {
			call(gdi32, "GdiFlush")
			gdiDirty = false
		}
		m.drawPixels(surf, clip, source, source.Rect.Min)
		if m.needsTextDC() {
			m.drawTextDC(dc, source, source.Rect.Min)
			gdiDirty = true
		}
	}
	if gdiDirty {
		call(gdi32, "GdiFlush")
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(pix); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 255
	}
	return out, nil
}

func (s *selectionWindow) annotationMarks() []annotation {
	marks := cloneMarks(s.marks)
	for i := range marks {
		for j := range marks[i].points {
			marks[i].points[j] = marks[i].points[j].Sub(s.selected.Min)
		}
	}
	return marks
}

func (s *selectionWindow) pushHistory() {
	s.undo = append(s.undo, cloneMarks(s.marks))
	if len(s.undo) > maxMarkHistory {
		s.undo = s.undo[len(s.undo)-maxMarkHistory:]
	}
	s.redo = nil
}

func (s *selectionWindow) canUndo() bool {
	return len(s.undo) > 0 || len(s.marks) > 0
}

func (s *selectionWindow) undoMark(redo bool) {
	s.finishText(true)
	if redo {
		if len(s.redo) == 0 {
			return
		}
		s.undo = append(s.undo, cloneMarks(s.marks))
		if len(s.undo) > maxMarkHistory {
			s.undo = s.undo[len(s.undo)-maxMarkHistory:]
		}
		s.marks = s.redo[len(s.redo)-1]
		s.redo = s.redo[:len(s.redo)-1]
	} else {
		if len(s.undo) > 0 {
			s.redo = append(s.redo, cloneMarks(s.marks))
			s.marks = s.undo[len(s.undo)-1]
			s.undo = s.undo[:len(s.undo)-1]
		} else if len(s.marks) > 0 {
			// Support callers/tests that populated s.marks directly without pushHistory.
			s.redo = append(s.redo, cloneMarks(s.marks))
			s.marks = cloneMarks(s.marks[:len(s.marks)-1])
		} else {
			return
		}
	}
	if s.selectedMark >= len(s.marks) {
		s.selectedMark = -1
	}
	s.hoverMark = -1
	s.hoverHandle = handleNone
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) markTextRect(m annotation) image.Rectangle {
	if m.kind != "text" || len(m.points) == 0 {
		return image.Rectangle{}
	}
	maxW := s.selected.Max.X - m.points[0].X
	if maxW <= 0 && s.image != nil {
		maxW = s.image.Rect.Max.X - m.points[0].X
	}
	fontH := m.fontHeight
	if fontH == 0 {
		fontH = max(18, m.width*6)
	}
	key := textMeasureKey{text: m.text, fontHeight: fontH, maxWidth: maxW}
	if s.textSizeCache != nil {
		if sz, ok := s.textSizeCache[key]; ok {
			return image.Rectangle{Min: m.points[0], Max: m.points[0].Add(sz)}
		}
	}
	r := m.measureTextRect(maxW)
	if s.textSizeCache == nil {
		s.textSizeCache = make(map[textMeasureKey]image.Point, 8)
	} else if len(s.textSizeCache) >= 64 {
		clear(s.textSizeCache)
	}
	s.textSizeCache[key] = r.Size()
	return r
}

func (s *selectionWindow) hitTestMarks(p image.Point) (int, handleKind) {
	scale := 1.0
	if s.hwnd != 0 {
		scale = uiScale(s.hwnd)
	}
	handleTol := px(8, scale)
	bodyTol := px(6, scale)
	if s.selectedMark >= 0 && s.selectedMark < len(s.marks) {
		m := s.marks[s.selectedMark]
		if h := m.hitHandle(p, s.markTextRect(m), handleTol); h != handleNone {
			return s.selectedMark, h
		}
	}
	for i := len(s.marks) - 1; i >= 0; i-- {
		m := s.marks[i]
		if m.hitBody(p, s.markTextRect(m), bodyTol) {
			return i, handleBody
		}
	}
	return -1, handleNone
}

func (s *selectionWindow) deleteSelectedMark() bool {
	if s.selectedMark < 0 || s.selectedMark >= len(s.marks) {
		return false
	}
	s.pushHistory()
	idx := s.selectedMark
	s.marks = append(s.marks[:idx], s.marks[idx+1:]...)
	s.selectedMark = -1
	s.hoverMark = -1
	s.hoverHandle = handleNone
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
	return true
}

func (s *selectionWindow) nudgeSelectedMark(key uint32, shift bool) bool {
	if s.selectedMark < 0 || s.selectedMark >= len(s.marks) {
		return false
	}
	step := 1
	if shift {
		step = 10
	}
	var dx, dy int
	switch key {
	case 0x25:
		dx = -step
	case 0x26:
		dy = -step
	case 0x27:
		dx = step
	case 0x28:
		dy = step
	default:
		return false
	}
	candidate := s.marks[s.selectedMark].clone()
	if !candidate.translate(dx, dy, s.markTextRect(candidate), s.selected) {
		return true
	}
	s.pushHistory()
	s.marks[s.selectedMark] = candidate
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
	return true
}

func (s *selectionWindow) applyInk(color uint32, recordUndo bool, persist bool) {
	color &= 0xffffff
	s.ink = color
	s.pickerHue, s.pickerSat, s.pickerVal = rgbToHSV(color)
	if s.selectedMark >= 0 && s.selectedMark < len(s.marks) {
		m := &s.marks[s.selectedMark]
		if m.kind != "mosaic" && m.color != color {
			if recordUndo {
				s.pushHistory()
			}
			m.color = color
		}
	}
	if persist {
		s.rememberInkStyle(color, s.strokeWidth, false)
	}
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) applyStrokeWidth(width int) {
	width = max(1, min(24, width))
	s.strokeWidth = width
	if s.selectedMark >= 0 && s.selectedMark < len(s.marks) {
		m := &s.marks[s.selectedMark]
		if m.width != width {
			s.pushHistory()
			m.width = width
		}
	}
	s.rememberInkStyle(s.ink, width, false)
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) paintMarkSelection(surf *pixelSurface, clip image.Rectangle) {
	if surf == nil {
		return
	}
	scale := 1.0
	if s.hwnd != 0 {
		scale = uiScale(s.hwnd)
	}
	accent := s.d.theme.Accent
	// Subtle hover guide when pointer hovers another editable mark.
	if s.hoverMark >= 0 && s.hoverMark < len(s.marks) && s.hoverMark != s.selectedMark && s.draft == nil && s.markDrag == handleNone {
		m := s.marks[s.hoverMark]
		if m.kind == "rect" || m.kind == "ellipse" || m.kind == "mosaic" || m.kind == "text" || m.kind == "pen" {
			b := m.bounds(s.markTextRect(m)).Inset(-3)
			drawDashedRect(surf, clip, b, accent)
		} else if m.kind == "line" || m.kind == "arrow" {
			for _, h := range m.handles(image.Rectangle{}) {
				fillAACircle(surf, clip, float64(h.pos.X)+0.5, float64(h.pos.Y)+0.5, float64(px(4, scale)), 0xffffff)
				strokeAACircle(surf, clip, float64(h.pos.X)+0.5, float64(h.pos.Y)+0.5, float64(px(4, scale)), max(1.2, 1.4*scale), accent)
			}
		}
	}
	if s.selectedMark < 0 || s.selectedMark >= len(s.marks) {
		return
	}
	m := s.marks[s.selectedMark]
	textRect := s.markTextRect(m)
	if m.kind == "rect" || m.kind == "ellipse" || m.kind == "mosaic" || m.kind == "pen" || m.kind == "text" {
		pad := 1
		if m.kind == "text" || m.kind == "pen" {
			pad = 3
		}
		drawDashedRect(surf, clip, m.bounds(textRect).Inset(-pad), accent)
	}
	radius := max(4.0, float64(px(5, scale)))
	ringW := max(1.5, 1.8*scale)
	for _, h := range m.handles(textRect) {
		cx, cy := float64(h.pos.X)+0.5, float64(h.pos.Y)+0.5
		fillAACircle(surf, clip, cx, cy, radius, 0xffffff)
		strokeAACircle(surf, clip, cx, cy, radius, ringW, accent)
	}
}

func cursorForHandle(h handleKind) int {
	switch h {
	case handleBody:
		return 32646 // IDC_SIZEALL
	case handleNW, handleSE:
		return 32642 // IDC_SIZENWSE
	case handleNE, handleSW:
		return 32643 // IDC_SIZENESW
	case handleN, handleS:
		return 32645 // IDC_SIZENS
	case handleE, handleW:
		return 32644 // IDC_SIZEWE
	case handleStart, handleEnd:
		return 32649 // IDC_HAND
	default:
		return 32515 // IDC_CROSS
	}
}

var editSubclass = windows.NewCallback(func(hwnd uintptr, msg uint32, wparam, lparam, id, data uintptr) uintptr {
	if gui != nil && gui.selection != nil {
		s := gui.selection
		if s.edit == hwnd {
			if msg == wmKeyDown && (wparam == 0x0d || wparam == 0x1b) {
				s.finishText(wparam == 0x0d)
				return 0
			}
			if msg == 0x0102 && (wparam == 0x0d || wparam == 0x1b) {
				return 0
			}
		} else if s.hexEdit == hwnd {
			if msg == wmKeyDown && (wparam == 0x0d || wparam == 0x1b) {
				s.finishHexEdit(wparam == 0x0d)
				return 0
			}
			if msg == 0x0102 && (wparam == 0x0d || wparam == 0x1b) {
				return 0
			}
		}
	}
	return call(comctl32, "DefSubclassProc", hwnd, msg, wparam, lparam)
})

func (s *selectionWindow) startText(p image.Point) {
	s.startTextEdit(p, "", -1)
}

func (s *selectionWindow) startEditText(index int) {
	if index < 0 || index >= len(s.marks) || s.marks[index].kind != "text" || len(s.marks[index].points) == 0 {
		return
	}
	m := s.marks[index]
	s.ink = m.color
	s.strokeWidth = m.width
	s.startTextEdit(m.points[0], m.text, index)
}

func (s *selectionWindow) startTextEdit(p image.Point, initial string, editIndex int) {
	s.finishText(true)
	s.finishHexEdit(true)
	scale := uiScale(s.hwnd)
	fontH := max(18, s.strokeWidth*6)
	w := min(px(280, scale), max(px(80, scale), s.selected.Max.X-p.X))
	h := min(max(px(32, scale), fontH+px(10, scale)), max(px(24, scale), s.selected.Max.Y-p.Y))
	if w < 20 || h < 16 {
		return
	}
	s.textPoint = p
	s.editingTextIndex = editIndex
	s.edit = call(user32, "CreateWindowExW", 0, ptr(u16("EDIT")), ptr(u16(initial)), 0x50000000|0x00800000|0x80, coord(p.X), coord(p.Y), w, h, s.hwnd, 0, call(kernel32, "GetModuleHandleW", 0), 0)
	if s.edit == 0 {
		s.editingTextIndex = -1
		return
	}
	font := logFont{Height: -int32(fontH), Weight: 400, Quality: 5}
	face, _ := windows.UTF16FromString("Segoe UI")
	copy(font.Face[:], face)
	s.editFont = call(gdi32, "CreateFontIndirectW", ptr(&font))
	s.editBrush = call(gdi32, "CreateSolidBrush", rgbRef(s.d.theme.Background))
	call(user32, "SendMessageW", s.edit, 0x30, s.editFont, 1)
	call(user32, "SendMessageW", s.edit, 0xc5, 2000, 0)
	if initial != "" {
		call(user32, "SendMessageW", s.edit, 0xb1, 0, ^uintptr(0)) // EM_SETSEL select all
	}
	call(comctl32, "SetWindowSubclass", s.edit, editSubclass, 1, 0)
	call(user32, "SetFocus", s.edit)
}

func (s *selectionWindow) finishText(commit bool) {
	if s.edit == 0 {
		return
	}
	hwnd := s.edit
	editIndex := s.editingTextIndex
	s.edit = 0
	s.editingTextIndex = -1
	if commit {
		buffer := make([]uint16, 2001)
		call(user32, "GetWindowTextW", hwnd, unsafe.Pointer(&buffer[0]), len(buffer))
		value := strings.TrimSpace(windows.UTF16ToString(buffer))
		if editIndex >= 0 && editIndex < len(s.marks) {
			if value == "" {
				s.pushHistory()
				s.marks = append(s.marks[:editIndex], s.marks[editIndex+1:]...)
				s.selectedMark = -1
			} else if value != s.marks[editIndex].text || s.marks[editIndex].color != s.ink || s.marks[editIndex].width != s.strokeWidth {
				s.pushHistory()
				s.marks[editIndex].text = value
				s.marks[editIndex].color = s.ink
				s.marks[editIndex].width = s.strokeWidth
				s.selectedMark = editIndex
			}
		} else if value != "" {
			s.pushHistory()
			s.marks = append(s.marks, annotation{kind: "text", points: []image.Point{s.textPoint}, text: value, color: s.ink, width: s.strokeWidth})
			s.selectedMark = len(s.marks) - 1
		}
	}
	call(user32, "DestroyWindow", hwnd)
	call(gdi32, "DeleteObject", s.editFont)
	call(gdi32, "DeleteObject", s.editBrush)
	s.editFont, s.editBrush = 0, 0
	call(user32, "SetFocus", s.hwnd)
	invalidate(s.hwnd)
}

// Keep math referenced in case future platform-specific math helpers live here.
var _ = math.Abs
