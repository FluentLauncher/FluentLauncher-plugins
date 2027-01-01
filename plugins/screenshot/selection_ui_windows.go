//go:build windows

package main

import (
	"fmt"
	"image"
)

type captureTool struct{ id, label, hint string }

var captureTools = []captureTool{
	{"rect", "矩形", "R"}, {"ellipse", "椭圆", "E"}, {"line", "直线", "D"}, {"arrow", "箭头", "A"},
	{"pen", "画笔", "B"}, {"highlighter", "荧光笔", "H"}, {"mosaic", "马赛克", "M"}, {"blur", "高斯模糊", "U"}, {"text", "文字", "T"},
	{"undo", "撤销", "Ctrl+Z"}, {"redo", "重做", "Ctrl+Y"},
	{"scroll", "滚动截图", "L"}, {"record", "录制", "V"}, {"ocr", "识别文字", "O"}, {"pin", "原地贴图", "P"}, {"save", "保存", "Ctrl+S"},
	{"close", "取消", "Esc"}, {"check", "完成", "Enter"},
}

var presetInkColors = []uint32{
	0xef4444, // 红
	0xf97316, // 橙
	0xeab308, // 黄
	0x22c55e, // 绿
	0x3b82f6, // 蓝
	0xa855f7, // 紫
	0x18181b, // 深灰/黑
	0xffffff, // 白
}

var strokeWidths = []int{2, 3, 6, 10}

func (s *selectionWindow) toolbarButtons() []image.Rectangle {
	bar := s.toolbar()
	scale := uiScale(s.hwnd)
	gap := px(2, scale)
	inner := image.Rect(bar.Min.X+px(4, scale), bar.Min.Y+px(3, scale), bar.Max.X-px(4, scale), bar.Min.Y+px(31, scale))
	buttons := make([]image.Rectangle, len(captureTools))
	for i := range buttons {
		buttons[i] = image.Rect(inner.Min.X+i*inner.Dx()/len(buttons), inner.Min.Y, inner.Min.X+(i+1)*inner.Dx()/len(buttons)-gap, inner.Max.Y)
	}
	return buttons
}

func (s *selectionWindow) toolbarHit(p image.Point) int {
	if s.selected.Empty() || s.dragMode != 0 {
		return -1
	}
	for i, r := range s.toolbarButtons() {
		if p.In(r) {
			return i
		}
	}
	return -1
}

func (s *selectionWindow) inkColors() []uint32 {
	return presetInkColors
}

func (s *selectionWindow) inkOptions() []image.Rectangle {
	bar, scale := s.toolbar(), uiScale(s.hwnd)
	y0, y1 := bar.Min.Y+px(36, scale), bar.Min.Y+px(60, scale)
	var out []image.Rectangle
	// 0..7: 8 preset colors
	for i := 0; i < len(presetInkColors); i++ {
		x := bar.Min.X + px(6+i*23, scale)
		out = append(out, image.Rect(x, y0, x+px(22, scale), y1))
	}
	// 8: custom HSV color wheel button
	cx := bar.Min.X + px(6+len(presetInkColors)*23+3, scale)
	out = append(out, image.Rect(cx, y0, cx+px(24, scale), y1))
	// 9: screen eyedropper button
	ex := cx + px(26, scale)
	out = append(out, image.Rect(ex, y0, ex+px(24, scale), y1))
	// 10..13: 4 stroke widths
	wx := ex + px(32, scale)
	for i := 0; i < len(strokeWidths); i++ {
		x := wx + px(i*25, scale)
		out = append(out, image.Rect(x, y0, x+px(24, scale), y1))
	}
	return out
}

func (s *selectionWindow) customColorButton() image.Rectangle {
	if s.tool == "" {
		return image.Rectangle{}
	}
	opts := s.inkOptions()
	idx := len(presetInkColors)
	if idx < len(opts) {
		return opts[idx]
	}
	return image.Rectangle{}
}

func (s *selectionWindow) eyedropperButton() image.Rectangle {
	if s.tool == "" {
		return image.Rectangle{}
	}
	opts := s.inkOptions()
	idx := len(presetInkColors) + 1
	if idx < len(opts) {
		return opts[idx]
	}
	return image.Rectangle{}
}

func (s *selectionWindow) secondaryOptionHit(p image.Point) int {
	if s.tool == "" || s.selected.Empty() || s.dragMode != 0 {
		return -1
	}
	for i, r := range s.inkOptions() {
		if p.In(r) {
			return i
		}
	}
	return -1
}

func (s *selectionWindow) paintToolbar(dc uintptr) {
	var surf *pixelSurface
	if dc == s.paintBuffer.dc {
		surf = s.paintBuffer.surface()
	}
	s.paintToolbarOn(dc, surf)
}

func (s *selectionWindow) paintToolbarOn(dc uintptr, surf *pixelSurface) {
	t, scale := s.d.theme, uiScale(s.hwnd)
	bar := s.toolbar()
	clip := s.image.Bounds()
	if surf != nil {
		clip = s.paintBuffer.clipRect()
	}
	s.paintFrozenPanelOn(dc, surf, clip, bar)
	primary := s.defaultOutput()
	if primary == "copy" {
		primary = "check"
	}
	buttons := s.toolbarButtons()
	for i, r := range buttons {
		color := t.Text
		id := captureTools[i].id
		disabled := (id == "undo" && !s.canUndo()) || (id == "redo" && len(s.redo) == 0)
		if id == primary || id == s.tool {
			roundPanelOn(dc, surf, clip, r, px(4, scale), t.Accent, t.Accent)
			color = t.AccentText
		} else if i == s.toolbarHover {
			roundPanelOn(dc, surf, clip, r, px(4, scale), t.SurfaceHover, t.SurfaceHover)
		}
		if id == "close" && i == s.toolbarHover {
			color = t.Danger
		}
		if disabled {
			color = t.TextMuted
		}
		size := px(18, scale)
		x := (r.Min.X + r.Max.X - size) / 2
		y := (r.Min.Y + r.Max.Y - size) / 2
		iconOn(dc, surf, clip, id, image.Rect(x, y, x+size, y+size), color)
		if i == s.toolbarFocus {
			frame(dc, r.Inset(1), t.Accent, 1)
		}
	}
	var secondaryHint string
	var secondaryBtn image.Rectangle
	if s.tool != "" {
		opts := s.inkOptions()
		nPresets := len(presetInkColors)
		customIdx := nPresets
		eyeIdx := nPresets + 1
		// Highlight hover/active backgrounds for eyedropper & stroke width buttons.
		if eyeIdx < len(opts) {
			er := opts[eyeIdx]
			eyeColor := t.Text
			if s.eyedropper {
				roundPanelOn(dc, surf, clip, er, px(4, scale), t.Accent, t.Accent)
				eyeColor = t.AccentText
			} else if s.cursor.In(er) {
				roundPanelOn(dc, surf, clip, er, px(4, scale), t.SurfaceHover, t.SurfaceHover)
			}
			iconSize := px(16, scale)
			ix := (er.Min.X + er.Max.X - iconSize) / 2
			iy := (er.Min.Y + er.Max.Y - iconSize) / 2
			iconOn(dc, surf, clip, "eyedropper", image.Rect(ix, iy, ix+iconSize, iy+iconSize), eyeColor)
			// Vertical divider between color section and stroke widths.
			divX := er.Max.X + px(4, scale)
			line(dc, image.Pt(divX, er.Min.Y+px(4, scale)), image.Pt(divX, er.Max.Y-px(4, scale)), t.Border, 1)
		}
		for wi, wv := range strokeWidths {
			r := opts[eyeIdx+1+wi]
			if s.strokeWidth == wv {
				roundPanelOn(dc, surf, clip, r, px(4, scale), t.SurfaceHover, t.Border)
			} else if s.cursor.In(r) {
				roundPanelOn(dc, surf, clip, r, px(4, scale), t.SurfaceHover, t.SurfaceHover)
			}
		}
		if surf != nil {
			call(gdi32, "GdiFlush")
			barClip := bar.Intersect(clip)
			// Anti-aliased preset color circles.
			for i := 0; i < nPresets; i++ {
				r := opts[i]
				c := presetInkColors[i]
				cx := float64(r.Min.X+r.Max.X) * 0.5
				cy := float64(r.Min.Y+r.Max.Y) * 0.5
				rad := float64(px(7, scale))
				fillAACircle(surf, barClip, cx, cy, rad, c)
				strokeAACircle(surf, barClip, cx, cy, rad, max(1.0, scale), t.Border)
				if c == s.ink {
					strokeAACircle(surf, barClip, cx, cy, rad+float64(px(2, scale)), max(1.6, 1.8*scale), t.Accent)
				} else if s.cursor.In(r) {
					strokeAACircle(surf, barClip, cx, cy, rad+float64(px(2, scale)), max(1.2, 1.3*scale), t.TextMuted)
				}
			}
			// Custom HSV color wheel button.
			cr := opts[customIdx]
			drawAAColorWheel(surf, barClip, cr.Inset(px(2, scale)), s.ink)
			if s.colorPickerOpen || !s.isPresetInk(s.ink) {
				cx := float64(cr.Min.X+cr.Max.X) * 0.5
				cy := float64(cr.Min.Y+cr.Max.Y) * 0.5
				strokeAACircle(surf, barClip, cx, cy, float64(px(10, scale)), max(1.6, 1.8*scale), t.Accent)
			}
			// Anti-aliased stroke width dots.
			dotRadii := []float64{2.2, 3.6, 5.2, 6.8}
			for wi := range strokeWidths {
				r := opts[eyeIdx+1+wi]
				cx := float64(r.Min.X+r.Max.X) * 0.5
				cy := float64(r.Min.Y+r.Max.Y) * 0.5
				dotColor := t.Text
				if s.strokeWidth == strokeWidths[wi] {
					dotColor = t.Accent
				}
				fillAACircle(surf, barClip, cx, cy, dotRadii[wi]*scale, dotColor)
			}
		} else {
			for i := 0; i < nPresets; i++ {
				r := opts[i]
				c := presetInkColors[i]
				roundPanel(dc, r.Inset(px(4, scale)), px(3, scale), c, t.Border)
				if c == s.ink {
					frame(dc, r, t.Accent, 1)
				}
			}
			for wi, wv := range strokeWidths {
				r := opts[eyeIdx+1+wi]
				line(dc, image.Pt(r.Min.X+5, (r.Min.Y+r.Max.Y)/2), image.Pt(r.Max.X-5, (r.Min.Y+r.Max.Y)/2), t.Text, wv)
			}
		}
		cp := getShotUICopy(s.d.currentSettingsLang())
		hintText := cp.HintAdjust
		if s.eyedropper {
			hintText = cp.HintEyedrop
		} else if s.selectedMark >= 0 {
			hintText = cp.HintSelected
		}
		lastOpt := opts[len(opts)-1]
		if bar.Max.X-lastOpt.Max.X >= px(60, scale) {
			textAligned(dc, hintText, image.Rect(lastOpt.Max.X+px(6, scale), bar.Min.Y+px(35, scale), bar.Max.X-px(6, scale), bar.Max.Y-px(2, scale)), rgbRef(t.TextMuted), false)
		}
		if hit := s.secondaryOptionHit(s.cursor); hit >= 0 && s.toolbarHover < 0 && !s.colorPickerOpen {
			secondaryBtn = opts[hit]
			switch {
			case hit == customIdx:
				secondaryHint = cp.HintColorPick
			case hit == eyeIdx:
				secondaryHint = cp.HintScreenEye
			case hit > eyeIdx:
				secondaryHint = fmt.Sprintf(cp.HintStrokeFmt, strokeWidths[hit-eyeIdx-1])
			}
		}
	}
	hintIndex := s.toolbarHover
	if hintIndex < 0 {
		hintIndex = s.toolbarFocus
	}
	if hintIndex >= 0 {
		cp := getShotUICopy(s.d.currentSettingsLang())
		label := captureTools[hintIndex].label
		if loc, ok := cp.Tools[captureTools[hintIndex].id]; ok && loc != "" {
			label = loc
		}
		hint := label + " · " + captureTools[hintIndex].hint
		button := buttons[hintIndex]
		monitor := currentMonitor(button.Min.Add(button.Size().Div(2)).Add(s.desktopBounds.Min)).Sub(s.desktopBounds.Min).Intersect(s.image.Bounds())
		if monitor.Empty() {
			monitor = s.image.Bounds()
		}
		paintToolbarHintOn(dc, surf, clip, hint, button, monitor, scale, t)
	} else if secondaryHint != "" {
		monitor := currentMonitor(secondaryBtn.Min.Add(secondaryBtn.Size().Div(2)).Add(s.desktopBounds.Min)).Sub(s.desktopBounds.Min).Intersect(s.image.Bounds())
		if monitor.Empty() {
			monitor = s.image.Bounds()
		}
		paintToolbarHintOn(dc, surf, clip, secondaryHint, secondaryBtn, monitor, scale, t)
	}
}

func (s *selectionWindow) activateTool(index int) {
	s.finishText(true)
	s.closeColorPicker(true)
	s.eyedropper = false
	id := captureTools[index].id
	switch id {
	case "rect", "ellipse", "line", "arrow", "pen", "highlighter", "mosaic", "blur", "text":
		if s.tool == id {
			s.tool = ""
			s.selectedMark = -1
			s.hoverMark = -1
			s.hoverHandle = handleNone
		} else {
			s.tool = id
		}
	case "undo", "redo":
		s.undoMark(id == "redo")
	case "scroll":
		s.output("scroll")
	case "close":
		s.close()
	case "check":
		s.output(s.defaultOutput())
	default:
		s.output(id)
	}
	invalidate(s.hwnd)
}

func (s *selectionWindow) sizeRect() image.Rectangle {
	scale := uiScale(s.hwnd)
	h, w := px(26, scale), px(128, scale)
	y := max(0, s.selected.Min.Y-h-px(6, scale))
	x := min(s.selected.Min.X, max(0, s.image.Rect.Dx()-w))
	return image.Rect(x, y, min(x+w, s.image.Rect.Dx()), y+h)
}

func (s *selectionWindow) paintSize(dc uintptr) {
	t, scale := s.d.theme, uiScale(s.hwnd)
	r := s.sizeRect()
	var surf *pixelSurface
	if dc == s.paintBuffer.dc {
		surf = s.paintBuffer.surface()
	}
	roundPanelOn(dc, surf, s.paintBuffer.clipRect(), r, px(4, scale), t.Background, t.Border)
	text(dc, fmt.Sprintf("%d × %d", s.selected.Dx(), s.selected.Dy()), r, rgbRef(t.Text))
}

// Lens placement is local to the frozen virtual desktop. Flip sides at edges,
// then clamp so the complete HUD stays visible even on small displays.
func lensBounds(cursor, size image.Point, bounds image.Rectangle, gap int) image.Rectangle {
	pos := cursor.Add(image.Pt(gap, gap))
	if pos.X+size.X > bounds.Max.X {
		pos.X = cursor.X - gap - size.X
	}
	if pos.Y+size.Y > bounds.Max.Y {
		pos.Y = cursor.Y - gap - size.Y
	}
	pos.X = max(bounds.Min.X, min(pos.X, bounds.Max.X-size.X))
	pos.Y = max(bounds.Min.Y, min(pos.Y, bounds.Max.Y-size.Y))
	return image.Rectangle{Min: pos, Max: pos.Add(size)}.Intersect(bounds)
}

func (s *selectionWindow) paintMagnifier(dc uintptr) {
	t, scale := s.d.theme, uiScale(s.hwnd)
	const cols, rows = 17, 11
	cell, pad := px(8, scale), px(9, scale)
	size := image.Pt(cols*cell+pad*2, rows*cell+pad*2+px(52, scale))
	cursor := s.cursor
	cursor.X = max(0, min(cursor.X, s.image.Rect.Dx()-1))
	cursor.Y = max(0, min(cursor.Y, s.image.Rect.Dy()-1))
	// Keep the HUD on the monitor containing the pointer, not in virtual gaps.
	monitor := currentMonitor(cursor.Add(s.desktopBounds.Min)).Sub(s.desktopBounds.Min).Intersect(s.image.Bounds())
	if monitor.Empty() {
		monitor = s.image.Bounds()
	}
	r := lensBounds(cursor, size, monitor, px(22, scale))
	if s.dragMode == 0 && !s.selected.Empty() && r.Overlaps(s.toolbar()) {
		for _, delta := range []image.Point{image.Pt(-size.X-px(22, scale), px(22, scale)), image.Pt(px(22, scale), -size.Y-px(22, scale)), image.Pt(-size.X-px(22, scale), -size.Y-px(22, scale))} {
			candidate := image.Rectangle{Min: cursor.Add(delta), Max: cursor.Add(delta).Add(size)}
			if candidate.In(monitor) && !candidate.Overlaps(s.toolbar()) {
				r = candidate
				break
			}
		}
	}
	var surf *pixelSurface
	if dc == s.paintBuffer.dc {
		surf = s.paintBuffer.surface()
	}
	roundPanelOn(dc, surf, s.paintBuffer.clipRect(), r, px(int(t.Radius), scale), t.Background, t.Border)
	origin := r.Min.Add(image.Pt(pad, pad))
	grid := image.Rectangle{Min: origin, Max: origin.Add(image.Pt(cols*cell, rows*cell))}
	fill(dc, grid, rgbRef(t.Surface))
	source := image.Rect(cursor.X-cols/2, cursor.Y-rows/2, cursor.X-cols/2+cols, cursor.Y-rows/2+rows)
	clipped := source.Intersect(s.image.Bounds())
	start := origin.Add(clipped.Min.Sub(source.Min).Mul(cell))
	destination := image.Rectangle{Min: start, Max: start.Add(clipped.Size().Mul(cell))}
	s.background.drawMode(dc, destination, clipped, 3) // COLORONCOLOR: exact nearest-neighbor pixels.
	for x := 0; x <= cols; x++ {
		line(dc, origin.Add(image.Pt(x*cell, 0)), origin.Add(image.Pt(x*cell, rows*cell)), t.Border, 1)
	}
	for y := 0; y <= rows; y++ {
		line(dc, origin.Add(image.Pt(0, y*cell)), origin.Add(image.Pt(cols*cell, y*cell)), t.Border, 1)
	}
	center := image.Rect(origin.X+cols/2*cell, origin.Y+rows/2*cell, origin.X+(cols/2+1)*cell, origin.Y+(rows/2+1)*cell)
	frame(dc, center.Inset(-1), t.Accent, 2)
	y := origin.Y + rows*cell + px(5, scale)
	position := cursor.Add(s.desktopBounds.Min)
	textAligned(dc, fmt.Sprintf("X %d   Y %d", position.X, position.Y), image.Rect(origin.X, y, r.Max.X-pad, y+px(23, scale)), rgbRef(t.Text), false)
	c := s.image.RGBAAt(cursor.X, cursor.Y)
	swatch := image.Rect(origin.X, y+px(28, scale), origin.X+px(12, scale), y+px(40, scale))
	fill(dc, swatch, rgbRef(uint32(c.R)<<16|uint32(c.G)<<8|uint32(c.B)))
	frame(dc, swatch, t.Border, 1)
	textAligned(dc, fmt.Sprintf("RGB %d, %d, %d", c.R, c.G, c.B), image.Rect(swatch.Max.X+px(5, scale), y+px(23, scale), r.Max.X-pad, y+px(46, scale)), rgbRef(t.TextMuted), false)
}

func frame(dc uintptr, r image.Rectangle, c uint32, width int) {
	for i := 0; i < width; i++ {
		wr := winRect(r.Inset(i))
		brush := call(gdi32, "CreateSolidBrush", rgbRef(c))
		call(user32, "FrameRect", dc, ptr(&wr), brush)
		call(gdi32, "DeleteObject", brush)
	}
}
