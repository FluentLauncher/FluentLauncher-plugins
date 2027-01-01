package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

var allScreenshotIcons = []string{
	"pause", "rect", "ellipse", "line", "arrow", "eyedropper", "pen", "highlighter",
	"mosaic", "blur", "text", "undo", "redo", "ocr", "scroll", "cursor", "start",
	"copy", "save", "pin", "record", "number", "eraser", "speaker", "mute", "move",
	"stop", "folder", "close", "check", "right", "left", "size", "rotate", "mirror",
	"opacity", "file", "reset", "hide", "info", "shadow", "taskbar",
}

func TestDrawIconAntiAliasedAndBounded(t *testing.T) {
	curvedIcons := map[string]bool{
		"ellipse": true, "record": true, "blur": true, "undo": true, "redo": true,
		"line": true, "arrow": true, "pen": true, "highlighter": true, "eyedropper": true,
		"close": true, "check": true, "pin": true, "number": true, "rotate": true,
		"reset": true, "speaker": true, "mute": true, "start": true, "right": true, "left": true,
	}
	for _, size := range []int{18, 27, 36} {
		for _, name := range allScreenshotIcons {
			img := image.NewRGBA(image.Rect(0, 0, size+8, size+8))
			surf := &pixelSurface{pix: img.Pix, stride: img.Stride, bounds: img.Rect, premul: true}
			rect := image.Rect(4, 4, 4+size, 4+size)
			drawIcon(surf, img.Bounds(), name, rect, 0xffffff)

			solid, semi := 0, 0
			for y := 0; y < img.Rect.Dy(); y++ {
				for x := 0; x < img.Rect.Dx(); x++ {
					c := img.RGBAAt(x, y)
					if c.A == 0 {
						continue
					}
					if !image.Pt(x, y).In(rect) {
						t.Fatalf("icon %q size %d drew outside %v at (%d,%d)", name, size, rect, x, y)
					}
					if c.A == 255 {
						solid++
					} else {
						semi++
					}
				}
			}
			if solid+semi == 0 {
				t.Fatalf("icon %q size %d produced no pixels", name, size)
			}
			if curvedIcons[name] && semi == 0 {
				t.Fatalf("curved/diagonal icon %q size %d has no anti-aliased edge pixels (solid=%d)", name, size, solid)
			}
		}
	}
}

func TestDrawAARoundPanelSmoothCornersAndCrispEdges(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 80, 48))
	bg := color.RGBA{0x18, 0x18, 0x1b, 255}
	for y := 0; y < 48; y++ {
		for x := 0; x < 80; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	surf := rgbaSurface(img)
	panel := image.Rect(8, 8, 72, 40)
	drawAARoundPanel(surf, img.Bounds(), panel, 10, 0x3b82f6, 0x3b82f6)

	// Center pixel must be exact Accent.
	if got := img.RGBAAt(40, 24); got != (color.RGBA{0x3b, 0x82, 0xf6, 255}) {
		t.Fatalf("panel center color = %v, want accent", got)
	}
	// Outer corner (8, 8) must remain background.
	if got := img.RGBAAt(8, 8); got != bg {
		t.Fatalf("outer corner leaked: %v", got)
	}
	// Straight top edge mid-pixel (40, 8) must be crisp Accent (no vertical blur).
	if got := img.RGBAAt(40, 8); got != (color.RGBA{0x3b, 0x82, 0xf6, 255}) {
		t.Fatalf("straight edge blurred: %v", got)
	}
	// Top-left corner region must contain intermediate anti-aliased blended pixels.
	blended := 0
	for y := 8; y < 18; y++ {
		for x := 8; x < 18; x++ {
			c := img.RGBAAt(x, y)
			if c != bg && c != (color.RGBA{0x3b, 0x82, 0xf6, 255}) {
				blended++
			}
		}
	}
	if blended < 4 {
		t.Fatalf("rounded corner lacks anti-aliasing: only %d blended pixels", blended)
	}
}

func TestRenderIconContactSheet(t *testing.T) {
	dir := os.Getenv("FL_SCREENSHOT_ICON_SHEET_DIR")
	if dir == "" {
		t.Skip("opt-in icon visual inspection")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// Render a 1.5x (27px) selection toolbar mockup + 4x zoomed comparison sheet.
	scale := 1.5
	barW, barH := px(548, scale), px(34, scale)
	pad := 24
	img := image.NewRGBA(image.Rect(0, 0, barW+pad*2, barH+pad*2+180))
	for y := 0; y < img.Rect.Dy(); y++ {
		for x := 0; x < img.Rect.Dx(); x++ {
			img.SetRGBA(x, y, color.RGBA{0x12, 0x14, 0x1a, 255})
		}
	}
	surf := rgbaSurface(img)
	bar := image.Rect(pad, pad, pad+barW, pad+barH)
	drawAARoundPanel(surf, img.Bounds(), bar, float64(px(16, scale)), 0x18181b, 0x2a2a30)
	gap := px(2, scale)
	inner := image.Rect(bar.Min.X+px(4, scale), bar.Min.Y+px(3, scale), bar.Max.X-px(4, scale), bar.Min.Y+px(31, scale))
	ids := []string{"rect", "ellipse", "line", "arrow", "pen", "highlighter", "mosaic", "blur", "text", "undo", "redo", "scroll", "record", "ocr", "pin", "save", "close", "check"}
	for i, id := range ids {
		r := image.Rect(inner.Min.X+i*inner.Dx()/len(ids), inner.Min.Y, inner.Min.X+(i+1)*inner.Dx()/len(ids)-gap, inner.Max.Y)
		fg := uint32(0xf4f4f5)
		if id == "check" {
			drawAARoundPanel(surf, img.Bounds(), r, float64(px(4, scale)), 0x0ea5e9, 0x0ea5e9)
			fg = 0xffffff
		} else if id == "undo" || id == "redo" {
			fg = 0x8e8e96
		}
		size := px(18, scale)
		x := (r.Min.X + r.Max.X - size) / 2
		y := (r.Min.Y + r.Max.Y - size) / 2
		drawIcon(surf, img.Bounds(), id, image.Rect(x, y, x+size, y+size), fg)
	}
	// Also render all 42 icons below in a 14x3 grid at 27px.
	for i, name := range allScreenshotIcons {
		col, row := i%14, i/14
		bx := pad + col*56
		by := bar.Max.Y + 28 + row*48
		r := image.Rect(bx, by, bx+40, by+40)
		drawAARoundPanel(surf, img.Bounds(), r, 6, 0x22232a, 0x32343e)
		drawIcon(surf, img.Bounds(), name, image.Rect(bx+6, by+6, bx+33, by+33), 0xf4f4f5)
	}
	f, err := os.Create(filepath.Join(dir, "icons-1.5x.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
