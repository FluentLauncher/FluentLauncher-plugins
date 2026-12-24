//go:build windows

package main

import (
	"image"
	"math"
	"strconv"
	"strings"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

// bgraCanvas draws anti-aliased vector shapes into a 32-bit premultiplied BGRA buffer
// matching UpdateLayeredWindow and GDI+ PixelFormat32bppPARGB layout.
type bgraCanvas struct {
	w, h int
	pix  []byte // B, G, R, A (premultiplied)
}

func newBGRACanvas(w, h int, pix []byte) *bgraCanvas {
	return &bgraCanvas{w: w, h: h, pix: pix}
}

func (c *bgraCanvas) clear() {
	clear(c.pix)
}

func rgbComponents(rgb uint32) (r, g, b uint8) {
	return uint8((rgb >> 16) & 0xFF), uint8((rgb >> 8) & 0xFF), uint8(rgb & 0xFF)
}

func rgbLuminance(rgb uint32) float64 {
	r, g, b := rgbComponents(rgb)
	return (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 255.0
}

func lerpRGB(a, b uint32, t float64) uint32 {
	t = clampFloat(t, 0, 1)
	ar, ag, ab := rgbComponents(a)
	br, bg, bb := rgbComponents(b)
	r := uint32(float64(ar)*(1-t) + float64(br)*t + 0.5)
	g := uint32(float64(ag)*(1-t) + float64(bg)*t + 0.5)
	bl := uint32(float64(ab)*(1-t) + float64(bb)*t + 0.5)
	return r<<16 | g<<8 | bl
}

func (c *bgraCanvas) blendPixel(x, y int, r, g, b, a uint8) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || a == 0 {
		return
	}
	i := (y*c.w + x) * 4
	sa := uint32(a)
	sr := (uint32(r)*sa + 127) / 255
	sg := (uint32(g)*sa + 127) / 255
	sb := (uint32(b)*sa + 127) / 255
	if sa == 255 {
		c.pix[i] = uint8(sb)
		c.pix[i+1] = uint8(sg)
		c.pix[i+2] = uint8(sr)
		c.pix[i+3] = 255
		return
	}
	inv := 255 - sa
	outB := sb + (uint32(c.pix[i])*inv+127)/255
	outG := sg + (uint32(c.pix[i+1])*inv+127)/255
	outR := sr + (uint32(c.pix[i+2])*inv+127)/255
	outA := sa + (uint32(c.pix[i+3])*inv+127)/255
	c.pix[i] = uint8(min(outB, 255))
	c.pix[i+1] = uint8(min(outG, 255))
	c.pix[i+2] = uint8(min(outR, 255))
	c.pix[i+3] = uint8(min(outA, 255))
}

func sdRoundedRect(px, py, x0, y0, x1, y1, radius float64) float64 {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hw := max(0.0, (x1-x0)*0.5-radius)
	hh := max(0.0, (y1-y0)*0.5-radius)
	dx := math.Abs(px-cx) - hw
	dy := math.Abs(py-cy) - hh
	out := math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
	in := math.Min(math.Max(dx, dy), 0)
	return out + in - radius
}

func (c *bgraCanvas) fillRoundedPlate(x, y, w, h int, radius float64, topRGB uint32, bottomRGB *uint32, fillAlpha uint8, borderRGB uint32, borderAlpha uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	maxR := math.Min(float64(w), float64(h)) * 0.5
	radius = clampFloat(radius, 0, maxR)
	x0, y0 := float64(x), float64(y)
	x1, y1 := float64(x+w), float64(y+h)
	br, bg, bb := rgbComponents(borderRGB)
	denom := float64(max(1, h-1))

	minY := max(0, y)
	maxY := min(c.h, y+h)
	minX := max(0, x)
	maxX := min(c.w, x+w)

	edgeMargin := int(math.Ceil(radius)) + 2
	innerTop := y + edgeMargin
	innerBot := y + h - edgeMargin
	innerLeft := max(minX, x+edgeMargin)
	innerRight := min(maxX, x+w-edgeMargin)
	hasFastInterior := innerLeft < innerRight && innerTop < innerBot

	subOffsets := [4]float64{0.125, 0.375, 0.625, 0.875}

	for py := minY; py < maxY; py++ {
		rgb := topRGB
		if bottomRGB != nil {
			rgb = lerpRGB(topRGB, *bottomRGB, float64(py-y)/denom)
		}
		fr, fg, fb := rgbComponents(rgb)
		fy := float64(py) + 0.5
		inFastRow := hasFastInterior && py >= innerTop && py < innerBot
		for px := minX; px < maxX; px++ {
			if inFastRow && px >= innerLeft && px < innerRight {
				if fillAlpha > 0 {
					c.blendPixel(px, py, fr, fg, fb, fillAlpha)
				}
				continue
			}
			fx := float64(px) + 0.5
			d := sdRoundedRect(fx, fy, x0, y0, x1, y1, radius)
			if d > 1.25 {
				continue
			}
			if d < -2.25 {
				if fillAlpha > 0 {
					c.blendPixel(px, py, fr, fg, fb, fillAlpha)
				}
				continue
			}
			var covHits, ringHits int
			pxF, pyF := float64(px), float64(py)
			for _, sy := range subOffsets {
				sfy := pyF + sy
				for _, sx := range subOffsets {
					sd := sdRoundedRect(pxF+sx, sfy, x0, y0, x1, y1, radius)
					if sd <= 0 {
						covHits++
						if sd > -1.0 {
							ringHits++
						}
					}
				}
			}
			if fillAlpha > 0 && covHits > 0 {
				a := uint8((int(fillAlpha)*covHits + 8) / 16)
				c.blendPixel(px, py, fr, fg, fb, a)
			}
			if borderAlpha > 0 && ringHits > 0 {
				ba := uint8((int(borderAlpha)*ringHits + 8) / 16)
				c.blendPixel(px, py, br, bg, bb, ba)
			}
		}
	}
}

func (c *bgraCanvas) fillRoundedRect(x, y, w, h int, radius float64, rgb uint32, alpha uint8) {
	c.fillRoundedPlate(x, y, w, h, radius, rgb, nil, alpha, 0, 0)
}

func (c *bgraCanvas) fillCircle(cx, cy, radius float64, rgb uint32, alpha uint8) {
	r, g, b := rgbComponents(rgb)
	minX := max(0, int(math.Floor(cx-radius-1)))
	maxX := min(c.w-1, int(math.Ceil(cx+radius+1)))
	minY := max(0, int(math.Floor(cy-radius-1)))
	maxY := min(c.h-1, int(math.Ceil(cy+radius+1)))
	for py := minY; py <= maxY; py++ {
		fy := float64(py) + 0.5
		for px := minX; px <= maxX; px++ {
			fx := float64(px) + 0.5
			dist := math.Hypot(fx-cx, fy-cy)
			cov := clampFloat(radius+0.5-dist, 0, 1)
			if cov > 0 {
				c.blendPixel(px, py, r, g, b, uint8(float64(alpha)*cov+0.5))
			}
		}
	}
}

func (c *bgraCanvas) drawProgressBar(x, y, w, h int, pct float64, trackRGB uint32, trackAlpha uint8, fillRGB uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	r := float64(h) * 0.5
	c.fillRoundedRect(x, y, w, h, r, trackRGB, trackAlpha)
	pct = clampFloat(pct, 0, 100)
	fw := int(math.Round(float64(w) * pct / 100.0))
	if pct > 0 && fw < h {
		fw = min(w, h)
	}
	if fw > 0 {
		c.fillRoundedRect(x, y, fw, h, r, fillRGB, 240)
	}
}

type floatSize struct {
	w, h int
}

// measureFloatSize computes the pixel dimensions for the floating bar from config and DPI scale.
func measureFloatSize(cfg Config, scale float64) floatSize {
	cfg = cfg.Normalize()
	if scale <= 0 {
		scale = 1.0
	}
	wDip := cfg.FloatWidth
	lineHDip := int(math.Round(float64(cfg.FloatFontSize) * 1.62))
	if lineHDip < 20 {
		lineHDip = 20
	}
	padYDip := 8
	switch cfg.FloatStyle {
	case floatStyleTransparent:
		padYDip = 4
	case floatStyleCodeLog:
		padYDip = 6
	default: // floatStyleCard
		padYDip = 10
	}
	hDip := padYDip*2 + cfg.FloatLines*lineHDip
	if cfg.FloatStyle == floatStyleCard && cfg.FloatLines >= 1 {
		// Reserve a subtle sliver for the optional accent progress bar.
		hDip += 3
	}
	return floatSize{
		w: max(120, dip(wDip, scale)),
		h: max(24, dip(hDip, scale)),
	}
}

func measureTaskbarSize(cfg Config, tb taskbarLayout) (w, h int) {
	cfg = cfg.Normalize()
	scale := max(1.0, tb.scale)
	w = dip(cfg.TaskbarWidth, scale)
	if maxW := tb.barRect.Dx() - dip(160, scale); maxW > 120 && w > maxW {
		w = maxW
	}
	h = max(dip(28, scale), tb.barRect.Dy()-dip(6, scale))
	if h > tb.barRect.Dy() {
		h = tb.barRect.Dy()
	}
	return w, h
}

func computeTargetOpacity(cfg Config, hovered bool) float64 {
	cfg = cfg.Normalize()
	if cfg.FadeOnLeave && !hovered {
		return clampFloat(cfg.IdleOpacity, 0.0, 1.0)
	}
	return clampFloat(cfg.Opacity, 0.15, 1.0)
}

func opacityToByte(op float64) uint8 {
	v := int(math.Round(clampFloat(op, 0.0, 1.0) * 255.0))
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func stepOpacity(current, target float64) (next float64, done bool) {
	diff := target - current
	if math.Abs(diff) <= 0.015 {
		return target, true
	}
	next = current + diff*0.35
	if math.Abs(target-next) <= 0.015 {
		return target, true
	}
	return next, false
}

func resolveFloatTextColor(cfg Config, t pluginsdk.Theme) uint32 {
	if rgb, ok := parseHexRGB(cfg.ReaderTextColor); ok {
		return rgb
	}
	switch cfg.FloatStyle {
	case floatStyleCodeLog:
		if t.Dark {
			return 0xCCCCCC
		}
		return 0x333333
	case floatStyleTransparent:
		if t.Dark {
			return 0xF0F0F0
		}
		return 0x1F1F1F
	default:
		return t.Text
	}
}

// extractProgressPct parses a percentage like "42%" or "42.5%" from a subtitle string.
func extractProgressPct(subtitle string) (float64, bool) {
	idx := strings.IndexByte(subtitle, '%')
	if idx <= 0 {
		return 0, false
	}
	start := idx
	seenDot := false
	for start > 0 {
		ch := subtitle[start-1]
		if ch >= '0' && ch <= '9' {
			start--
		} else if ch == '.' && !seenDot {
			seenDot = true
			start--
		} else {
			break
		}
	}
	if start == idx {
		return 0, false
	}
	v, err := strconv.ParseFloat(subtitle[start:idx], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return clampFloat(v, 0, 100), true
}

func visibleLines(content DesktopContent, maxLines int, lang langCode) []string {
	if maxLines < 1 {
		maxLines = 1
	}
	var out []string
	for _, ln := range content.Lines {
		s := strings.TrimSpace(ln)
		if s != "" {
			out = append(out, s)
		}
		if len(out) >= maxLines {
			break
		}
	}
	if len(out) == 0 {
		if tb := strings.TrimSpace(content.TaskbarText); tb != "" {
			return []string{tb}
		}
		return []string{tr(lang, "摸鱼助手 · 就绪", "摸魚助手 · 就緒", "Moyu · Ready")}
	}
	return out
}

func renderFloatSurface(surf *layeredSurface, cfg Config, t pluginsdk.Theme, lang langCode, content DesktopContent, scale float64) {
	if surf == nil {
		return
	}
	cfg = cfg.Normalize()
	if scale <= 0 {
		scale = 1.0
	}
	cv := surf.canvas()
	cv.clear()

	lines := visibleLines(content, cfg.FloatLines, lang)
	textRGB := resolveFloatTextColor(cfg, t)
	fontPx := dip(cfg.FloatFontSize, scale)
	lineH := float32(dip(int(math.Round(float64(cfg.FloatFontSize)*1.62)), scale))
	if lineH < float32(dip(20, scale)) {
		lineH = float32(dip(20, scale))
	}

	subtitle := strings.TrimSpace(content.Subtitle)

	switch cfg.FloatStyle {
	case floatStyleTransparent:
		// Minimal hit-test alpha=1 only when interactive so drag/wheel/dblclk work across the strip.
		if !cfg.ClickThrough {
			cv.fillRoundedRect(0, 0, surf.w, surf.h, float64(dip(4, scale)), 0x000000, 1)
		}
		tp := surf.beginText()
		if tp == nil {
			return
		}
		defer tp.end()

		padX := float32(dip(8, scale))
		totalTextH := lineH * float32(len(lines))
		startY := (float32(surf.h) - totalTextH) * 0.5
		textW := float32(surf.w) - padX*2
		shadowRGB := uint32(0x000000)
		shadowAlpha := uint8(140)
		if rgbLuminance(textRGB) < 0.5 {
			shadowRGB = 0xFFFFFF
			shadowAlpha = 135
		}
		off := float32(max(1, dip(1, scale)))
		for i, ln := range lines {
			y := startY + float32(i)*lineH
			// Subtle shadow/halo ensures readability on both dark and light windows.
			tp.drawText(ln, padX+off, y+off, textW, lineH, fontPx, false, false, shadowRGB, shadowAlpha, stringAlignNear)
			tp.drawText(ln, padX, y, textW, lineH, fontPx, false, false, textRGB, 255, stringAlignNear)
		}

	case floatStyleCodeLog:
		bgRGB := uint32(0x1E1E1E)
		borderRGB := uint32(0x3C3C3C)
		dotRGB := uint32(0x4EC9B0)
		subRGB := uint32(0x808080)
		fillAlpha := uint8(232)
		borderAlpha := uint8(190)
		if !t.Dark {
			bgRGB = 0xF3F3F3
			borderRGB = 0xCECECE
			dotRGB = 0x007ACC
			subRGB = 0x6E6E6E
			fillAlpha = 238
			borderAlpha = 200
		}
		radius := float64(dip(4, scale))
		cv.fillRoundedPlate(0, 0, surf.w, surf.h, radius, bgRGB, nil, fillAlpha, borderRGB, borderAlpha)

		dotR := max(2.2, 2.8*scale)
		dotX := float64(dip(12, scale))
		dotY := float64(surf.h) * 0.5
		if len(lines) > 1 {
			dotY = float64(dip(6, scale)) + float64(lineH)*0.5
		}
		cv.fillCircle(dotX, dotY, dotR, dotRGB, 235)

		tp := surf.beginText()
		if tp == nil {
			return
		}
		defer tp.end()

		leftX := float32(dip(22, scale))
		rightPad := float32(dip(10, scale))
		subW := float32(0)
		if subtitle != "" && surf.w >= dip(300, scale) {
			subW = float32(dip(56, scale))
		}
		textW := float32(surf.w) - leftX - rightPad - subW
		totalTextH := lineH * float32(len(lines))
		startY := (float32(surf.h) - totalTextH) * 0.5
		for i, ln := range lines {
			y := startY + float32(i)*lineH
			w := textW
			if i > 0 {
				w = float32(surf.w) - leftX - rightPad
			}
			tp.drawText(ln, leftX, y, w, lineH, fontPx, false, true, textRGB, 250, stringAlignNear)
		}
		if subW > 0 {
			tp.drawText(subtitle, float32(surf.w)-rightPad-subW, startY, subW, lineH, max(dip(9, scale), fontPx-2), false, true, subRGB, 210, stringAlignFar)
		}

	default: // floatStyleCard
		radius := float64(dip(int(max(6, t.Radius)), scale))
		fillAlpha := uint8(238)
		borderAlpha := uint8(160)
		if !t.Dark {
			borderAlpha = 185
		}
		cv.fillRoundedPlate(0, 0, surf.w, surf.h, radius, t.Background, t.GradientEnd, fillAlpha, t.Border, borderAlpha)

		pct, hasPct := extractProgressPct(subtitle)
		if hasPct {
			padX := dip(12, scale)
			barH := max(2, dip(3, scale))
			barY := surf.h - dip(6, scale)
			trackAlpha := uint8(55)
			if !t.Dark {
				trackAlpha = 40
			}
			cv.drawProgressBar(padX, barY, surf.w-padX*2, barH, pct, t.Border, trackAlpha, t.Accent)
		}

		tp := surf.beginText()
		if tp == nil {
			return
		}
		defer tp.end()

		padX := float32(dip(12, scale))
		subW := float32(0)
		if subtitle != "" && surf.w >= dip(280, scale) {
			subW = float32(dip(60, scale))
		}
		contentH := float32(surf.h)
		if hasPct {
			contentH -= float32(dip(5, scale))
		}
		totalTextH := lineH * float32(len(lines))
		startY := (contentH - totalTextH) * 0.5
		for i, ln := range lines {
			y := startY + float32(i)*lineH
			w := float32(surf.w) - padX*2
			if i == 0 && subW > 0 {
				w -= subW + float32(dip(6, scale))
			}
			tp.drawText(ln, padX, y, w, lineH, fontPx, false, false, textRGB, 255, stringAlignNear)
		}
		if subW > 0 {
			tp.drawText(subtitle, float32(surf.w)-padX-subW, startY, subW, lineH, max(dip(9, scale), fontPx-2), false, false, t.TextMuted, 225, stringAlignFar)
		}
	}
}

func renderTaskbarSurface(surf *layeredSurface, cfg Config, tb taskbarLayout, lang langCode, content DesktopContent) {
	if surf == nil {
		return
	}
	cfg = cfg.Normalize()
	cv := surf.canvas()
	cv.clear()

	scale := max(1.0, tb.scale)
	// Alpha=1 backdrop keeps hit-testing (wheel, dblclk, right-click) reliable while appearing fully transparent.
	bgRGB := uint32(0x1E1E1E)
	textRGB := uint32(0xF3F3F3)
	if !tb.dark {
		bgRGB = 0xF5F5F5
		textRGB = 0x1A1A1A
	}
	if custom, ok := parseHexRGB(cfg.ReaderTextColor); ok {
		textRGB = custom
	}
	cv.fillRoundedRect(0, 0, surf.w, surf.h, float64(dip(4, scale)), bgRGB, 1)

	text := strings.TrimSpace(content.TaskbarText)
	if text == "" && len(content.Lines) > 0 {
		text = strings.TrimSpace(content.Lines[0])
	}
	if text == "" {
		text = tr(lang, "摸鱼 · 就绪", "摸魚 · 就緒", "Moyu")
	}

	tp := surf.beginText()
	if tp == nil {
		return
	}
	defer tp.end()

	padX := float32(dip(6, scale))
	fontPx := dip(cfg.TaskbarFontSize, scale)
	tp.drawText(text, padX, 0, float32(surf.w)-padX*2, float32(surf.h), fontPx, false, false, textRGB, 245, stringAlignNear)
}

func clampToWorkArea(pos image.Point, w, h int, work image.Rectangle) image.Point {
	x, y := pos.X, pos.Y
	const snap = 12
	if math.Abs(float64(x-work.Min.X)) <= snap {
		x = work.Min.X
	} else if math.Abs(float64(x+w-work.Max.X)) <= snap {
		x = work.Max.X - w
	}
	if math.Abs(float64(y-work.Min.Y)) <= snap {
		y = work.Min.Y
	} else if math.Abs(float64(y+h-work.Max.Y)) <= snap {
		y = work.Max.Y - h
	}
	if x < work.Min.X {
		x = work.Min.X
	}
	if y < work.Min.Y {
		y = work.Min.Y
	}
	if x+w > work.Max.X {
		x = work.Max.X - w
	}
	if y+h > work.Max.Y {
		y = work.Max.Y - h
	}
	return image.Pt(x, y)
}
