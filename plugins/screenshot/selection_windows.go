//go:build windows

package main

import (
	"errors"
	"fmt"
	"image"
	"sync/atomic"
	"time"
)

type selectionWindow struct {
	d                          *desktop
	hwnd                       uintptr
	originalFocus              uintptr
	image                      *image.RGBA
	background, dimmed         *bitmap
	desktopBounds              image.Rectangle
	selected                   image.Rectangle
	anchor                     image.Point
	dragStart                  image.Rectangle
	dragMode                   int // 0 idle, 1 new, 2 move, 4/8/16/32 resize edges
	snaps                      []snapTarget
	snapOff                    bool // the current press moved far enough to be a drag
	snapLeaf                   image.Rectangle
	snapHeld                   []image.Rectangle // the path being highlighted, kept through jitter at its edge
	snapLeft                   time.Time         // when the pointer last moved while off the held part; zero while on it
	snapRest                   image.Point       // where it was at that moment
	snapLevel                  int               // steps outward from the smallest part, chosen with the wheel
	closed                     atomic.Bool       // tells background work that this selection is gone
	preferPin                  bool
	preferRecord               bool // opened by the record command: Enter starts recording
	preferOCR                  bool // opened by the text command: Enter recognizes and copies text
	busy                       bool
	cursor                     image.Point
	lensVisible                bool
	toolbarHover               int
	secondaryHover             int
	toolbarFocus               int
	tool                       string
	ink                        uint32
	strokeWidth                int
	marks                      []annotation
	undo, redo                 [][]annotation
	draft                      *annotation
	selectedMark               int
	hoverMark                  int
	hoverHandle                handleKind
	markDrag                   handleKind
	markDragOrigin             image.Point
	markDragInitial            annotation
	markDragDirty              bool
	colorPickerOpen            bool
	pickerHue                  float64
	pickerSat                  float64
	pickerVal                  float64
	pickerDrag                 int
	pickerDragUndo             bool
	eyedropper                 bool
	editingTextIndex           int
	edit, editFont, editBrush  uintptr
	hexEdit, hexFont, hexBrush uintptr
	textPoint                  image.Point
	panelCache                 *bitmap
	panelBounds                image.Rectangle
	paintBuffer                paintBuffer
	textSizeCache              map[textMeasureKey]image.Point
}

type textMeasureKey struct {
	text       string
	fontHeight int
	maxWidth   int
}

func (d *desktop) openSelection(img *image.RGBA, bounds image.Rectangle, preferPin bool, focus uintptr) error {
	b, err := newBitmap(img)
	if err != nil {
		return err
	}
	dimBitmap, err := newDimmedBitmap(img)
	if err != nil {
		b.close()
		return err
	}
	s := &selectionWindow{
		d:                d,
		image:            img,
		background:       b,
		dimmed:           dimBitmap,
		desktopBounds:    bounds,
		preferPin:        preferPin,
		originalFocus:    focus,
		cursor:           cursorPoint().Sub(bounds.Min),
		toolbarHover:     -1,
		secondaryHover:   -1,
		toolbarFocus:     -1,
		selectedMark:     -1,
		hoverMark:        -1,
		editingTextIndex: -1,
	}
	s.hwnd = d.createWindow("FLScreenshotSelection", "截图：拖选区域，Enter 确认，P 贴图，Esc 取消", wsExTopmost|wsExToolwindow, d.controller, bounds)
	if s.hwnd == 0 {
		b.close()
		dimBitmap.close()
		return errors.New("无法创建截图选区")
	}
	d.selection = s
	s.ink, s.strokeWidth = d.theme.Danger, 3
	if d.preferences.Annotation.Color != nil {
		s.ink = *d.preferences.Annotation.Color & 0xffffff
	}
	if d.preferences.Annotation.StrokeWidth > 0 {
		s.strokeWidth = d.preferences.Annotation.StrokeWidth
	}
	s.pickerHue, s.pickerSat, s.pickerVal = rgbToHSV(s.ink)
	windowAt(s.hwnd, bounds, true)
	call(user32, "SetForegroundWindow", s.hwnd)
	call(user32, "SetFocus", s.hwnd)
	return nil
}

func (s *selectionWindow) close() {
	if s.d.selection != s {
		return
	}
	s.d.selection = nil
	s.closed.Store(true)
	s.finishText(false)
	s.closeColorPicker(false)
	call(user32, "ReleaseCapture")
	call(user32, "DestroyWindow", s.hwnd)
	s.background.close()
	s.dimmed.close()
	s.panelCache.close()
	s.paintBuffer.close()
	s.d.capturing.Store(false)
	if s.originalFocus != 0 && call(user32, "IsWindow", s.originalFocus) != 0 {
		call(user32, "SetForegroundWindow", s.originalFocus)
	}
}

func (s *selectionWindow) toolbar() image.Rectangle {
	scale := max(1.0, float64(call(user32, "GetDpiForWindow", s.hwnd))/96)
	w, h := px(548, scale), px(34, scale)
	if s.tool != "" {
		h = px(64, scale)
	}
	w = min(w, s.image.Rect.Dx())
	monitor := currentMonitor(s.selected.Min.Add(s.selected.Size().Div(2)).Add(s.desktopBounds.Min)).Sub(s.desktopBounds.Min).Intersect(s.image.Bounds())
	if monitor.Empty() {
		monitor = s.image.Bounds()
	}
	w = min(w, monitor.Dx())
	x := max(monitor.Min.X, min(s.selected.Max.X-w, monitor.Max.X-w))
	y := s.selected.Max.Y + px(6, scale)
	if y+h > monitor.Max.Y {
		y = max(monitor.Min.Y, s.selected.Min.Y-h-px(6, scale))
	}
	return image.Rect(x, y, x+w, y+h)
}

func (s *selectionWindow) handle(msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmClose:
		if !s.busy {
			s.close()
		}
		return 0
	case 0x0014:
		return 1 // WM_ERASEBKGND
	case 0x0020:
		cursor := 32515 // IDC_CROSS
		if s.eyedropper {
			cursor = 32515
		} else if s.colorPickerOpen && s.cursor.In(s.colorPickerLayout().panel) {
			cursor = 32512
		} else if s.toolbarHover >= 0 || (!s.selected.Empty() && s.dragMode == 0 && s.cursor.In(s.toolbar())) {
			cursor = 32512
		} else if s.markDrag != handleNone {
			cursor = cursorForHandle(s.markDrag)
		} else if s.tool != "" && s.hoverMark >= 0 {
			cursor = cursorForHandle(s.hoverHandle)
		}
		call(user32, "SetCursor", call(user32, "LoadCursorW", 0, cursor))
		return 1
	case wmPaint:
		s.paint()
		return 0
	case wmRButtonUp:
		if !s.busy {
			if s.eyedropper {
				s.eyedropper = false
				invalidate(s.hwnd)
			} else if s.colorPickerOpen {
				s.closeColorPicker(false)
			} else if s.tool != "" {
				s.finishText(false)
				s.tool = ""
				s.draft = nil
				s.selectedMark = -1
				s.hoverMark = -1
				s.hoverHandle = handleNone
				s.markDrag = handleNone
				invalidate(s.hwnd)
			} else {
				s.close()
			}
		}
		return 0
	case 0x0215:
		s.dragMode, s.snapOff = 0, false
		s.draft = nil
		s.markDrag = handleNone
		s.markDragDirty = false
		s.pickerDrag = 0
		s.pickerDragUndo = false
		return 0
	case 0x0133: // WM_CTLCOLOREDIT: native edit keeps IME support.
		if lparam == s.hexEdit && s.hexEdit != 0 {
			call(gdi32, "SetTextColor", wparam, rgbRef(s.d.theme.Text))
			call(gdi32, "SetBkColor", wparam, rgbRef(s.d.theme.Surface))
			return s.hexBrush
		}
		call(gdi32, "SetTextColor", wparam, rgbRef(s.ink))
		call(gdi32, "SetBkColor", wparam, rgbRef(s.d.theme.Background))
		return s.editBrush
	case 0x0113: // WM_TIMER: a held snap may now grow to its container
		if wparam == snapStickTimer {
			call(user32, "KillTimer", s.hwnd, snapStickTimer)
			invalidate(s.hwnd)
		}
		return 0
	case wmMouseWheel:
		if !s.busy && s.dragMode == 0 && !s.colorPickerOpen {
			s.snapWheel(int16(wparam>>16) > 0)
		}
		return 0
	case wmLButtonDbl:
		if s.busy {
			return 0
		}
		p := mousePoint(lparam)
		if s.tool != "" && !s.colorPickerOpen && !s.eyedropper && p.In(s.selected) && !p.In(s.toolbar()) {
			if idx, _ := s.hitTestMarks(p); idx >= 0 && s.marks[idx].kind == "text" {
				s.selectedMark = idx
				s.startEditText(idx)
				return 0
			}
		}
		if s.tool == "" && !s.selected.Empty() && p.In(s.selected) && !p.In(s.toolbar()) {
			s.output(s.defaultOutput())
		}
		return 0
	case wmLButtonDown:
		if s.busy {
			return 0
		}
		p := mousePoint(lparam)
		s.toolbarFocus = -1
		s.finishText(true)
		if s.eyedropper {
			if p.In(s.eyedropperButton()) {
				s.eyedropper = false
				invalidate(s.hwnd)
				return 0
			}
			s.pickScreenColor(p)
			return 0
		}
		if s.colorPickerOpen {
			if s.handleColorPickerDown(p) {
				return 0
			}
		}
		if index := s.toolbarHit(p); index >= 0 {
			s.activateTool(index)
			return 0
		}
		if s.tool != "" {
			nPresets := len(presetInkColors)
			for i, r := range s.inkOptions() {
				if p.In(r) {
					switch {
					case i < nPresets:
						s.closeColorPicker(true)
						s.applyInk(presetInkColors[i], true, true)
					case i == nPresets:
						if s.colorPickerOpen {
							s.closeColorPicker(true)
						} else {
							s.openColorPicker()
						}
					case i == nPresets+1:
						s.closeColorPicker(true)
						s.eyedropper = !s.eyedropper
						invalidate(s.hwnd)
					default:
						s.applyStrokeWidth(strokeWidths[i-nPresets-2])
					}
					return 0
				}
			}
		}
		if !s.selected.Empty() && p.In(s.toolbar()) {
			return 0
		}
		if s.tool != "" && p.In(s.selected) {
			if idx, h := s.hitTestMarks(p); idx >= 0 {
				s.selectedMark = idx
				m := s.marks[idx]
				if m.kind != "mosaic" && m.kind != "blur" {
					s.ink = m.color
					s.pickerHue, s.pickerSat, s.pickerVal = rgbToHSV(s.ink)
				}
				if m.width > 0 {
					s.strokeWidth = m.width
				}
				s.markDrag = h
				s.markDragOrigin = p
				s.markDragInitial = m.clone()
				s.markDragDirty = false
				if s.hwnd != 0 {
					call(user32, "SetCapture", s.hwnd)
				}
				invalidate(s.hwnd)
				return 0
			}
			s.selectedMark = -1
			if s.tool == "text" {
				s.startText(p)
			} else {
				pts := []image.Point{p, p}
				if s.tool == "pen" || s.tool == "highlighter" {
					pts = []image.Point{p}
				}
				s.draft = &annotation{kind: s.tool, points: pts, color: s.ink, width: s.strokeWidth}
				if s.hwnd != 0 {
					call(user32, "SetCapture", s.hwnd)
				}
			}
			invalidate(s.hwnd)
			return 0
		}
		s.selectedMark = -1
		s.anchor, s.dragStart = p, s.selected
		s.dragMode = s.hitTest(p)
		if s.dragMode == 1 {
			s.selected = image.Rectangle{}
		}
		call(user32, "SetCapture", s.hwnd)
		return 0
	case wmMouseMove:
		previousHover := s.toolbarHover
		previousSecondary := s.secondaryHover
		previousMarkHover, previousHandleHover := s.hoverMark, s.hoverHandle
		s.cursor = mousePoint(lparam)
		if s.handleColorPickerMove(s.cursor) {
			return 0
		}
		if s.markDrag != handleNone && s.selectedMark >= 0 && s.selectedMark < len(s.marks) {
			oldMark := s.marks[s.selectedMark]
			candidate := s.markDragInitial.clone()
			if s.markDrag == handleBody {
				delta := s.cursor.Sub(s.markDragOrigin)
				candidate.translate(delta.X, delta.Y, s.markTextRect(candidate), s.selected)
			} else {
				candidate.applyHandleDrag(s.markDragInitial, s.markDrag, s.cursor, s.selected, shiftDown())
			}
			firstDirty := !s.markDragDirty
			if firstDirty {
				s.marks[s.selectedMark] = s.markDragInitial.clone()
				s.pushHistory()
				s.markDragDirty = true
			}
			s.marks[s.selectedMark] = candidate
			if s.hwnd != 0 {
				handlePad := px(10, uiScale(s.hwnd)) + 4
				oldDirty := oldMark.visualBounds(s.markTextRect(oldMark)).Inset(-handlePad).Intersect(s.selected)
				newDirty := candidate.visualBounds(s.markTextRect(candidate)).Inset(-handlePad).Intersect(s.selected)
				invalidateRect(s.hwnd, oldDirty.Union(newDirty))
				if firstDirty {
					invalidateRect(s.hwnd, s.toolbar())
				}
			}
			return 0
		}
		if s.draft != nil {
			p := clampPoint(s.cursor, s.selected)
			if s.draft.kind == "pen" || s.draft.kind == "highlighter" {
				prev := s.draft.points[len(s.draft.points)-1]
				if p != prev {
					s.draft.points = append(s.draft.points, p)
					w := s.draft.width
					if s.draft.kind == "highlighter" {
						w = max(14, w*5)
					}
					pad := max(4, (w+1)/2+4)
					seg := orderedRect(prev, p)
					dirty := image.Rect(seg.Min.X-pad, seg.Min.Y-pad, seg.Max.X+1+pad, seg.Max.Y+1+pad).Intersect(s.selected)
					invalidateRect(s.hwnd, dirty)
				}
				return 0
			}
			if shiftDown() {
				p = constrainDraftPoint(s.draft.kind, s.draft.points[0], p, s.selected)
			}
			if p == s.draft.points[1] {
				return 0
			}
			oldDirty := s.draft.visualBounds(image.Rectangle{}).Intersect(s.selected)
			s.draft.points[1] = p
			newDirty := s.draft.visualBounds(image.Rectangle{}).Intersect(s.selected)
			invalidateRect(s.hwnd, oldDirty.Union(newDirty))
			return 0
		}
		s.toolbarHover = s.toolbarHit(s.cursor)
		s.secondaryHover = s.secondaryOptionHit(s.cursor)
		if s.dragMode != 0 && !s.busy {
			s.drag(s.cursor)
		}
		if s.tool != "" && !s.eyedropper && !s.colorPickerOpen && s.dragMode == 0 && s.cursor.In(s.selected) && !s.cursor.In(s.toolbar()) {
			s.hoverMark, s.hoverHandle = s.hitTestMarks(s.cursor)
		} else {
			s.hoverMark, s.hoverHandle = -1, handleNone
		}
		if s.dragMode == 0 && !s.eyedropper && !s.colorPickerOpen && !s.selected.Empty() {
			showLens := s.tool == "" && s.toolbarHover < 0 && s.hitTest(s.cursor) > 2
			wasLens := s.lensVisible
			s.lensVisible = showLens
			if !showLens && !wasLens && previousMarkHover == s.hoverMark && previousHandleHover == s.hoverHandle {
				if previousHover == s.toolbarHover && previousSecondary == s.secondaryHover {
					return 0
				}
				if previousHover >= 0 || s.toolbarHover >= 0 || previousSecondary >= 0 || s.secondaryHover >= 0 {
					bar := s.toolbar()
					margin := px(34, uiScale(s.hwnd))
					invalidateRect(s.hwnd, image.Rect(0, max(0, bar.Min.Y-margin), s.image.Rect.Dx(), min(s.image.Rect.Dy(), bar.Max.Y+margin)))
					return 0
				}
			}
		} else {
			s.lensVisible = !s.busy && (s.eyedropper || (s.tool == "" && s.toolbarHover < 0 && (s.dragMode != 0 || s.selected.Empty() || s.hitTest(s.cursor) > 2)))
		}
		invalidate(s.hwnd)
		return 0
	case wmLButtonUp:
		s.cursor = mousePoint(lparam)
		if s.handleColorPickerUp() {
			return 0
		}
		if s.markDrag != handleNone {
			s.markDrag = handleNone
			s.markDragDirty = false
			if s.hwnd != 0 {
				call(user32, "ReleaseCapture")
			}
			invalidate(s.hwnd)
			return 0
		}
		if s.draft != nil {
			p := clampPoint(s.cursor, s.selected)
			if s.draft.kind == "pen" || s.draft.kind == "highlighter" {
				if p != s.draft.points[len(s.draft.points)-1] {
					s.draft.points = append(s.draft.points, p)
				}
			} else {
				if shiftDown() {
					p = constrainDraftPoint(s.draft.kind, s.draft.points[0], p, s.selected)
				}
				s.draft.points[1] = p
			}
			m := *s.draft
			s.draft = nil
			if m.points[0] != m.points[len(m.points)-1] || ((m.kind == "pen" || m.kind == "highlighter") && len(m.points) > 1) {
				s.pushHistory()
				s.marks = append(s.marks, m)
				s.selectedMark = len(s.marks) - 1
			}
			if s.hwnd != 0 {
				call(user32, "ReleaseCapture")
			}
			invalidate(s.hwnd)
			return 0
		}
		if s.dragMode != 0 {
			s.drag(mousePoint(lparam))
			if r := s.snapCandidate(); !r.Empty() {
				s.selected = r // released without dragging: take the highlighted window
			}
			s.dragMode, s.snapOff = 0, false
			call(user32, "ReleaseCapture")
			invalidate(s.hwnd)
		}
		return 0
	case wmKeyDown:
		if s.busy {
			return 0
		}
		switch wparam {
		case 0x1B:
			if s.eyedropper {
				s.eyedropper = false
				invalidate(s.hwnd)
			} else if s.colorPickerOpen {
				s.closeColorPicker(false)
			} else if s.selectedMark >= 0 {
				s.selectedMark = -1
				invalidate(s.hwnd)
			} else if s.tool != "" {
				s.tool = ""
				s.hoverMark = -1
				s.hoverHandle = handleNone
				invalidate(s.hwnd)
			} else {
				s.close()
			}
		case 0x2E, 0x08: // Delete / Backspace
			s.deleteSelectedMark()
		case 0x0D:
			if s.toolbarFocus >= 0 {
				s.activateTool(s.toolbarFocus)
			} else {
				s.output(s.defaultOutput())
			}
		case 0x09:
			if !s.selected.Empty() {
				n := len(s.toolbarButtons())
				delta := 1
				if shiftDown() {
					delta = -1
				}
				s.toolbarFocus = (s.toolbarFocus + delta + n) % n
				invalidate(s.hwnd)
			}
		case 'P':
			s.output("pin")
		case 'A':
			if !ctrlDown() {
				s.closeColorPicker(true)
				s.eyedropper = false
				s.tool = "arrow"
				invalidate(s.hwnd)
			}
		case 'D':
			if !ctrlDown() {
				s.closeColorPicker(true)
				s.eyedropper = false
				s.tool = "line"
				invalidate(s.hwnd)
			}
		case 'M':
			s.closeColorPicker(true)
			s.eyedropper = false
			s.tool = "mosaic"
			invalidate(s.hwnd)
		case 'H':
			s.closeColorPicker(true)
			s.eyedropper = false
			s.tool = "highlighter"
			invalidate(s.hwnd)
		case 'U':
			s.closeColorPicker(true)
			s.eyedropper = false
			s.tool = "blur"
			invalidate(s.hwnd)
		case 'R', 'E', 'B', 'T':
			s.closeColorPicker(true)
			s.eyedropper = false
			s.tool = map[uintptr]string{'R': "rect", 'E': "ellipse", 'B': "pen", 'T': "text"}[wparam]
			invalidate(s.hwnd)
		case 0xDB: // '['
			if s.tool != "" {
				s.applyStrokeWidth(s.strokeWidth - 1)
			}
		case 0xDD: // ']'
			if s.tool != "" {
				s.applyStrokeWidth(s.strokeWidth + 1)
			}
		case 'O':
			s.output("ocr")
		case 'L':
			s.output("scroll")
		case 'V':
			s.output("record")
		case 'Z', 'Y':
			if ctrlDown() {
				s.undoMark(wparam == 'Y' || shiftDown())
			}
		case 'C':
			if ctrlDown() {
				s.output("copy")
			}
		case 'S':
			if ctrlDown() {
				s.output("save")
			}
		case 0x25, 0x26, 0x27, 0x28:
			if s.selectedMark >= 0 {
				s.nudgeSelectedMark(uint32(wparam), shiftDown())
			} else if !s.selected.Empty() {
				p := pinState{Bounds: s.selected}
				p.nudge(uint32(wparam), shiftDown())
				if p.Bounds.In(s.image.Bounds()) {
					s.selected = p.Bounds
					invalidate(s.hwnd)
				}
			}
		}
		return 0
	}
	return call(user32, "DefWindowProcW", s.hwnd, msg, wparam, lparam)
}

func (s *selectionWindow) defaultOutput() string {
	if s.preferOCR {
		return "ocr"
	}
	if s.preferRecord {
		return "record"
	}
	if s.preferPin {
		return "pin"
	}
	return "copy"
}

func (s *selectionWindow) hitTest(p image.Point) int {
	r := s.selected
	if r.Empty() || !p.In(r.Inset(-6)) {
		return 1
	}
	mode := 0
	if abs(p.X-r.Min.X) <= 6 {
		mode |= 4
	} else if abs(p.X-r.Max.X) <= 6 {
		mode |= 8
	}
	if abs(p.Y-r.Min.Y) <= 6 {
		mode |= 16
	} else if abs(p.Y-r.Max.Y) <= 6 {
		mode |= 32
	}
	if mode != 0 {
		return mode
	}
	if p.In(r) {
		return 2
	}
	return 1
}
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (s *selectionWindow) drag(p image.Point) {
	s.panelCache.close()
	s.panelCache = nil
	p.X, p.Y = max(0, min(p.X, s.image.Rect.Dx())), max(0, min(p.Y, s.image.Rect.Dy()))
	r := s.dragStart
	switch s.dragMode {
	case 1:
		if !s.snapCandidate().Empty() && abs(p.X-s.anchor.X) < snapSlop && abs(p.Y-s.anchor.Y) < snapSlop {
			return // still a click on the highlighted window
		}
		s.snapOff = true
		r = orderedRect(s.anchor, p)
	case 2:
		delta := p.Sub(s.anchor)
		delta.X = max(-r.Min.X, min(delta.X, s.image.Rect.Dx()-r.Max.X))
		delta.Y = max(-r.Min.Y, min(delta.Y, s.image.Rect.Dy()-r.Max.Y))
		r = r.Add(delta)
	default:
		if s.dragMode&4 != 0 {
			r.Min.X = p.X
		}
		if s.dragMode&8 != 0 {
			r.Max.X = p.X
		}
		if s.dragMode&16 != 0 {
			r.Min.Y = p.Y
		}
		if s.dragMode&32 != 0 {
			r.Max.Y = p.Y
		}
		r = orderedRect(r.Min, r.Max)
	}
	s.selected = r.Intersect(s.image.Bounds())
}

func (s *selectionWindow) paint() {
	s.paintBuffer.paint(s.hwnd, s.image.Bounds().Size(), s.draw)
}

func (s *selectionWindow) draw(dc uintptr) {
	surf := s.paintBuffer.surface()
	clip := s.paintBuffer.clipRect()
	if clip.Empty() {
		clip = s.image.Bounds()
	}
	if s.selected.Empty() || !clip.In(s.selected) {
		s.dimmed.draw(dc, clip, clip)
	}
	if !s.selected.Empty() {
		selClip := s.selected.Intersect(clip)
		if !selClip.Empty() {
			s.background.draw(dc, selClip, selClip)
		}
		if !clip.In(s.selected) {
			wr := winRect(s.selected.Inset(-1))
			brush := call(gdi32, "CreateSolidBrush", rgbRef(s.d.theme.Accent))
			call(user32, "FrameRect", dc, ptr(&wr), brush)
			call(gdi32, "DeleteObject", brush)
		}
		if s.sizeRect().Overlaps(clip) {
			s.paintSize(dc)
		}
		if !selClip.Empty() {
			call(gdi32, "SaveDC", dc)
			call(gdi32, "IntersectClipRect", dc, coord(s.selected.Min.X), coord(s.selected.Min.Y), coord(s.selected.Max.X), coord(s.selected.Max.Y))
			if surf != nil {
				gdiDirty := true
				drawMark := func(m annotation) {
					if gdiDirty {
						call(gdi32, "GdiFlush")
						gdiDirty = false
					}
					m.drawPixels(surf, selClip, s.image, image.Point{})
					if m.needsTextDC() {
						m.drawTextDC(dc, s.image, image.Point{})
						gdiDirty = true
					}
				}
				for _, m := range s.marks {
					var tr image.Rectangle
					if m.kind == "text" {
						tr = s.markTextRect(m)
					}
					if !m.visualBounds(tr).Overlaps(selClip) {
						continue
					}
					drawMark(m)
				}
				if s.draft != nil {
					drawMark(*s.draft)
				}
				if !s.busy {
					if gdiDirty {
						call(gdi32, "GdiFlush")
					}
					s.paintMarkSelection(surf, selClip)
				}
			} else {
				for _, m := range s.marks {
					m.draw(dc, s.image, image.Point{})
				}
				if s.draft != nil {
					s.draft.draw(dc, s.image, image.Point{})
				}
			}
			call(gdi32, "RestoreDC", dc, coord(-1))
		}
	} else {
		cp := getShotUICopy(s.d.currentSettingsLang())
		hint := cp.CanvasHint
		if snap := s.snapCandidate(); !snap.Empty() {
			s.background.draw(dc, snap, snap)
			frame(dc, snap, s.d.theme.Accent, 2)
			hint = fmt.Sprintf(cp.SnapHintFmt, snap.Dx(), snap.Dy())
		}
		r := image.Rect(16, 16, min(s.image.Rect.Dx()-16, 650), 52)
		roundPanelOn(dc, surf, clip, r, px(int(s.d.theme.Radius), uiScale(s.hwnd)), s.d.theme.Background, s.d.theme.Border)
		text(dc, hint, r, rgbRef(s.d.theme.Text))
	}
	if !s.busy && (s.eyedropper || (s.tool == "" && s.toolbarHover < 0 && (s.dragMode != 0 || s.selected.Empty() || s.hitTest(s.cursor) > 2))) {
		s.paintMagnifier(dc)
	}
	if !s.selected.Empty() && s.dragMode == 0 {
		bar := s.toolbar()
		toolbarRegion := bar.Inset(-2)
		if s.draft == nil && (s.toolbarHover >= 0 || s.toolbarFocus >= 0 || (s.tool != "" && s.secondaryOptionHit(s.cursor) >= 0)) {
			margin := px(34, uiScale(s.hwnd))
			toolbarRegion = image.Rect(0, max(0, bar.Min.Y-margin), s.image.Rect.Dx(), min(s.image.Rect.Dy(), bar.Max.Y+margin))
		}
		if clip.Overlaps(toolbarRegion) {
			s.paintToolbarOn(dc, surf)
		}
		if s.colorPickerOpen && clip.Overlaps(s.colorPickerLayout().panel.Inset(-4)) {
			s.paintColorPicker(dc, surf)
		}
	}
	if s.busy {
		cp := getShotUICopy(s.d.currentSettingsLang())
		r := image.Rect(16, 60, min(s.image.Rect.Dx(), 400), 96)
		roundPanelOn(dc, surf, clip, r, px(int(s.d.theme.Radius), uiScale(s.hwnd)), s.d.theme.Background, s.d.theme.Border)
		text(dc, cp.Processing, r, rgbRef(s.d.theme.Text))
	}
}

func (s *selectionWindow) output(kind string) {
	if s.busy || s.selected.Empty() {
		return
	}
	s.finishText(true)
	s.closeColorPicker(true)
	s.eyedropper = false
	if kind == "scroll" || kind == "record" {
		region, scale := s.selected.Add(s.desktopBounds.Min), uiScale(s.hwnd)
		s.d.active.Add(1)
		defer s.d.active.Add(-1)
		seed := longSeed{crop(s.image, s.selected), s.annotationMarks()}
		s.close()
		started := false
		if kind == "record" {
			// The live screen is recorded: the frozen frame and its marks are dropped.
			started = s.d.startRecording(region, s.originalFocus)
		} else {
			s.d.startLongCapture(region, scale, seed)
			started = s.d.scrolling != nil
		}
		if !started {
			if err := s.d.openSelection(s.image, s.desktopBounds, s.preferPin, s.originalFocus); err != nil {
				s.d.report(s.d.controller, err)
			} else {
				restored := s.d.selection
				restored.selected, restored.marks, restored.undo, restored.redo, restored.tool = s.selected, s.marks, s.undo, s.redo, s.tool
				restored.ink, restored.strokeWidth, restored.preferRecord, restored.snaps = s.ink, s.strokeWidth, s.preferRecord, s.snaps
				restored.preferOCR = s.preferOCR
				restored.pickerHue, restored.pickerSat, restored.pickerVal = rgbToHSV(s.ink)
				s.d.capturing.Store(true)
			}
		}
		return
	}
	img := crop(s.image, s.selected)
	if kind == "ocr" {
		// Recognize the frozen pixels themselves: annotations would cover the text.
		s.busy = true
		invalidate(s.hwnd)
		s.d.active.Add(1)
		go func() {
			text, err := s.d.recognize(img)
			if err == nil {
				err = s.d.writeText(text)
			}
			_ = s.d.post(func() {
				defer s.d.active.Add(-1)
				if s.d.selection != s {
					return
				}
				s.busy = false
				if err == nil {
					showDialog := s.d.readPreferences().OCRShowDialog && s.d.textOut == nil
					s.close()
					if showDialog {
						s.d.openOCRResultView(text)
					}
				} else {
					s.d.report(s.hwnd, err)
					invalidate(s.hwnd)
				}
			})
		}()
		return
	}
	var err error
	img, err = renderAnnotations(img, s.annotationMarks())
	if err != nil {
		s.d.report(s.hwnd, err)
		return
	}
	bounds := s.selected.Add(s.desktopBounds.Min)
	if kind == "pin" {
		if _, err := s.d.openPin(img, bounds); err != nil {
			s.d.report(s.hwnd, err)
			return
		}
		s.close()
		return
	}
	s.busy = true
	invalidate(s.hwnd)
	if kind == "save" {
		s.d.saveAs(s.hwnd, img, func(err error, saved bool) {
			if s.d.selection != s {
				return
			}
			s.busy = false
			if saved {
				s.close()
			} else {
				s.d.report(s.hwnd, err)
				invalidate(s.hwnd)
			}
		})
		return
	}
	s.d.outputImage(img, bounds, false, func(err error) {
		if s.d.selection != s {
			return
		}
		s.busy = false
		if err == nil {
			s.close()
		} else {
			s.d.report(s.hwnd, err)
			invalidate(s.hwnd)
		}
	})
}
