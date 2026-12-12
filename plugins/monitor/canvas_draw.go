package main

import (
	"math"
)

// bgraCanvas draws anti-aliased vector shapes directly into a 32-bit premultiplied BGRA buffer
// matching Windows UpdateLayeredWindow / GDI+ PixelFormat32bppPARGB memory layout.
type bgraCanvas struct {
	w, h int
	pix  []byte // 4 bytes per pixel: B, G, R, A (premultiplied)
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

func lerpRGB(a, b uint32, t float64) uint32 {
	t = clampFloat(t, 0, 1)
	ar, ag, ab := rgbComponents(a)
	br, bg, bb := rgbComponents(b)
	r := uint32(float64(ar)*(1-t) + float64(br)*t + 0.5)
	g := uint32(float64(ag)*(1-t) + float64(bg)*t + 0.5)
	bl := uint32(float64(ab)*(1-t) + float64(bb)*t + 0.5)
	return r<<16 | g<<8 | bl
}

// blendPixel composites straight-alpha (r, g, b, a) over the premultiplied BGRA pixel at (x, y).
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
	db := uint32(c.pix[i])
	dg := uint32(c.pix[i+1])
	dr := uint32(c.pix[i+2])
	da := uint32(c.pix[i+3])

	outB := sb + (db*inv+127)/255
	outG := sg + (dg*inv+127)/255
	outR := sr + (dr*inv+127)/255
	outA := sa + (da*inv+127)/255
	if outB > 255 {
		outB = 255
	}
	if outG > 255 {
		outG = 255
	}
	if outR > 255 {
		outR = 255
	}
	if outA > 255 {
		outA = 255
	}
	c.pix[i] = uint8(outB)
	c.pix[i+1] = uint8(outG)
	c.pix[i+2] = uint8(outR)
	c.pix[i+3] = uint8(outA)
}

func sdRoundedRect(px, py, x0, y0, x1, y1, radius float64) float64 {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hw := (x1-x0)*0.5 - radius
	hh := (y1-y0)*0.5 - radius
	if hw < 0 {
		hw = 0
	}
	if hh < 0 {
		hh = 0
	}
	dx := math.Abs(px-cx) - hw
	dy := math.Abs(py-cy) - hh
	out := math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
	in := math.Min(math.Max(dx, dy), 0)
	return out + in - radius
}

// fillRoundedPlate draws an anti-aliased rounded rectangle plate with optional vertical gradient and 1px border.
func (c *bgraCanvas) fillRoundedPlate(x, y, w, h int, radius float64, topRGB uint32, bottomRGB *uint32, fillAlpha uint8, borderRGB uint32, borderAlpha uint8) {
	if w <= 0 || h <= 0 {
		return
	}
	maxR := math.Min(float64(w), float64(h)) * 0.5
	if radius > maxR {
		radius = maxR
	}
	if radius < 0 {
		radius = 0
	}
	x0, y0 := float64(x), float64(y)
	x1, y1 := float64(x+w), float64(y+h)
	br, bg, bb := rgbComponents(borderRGB)
	denom := float64(max(1, h-1))

	minY := max(0, y)
	maxY := min(c.h, y+h)
	minX := max(0, x)
	maxX := min(c.w, x+w)

	// Interior spans strictly inside the rounded corners and border ring have
	// cov=1 and ring=0, skipping per-pixel sdRoundedRect + math.Hypot.
	edgeMargin := int(math.Ceil(radius)) + 2
	innerTop := y + edgeMargin
	innerBot := y + h - edgeMargin
	innerLeft := max(minX, x+edgeMargin)
	innerRight := min(maxX, x+w-edgeMargin)
	hasFastInterior := innerLeft < innerRight && innerTop < innerBot

	// 4x4 supersampling offsets for crisp, jag-free rounded corner anti-aliasing.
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
			// Near the rounded perimeter or border ring: compute exact 4x4 subpixel coverage.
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
		c.fillRoundedRect(x, y, fw, h, r, fillRGB, 255)
	}
}

// drawSparkline draws a smooth anti-aliased line chart with subtle translucent area fill.
func (c *bgraCanvas) drawSparkline(x, y, w, h int, values []float64, maxVal float64, lineRGB uint32, strokeWidth float64) {
	if w < 4 || h < 4 || len(values) == 0 {
		return
	}
	if maxVal <= 0 {
		for _, v := range values {
			if v > maxVal {
				maxVal = v
			}
		}
		if maxVal <= 0 {
			maxVal = 1
		}
	}
	r, g, b := rgbComponents(lineRGB)
	n := len(values)
	pts := make([][2]float64, n)
	if n == 1 {
		py := float64(y+h-1) - clampFloat(values[0]/maxVal, 0, 1)*float64(h-2)
		pts[0] = [2]float64{float64(x + w - 1), py}
	} else {
		step := float64(w-1) / float64(n-1)
		for i, v := range values {
			px := float64(x) + float64(i)*step
			py := float64(y+h-1) - clampFloat(v/maxVal, 0, 1)*float64(h-2)
			pts[i] = [2]float64{px, py}
		}
	}

	// Soft vertical gradient area fill underneath the curve.
	if n >= 2 {
		for px := x; px < x+w; px++ {
			fx := float64(px) + 0.5
			t := (fx - float64(x)) / float64(max(1, w-1)) * float64(n-1)
			idx := int(math.Floor(t))
			if idx < 0 {
				idx = 0
			}
			if idx >= n-1 {
				idx = n - 2
			}
			frac := t - float64(idx)
			topY := pts[idx][1]*(1-frac) + pts[idx+1][1]*frac
			startY := max(y, int(math.Floor(topY)))
			for py := startY; py < y+h; py++ {
				if float64(py)+0.5 < topY {
					continue
				}
				grad := 1.0 - float64(py-y)/float64(max(1, h))
				a := uint8(clampFloat(grad*70+12, 0, 85))
				c.blendPixel(px, py, r, g, b, a)
			}
		}
	}

	// Anti-aliased line segments.
	halfW := strokeWidth * 0.5
	for i := 0; i < n-1; i++ {
		c.drawAASegment(pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], halfW, r, g, b, 245)
	}
}

func (c *bgraCanvas) drawAASegment(x0, y0, x1, y1, halfW float64, r, g, b, alpha uint8) {
	minX := max(0, int(math.Floor(math.Min(x0, x1)-halfW-1)))
	maxX := min(c.w-1, int(math.Ceil(math.Max(x0, x1)+halfW+1)))
	minY := max(0, int(math.Floor(math.Min(y0, y1)-halfW-1)))
	maxY := min(c.h-1, int(math.Ceil(math.Max(y0, y1)+halfW+1)))
	dx, dy := x1-x0, y1-y0
	lenSq := dx*dx + dy*dy
	for py := minY; py <= maxY; py++ {
		fy := float64(py) + 0.5
		for px := minX; px <= maxX; px++ {
			fx := float64(px) + 0.5
			var dist float64
			if lenSq < 1e-6 {
				dist = math.Hypot(fx-x0, fy-y0)
			} else {
				t := clampFloat(((fx-x0)*dx+(fy-y0)*dy)/lenSq, 0, 1)
				dist = math.Hypot(fx-(x0+t*dx), fy-(y0+t*dy))
			}
			cov := clampFloat(halfW+0.5-dist, 0, 1)
			if cov > 0 {
				c.blendPixel(px, py, r, g, b, uint8(float64(alpha)*cov+0.5))
			}
		}
	}
}
