//go:build windows

package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAntiAliasedAnnotationsAndPenSmoothing(t *testing.T) {
	// Solid white canvas makes blended AA edge pixels unambiguous.
	makeWhite := func(w, h int) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
		}
		return img
	}
	countShades := func(img *image.RGBA, target color.RGBA) (solid, blended int) {
		for y := 0; y < img.Rect.Dy(); y++ {
			for x := 0; x < img.Rect.Dx(); x++ {
				c := img.RGBAAt(x, y)
				if c.R == 255 && c.G == 255 && c.B == 255 {
					continue
				}
				if c.R == target.R && c.G == target.G && c.B == target.B {
					solid++
				} else {
					blended++
				}
			}
		}
		return solid, blended
	}

	ink := uint32(0x18181b)
	target := color.RGBA{R: 0x18, G: 0x18, B: 0x1b, A: 255}
	cases := []struct {
		name string
		mark annotation
	}{
		{"diagonal-line", annotation{kind: "line", points: []image.Point{{20, 20}, {160, 95}}, color: ink, width: 3}},
		{"diagonal-arrow", annotation{kind: "arrow", points: []image.Point{{20, 120}, {165, 35}}, color: ink, width: 3}},
		{"ellipse", annotation{kind: "ellipse", points: []image.Point{{25, 20}, {165, 115}}, color: ink, width: 3}},
		{"curved-pen", annotation{kind: "pen", points: []image.Point{{15, 25}, {45, 70}, {85, 35}, {130, 105}, {165, 50}}, color: ink, width: 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := renderAnnotations(makeWhite(190, 140), []annotation{tc.mark})
			if err != nil {
				t.Fatal(err)
			}
			solid, blended := countShades(out, target)
			if solid == 0 || blended == 0 {
				t.Fatalf("%s expected both solid core and anti-aliased edge pixels, got solid=%d blended=%d", tc.name, solid, blended)
			}
		})
	}

	// Even-width axis-aligned line must have zero half-pixel fuzzy fringe.
	horiz, err := renderAnnotations(makeWhite(80, 40), []annotation{{kind: "line", points: []image.Point{{10, 20}, {70, 20}}, color: ink, width: 2}})
	if err != nil {
		t.Fatal(err)
	}
	for _, y := range []int{18, 21} {
		if c := horiz.RGBAAt(40, y); c.R != 255 || c.G != 255 || c.B != 255 {
			t.Fatalf("even-width horizontal line leaked fuzzy fringe at y=%d: %v", y, c)
		}
	}
	for _, y := range []int{19, 20} {
		if c := horiz.RGBAAt(40, y); c != target {
			t.Fatalf("even-width horizontal line core not solid at y=%d: %v", y, c)
		}
	}

	// Pen smoothing anchors start/end and subdivides curves smoothly.
	raw := []image.Point{{10, 10}, {40, 60}, {80, 20}, {120, 70}}
	smoothed := smoothPenPoints(raw)
	if len(smoothed) <= len(raw) {
		t.Fatalf("expected Bezier subdivision to produce more points than %d, got %d", len(raw), len(smoothed))
	}
	if math.Abs(smoothed[0].x-10.5) > 0.01 || math.Abs(smoothed[0].y-10.5) > 0.01 {
		t.Fatalf("pen start point shifted: %+v", smoothed[0])
	}
	last := smoothed[len(smoothed)-1]
	if math.Abs(last.x-120.5) > 0.01 || math.Abs(last.y-70.5) > 0.01 {
		t.Fatalf("pen end point shifted: %+v", last)
	}
}

func TestAnnotationHitTestEditAndFullUndoRedo(t *testing.T) {
	bounds := image.Rect(10, 10, 410, 310)
	// Hollow rect must hit border but leave interior open for drawing inside.
	rectMark := annotation{kind: "rect", points: []image.Point{{40, 40}, {200, 160}}, color: 0xef4444, width: 3}
	if !rectMark.hitBody(image.Pt(40, 100), image.Rectangle{}, 6) {
		t.Fatal("rect border click missed")
	}
	if rectMark.hitBody(image.Pt(120, 100), image.Rectangle{}, 6) {
		t.Fatal("rect hollow interior should not capture clicks")
	}
	if h := rectMark.hitHandle(image.Pt(200, 160), image.Rectangle{}, 8); h != handleSE {
		t.Fatalf("expected SE handle, got %v", h)
	}
	resized := rectMark.clone()
	resized.applyHandleDrag(rectMark, handleSE, image.Pt(260, 190), bounds, true)
	r := orderedRect(resized.points[0], resized.points[1])
	if r.Dx() != r.Dy() {
		t.Fatalf("Shift-constrained rect resize should be square, got %v", r)
	}

	// Hollow ellipse border vs interior.
	ell := annotation{kind: "ellipse", points: []image.Point{{40, 40}, {200, 160}}, color: 0x3b82f6, width: 3}
	if !ell.hitBody(image.Pt(120, 41), image.Rectangle{}, 6) {
		t.Fatal("ellipse perimeter click missed")
	}
	if ell.hitBody(image.Pt(120, 100), image.Rectangle{}, 6) {
		t.Fatal("ellipse hollow interior should not capture clicks")
	}

	// Line / arrow endpoint adjustment with Shift angle snap.
	arrow := annotation{kind: "arrow", points: []image.Point{{50, 50}, {150, 90}}, color: 0x22c55e, width: 4}
	if h := arrow.hitHandle(image.Pt(150, 90), image.Rectangle{}, 8); h != handleEnd {
		t.Fatalf("expected end handle, got %v", h)
	}
	snapped := arrow.clone()
	snapped.applyHandleDrag(arrow, handleEnd, image.Pt(155, 53), bounds, true)
	if snapped.points[1].Y != 50 {
		t.Fatalf("Shift-constrained horizontal arrow should snap Y=50, got %v", snapped.points[1])
	}

	// Pen corner scaling and body translation.
	pen := annotation{kind: "pen", points: []image.Point{{60, 60}, {90, 90}, {120, 60}}, color: 0xa855f7, width: 3}
	scaledPen := pen.clone()
	scaledPen.applyHandleDrag(pen, handleSE, image.Pt(180, 120), bounds, false)
	if scaledPen.pointBounds().Max.X <= pen.pointBounds().Max.X || scaledPen.pointBounds().Max.Y <= pen.pointBounds().Max.Y {
		t.Fatalf("pen scaling did not expand points: %v -> %v", pen.pointBounds(), scaledPen.pointBounds())
	}

	// Full snapshot Undo/Redo across add, style edit, nudge, and delete.
	d := &desktop{theme: testTheme(false)}
	s := &selectionWindow{
		d:                d,
		image:            image.NewRGBA(image.Rect(0, 0, 450, 350)),
		selected:         bounds,
		selectedMark:     -1,
		hoverMark:        -1,
		editingTextIndex: -1,
		ink:              0xef4444,
		strokeWidth:      3,
	}
	s.pushHistory()
	s.marks = append(s.marks, arrow.clone())
	s.selectedMark = 0

	s.applyInk(0x123456, true, false)
	if s.marks[0].color != 0x123456 {
		t.Fatal("applyInk did not recolor selected mark")
	}
	s.applyStrokeWidth(8)
	if s.marks[0].width != 8 {
		t.Fatal("applyStrokeWidth did not resize selected mark")
	}
	if !s.nudgeSelectedMark(0x27, true) || s.marks[0].points[0].X != 60 {
		t.Fatalf("Shift+Right nudge failed: %+v", s.marks[0].points)
	}
	if !s.deleteSelectedMark() || len(s.marks) != 0 {
		t.Fatal("deleteSelectedMark failed")
	}
	// Undo delete -> nudge -> width -> color -> add.
	s.undoMark(false)
	if len(s.marks) != 1 || s.marks[0].points[0].X != 60 {
		t.Fatal("undo delete failed")
	}
	s.undoMark(false)
	if s.marks[0].points[0].X != 50 {
		t.Fatal("undo nudge failed")
	}
	s.undoMark(false)
	if s.marks[0].width != 4 {
		t.Fatal("undo width failed")
	}
	s.undoMark(false)
	if s.marks[0].color != 0x22c55e {
		t.Fatal("undo recolor failed")
	}
	s.undoMark(false)
	if len(s.marks) != 0 {
		t.Fatal("undo add failed")
	}
	// Redo all the way back to deleted.
	for i := 0; i < 5; i++ {
		s.undoMark(true)
	}
	if len(s.marks) != 0 {
		t.Fatal("redo sequence did not replay delete")
	}
}

func TestHSVColorPickerHexAndEyedropper(t *testing.T) {
	// HSV round-trip across diverse colors.
	for _, want := range []uint32{0xff0000, 0x00ff00, 0x0000ff, 0xffff00, 0x00ffff, 0xff00ff, 0x000000, 0xffffff, 0x808080, 0x3b82f6, 0xf97316, 0x2a9d8f} {
		h, s, v := rgbToHSV(want)
		got := hsvToRGB(h, s, v)
		dr := abs(int((want>>16)&255) - int((got>>16)&255))
		dg := abs(int((want>>8)&255) - int((got>>8)&255))
		db := abs(int(want&255) - int(got&255))
		if dr > 1 || dg > 1 || db > 1 {
			t.Fatalf("HSV round-trip mismatch for %06x -> (%v,%v,%v) -> %06x", want, h, s, v, got)
		}
	}

	// Hex parsing & formatting.
	if c, ok := parseHexColor("#1a2b3c"); !ok || c != 0x1a2b3c {
		t.Fatalf("parseHexColor #1a2b3c failed: %06x %v", c, ok)
	}
	if c, ok := parseHexColor("f0a"); !ok || c != 0xff00aa {
		t.Fatalf("parseHexColor shorthand failed: %06x %v", c, ok)
	}
	if _, ok := parseHexColor("not-a-color"); ok {
		t.Fatal("invalid hex accepted")
	}
	if got := formatHexColor(0x0a0b0c); got != "#0A0B0C" {
		t.Fatalf("formatHexColor = %q", got)
	}

	// Color picker drag & eyedropper on synthetic selectionWindow.
	img := image.NewRGBA(image.Rect(0, 0, 640, 420))
	img.SetRGBA(120, 90, color.RGBA{R: 0x12, G: 0xab, B: 0xcd, A: 255})
	d := &desktop{theme: testTheme(false)}
	s := &selectionWindow{
		d:                d,
		image:            img,
		selected:         image.Rect(20, 20, 600, 280),
		tool:             "arrow",
		ink:              0xef4444,
		strokeWidth:      3,
		marks:            []annotation{{kind: "arrow", points: []image.Point{{40, 40}, {160, 110}}, color: 0xef4444, width: 3}},
		selectedMark:     0,
		hoverMark:        -1,
		editingTextIndex: -1,
	}
	s.openColorPicker()
	l := s.colorPickerLayout()
	// Drag in Hue bar + SV square updates selected mark with a single undo step.
	if !s.handleColorPickerDown(l.hue.Min.Add(image.Pt(l.hue.Dx()/2, l.hue.Dy()/2))) {
		t.Fatal("hue press not handled")
	}
	s.handleColorPickerMove(l.hue.Min.Add(image.Pt(l.hue.Dx()/3, l.hue.Dy()/2)))
	s.handleColorPickerUp()
	if len(s.undo) != 1 {
		t.Fatalf("continuous color drag should push 1 undo step, got %d", len(s.undo))
	}
	if s.marks[0].color != s.ink {
		t.Fatal("picker did not live-update selected mark color")
	}
	// Eyedropper picks exact screen pixel and stores custom color.
	if !s.pickScreenColor(image.Pt(120, 90)) || s.ink != 0x12abcd || s.marks[0].color != 0x12abcd {
		t.Fatalf("eyedropper failed: ink=%06x mark=%06x", s.ink, s.marks[0].color)
	}
	if len(d.preferences.Annotation.CustomColors) == 0 || d.preferences.Annotation.CustomColors[0] != 0x12abcd {
		t.Fatalf("custom color not recorded: %+v", d.preferences.Annotation.CustomColors)
	}
}

// Offscreen visual render for inspecting AA lines, curves, selection handles,
// enhanced toolbar, and built-in HSV color picker in both light and dark themes.
func TestAnnotationEnhanceVisualRender(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := os.Getenv("FL_SCREENSHOT_ARTIFACT_DIR")

	for _, dark := range []bool{false, true} {
		theme := testTheme(dark)
		img := image.NewRGBA(image.Rect(0, 0, 760, 560))
		for y := 0; y < 560; y++ {
			for x := 0; x < 760; x++ {
				if dark {
					c := color.RGBA{R: 34, G: 38, B: 46, A: 255}
					if (x/20+y/20)%2 == 0 {
						c = color.RGBA{R: 40, G: 45, B: 54, A: 255}
					}
					img.SetRGBA(x, y, c)
				} else {
					c := color.RGBA{R: 244, G: 246, B: 250, A: 255}
					if (x/20+y/20)%2 == 0 {
						c = color.RGBA{R: 235, G: 239, B: 246, A: 255}
					}
					img.SetRGBA(x, y, c)
				}
			}
		}
		bg, err := newBitmap(img)
		if err != nil {
			t.Fatal(err)
		}
		defer bg.close()
		dimImg := image.NewRGBA(img.Bounds())
		for i := 0; i < len(img.Pix); i += 4 {
			dimImg.Pix[i], dimImg.Pix[i+1], dimImg.Pix[i+2], dimImg.Pix[i+3] = uint8(uint16(img.Pix[i])*3/5), uint8(uint16(img.Pix[i+1])*3/5), uint8(uint16(img.Pix[i+2])*3/5), 255
		}
		dim, err := newBitmap(dimImg)
		if err != nil {
			t.Fatal(err)
		}
		defer dim.close()

		d := &desktop{theme: theme}
		d.preferences.Annotation.CustomColors = []uint32{0x14b8a6, 0xec4899, 0x6366f1, 0xf59e0b}
		s := &selectionWindow{
			d:                d,
			image:            img,
			background:       bg,
			dimmed:           dim,
			selected:         image.Rect(30, 30, 720, 260),
			tool:             "arrow",
			ink:              0x14b8a6,
			strokeWidth:      3,
			toolbarHover:     -1,
			toolbarFocus:     -1,
			selectedMark:     1,
			hoverMark:        -1,
			editingTextIndex: -1,
			marks: []annotation{
				{kind: "line", points: []image.Point{{55, 60}, {210, 115}}, color: 0xef4444, width: 3},
				{kind: "arrow", points: []image.Point{{65, 195}, {235, 130}}, color: 0x14b8a6, width: 4},
				{kind: "ellipse", points: []image.Point{{270, 55}, {410, 150}}, color: 0x3b82f6, width: 3},
				{kind: "pen", points: []image.Point{{275, 200}, {305, 170}, {340, 220}, {380, 175}, {425, 210}, {465, 165}}, color: 0xf97316, width: 4},
				{kind: "rect", points: []image.Point{{480, 60}, {675, 155}}, color: 0xa855f7, width: 3},
				{kind: "text", points: []image.Point{{495, 178}}, text: "抗锯齿标注与自由取色", color: 0x22c55e, width: 3},
			},
		}
		defer func() { s.panelCache.close(); s.paintBuffer.close() }()
		s.openColorPicker()
		if err := s.paintBuffer.render(0, img.Bounds().Size(), s.draw); err != nil {
			t.Fatal(err)
		}
		shot, err := s.paintBuffer.pixels()
		if err != nil {
			t.Fatal(err)
		}
		if dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			mode := "light"
			if dark {
				mode = "dark"
			}
			if err := savePNG(filepath.Join(dir, fmt.Sprintf("enhance-%s.png", mode)), shot, false); err != nil {
				t.Fatal(err)
			}
			// Save a 4x nearest-neighbor zoom of the line, arrow tip, ellipse, and pen curve
			// so individual anti-aliased edge pixels can be inspected directly.
			cropRect := image.Rect(45, 50, 425, 235)
			zoom := image.NewRGBA(image.Rect(0, 0, cropRect.Dx()*4, cropRect.Dy()*4))
			for y := 0; y < cropRect.Dy(); y++ {
				for x := 0; x < cropRect.Dx(); x++ {
					c := shot.RGBAAt(cropRect.Min.X+x, cropRect.Min.Y+y)
					for dy := 0; dy < 4; dy++ {
						for dx := 0; dx < 4; dx++ {
							zoom.SetRGBA(x*4+dx, y*4+dy, c)
						}
					}
				}
			}
			if err := savePNG(filepath.Join(dir, fmt.Sprintf("enhance-%s-zoom4x.png", mode)), zoom, false); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRecordOverlayPremultipliedAlpha(t *testing.T) {
	bounds := image.Rect(0, 0, 220, 140)
	pix := make([]byte, bounds.Dx()*bounds.Dy()*4)
	surf := &pixelSurface{pix: pix, stride: bounds.Dx() * 4, bounds: bounds, bgra: true, premul: true}
	ink := uint32(0xef4444)
	rectMark := annotation{kind: "rect", points: []image.Point{{20, 20}, {120, 90}}, color: ink, width: 3}
	arrowMark := annotation{kind: "arrow", points: []image.Point{{30, 115}, {195, 35}}, color: ink, width: 3}
	rectMark.drawPixels(surf, bounds, nil, image.Point{})
	arrowMark.drawPixels(surf, bounds, nil, image.Point{})

	pixelAt := func(x, y int) (b, g, r, a uint8) {
		o := (y*bounds.Dx() + x) * 4
		return pix[o], pix[o+1], pix[o+2], pix[o+3]
	}
	// Solid rect corner matches exact opaque BGRA ink.
	b, g, r, a := pixelAt(20, 20)
	if a != 255 || r != 0xef || g != 0x44 || b != 0x44 {
		t.Fatalf("rect corner BGRA=(%d,%d,%d,%d), want opaque %06x", b, g, r, a, ink)
	}
	// Untouched pixel stays fully transparent.
	if b, g, r, a := pixelAt(0, 0); a != 0 || r != 0 || g != 0 || b != 0 {
		t.Fatalf("untouched pixel not transparent: (%d,%d,%d,%d)", b, g, r, a)
	}
	// Diagonal arrow must produce semi-transparent premultiplied AA edge pixels (0 < a < 255, rgb <= a).
	semi := 0
	for i := 0; i < len(pix); i += 4 {
		a := pix[i+3]
		if a > 0 && a < 255 {
			if pix[i] > a || pix[i+1] > a || pix[i+2] > a {
				t.Fatalf("invalid premultiplied pixel at %d: BGRA=(%d,%d,%d,%d)", i/4, pix[i], pix[i+1], pix[i+2], a)
			}
			semi++
		}
	}
	if semi == 0 {
		t.Fatal("expected anti-aliased semi-transparent edge pixels on diagonal arrow")
	}
}
