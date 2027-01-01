//go:build windows

package main

import (
	"image"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type colorPickerLayout struct {
	panel      image.Rectangle
	sv         image.Rectangle
	hue        image.Rectangle
	preview    image.Rectangle
	hexBox     image.Rectangle
	eyedropper image.Rectangle
	recents    []image.Rectangle
}

func (s *selectionWindow) colorPickerLayout() colorPickerLayout {
	scale := 1.0
	if s.hwnd != 0 {
		scale = uiScale(s.hwnd)
	}
	bar := s.toolbar()
	anchor := bar.Min.X
	if btn := s.customColorButton(); !btn.Empty() {
		anchor = btn.Min.X
	}
	w, h := px(216, scale), px(224, scale)
	monitor := s.image.Bounds()
	if !s.selected.Empty() {
		m := currentMonitor(s.selected.Min.Add(s.selected.Size().Div(2)).Add(s.desktopBounds.Min)).Sub(s.desktopBounds.Min).Intersect(s.image.Bounds())
		if !m.Empty() {
			monitor = m
		}
	}
	gap := px(6, scale)
	x := max(monitor.Min.X, min(anchor-px(24, scale), monitor.Max.X-w))
	y := bar.Max.Y + gap
	if y+h > monitor.Max.Y {
		y = max(monitor.Min.Y, bar.Min.Y-h-gap)
	}
	panel := image.Rect(x, y, x+w, y+h)
	pad := px(10, scale)
	innerW := panel.Dx() - pad*2
	sv := image.Rect(panel.Min.X+pad, panel.Min.Y+pad, panel.Min.X+pad+innerW, panel.Min.Y+pad+px(122, scale))
	hue := image.Rect(sv.Min.X, sv.Max.Y+px(8, scale), sv.Max.X, sv.Max.Y+px(22, scale))
	rowY := hue.Max.Y + px(8, scale)
	rowH := px(24, scale)
	preview := image.Rect(sv.Min.X, rowY+px(1, scale), sv.Min.X+px(22, scale), rowY+px(23, scale))
	hexBox := image.Rect(preview.Max.X+px(6, scale), rowY, preview.Max.X+px(108, scale), rowY+rowH)
	eyedropper := image.Rect(hexBox.Max.X+px(6, scale), rowY, sv.Max.X, rowY+rowH)
	recentY := rowY + rowH + px(8, scale)
	recentSize := px(20, scale)
	recents := make([]image.Rectangle, 7)
	step := (innerW - recentSize) / 6
	for i := range recents {
		rx := sv.Min.X + i*step
		recents[i] = image.Rect(rx, recentY, rx+recentSize, recentY+recentSize)
	}
	return colorPickerLayout{
		panel:      panel,
		sv:         sv,
		hue:        hue,
		preview:    preview,
		hexBox:     hexBox,
		eyedropper: eyedropper,
		recents:    recents,
	}
}

func (s *selectionWindow) openColorPicker() {
	s.finishText(true)
	s.eyedropper = false
	s.pickerHue, s.pickerSat, s.pickerVal = rgbToHSV(s.ink)
	s.colorPickerOpen = true
	s.pickerDrag = 0
	s.pickerDragUndo = false
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) closeColorPicker(commitHex bool) {
	if !s.colorPickerOpen && s.hexEdit == 0 {
		return
	}
	s.finishHexEdit(commitHex)
	s.colorPickerOpen = false
	s.pickerDrag = 0
	s.pickerDragUndo = false
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) paintColorPicker(dc uintptr, surf *pixelSurface) {
	if !s.colorPickerOpen {
		return
	}
	t := s.d.theme
	scale := uiScale(s.hwnd)
	l := s.colorPickerLayout()
	clip := l.panel.Intersect(s.paintBuffer.clipRect())
	roundPanelOn(dc, surf, clip, l.panel, px(int(t.Radius), scale), t.Background, t.Border)
	if surf != nil {
		call(gdi32, "GdiFlush")
		drawSVSquare(surf, clip, l.sv, s.pickerHue)
		drawAARectFrame(surf, clip, l.sv.Inset(-1), 1, t.Border)
		// Crisp dual-contrast SV reticle.
		sx := float64(l.sv.Min.X) + s.pickerSat*float64(max(1, l.sv.Dx()-1)) + 0.5
		sy := float64(l.sv.Min.Y) + (1.0-s.pickerVal)*float64(max(1, l.sv.Dy()-1)) + 0.5
		rRet := float64(px(5, scale))
		strokeAACircle(surf, clip, sx, sy, rRet+1.0, max(1.2, 1.4*scale), 0x18181b)
		strokeAACircle(surf, clip, sx, sy, rRet, max(1.5, 1.8*scale), 0xffffff)

		drawHueBar(surf, clip, l.hue)
		drawAARectFrame(surf, clip, l.hue.Inset(-1), 1, t.Border)
		hx := float64(l.hue.Min.X) + (s.pickerHue/360.0)*float64(max(1, l.hue.Dx()-1)) + 0.5
		hy := float64(l.hue.Min.Y+l.hue.Max.Y) * 0.5
		rHue := float64(px(6, scale))
		fillAACircle(surf, clip, hx, hy, rHue, hsvToRGB(s.pickerHue, 1, 1))
		strokeAACircle(surf, clip, hx, hy, rHue, max(1.6, 1.8*scale), 0xffffff)
		strokeAACircle(surf, clip, hx, hy, rHue+1.0, 1.0, 0x18181b)

		// Current color preview swatch.
		pcx := float64(l.preview.Min.X+l.preview.Max.X) * 0.5
		pcy := float64(l.preview.Min.Y+l.preview.Max.Y) * 0.5
		pr := float64(min(l.preview.Dx(), l.preview.Dy())) * 0.45
		fillAACircle(surf, clip, pcx, pcy, pr, s.ink)
		strokeAACircle(surf, clip, pcx, pcy, pr, 1.2, t.Border)

		// Recent custom color slots.
		recents := s.recentCustomColors()
		for i, rr := range l.recents {
			cx := float64(rr.Min.X+rr.Max.X) * 0.5
			cy := float64(rr.Min.Y+rr.Max.Y) * 0.5
			rad := float64(min(rr.Dx(), rr.Dy())) * 0.42
			if i < len(recents) {
				c := recents[i]
				fillAACircle(surf, clip, cx, cy, rad, c)
				strokeAACircle(surf, clip, cx, cy, rad, 1.0, t.Border)
				if c == s.ink {
					strokeAACircle(surf, clip, cx, cy, rad+2.0, max(1.5, 1.6*scale), t.Accent)
				}
			} else {
				fillAACircle(surf, clip, cx, cy, rad, t.Surface)
				strokeAACircle(surf, clip, cx, cy, rad, 1.0, t.Border)
			}
		}
	}
	if s.hexEdit == 0 {
		hexBg := t.Surface
		if s.cursor.In(l.hexBox) {
			hexBg = t.SurfaceHover
		}
		roundPanelOn(dc, surf, clip, l.hexBox, px(4, scale), hexBg, t.Border)
		text(dc, formatHexColor(s.ink), l.hexBox, rgbRef(t.Text))
	}
	eyeBg := t.Surface
	if s.cursor.In(l.eyedropper) {
		eyeBg = t.SurfaceHover
	}
	roundPanelOn(dc, surf, clip, l.eyedropper, px(4, scale), eyeBg, t.Border)
	iconSize := px(14, scale)
	ix := l.eyedropper.Min.X + px(6, scale)
	iy := (l.eyedropper.Min.Y + l.eyedropper.Max.Y - iconSize) / 2
	iconOn(dc, surf, clip, "eyedropper", image.Rect(ix, iy, ix+iconSize, iy+iconSize), t.Text)
	textAligned(dc, "取色", image.Rect(ix+iconSize+px(4, scale), l.eyedropper.Min.Y, l.eyedropper.Max.X-px(4, scale), l.eyedropper.Max.Y), rgbRef(t.Text), false)
}

func (s *selectionWindow) updatePickerFromPoint(p image.Point) {
	l := s.colorPickerLayout()
	switch s.pickerDrag {
	case 1:
		sat := float64(p.X-l.sv.Min.X) / float64(max(1, l.sv.Dx()-1))
		val := 1.0 - float64(p.Y-l.sv.Min.Y)/float64(max(1, l.sv.Dy()-1))
		s.pickerSat = max(0.0, min(1.0, sat))
		s.pickerVal = max(0.0, min(1.0, val))
	case 2:
		hue := float64(p.X-l.hue.Min.X) / float64(max(1, l.hue.Dx()-1)) * 360.0
		s.pickerHue = max(0.0, min(359.99, hue))
	default:
		return
	}
	c := hsvToRGB(s.pickerHue, s.pickerSat, s.pickerVal)
	s.ink = c
	if s.selectedMark >= 0 && s.selectedMark < len(s.marks) {
		m := &s.marks[s.selectedMark]
		if m.kind != "mosaic" && m.color != c {
			if !s.pickerDragUndo {
				s.pushHistory()
				s.pickerDragUndo = true
			}
			m.color = c
		}
	}
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) handleColorPickerDown(p image.Point) bool {
	if !s.colorPickerOpen {
		return false
	}
	l := s.colorPickerLayout()
	if !p.In(l.panel) {
		// Allow clicking the custom color toggle button itself to close cleanly.
		s.closeColorPicker(true)
		return p.In(s.customColorButton())
	}
	if s.hexEdit != 0 && !p.In(l.hexBox) {
		s.finishHexEdit(true)
	}
	if p.In(l.sv.Inset(-2)) {
		s.pickerDrag = 1
		s.pickerDragUndo = false
		s.updatePickerFromPoint(p)
		if s.hwnd != 0 {
			call(user32, "SetCapture", s.hwnd)
		}
		return true
	}
	if p.In(l.hue.Inset(-3)) {
		s.pickerDrag = 2
		s.pickerDragUndo = false
		s.updatePickerFromPoint(p)
		if s.hwnd != 0 {
			call(user32, "SetCapture", s.hwnd)
		}
		return true
	}
	if p.In(l.hexBox) {
		s.startHexEdit(l.hexBox)
		return true
	}
	if p.In(l.eyedropper) {
		s.closeColorPicker(true)
		s.eyedropper = true
		if s.hwnd != 0 {
			invalidate(s.hwnd)
		}
		return true
	}
	recents := s.recentCustomColors()
	for i, rr := range l.recents {
		if i < len(recents) && p.In(rr.Inset(-2)) {
			s.applyInk(recents[i], true, true)
			return true
		}
	}
	return true
}

func (s *selectionWindow) handleColorPickerMove(p image.Point) bool {
	if !s.colorPickerOpen {
		return false
	}
	if s.pickerDrag != 0 {
		s.updatePickerFromPoint(p)
		return true
	}
	return false
}

func (s *selectionWindow) handleColorPickerUp() bool {
	if s.pickerDrag == 0 {
		return false
	}
	s.pickerDrag = 0
	s.pickerDragUndo = false
	if s.hwnd != 0 {
		call(user32, "ReleaseCapture")
	}
	s.rememberInkStyle(s.ink, s.strokeWidth, true)
	if s.hwnd != 0 {
		invalidate(s.hwnd)
	}
	return true
}

func (s *selectionWindow) startHexEdit(r image.Rectangle) {
	s.finishText(true)
	s.finishHexEdit(false)
	if s.hwnd == 0 {
		return
	}
	scale := uiScale(s.hwnd)
	s.hexEdit = call(user32, "CreateWindowExW", 0, ptr(u16("EDIT")), ptr(u16(formatHexColor(s.ink))),
		0x50000000|0x00800000|0x80|0x0001, coord(r.Min.X), coord(r.Min.Y), r.Dx(), r.Dy(),
		s.hwnd, 0, call(kernel32, "GetModuleHandleW", 0), 0)
	if s.hexEdit == 0 {
		return
	}
	font := logFont{Height: -int32(px(13, scale)), Weight: 400, Quality: 5}
	face, _ := windows.UTF16FromString("Consolas")
	copy(font.Face[:], face)
	s.hexFont = call(gdi32, "CreateFontIndirectW", ptr(&font))
	s.hexBrush = call(gdi32, "CreateSolidBrush", rgbRef(s.d.theme.Surface))
	call(user32, "SendMessageW", s.hexEdit, 0x30, s.hexFont, 1)
	call(user32, "SendMessageW", s.hexEdit, 0xc5, 16, 0)
	call(user32, "SendMessageW", s.hexEdit, 0xb1, 0, ^uintptr(0))
	call(comctl32, "SetWindowSubclass", s.hexEdit, editSubclass, 2, 0)
	call(user32, "SetFocus", s.hexEdit)
}

func (s *selectionWindow) finishHexEdit(commit bool) {
	if s.hexEdit == 0 {
		return
	}
	hwnd := s.hexEdit
	s.hexEdit = 0
	if commit {
		buf := make([]uint16, 32)
		call(user32, "GetWindowTextW", hwnd, unsafe.Pointer(&buf[0]), len(buf))
		if c, ok := parseHexColor(strings.TrimSpace(windows.UTF16ToString(buf))); ok {
			s.applyInk(c, true, false)
			s.rememberInkStyle(c, s.strokeWidth, true)
		}
	}
	call(user32, "DestroyWindow", hwnd)
	call(gdi32, "DeleteObject", s.hexFont)
	call(gdi32, "DeleteObject", s.hexBrush)
	s.hexFont, s.hexBrush = 0, 0
	if s.hwnd != 0 {
		call(user32, "SetFocus", s.hwnd)
		invalidate(s.hwnd)
	}
}

func (s *selectionWindow) recentCustomColors() []uint32 {
	if s.d == nil {
		return nil
	}
	return s.d.preferences.Annotation.CustomColors
}

func (s *selectionWindow) isPresetInk(c uint32) bool {
	c &= 0xffffff
	for _, p := range s.inkColors() {
		if p == c {
			return true
		}
	}
	return false
}

func (s *selectionWindow) rememberInkStyle(color uint32, width int, addCustom bool) {
	if s.d == nil {
		return
	}
	c := color & 0xffffff
	s.d.preferences.Annotation.Color = &c
	s.d.preferences.Annotation.StrokeWidth = width
	if addCustom && !s.isPresetInk(c) {
		list := make([]uint32, 0, 7)
		list = append(list, c)
		for _, prev := range s.d.preferences.Annotation.CustomColors {
			if prev&0xffffff != c {
				list = append(list, prev&0xffffff)
				if len(list) == 7 {
					break
				}
			}
		}
		s.d.preferences.Annotation.CustomColors = list
	}
	s.d.preferences.Annotation = s.d.preferences.Annotation.normalized()
	if s.hwnd != 0 {
		_ = savePreferences(s.d.preferences)
	}
}

func (s *selectionWindow) pickScreenColor(p image.Point) bool {
	if s.image == nil || s.image.Bounds().Empty() {
		return false
	}
	pt := clampPoint(p, s.image.Bounds())
	c := s.image.RGBAAt(pt.X, pt.Y)
	rgb := uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
	s.eyedropper = false
	s.applyInk(rgb, true, false)
	s.rememberInkStyle(rgb, s.strokeWidth, true)
	return true
}
