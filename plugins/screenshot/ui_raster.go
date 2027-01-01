package main

import (
	"image"
	"math"
)

// roundRectSignedDist returns the exact Euclidean signed distance from (px, py)
// to the rounded rectangle [x0, x1] x [y0, y1] with corner radius rad.
// Negative inside, positive outside.
func roundRectSignedDist(px, py, x0, y0, x1, y1, rad float64) float64 {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hx := max(0, (x1-x0)*0.5)
	hy := max(0, (y1-y0)*0.5)
	rad = max(0, min(rad, min(hx, hy)))
	qx := math.Abs(px-cx) - (hx - rad)
	qy := math.Abs(py-cy) - (hy - rad)
	ox := max(qx, 0)
	oy := max(qy, 0)
	return math.Hypot(ox, oy) + min(max(qx, qy), 0) - rad
}

func lerpU8(a, b uint8, t float64) uint8 {
	return uint8(min(255, max(0, int(math.Round(float64(a)+(float64(b)-float64(a))*t)))))
}

// drawAARoundPanel draws an analytically anti-aliased rounded rectangle onto s.
// Straight edges stay 100% pixel-aligned while all four corners receive smooth
// 256-level distance-field coverage. When border != bg, a crisp 1px border is
// drawn inset inside r with seamless corner transitions.
func drawAARoundPanel(s *pixelSurface, clip, r image.Rectangle, radius float64, bg, border uint32) {
	drawAARoundGradientPanel(s, clip, r, radius, func(int) uint32 { return bg }, border, bg == border)
}

func drawAARoundGradientPanel(s *pixelSurface, clip, r image.Rectangle, radius float64, bgAt func(y int) uint32, border uint32, borderless bool) {
	if s == nil || r.Empty() {
		return
	}
	box := r.Intersect(clip).Intersect(s.bounds)
	if box.Empty() {
		return
	}
	x0, y0 := float64(r.Min.X), float64(r.Min.Y)
	x1, y1 := float64(r.Max.X), float64(r.Max.Y)
	rad := max(0, min(radius, min(x1-x0, y1-y0)*0.5))
	br, bgc, bb := unpackRGB(border)

	for y := box.Min.Y; y < box.Max.Y; y++ {
		py := float64(y) + 0.5
		bg := bgAt(y - r.Min.Y)
		fr, fg, fb := unpackRGB(bg)
		same := borderless || bg == border
		for x := box.Min.X; x < box.Max.X; x++ {
			d := roundRectSignedDist(float64(x)+0.5, py, x0, y0, x1, y1, rad)
			outerCov := coverageFromDist(d)
			if outerCov == 0 {
				continue
			}
			if same {
				s.blendPixel(x, y, fr, fg, fb, outerCov)
				continue
			}
			innerCov := coverageFromDist(d + 1.0)
			if innerCov == 255 {
				s.blendPixel(x, y, fr, fg, fb, 255)
				continue
			}
			if innerCov == 0 {
				s.blendPixel(x, y, br, bgc, bb, outerCov)
				continue
			}
			t := float64(innerCov) / float64(outerCov)
			s.blendPixel(x, y, lerpU8(br, fr, t), lerpU8(bgc, fg, t), lerpU8(bb, fb, t), outerCov)
		}
	}
}

// blitAARoundBGRA composites an opaque BGRA pixel buffer of size (srcW, srcH)
// into rect r on s, clipping all four corners with an analytical AA rounded mask.
func blitAARoundBGRA(s *pixelSurface, clip, r image.Rectangle, radius float64, srcBGRA []byte, srcW, srcH int) {
	if s == nil || r.Empty() || srcW <= 0 || srcH <= 0 || len(srcBGRA) < srcW*srcH*4 {
		return
	}
	box := r.Intersect(clip).Intersect(s.bounds)
	if box.Empty() {
		return
	}
	x0, y0 := float64(r.Min.X), float64(r.Min.Y)
	x1, y1 := float64(r.Max.X), float64(r.Max.Y)
	rad := max(0, min(radius, min(x1-x0, y1-y0)*0.5))
	for y := box.Min.Y; y < box.Max.Y; y++ {
		sy := y - r.Min.Y
		if sy < 0 || sy >= srcH {
			continue
		}
		py := float64(y) + 0.5
		rowOff := sy * srcW * 4
		for x := box.Min.X; x < box.Max.X; x++ {
			sx := x - r.Min.X
			if sx < 0 || sx >= srcW {
				continue
			}
			d := roundRectSignedDist(float64(x)+0.5, py, x0, y0, x1, y1, rad)
			cov := coverageFromDist(d)
			if cov == 0 {
				continue
			}
			o := rowOff + sx*4
			s.blendPixel(x, y, srcBGRA[o+2], srcBGRA[o+1], srcBGRA[o], cov)
		}
	}
}

// iconCanvas accumulates anti-aliased vector icon coverage in a compact local
// buffer (union via max) so stroke joints, corners, and intersecting shapes
// never double-blend, then composites once onto the target pixelSurface.
type iconCanvas struct {
	bounds image.Rectangle
	cov    []uint8
	scaleX float64
	scaleY float64
	stroke float64
}

func newIconCanvas(r image.Rectangle) *iconCanvas {
	if r.Empty() {
		return nil
	}
	w, h := r.Dx(), r.Dy()
	// Balanced stroke weight across 1x (18px -> 1.5px), 1.5x (27px -> 2.25px), 2x (36px -> 3.0px).
	sw := max(1.35, float64(min(w, h))/12.0)
	return &iconCanvas{
		bounds: r,
		cov:    make([]uint8, w*h),
		scaleX: float64(w) / 20.0,
		scaleY: float64(h) / 20.0,
		stroke: sw,
	}
}

func (c *iconCanvas) tx(x float64) float64 { return x * c.scaleX }
func (c *iconCanvas) ty(y float64) float64 { return y * c.scaleY }

func (c *iconCanvas) s() float64 { return min(c.scaleX, c.scaleY) }

// snapAxis aligns a pure horizontal/vertical stroke center to the pixel grid
// (half-pixel for odd pixel widths, integer boundary for even pixel widths)
// so orthogonal lines stay sharp instead of straddling two pixel rows.
func snapAxis(v, width float64) float64 {
	if int(math.Round(width))%2 == 0 {
		return math.Round(v)
	}
	return math.Floor(v) + 0.5
}

func (c *iconCanvas) emit(x, y int, cov uint8) {
	if cov == 0 || x < 0 || y < 0 || x >= c.bounds.Dx() || y >= c.bounds.Dy() {
		return
	}
	i := y*c.bounds.Dx() + x
	if cov > c.cov[i] {
		c.cov[i] = cov
	}
}

func (c *iconCanvas) composite(s *pixelSurface, clip image.Rectangle, color uint32) {
	if c == nil || s == nil {
		return
	}
	box := c.bounds.Intersect(clip).Intersect(s.bounds)
	if box.Empty() {
		return
	}
	red, green, blue := unpackRGB(color)
	w := c.bounds.Dx()
	for y := box.Min.Y; y < box.Max.Y; y++ {
		row := c.cov[(y-c.bounds.Min.Y)*w:]
		for x := box.Min.X; x < box.Max.X; x++ {
			if cov := row[x-c.bounds.Min.X]; cov != 0 {
				s.blendPixel(x, y, red, green, blue, cov)
			}
		}
	}
}

func (c *iconCanvas) lineRaw(ax, ay, bx, by, width float64) {
	radius := max(0.5, width*0.5)
	pad := radius + 1.0
	x0 := max(0, int(math.Floor(min(ax, bx)-pad)))
	x1 := min(c.bounds.Dx()-1, int(math.Ceil(max(ax, bx)+pad)))
	y0 := max(0, int(math.Floor(min(ay, by)-pad)))
	y1 := min(c.bounds.Dy()-1, int(math.Ceil(max(ay, by)+pad)))
	outerR := radius + 0.5
	outerR2 := outerR * outerR
	innerR := radius - 0.5
	innerR2 := innerR * innerR
	hasInner := innerR > 0
	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			d2 := distPointToSegmentSq(px, py, ax, ay, bx, by)
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				c.emit(x, y, 255)
				continue
			}
			if cov := coverageFromDist(math.Sqrt(d2) - radius); cov != 0 {
				c.emit(x, y, cov)
			}
		}
	}
}

// line draws a round-capped anti-aliased segment in 20x20 icon coordinates.
func (c *iconCanvas) line(x1, y1, x2, y2 float64) {
	ax, ay := c.tx(x1), c.ty(y1)
	bx, by := c.tx(x2), c.ty(y2)
	if math.Abs(x1-x2) < 1e-6 {
		ax = snapAxis(ax, c.stroke)
		bx = ax
	}
	if math.Abs(y1-y2) < 1e-6 {
		ay = snapAxis(ay, c.stroke)
		by = ay
	}
	c.lineRaw(ax, ay, bx, by, c.stroke)
}

// lineFree draws a segment without axis snapping (for polylines joining curves).
func (c *iconCanvas) lineFree(x1, y1, x2, y2 float64) {
	c.lineRaw(c.tx(x1), c.ty(y1), c.tx(x2), c.ty(y2), c.stroke)
}

// rect draws a crisp anti-aliased rounded-rectangle stroke in 20x20 coordinates.
func (c *iconCanvas) rect(x1, y1, x2, y2, cornerRad float64) {
	lx0 := snapAxis(c.tx(x1), c.stroke)
	ly0 := snapAxis(c.ty(y1), c.stroke)
	lx1 := snapAxis(c.tx(x2), c.stroke)
	ly1 := snapAxis(c.ty(y2), c.stroke)
	rad := cornerRad * c.s()
	half := max(0.5, c.stroke*0.5)
	pad := half + 1.0
	ix0 := max(0, int(math.Floor(lx0-pad)))
	ix1 := min(c.bounds.Dx()-1, int(math.Ceil(lx1+pad)))
	iy0 := max(0, int(math.Floor(ly0-pad)))
	iy1 := min(c.bounds.Dy()-1, int(math.Ceil(ly1+pad)))
	for y := iy0; y <= iy1; y++ {
		py := float64(y) + 0.5
		for x := ix0; x <= ix1; x++ {
			d := math.Abs(roundRectSignedDist(float64(x)+0.5, py, lx0, ly0, lx1, ly1, rad)) - half
			if cov := coverageFromDist(d); cov != 0 {
				c.emit(x, y, cov)
			}
		}
	}
}

// fillRect draws an anti-aliased filled rounded rectangle in 20x20 coordinates.
func (c *iconCanvas) fillRect(x1, y1, x2, y2, cornerRad float64) {
	lx0, ly0 := c.tx(x1), c.ty(y1)
	lx1, ly1 := c.tx(x2), c.ty(y2)
	rad := cornerRad * c.s()
	ix0 := max(0, int(math.Floor(lx0-1.0)))
	ix1 := min(c.bounds.Dx()-1, int(math.Ceil(lx1+1.0)))
	iy0 := max(0, int(math.Floor(ly0-1.0)))
	iy1 := min(c.bounds.Dy()-1, int(math.Ceil(ly1+1.0)))
	for y := iy0; y <= iy1; y++ {
		py := float64(y) + 0.5
		for x := ix0; x <= ix1; x++ {
			d := roundRectSignedDist(float64(x)+0.5, py, lx0, ly0, lx1, ly1, rad)
			if cov := coverageFromDist(d); cov != 0 {
				c.emit(x, y, cov)
			}
		}
	}
}

// circle draws an analytically anti-aliased circle stroke in 20x20 coordinates.
func (c *iconCanvas) circle(cx, cy, rad float64) {
	lcx, lcy := c.tx(cx), c.ty(cy)
	lrad := rad * c.s()
	half := max(0.5, c.stroke*0.5)
	pad := lrad + half + 1.0
	x0 := max(0, int(math.Floor(lcx-pad)))
	x1 := min(c.bounds.Dx()-1, int(math.Ceil(lcx+pad)))
	y0 := max(0, int(math.Floor(lcy-pad)))
	y1 := min(c.bounds.Dy()-1, int(math.Ceil(lcy+pad)))
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - lcy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - lcx
			d := math.Abs(math.Hypot(dx, dy)-lrad) - half
			if cov := coverageFromDist(d); cov != 0 {
				c.emit(x, y, cov)
			}
		}
	}
}

// fillCircle draws an analytically anti-aliased filled disk in 20x20 coordinates.
func (c *iconCanvas) fillCircle(cx, cy, rad float64) {
	lcx, lcy := c.tx(cx), c.ty(cy)
	lrad := rad * c.s()
	pad := lrad + 1.0
	x0 := max(0, int(math.Floor(lcx-pad)))
	x1 := min(c.bounds.Dx()-1, int(math.Ceil(lcx+pad)))
	y0 := max(0, int(math.Floor(lcy-pad)))
	y1 := min(c.bounds.Dy()-1, int(math.Ceil(lcy+pad)))
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - lcy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - lcx
			if cov := coverageFromDist(math.Hypot(dx, dy) - lrad); cov != 0 {
				c.emit(x, y, cov)
			}
		}
	}
}

// arc draws an exact analytical round-capped circular arc from startDeg to endDeg
// (clockwise in screen space: 0=right, 90=down, 180=left, 270/-90=up).
func (c *iconCanvas) arc(cx, cy, rad, startDeg, endDeg float64) {
	lcx, lcy := c.tx(cx), c.ty(cy)
	lrad := rad * c.s()
	half := max(0.5, c.stroke*0.5)
	a0 := startDeg * math.Pi / 180.0
	a1 := endDeg * math.Pi / 180.0
	sweep := a1 - a0
	if sweep < 0 {
		a0, a1 = a1, a0
		sweep = -sweep
	}
	sx, sy := lcx+lrad*math.Cos(a0), lcy+lrad*math.Sin(a0)
	ex, ey := lcx+lrad*math.Cos(a1), lcy+lrad*math.Sin(a1)

	pad := lrad + half + 1.0
	x0 := max(0, int(math.Floor(lcx-pad)))
	x1 := min(c.bounds.Dx()-1, int(math.Ceil(lcx+pad)))
	y0 := max(0, int(math.Floor(lcy-pad)))
	y1 := min(c.bounds.Dy()-1, int(math.Ceil(lcy+pad)))
	twoPi := 2 * math.Pi
	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		dy := py - lcy
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			dx := px - lcx
			ang := math.Atan2(dy, dx)
			rel := math.Mod(ang-a0, twoPi)
			if rel < 0 {
				rel += twoPi
			}
			var dist float64
			if rel <= sweep {
				dist = math.Abs(math.Hypot(dx, dy) - lrad)
			} else {
				dist = min(math.Hypot(px-sx, py-sy), math.Hypot(px-ex, py-ey))
			}
			if cov := coverageFromDist(dist - half); cov != 0 {
				c.emit(x, y, cov)
			}
		}
	}
}

// bezier2 renders a smooth quadratic Bezier curve in 20x20 icon coordinates.
func (c *iconCanvas) bezier2(x0, y0, cx, cy, x1, y1 float64) {
	const steps = 12
	px0, py0 := c.tx(x0), c.ty(y0)
	pcx, pcy := c.tx(cx), c.ty(cy)
	px1, py1 := c.tx(x1), c.ty(y1)
	prevX, prevY := px0, py0
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		u := 1 - t
		nx := u*u*px0 + 2*u*t*pcx + t*t*px1
		ny := u*u*py0 + 2*u*t*pcy + t*t*py1
		c.lineRaw(prevX, prevY, nx, ny, c.stroke)
		prevX, prevY = nx, ny
	}
}

// drawIcon rasterizes any screenshot UI icon with analytical anti-aliasing and
// zero joint double-blending onto pixelSurface s.
func drawIcon(s *pixelSurface, clip image.Rectangle, name string, r image.Rectangle, color uint32) {
	if s == nil || name == "" || r.Empty() {
		return
	}
	ic := newIconCanvas(r)
	switch name {
	case "pause":
		ic.line(7, 4.5, 7, 15.5)
		ic.line(13, 4.5, 13, 15.5)
	case "rect":
		ic.rect(3, 4.5, 17, 15.5, 1.2)
	case "ellipse":
		ic.circle(10, 10, 6.6)
	case "line":
		ic.line(3.8, 16.2, 16.2, 3.8)
	case "arrow":
		ic.line(4, 16, 16, 4)
		ic.line(9.5, 4, 16, 4)
		ic.line(16, 4, 16, 10.5)
	case "eyedropper":
		ic.line(13.2, 3.2, 16.8, 6.8)
		ic.line(11.2, 5.2, 14.8, 8.8)
		ic.line(12.2, 6.2, 5.2, 13.2)
		ic.line(13.8, 7.8, 6.8, 14.8)
		ic.line(5.2, 13.2, 3.2, 16.8)
		ic.line(6.8, 14.8, 3.2, 16.8)
	case "pen":
		ic.line(4.5, 12.5, 13, 4)
		ic.line(13, 4, 16, 7)
		ic.line(16, 7, 7.5, 15.5)
		ic.line(7.5, 15.5, 3.5, 16.5)
		ic.line(3.5, 16.5, 4.5, 12.5)
		ic.line(11, 6, 14, 9)
	case "highlighter":
		ic.line(6.8, 11.8, 13.6, 5)
		ic.line(13.6, 5, 16.4, 7.8)
		ic.line(16.4, 7.8, 9.6, 14.6)
		ic.line(9.6, 14.6, 5.8, 14.6)
		ic.line(5.8, 14.6, 6.8, 11.8)
		ic.line(3, 17, 17, 17)
	case "mosaic":
		ic.rect(2.5, 2.5, 17.5, 17.5, 1.2)
		ic.fillRect(5.2, 5.2, 8.2, 8.2, 0.3)
		ic.fillRect(11.8, 5.2, 14.8, 8.2, 0.3)
		ic.fillRect(8.5, 8.5, 11.5, 11.5, 0.3)
		ic.fillRect(5.2, 11.8, 8.2, 14.8, 0.3)
		ic.fillRect(11.8, 11.8, 14.8, 14.8, 0.3)
	case "blur":
		// Smooth teardrop outline + center focus dot.
		ic.arc(10, 12.1, 4.6, 0, 180)
		ic.bezier2(5.4, 12.1, 5.4, 8.6, 10, 3.1)
		ic.bezier2(14.6, 12.1, 14.6, 8.6, 10, 3.1)
		ic.fillCircle(10, 12.1, 1.25)
	case "text":
		ic.line(4, 4, 16, 4)
		ic.line(10, 4, 10, 16.5)
		ic.line(6.5, 16.5, 13.5, 16.5)
	case "undo":
		ic.lineFree(7.2, 3.4, 3.6, 7)
		ic.lineFree(3.6, 7, 7.2, 10.6)
		ic.lineFree(3.6, 7, 12.2, 7)
		ic.arc(12.2, 11.5, 4.5, -90, 90)
		ic.lineFree(12.2, 16, 7.5, 16)
	case "redo":
		ic.lineFree(12.8, 3.4, 16.4, 7)
		ic.lineFree(16.4, 7, 12.8, 10.6)
		ic.lineFree(16.4, 7, 7.8, 7)
		ic.arc(7.8, 11.5, 4.5, 90, 270)
		ic.lineFree(7.8, 16, 12.5, 16)
	case "ocr":
		ic.line(2.5, 6.5, 2.5, 2.5)
		ic.line(2.5, 2.5, 6.5, 2.5)
		ic.line(13.5, 2.5, 17.5, 2.5)
		ic.line(17.5, 2.5, 17.5, 6.5)
		ic.line(17.5, 13.5, 17.5, 17.5)
		ic.line(17.5, 17.5, 13.5, 17.5)
		ic.line(6.5, 17.5, 2.5, 17.5)
		ic.line(2.5, 17.5, 2.5, 13.5)
		ic.line(6, 7, 14, 7)
		ic.line(6, 10, 14, 10)
		ic.line(6, 13, 11.5, 13)
	case "scroll":
		ic.rect(2.8, 2.5, 11.6, 17.5, 1.0)
		ic.line(5.2, 6.5, 9.2, 6.5)
		ic.line(5.2, 10, 9.2, 10)
		ic.line(5.2, 13.5, 8.2, 13.5)
		ic.line(15.8, 4.5, 15.8, 15.5)
		ic.line(13.2, 12.8, 15.8, 15.5)
		ic.line(18.4, 12.8, 15.8, 15.5)
	case "cursor":
		ic.line(4.5, 2.5, 4.5, 15.6)
		ic.line(4.5, 15.6, 8.2, 12.2)
		ic.line(8.2, 12.2, 11.4, 17.6)
		ic.line(11.4, 17.6, 13.8, 16.3)
		ic.line(13.8, 16.3, 10.6, 11)
		ic.line(10.6, 11, 15.6, 11)
		ic.line(15.6, 11, 4.5, 2.5)
	case "start":
		ic.line(6, 3.8, 15.8, 10)
		ic.line(15.8, 10, 6, 16.2)
		ic.line(6, 16.2, 6, 3.8)
	case "copy":
		ic.rect(7, 7, 17, 17, 1.0)
		ic.line(3, 13, 3, 3.8)
		ic.line(3.8, 3, 13, 3)
	case "save":
		ic.rect(3, 3, 17, 17, 1.2)
		ic.rect(6.5, 3, 13, 8, 0.4)
		ic.rect(6, 12, 14, 17, 0.4)
	case "pin":
		ic.line(6.2, 3.2, 13.8, 3.2)
		ic.line(7.4, 3.2, 7.4, 8)
		ic.line(12.6, 3.2, 12.6, 8)
		ic.line(7.4, 8, 4.6, 12)
		ic.line(12.6, 8, 15.4, 12)
		ic.line(4.6, 12, 15.4, 12)
		ic.line(10, 12, 10, 17.5)
	case "record":
		ic.fillCircle(10, 10, 5.6)
	case "number":
		ic.circle(10, 10, 7.2)
		ic.line(8.2, 8, 10.2, 6)
		ic.line(10.2, 6, 10.2, 14)
	case "eraser":
		ic.line(3.5, 13, 11, 5.5)
		ic.line(11, 5.5, 16.5, 11)
		ic.line(16.5, 11, 11, 16.5)
		ic.line(11, 16.5, 7, 16.5)
		ic.line(7, 16.5, 3.5, 13)
		ic.line(7.2, 9.2, 12.8, 14.8)
	case "speaker", "mute":
		ic.line(3, 8, 6.8, 8)
		ic.line(6.8, 8, 10.8, 4.2)
		ic.line(10.8, 4.2, 10.8, 15.8)
		ic.line(10.8, 15.8, 6.8, 12)
		ic.line(6.8, 12, 3, 12)
		ic.line(3, 12, 3, 8)
		if name == "mute" {
			ic.line(14, 8, 18, 12)
			ic.line(18, 8, 14, 12)
		} else {
			ic.arc(11.4, 10, 3.5, -45, 45)
			ic.arc(11.4, 10, 6.3, -50, 50)
		}
	case "move":
		ic.line(10, 2.5, 10, 17.5)
		ic.line(2.5, 10, 17.5, 10)
		ic.line(10, 2.5, 7.2, 5.3)
		ic.line(10, 2.5, 12.8, 5.3)
		ic.line(10, 17.5, 7.2, 14.7)
		ic.line(10, 17.5, 12.8, 14.7)
		ic.line(2.5, 10, 5.3, 7.2)
		ic.line(2.5, 10, 5.3, 12.8)
		ic.line(17.5, 10, 14.7, 7.2)
		ic.line(17.5, 10, 14.7, 12.8)
	case "stop":
		ic.fillRect(5, 5, 15, 15, 1.5)
	case "folder":
		ic.line(2.5, 5, 8, 5)
		ic.line(8, 5, 10, 7)
		ic.line(10, 7, 17.5, 7)
		ic.line(17.5, 7, 17.5, 16)
		ic.line(17.5, 16, 2.5, 16)
		ic.line(2.5, 16, 2.5, 5)
	case "close":
		ic.line(5, 5, 15, 15)
		ic.line(5, 15, 15, 5)
	case "check":
		ic.line(4.2, 10.2, 8.2, 14.2)
		ic.line(8.2, 14.2, 15.8, 5.8)
	case "right":
		ic.line(7.5, 4.5, 13, 10)
		ic.line(13, 10, 7.5, 15.5)
	case "left":
		ic.line(12.5, 4.5, 7, 10)
		ic.line(7, 10, 12.5, 15.5)
	case "size":
		ic.rect(4, 4, 16, 16, 1.0)
		ic.line(4, 10, 16, 10)
		ic.line(10, 4, 10, 16)
	case "rotate":
		ic.arc(10, 10, 6.2, 45, 315)
		ic.lineFree(14.4, 5.6, 14.4, 2.2)
		ic.lineFree(14.4, 5.6, 11.0, 5.6)
	case "mirror":
		ic.line(10, 2.5, 10, 17.5)
		ic.line(6.5, 5.2, 2.5, 10)
		ic.line(2.5, 10, 6.5, 14.8)
		ic.line(13.5, 5.2, 17.5, 10)
		ic.line(17.5, 10, 13.5, 14.8)
	case "opacity":
		ic.rect(3, 3, 17, 17, 1.2)
		ic.line(3.5, 16.5, 16.5, 3.5)
		ic.line(3.5, 11, 11, 3.5)
	case "file":
		ic.rect(5, 2.5, 15, 17.5, 1.0)
		ic.line(7.8, 7, 12.2, 7)
		ic.line(7.8, 11, 12.2, 11)
	case "reset":
		ic.arc(10, 10, 6.2, 225, 495)
		ic.lineFree(5.6, 5.6, 5.6, 2.2)
		ic.lineFree(5.6, 5.6, 9.0, 5.6)
	case "hide":
		ic.rect(3, 5, 17, 15, 1.2)
		ic.line(2.5, 17.5, 17.5, 2.5)
	case "info":
		ic.circle(10, 10, 7.0)
		ic.line(10, 9.2, 10, 14)
		ic.fillCircle(10, 6.4, 0.95)
	case "shadow":
		ic.rect(3, 3, 13, 13, 1.0)
		ic.line(7, 17, 17, 17)
		ic.line(17, 17, 17, 7)
	case "taskbar":
		ic.rect(3, 3, 17, 17, 1.2)
		ic.line(3, 13, 17, 13)
	}
	ic.composite(s, clip, color)
}
