package main

import (
	"fmt"
	"image"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// Exact sRGB <-> linear-light lookup tables eliminate luminance beading ("roping")
// along anti-aliased diagonal edges on both light and dark backgrounds.
var (
	srgbToLin [256]uint16
	linToSrgb [4096]uint8
)

// Stratified 4x4 rotated-grid (N-rooks) subpixel offsets for fast ellipse boundary AA.
var subpixelGrid16 [16]fpoint

// Stratified 8x8 rotated-grid (N-rooks) subpixel offsets inside [-0.5, +0.5]^2.
// All 64 x and 64 y coordinates fall in unique bins, giving 64-level exact
// area coverage on boundary pixels while interior/exterior pixels fast-path in 1 check.
var subpixelGrid [64]fpoint

func init() {
	for i := 0; i < 256; i++ {
		c := float64(i) / 255.0
		var l float64
		if c <= 0.04045 {
			l = c / 12.92
		} else {
			l = math.Pow((c+0.055)/1.055, 2.4)
		}
		srgbToLin[i] = uint16(math.Round(l * 4095.0))
	}
	for i := 0; i < 4096; i++ {
		l := float64(i) / 4095.0
		var c float64
		if l <= 0.0031308 {
			c = l * 12.92
		} else {
			c = 1.055*math.Pow(l, 1.0/2.4) - 0.055
		}
		linToSrgb[i] = uint8(min(255, max(0, int(math.Round(c*255.0)))))
	}
	k16 := 0
	for row := 0; row < 4; row++ {
		for col := 0; col < 4; col++ {
			ox := (float64(col)+(float64(row)+0.5)/4.0)/4.0 - 0.5
			oy := (float64(row)+(float64(3-col)+0.5)/4.0)/4.0 - 0.5
			subpixelGrid16[k16] = fpoint{ox, oy}
			k16++
		}
	}
	k := 0
	for row := 0; row < 8; row++ {
		for col := 0; col < 8; col++ {
			ox := (float64(col)+(float64(row)+0.5)/8.0)/8.0 - 0.5
			oy := (float64(row)+(float64(7-col)+0.5)/8.0)/8.0 - 0.5
			subpixelGrid[k] = fpoint{ox, oy}
			k++
		}
	}
}

// pixelSurface wraps either an *image.RGBA (bgra=false) or a 32-bit top-down
// Win32 DIB section (bgra=true) so live preview, layered recording overlay,
// and final image export share one exact anti-aliased rasterizer.
type pixelSurface struct {
	pix    []byte
	stride int
	bounds image.Rectangle
	bgra   bool
	premul bool
}

func rgbaSurface(img *image.RGBA) *pixelSurface {
	return &pixelSurface{
		pix:    img.Pix,
		stride: img.Stride,
		bounds: img.Rect,
	}
}

func blendLinearChannel(fg, bg uint8, a, inv uint32) uint8 {
	l := (uint32(srgbToLin[fg])*a + uint32(srgbToLin[bg])*inv + 127) / 255
	if l > 4095 {
		l = 4095
	}
	return linToSrgb[l]
}

func (s *pixelSurface) blendPixel(x, y int, r, g, b, cov uint8) {
	if cov == 0 || !image.Pt(x, y).In(s.bounds) {
		return
	}
	o := (y-s.bounds.Min.Y)*s.stride + (x-s.bounds.Min.X)*4
	if s.premul {
		// Porter-Duff SrcOver onto a premultiplied BGRA layered buffer.
		inv := uint32(255 - cov)
		sr := (uint32(r)*uint32(cov) + 127) / 255
		sg := (uint32(g)*uint32(cov) + 127) / 255
		sb := (uint32(b)*uint32(cov) + 127) / 255
		da := uint32(s.pix[o+3])
		oa := uint32(cov) + (da*inv+127)/255
		if s.bgra {
			s.pix[o] = uint8(min(255, sb+(uint32(s.pix[o])*inv+127)/255))
			s.pix[o+1] = uint8(min(255, sg+(uint32(s.pix[o+1])*inv+127)/255))
			s.pix[o+2] = uint8(min(255, sr+(uint32(s.pix[o+2])*inv+127)/255))
		} else {
			s.pix[o] = uint8(min(255, sr+(uint32(s.pix[o])*inv+127)/255))
			s.pix[o+1] = uint8(min(255, sg+(uint32(s.pix[o+1])*inv+127)/255))
			s.pix[o+2] = uint8(min(255, sb+(uint32(s.pix[o+2])*inv+127)/255))
		}
		s.pix[o+3] = uint8(min(255, oa))
		return
	}
	if cov == 255 {
		if s.bgra {
			s.pix[o], s.pix[o+1], s.pix[o+2], s.pix[o+3] = b, g, r, 255
		} else {
			s.pix[o], s.pix[o+1], s.pix[o+2], s.pix[o+3] = r, g, b, 255
		}
		return
	}
	a := uint32(cov)
	inv := 255 - a
	if s.bgra {
		s.pix[o] = blendLinearChannel(b, s.pix[o], a, inv)
		s.pix[o+1] = blendLinearChannel(g, s.pix[o+1], a, inv)
		s.pix[o+2] = blendLinearChannel(r, s.pix[o+2], a, inv)
		s.pix[o+3] = 255
	} else {
		s.pix[o] = blendLinearChannel(r, s.pix[o], a, inv)
		s.pix[o+1] = blendLinearChannel(g, s.pix[o+1], a, inv)
		s.pix[o+2] = blendLinearChannel(b, s.pix[o+2], a, inv)
		s.pix[o+3] = 255
	}
}

func (s *pixelSurface) blendAlpha(x, y int, c uint32, alpha uint8) {
	s.blendPixel(x, y, uint8(c>>16), uint8(c>>8), uint8(c), alpha)
}

func unpackRGB(c uint32) (uint8, uint8, uint8) {
	return uint8((c >> 16) & 255), uint8((c >> 8) & 255), uint8(c & 255)
}

const allSubpixels uint64 = ^uint64(0)

func coverageFromBits(mask uint64) uint8 {
	if mask == 0 {
		return 0
	}
	if mask == allSubpixels {
		return 255
	}
	return uint8((bits.OnesCount64(mask)*255 + 32) / 64)
}

func coverageFromDist(d float64) uint8 {
	if d <= -0.5 {
		return 255
	}
	if d >= 0.5 {
		return 0
	}
	return uint8((0.5-d)*255 + 0.5)
}

type fpoint struct {
	x, y float64
}

func distPointToSegmentSq(px, py, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	wx, wy := px-ax, py-ay
	l2 := vx*vx + vy*vy
	if l2 <= 1e-9 {
		return wx*wx + wy*wy
	}
	t := (wx*vx + wy*vy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	dx := px - (ax + t*vx)
	dy := py - (ay + t*vy)
	return dx*dx + dy*dy
}

func distPointToSegment(px, py, ax, ay, bx, by float64) float64 {
	return math.Sqrt(distPointToSegmentSq(px, py, ax, ay, bx, by))
}

// subpixelMask stores a 64-bit rotated-grid coverage bitmask per pixel so
// overlapping curve segments and arrow shaft+head compose via exact CSG union
// (bitwise OR) with razor-sharp subpixel edges and zero double-blending.
type subpixelMask struct {
	bounds image.Rectangle
	data   []uint64
}

func newSubpixelMask(bounds image.Rectangle) *subpixelMask {
	if bounds.Empty() {
		return nil
	}
	return &subpixelMask{
		bounds: bounds,
		data:   make([]uint64, bounds.Dx()*bounds.Dy()),
	}
}

func (m *subpixelMask) orBits(x, y int, mask uint64) {
	if mask == 0 || !image.Pt(x, y).In(m.bounds) {
		return
	}
	m.data[(y-m.bounds.Min.Y)*m.bounds.Dx()+(x-m.bounds.Min.X)] |= mask
}

func (m *subpixelMask) composite(s *pixelSurface, color uint32) {
	if m == nil {
		return
	}
	r, g, b := unpackRGB(color)
	w := m.bounds.Dx()
	for y := m.bounds.Min.Y; y < m.bounds.Max.Y; y++ {
		row := m.data[(y-m.bounds.Min.Y)*w:]
		for x := 0; x < w; x++ {
			if mask := row[x]; mask != 0 {
				s.blendPixel(m.bounds.Min.X+x, y, r, g, b, coverageFromBits(mask))
			}
		}
	}
}

// rasterSegmentBits evaluates exact 64-sample rotated-grid coverage for a
// round-capped capsule segment, using fast 1-sample rejection outside the 1px edge band.
func rasterSegmentBits(clip image.Rectangle, ax, ay, bx, by, radius float64, emit func(x, y int, mask uint64)) {
	pad := radius + 1.5
	y0 := max(clip.Min.Y, int(math.Floor(min(ay, by)-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(max(ay, by)+pad)))
	if y0 > y1 {
		return
	}
	xMinBox := max(clip.Min.X, int(math.Floor(min(ax, bx)-pad)))
	xMaxBox := min(clip.Max.X-1, int(math.Ceil(max(ax, bx)+pad)))
	if xMinBox > xMaxBox {
		return
	}
	dy := by - ay
	dx := bx - ax
	absDy := math.Abs(dy)
	useSlope := absDy > 1.0 && math.Abs(dx) > 4.0
	var xMargin float64
	if useSlope {
		segLen := math.Hypot(dx, dy)
		xMargin = pad*(segLen/absDy) + 2.0
	}
	r2 := radius * radius
	innerR := radius - 0.72
	outerR := radius + 0.72
	innerR2 := innerR * innerR
	outerR2 := outerR * outerR
	hasInner := innerR > 0

	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		rx0, rx1 := xMinBox, xMaxBox
		if useSlope {
			t := (py - ay) / dy
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			cx := ax + t*dx
			rx0 = max(xMinBox, int(math.Floor(cx-xMargin)))
			rx1 = min(xMaxBox, int(math.Ceil(cx+xMargin)))
		}
		for x := rx0; x <= rx1; x++ {
			px := float64(x) + 0.5
			d2 := distPointToSegmentSq(px, py, ax, ay, bx, by)
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				emit(x, y, allSubpixels)
				continue
			}
			var mask uint64
			for k := 0; k < 64; k++ {
				sp := subpixelGrid[k]
				if distPointToSegmentSq(px+sp.x, py+sp.y, ax, ay, bx, by) <= r2 {
					mask |= 1 << k
				}
			}
			if mask != 0 {
				emit(x, y, mask)
			}
		}
	}
}

// alignAxisCoord snaps even-width axis-aligned strokes onto integer boundaries
// so horizontal/vertical lines never pick up half-pixel fringes.
func alignAxisSegment(a, b image.Point, width int) (ax, ay, bx, by float64) {
	ax, ay = float64(a.X)+0.5, float64(a.Y)+0.5
	bx, by = float64(b.X)+0.5, float64(b.Y)+0.5
	if width%2 == 0 {
		if a.Y == b.Y {
			ay, by = float64(a.Y), float64(b.Y)
		}
		if a.X == b.X {
			ax, bx = float64(a.X), float64(b.X)
		}
	}
	return ax, ay, bx, by
}

// halfPlaneBoxArea returns the exact covered area [0,1] of the unit pixel square
// [-0.5, +0.5]^2 on the negative side of a line with unit normal (nx, ny) at
// signed distance d from the pixel center (equivalent to infinite supersampling).
func halfPlaneBoxArea(d, nx, ny float64) float64 {
	ax, ay := math.Abs(nx), math.Abs(ny)
	if ax < ay {
		ax, ay = ay, ax
	}
	h := 0.5 * (ax + ay)
	if d <= -h {
		return 1.0
	}
	if d >= h {
		return 0.0
	}
	k := 0.5 * (ax - ay)
	if d >= -k && d <= k {
		return 0.5 - d/ax
	}
	if d > k {
		t := h - d
		return (t * t) / (2.0 * ax * ay)
	}
	t := h + d
	return 1.0 - (t*t)/(2.0*ax*ay)
}

func drawAASegment(s *pixelSurface, clip image.Rectangle, ax, ay, bx, by, width float64, color uint32) {
	drawAASegmentExcluding(s, clip, image.Rectangle{}, ax, ay, bx, by, width, color)
}

func drawAASegmentExcluding(s *pixelSurface, clip, exclude image.Rectangle, ax, ay, bx, by, width float64, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() {
		return
	}
	r, g, b := unpackRGB(color)
	radius := max(0.5, width*0.5)
	dx, dy := bx-ax, by-ay
	segLen := math.Hypot(dx, dy)
	if segLen < 1.5 {
		if exclude.Empty() {
			fillAACircle(s, clip, ax, ay, radius, color)
			return
		}
		pad := radius + 1.0
		x0 := max(clip.Min.X, int(math.Floor(ax-pad)))
		x1 := min(clip.Max.X-1, int(math.Ceil(ax+pad)))
		y0 := max(clip.Min.Y, int(math.Floor(ay-pad)))
		y1 := min(clip.Max.Y-1, int(math.Ceil(ay+pad)))
		outerR := radius + 0.5
		outerR2 := outerR * outerR
		innerR := radius - 0.5
		innerR2 := innerR * innerR
		hasInner := innerR > 0
		for y := y0; y <= y1; y++ {
			py := float64(y) + 0.5 - ay
			for x := x0; x <= x1; x++ {
				if x >= exclude.Min.X && x < exclude.Max.X && y >= exclude.Min.Y && y < exclude.Max.Y {
					continue
				}
				px := float64(x) + 0.5 - ax
				d2 := px*px + py*py
				if d2 >= outerR2 {
					continue
				}
				if hasInner && d2 <= innerR2 {
					s.blendPixel(x, y, r, g, b, 255)
					continue
				}
				if cov := coverageFromDist(math.Sqrt(d2) - radius); cov != 0 {
					s.blendPixel(x, y, r, g, b, cov)
				}
			}
		}
		return
	}
	ux, uy := dx/segLen, dy/segLen
	nx, ny := -uy, ux
	pad := radius + 1.5
	y0 := max(clip.Min.Y, int(math.Floor(min(ay, by)-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(max(ay, by)+pad)))
	if y0 > y1 {
		return
	}
	xMinBox := max(clip.Min.X, int(math.Floor(min(ax, bx)-pad)))
	xMaxBox := min(clip.Max.X-1, int(math.Ceil(max(ax, bx)+pad)))
	if xMinBox > xMaxBox {
		return
	}
	absDy := math.Abs(dy)
	useSlope := absDy > 1.0 && math.Abs(dx) > 4.0
	var xMargin float64
	if useSlope {
		xMargin = pad*(segLen/absDy) + 2.0
	}
	outerR := radius + 0.5
	outerR2 := outerR * outerR
	innerR := radius - 0.5
	innerR2 := innerR * innerR
	hasInner := innerR > 0
	capMargin := 0.75
	hasExclude := !exclude.Empty()

	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		rx0, rx1 := xMinBox, xMaxBox
		if useSlope {
			t := (py - ay) / dy
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			cx := ax + t*dx
			rx0 = max(xMinBox, int(math.Floor(cx-xMargin)))
			rx1 = min(xMaxBox, int(math.Ceil(cx+xMargin)))
		}
		exRow := hasExclude && y >= exclude.Min.Y && y < exclude.Max.Y
		for x := rx0; x <= rx1; x++ {
			if exRow && x >= exclude.Min.X && x < exclude.Max.X {
				continue
			}
			px := float64(x) + 0.5
			vx, vy := px-ax, py-ay
			proj := vx*ux + vy*uy
			// Interior of the straight segment: exact analytical 256-level box coverage.
			if proj >= capMargin && proj <= segLen-capMargin {
				sd := vx*nx + vy*ny
				area := halfPlaneBoxArea(sd-radius, nx, ny) - halfPlaneBoxArea(sd+radius, nx, ny)
				if area > 0 {
					cov := uint8(min(255, max(0, int(math.Round(area*255.0)))))
					s.blendPixel(x, y, r, g, b, cov)
				}
				continue
			}
			// Round endcaps: exact analytical capsule SDF coverage.
			d2 := distPointToSegmentSq(px, py, ax, ay, bx, by)
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				s.blendPixel(x, y, r, g, b, 255)
				continue
			}
			if cov := coverageFromDist(math.Sqrt(d2) - radius); cov != 0 {
				s.blendPixel(x, y, r, g, b, cov)
			}
		}
	}
}

func fillAACircle(s *pixelSurface, clip image.Rectangle, cx, cy, radius float64, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || radius <= 0 {
		return
	}
	pad := radius + 1.0
	x0 := max(clip.Min.X, int(math.Floor(cx-pad)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+pad)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+pad)))
	r, g, b := unpackRGB(color)
	innerR := radius - 0.5
	outerR := radius + 0.5
	innerR2 := innerR * innerR
	outerR2 := outerR * outerR
	hasInner := innerR > 0
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		dy2 := dy * dy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d2 := dx*dx + dy2
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				s.blendPixel(x, y, r, g, b, 255)
				continue
			}
			if cov := coverageFromDist(math.Sqrt(d2) - radius); cov != 0 {
				s.blendPixel(x, y, r, g, b, cov)
			}
		}
	}
}

func strokeAACircle(s *pixelSurface, clip image.Rectangle, cx, cy, radius, width float64, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || radius <= 0 {
		return
	}
	half := max(0.5, width*0.5)
	rOut := radius + half
	rIn := max(0.0, radius-half)
	pad := rOut + 1.0
	x0 := max(clip.Min.X, int(math.Floor(cx-pad)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+pad)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+pad)))
	r, g, b := unpackRGB(color)
	bandOuter := rOut + 0.5
	bandOuter2 := bandOuter * bandOuter
	bandInner := max(0.0, rIn-0.5)
	bandInner2 := bandInner * bandInner
	solidOuter := rOut - 0.5
	solidInner := rIn + 0.5
	hasSolid := solidOuter > solidInner
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		dy2 := dy * dy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d2 := dx*dx + dy2
			if d2 >= bandOuter2 || (rIn > 0 && d2 <= bandInner2) {
				continue
			}
			dist := math.Sqrt(d2)
			if hasSolid && dist <= solidOuter && dist >= solidInner {
				s.blendPixel(x, y, r, g, b, 255)
				continue
			}
			sd := dist - rOut
			if rIn > 0 {
				sd = max(sd, rIn-dist)
			}
			if cov := coverageFromDist(sd); cov != 0 {
				s.blendPixel(x, y, r, g, b, cov)
			}
		}
	}
}

// drawAARectFrame draws a crisp pixel-aligned frame inset inside [r.Min, r.Max),
// matching the existing geometry contract (e.g. record overlay pixel assertions).
func drawAARectFrame(s *pixelSurface, clip image.Rectangle, r image.Rectangle, width int, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || r.Empty() {
		return
	}
	w := max(1, width)
	red, green, blue := unpackRGB(color)
	fillBox := func(box image.Rectangle) {
		box = box.Intersect(clip)
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				s.blendPixel(x, y, red, green, blue, 255)
			}
		}
	}
	if r.Dx() <= w*2 || r.Dy() <= w*2 {
		fillBox(r)
		return
	}
	fillBox(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w))
	fillBox(image.Rect(r.Min.X, r.Max.Y-w, r.Max.X, r.Max.Y))
	fillBox(image.Rect(r.Min.X, r.Min.Y+w, r.Min.X+w, r.Max.Y-w))
	fillBox(image.Rect(r.Max.X-w, r.Min.Y+w, r.Max.X, r.Max.Y-w))
}

func fillAARect(s *pixelSurface, clip image.Rectangle, r image.Rectangle, color uint32, alpha uint8) {
	box := r.Intersect(clip).Intersect(s.bounds)
	if box.Empty() || alpha == 0 {
		return
	}
	red, green, blue := unpackRGB(color)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			s.blendPixel(x, y, red, green, blue, alpha)
		}
	}
}

// strokeAAEllipse rasterizes an ellipse outline inset cleanly inside r using
// exact outer/inner ellipse 16-sample supersampling on boundary pixels.
func strokeAAEllipse(s *pixelSurface, clip image.Rectangle, r image.Rectangle, width int, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || r.Empty() {
		return
	}
	w := float64(max(1, width))
	cx := float64(r.Min.X+r.Max.X) * 0.5
	cy := float64(r.Min.Y+r.Max.Y) * 0.5
	rxOut := max(0.5, float64(r.Dx())*0.5)
	ryOut := max(0.5, float64(r.Dy())*0.5)
	rxIn := rxOut - w
	ryIn := ryOut - w
	solidCenter := rxIn <= 0.5 || ryIn <= 0.5

	x0 := max(clip.Min.X, int(math.Floor(cx-rxOut-1.5)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+rxOut+1.5)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-ryOut-1.5)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+ryOut+1.5)))
	red, green, blue := unpackRGB(color)

	invRxOut2 := 1.0 / (rxOut * rxOut)
	invRyOut2 := 1.0 / (ryOut * ryOut)
	var invRxIn2, invRyIn2 float64
	if !solidCenter {
		invRxIn2 = 1.0 / (rxIn * rxIn)
		invRyIn2 = 1.0 / (ryIn * ryIn)
	}
	// Quick conservative outer/inner rejection ellipses (expanded by 1.2px).
	rxFar, ryFar := rxOut+1.2, ryOut+1.2
	invRxFar2, invRyFar2 := 1.0/(rxFar*rxFar), 1.0/(ryFar*ryFar)
	hasHoleSkip := !solidCenter && rxIn > 1.5 && ryIn > 1.5
	var invRxHole2, invRyHole2 float64
	if hasHoleSkip {
		rxHole, ryHole := rxIn-1.2, ryIn-1.2
		invRxHole2, invRyHole2 = 1.0/(rxHole*rxHole), 1.0/(ryHole*ryHole)
	}
	rxSolidOut, rySolidOut := rxOut-0.8, ryOut-0.8
	hasSolidBand := rxSolidOut > 0.5 && rySolidOut > 0.5
	var invRxSolidOut2, invRySolidOut2 float64
	if hasSolidBand {
		invRxSolidOut2, invRySolidOut2 = 1.0/(rxSolidOut*rxSolidOut), 1.0/(rySolidOut*rySolidOut)
	}
	var invRxSolidIn2, invRySolidIn2 float64
	if !solidCenter {
		rxSolidIn, rySolidIn := rxIn+0.8, ryIn+0.8
		invRxSolidIn2, invRySolidIn2 = 1.0/(rxSolidIn*rxSolidIn), 1.0/(rySolidIn*rySolidIn)
	}

	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		dy2 := dy * dy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			dx2 := dx * dx
			if dx2*invRxFar2+dy2*invRyFar2 > 1.0 {
				continue
			}
			if hasHoleSkip && dx2*invRxHole2+dy2*invRyHole2 < 1.0 {
				continue
			}
			if hasSolidBand && dx2*invRxSolidOut2+dy2*invRySolidOut2 <= 1.0 &&
				(solidCenter || dx2*invRxSolidIn2+dy2*invRySolidIn2 >= 1.0) {
				s.blendPixel(x, y, red, green, blue, 255)
				continue
			}
			hits := 0
			for k := 0; k < 16; k++ {
				sp := subpixelGrid16[k]
				sx, sy := dx+sp.x, dy+sp.y
				sx2, sy2 := sx*sx, sy*sy
				if sx2*invRxOut2+sy2*invRyOut2 <= 1.0 && (solidCenter || sx2*invRxIn2+sy2*invRyIn2 >= 1.0) {
					hits++
				}
			}
			if hits > 0 {
				s.blendPixel(x, y, red, green, blue, uint8((hits*255+8)/16))
			}
		}
	}
}

// smoothPenPoints converts recorded mouse coordinates into exact pixel-center
// stroke vertices, removing only consecutive duplicate points so freehand pen
// strokes strictly follow the user's cursor trajectory without shrinking or lag.
func smoothPenPoints(pts []image.Point) []fpoint {
	return penStrokePoints(pts, image.Point{})
}

func penStrokePoints(pts []image.Point, offset image.Point) []fpoint {
	n := len(pts)
	if n == 0 {
		return nil
	}
	out := make([]fpoint, 0, n)
	var last image.Point
	for i, p := range pts {
		if i > 0 && p == last {
			continue
		}
		last = p
		out = append(out, fpoint{float64(p.X-offset.X) + 0.5, float64(p.Y-offset.Y) + 0.5})
	}
	return out
}

// rasterCapsuleCoverage rasterizes a round-capped capsule segment using exact
// analytical signed distance (256-level smooth coverage), emitting non-zero pixels.
func rasterCapsuleCoverage(clip image.Rectangle, ax, ay, bx, by, radius float64, emit func(x, y int, cov uint8)) {
	pad := radius + 1.0
	y0 := max(clip.Min.Y, int(math.Floor(min(ay, by)-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(max(ay, by)+pad)))
	if y0 > y1 {
		return
	}
	xMinBox := max(clip.Min.X, int(math.Floor(min(ax, bx)-pad)))
	xMaxBox := min(clip.Max.X-1, int(math.Ceil(max(ax, bx)+pad)))
	if xMinBox > xMaxBox {
		return
	}
	dx, dy := bx-ax, by-ay
	absDy := math.Abs(dy)
	useSlope := absDy > 1.0 && math.Abs(dx) > 4.0
	var xMargin float64
	if useSlope {
		segLen := math.Hypot(dx, dy)
		xMargin = pad*(segLen/absDy) + 2.0
	}
	outerR := radius + 0.5
	outerR2 := outerR * outerR
	innerR := radius - 0.5
	innerR2 := innerR * innerR
	hasInner := innerR > 0

	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		rx0, rx1 := xMinBox, xMaxBox
		if useSlope {
			t := (py - ay) / dy
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			cx := ax + t*dx
			rx0 = max(xMinBox, int(math.Floor(cx-xMargin)))
			rx1 = min(xMaxBox, int(math.Ceil(cx+xMargin)))
		}
		for x := rx0; x <= rx1; x++ {
			px := float64(x) + 0.5
			d2 := distPointToSegmentSq(px, py, ax, ay, bx, by)
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				emit(x, y, 255)
				continue
			}
			if cov := coverageFromDist(math.Sqrt(d2) - radius); cov != 0 {
				emit(x, y, cov)
			}
		}
	}
}

type penTile struct {
	tx, ty int
	data   [32 * 32]uint8
}

// drawAAPen renders a freehand stroke strictly along its recorded mouse points
// with round-capped analytical anti-aliasing and sparse tile coverage union so
// overlapping joins never double-blend and large diagonal strokes never allocate
// megabyte-scale full-bounding-box masks.
func drawAAPen(s *pixelSurface, clip image.Rectangle, raw []image.Point, offset image.Point, width int, color uint32) {
	drawAAPenAlpha(s, clip, raw, offset, width, color, 255)
}

func drawHighlighter(s *pixelSurface, clip image.Rectangle, raw []image.Point, offset image.Point, width int, color uint32) {
	drawAAPenAlpha(s, clip, raw, offset, max(14, width*5), color, 110)
}

func scaleCoverage(cov, opacity uint8) uint8 {
	if opacity == 255 {
		return cov
	}
	return uint8((uint32(cov)*uint32(opacity) + 127) / 255)
}

func drawAAPenAlpha(s *pixelSurface, clip image.Rectangle, raw []image.Point, offset image.Point, width int, color uint32, opacity uint8) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || len(raw) == 0 || opacity == 0 {
		return
	}
	pts := penStrokePoints(raw, offset)
	radius := max(0.75, float64(max(1, width))*0.5)
	if len(pts) == 1 {
		if opacity == 255 {
			fillAACircle(s, clip, pts[0].x, pts[0].y, radius, color)
			return
		}
		red, green, blue := unpackRGB(color)
		rasterCapsuleCoverage(clip, pts[0].x, pts[0].y, pts[0].x, pts[0].y, radius, func(x, y int, cov uint8) {
			s.blendPixel(x, y, red, green, blue, scaleCoverage(cov, opacity))
		})
		return
	}
	pad := radius + 1.5
	cMinX, cMaxX := float64(clip.Min.X)-pad, float64(clip.Max.X)+pad
	cMinY, cMaxY := float64(clip.Min.Y)-pad, float64(clip.Max.Y)+pad

	// Fast filter: keep only segments intersecting the current clip rect.
	var firstIdx int
	visible := 0
	var activeBox image.Rectangle
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		sMinX, sMaxX := min(a.x, b.x), max(a.x, b.x)
		sMinY, sMaxY := min(a.y, b.y), max(a.y, b.y)
		if sMaxX < cMinX || sMinX > cMaxX || sMaxY < cMinY || sMinY > cMaxY {
			continue
		}
		if visible == 0 {
			firstIdx = i
		}
		visible++
		sb := image.Rect(int(math.Floor(sMinX-pad)), int(math.Floor(sMinY-pad)), int(math.Ceil(sMaxX+pad))+1, int(math.Ceil(sMaxY+pad))+1).Intersect(clip)
		if activeBox.Empty() {
			activeBox = sb
		} else {
			activeBox = activeBox.Union(sb)
		}
	}
	if visible == 0 || activeBox.Empty() {
		return
	}
	red, green, blue := unpackRGB(color)
	if visible == 1 {
		a, b := pts[firstIdx-1], pts[firstIdx]
		rasterCapsuleCoverage(activeBox, a.x, a.y, b.x, b.y, radius, func(x, y int, cov uint8) {
			s.blendPixel(x, y, red, green, blue, scaleCoverage(cov, opacity))
		})
		return
	}
	// Compact flat buffer for small active boxes (e.g. incremental dirty rects);
	// sparse 32x32 tiles for large cross-screen strokes to keep allocations tiny.
	if int64(activeBox.Dx())*int64(activeBox.Dy()) <= 65536 {
		w := activeBox.Dx()
		covBuf := make([]uint8, w*activeBox.Dy())
		emit := func(x, y int, cov uint8) {
			idx := (y-activeBox.Min.Y)*w + (x - activeBox.Min.X)
			if cov > covBuf[idx] {
				covBuf[idx] = cov
			}
		}
		for i := firstIdx; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			if max(a.x, b.x) < cMinX || min(a.x, b.x) > cMaxX || max(a.y, b.y) < cMinY || min(a.y, b.y) > cMaxY {
				continue
			}
			rasterCapsuleCoverage(activeBox, a.x, a.y, b.x, b.y, radius, emit)
		}
		for y := activeBox.Min.Y; y < activeBox.Max.Y; y++ {
			row := covBuf[(y-activeBox.Min.Y)*w:]
			for x := 0; x < w; x++ {
				if cov := row[x]; cov != 0 {
					s.blendPixel(activeBox.Min.X+x, y, red, green, blue, scaleCoverage(cov, opacity))
				}
			}
		}
		return
	}

	tiles := make(map[uint64]*penTile, 64)
	order := make([]*penTile, 0, 64)
	var cachedKey uint64
	var cachedTile *penTile
	emit := func(x, y int, cov uint8) {
		tx, ty := x>>5, y>>5
		key := (uint64(uint32(tx)) << 32) | uint64(uint32(ty))
		t := cachedTile
		if t == nil || key != cachedKey {
			t = tiles[key]
			if t == nil {
				t = &penTile{tx: tx, ty: ty}
				tiles[key] = t
				order = append(order, t)
			}
			cachedKey = key
			cachedTile = t
		}
		idx := ((y & 31) << 5) | (x & 31)
		if cov > t.data[idx] {
			t.data[idx] = cov
		}
	}
	for i := firstIdx; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if max(a.x, b.x) < cMinX || min(a.x, b.x) > cMaxX || max(a.y, b.y) < cMinY || min(a.y, b.y) > cMaxY {
			continue
		}
		rasterCapsuleCoverage(activeBox, a.x, a.y, b.x, b.y, radius, emit)
	}
	for _, t := range order {
		bx, by := t.tx<<5, t.ty<<5
		y0 := max(0, activeBox.Min.Y-by)
		y1 := min(32, activeBox.Max.Y-by)
		x0 := max(0, activeBox.Min.X-bx)
		x1 := min(32, activeBox.Max.X-bx)
		for ly := y0; ly < y1; ly++ {
			row := t.data[ly<<5:]
			py := by + ly
			for lx := x0; lx < x1; lx++ {
				if cov := row[lx]; cov != 0 {
					s.blendPixel(bx+lx, py, red, green, blue, scaleCoverage(cov, opacity))
				}
			}
		}
	}
}

func pointInPolygon(px, py float64, verts []fpoint) bool {
	n := len(verts)
	inside := false
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		a, b := verts[j], verts[i]
		if (a.y > py) != (b.y > py) {
			if px < a.x+(py-a.y)*(b.x-a.x)/(b.y-a.y) {
				inside = !inside
			}
		}
	}
	return inside
}

// polygonSignedDist computes signed distance to a simple convex/star polygon
// (negative inside, positive outside) using exact edge distances + winding.
func polygonSignedDist(px, py float64, verts []fpoint) float64 {
	n := len(verts)
	minDist := math.Inf(1)
	inside := false
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		a, b := verts[j], verts[i]
		if d := distPointToSegment(px, py, a.x, a.y, b.x, b.y); d < minDist {
			minDist = d
		}
		if (a.y > py) != (b.y > py) {
			xCross := a.x + (py-a.y)*(b.x-a.x)/(b.y-a.y)
			if px < xCross {
				inside = !inside
			}
		}
	}
	if inside {
		return -minDist
	}
	return minDist
}

// drawAAArrow draws a crisp arrow (axis-aligned when horizontal/vertical + sharp
// filled barbed arrowhead). The shaft uses zero-allocation analytical box coverage
// outside the arrowhead bounding box, while the compact arrowhead + shaft junction
// composites through an exact 64-sample subpixel mask with zero seam or double-blend.
func drawAAArrow(s *pixelSurface, clip image.Rectangle, a, b image.Point, width int, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() {
		return
	}
	ax, ay, bx, by := alignAxisSegment(a, b, width)
	dx, dy := bx-ax, by-ay
	dist := math.Hypot(dx, dy)
	radius := max(0.75, float64(max(1, width))*0.5)
	if dist < 1.5 {
		fillAACircle(s, clip, ax, ay, radius, color)
		return
	}
	ux, uy := dx/dist, dy/dist
	vx, vy := -uy, ux
	headLen := max(12.0, float64(width)*4.5)
	if headLen > dist*0.75 {
		headLen = dist * 0.75
	}
	headHalfW := max(radius*2.1, headLen*0.42)
	notchLen := headLen * 0.74
	tip := fpoint{bx, by}
	left := fpoint{bx - ux*headLen + vx*headHalfW, by - uy*headLen + vy*headHalfW}
	notch := fpoint{bx - ux*notchLen, by - uy*notchLen}
	right := fpoint{bx - ux*headLen - vx*headHalfW, by - uy*headLen - vy*headHalfW}
	head := []fpoint{tip, left, notch, right}

	minX := min(ax, min(bx, min(left.x, right.x)))
	maxX := max(ax, max(bx, max(left.x, right.x)))
	minY := min(ay, min(by, min(left.y, right.y)))
	maxY := max(ay, max(by, max(left.y, right.y)))
	pad := int(math.Ceil(radius + 2))
	box := image.Rect(int(math.Floor(minX))-pad, int(math.Floor(minY))-pad, int(math.Ceil(maxX))+pad, int(math.Ceil(maxY))+pad).Intersect(clip)
	if box.Empty() {
		return
	}
	shaftEnd := fpoint{bx - ux*(notchLen*0.92), by - uy*(notchLen*0.92)}
	headBox := image.Rect(
		int(math.Floor(min(tip.x, min(left.x, right.x))-2)),
		int(math.Floor(min(tip.y, min(left.y, right.y))-2)),
		int(math.Ceil(max(tip.x, max(left.x, right.x))+2))+1,
		int(math.Ceil(max(tip.y, max(left.y, right.y))+2))+1,
	).Intersect(box)
	rasterHead := func(area image.Rectangle, emit func(x, y int, mask uint64)) {
		for y := area.Min.Y; y < area.Max.Y; y++ {
			py := float64(y) + 0.5
			for x := area.Min.X; x < area.Max.X; x++ {
				px := float64(x) + 0.5
				d := polygonSignedDist(px, py, head)
				if d >= 0.75 {
					continue
				}
				if d <= -0.75 {
					emit(x, y, allSubpixels)
					continue
				}
				var mask uint64
				for k := 0; k < 64; k++ {
					sp := subpixelGrid[k]
					if pointInPolygon(px+sp.x, py+sp.y, head) {
						mask |= 1 << k
					}
				}
				if mask != 0 {
					emit(x, y, mask)
				}
			}
		}
	}
	hasShaft := dist > notchLen*0.5
	if hasShaft {
		drawAASegmentExcluding(s, box, headBox, ax, ay, shaftEnd.x, shaftEnd.y, radius*2, color)
	}
	if !headBox.Empty() {
		mask := newSubpixelMask(headBox)
		if hasShaft {
			rasterSegmentBits(headBox, ax, ay, shaftEnd.x, shaftEnd.y, radius, mask.orBits)
		}
		rasterHead(headBox, mask.orBits)
		mask.composite(s, color)
	}
}

func drawMosaic(s *pixelSurface, clip image.Rectangle, source *image.RGBA, area image.Rectangle, offset image.Point, block int) {
	if source == nil {
		return
	}
	area = area.Intersect(source.Bounds())
	if area.Empty() {
		return
	}
	block = max(6, block)
	clip = clip.Intersect(s.bounds)
	for y := area.Min.Y; y < area.Max.Y; y += block {
		for x := area.Min.X; x < area.Max.X; x += block {
			cell := image.Rect(x, y, min(x+block, area.Max.X), min(y+block, area.Max.Y))
			var red, green, blue, n uint32
			for yy := cell.Min.Y; yy < cell.Max.Y; yy++ {
				for xx := cell.Min.X; xx < cell.Max.X; xx++ {
					c := source.RGBAAt(xx, yy)
					red += uint32(c.R)
					green += uint32(c.G)
					blue += uint32(c.B)
					n++
				}
			}
			if n == 0 {
				continue
			}
			dst := cell.Sub(offset).Intersect(clip)
			r, g, b := uint8(red/n), uint8(green/n), uint8(blue/n)
			for yy := dst.Min.Y; yy < dst.Max.Y; yy++ {
				for xx := dst.Min.X; xx < dst.Max.X; xx++ {
					s.blendPixel(xx, yy, r, g, b, 255)
				}
			}
		}
	}
}

// drawGaussianBlur applies a fast 3-pass separable box blur (closely approximating
// a true Gaussian kernel) over area from source and writes the clipped region to s.
func drawGaussianBlur(s *pixelSurface, clip image.Rectangle, source *image.RGBA, area image.Rectangle, offset image.Point, radius int) {
	if source == nil {
		return
	}
	area = area.Intersect(source.Bounds())
	if area.Empty() {
		return
	}
	clip = clip.Intersect(s.bounds)
	dstArea := area.Sub(offset).Intersect(clip)
	if dstArea.Empty() {
		return
	}
	radius = max(3, min(radius, 36))
	// Expand work region slightly to avoid dark borders when blurring near area edges.
	pad := min(radius*2, 48)
	work := area.Inset(-pad).Intersect(source.Bounds())
	w, h := work.Dx(), work.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	cur := make([]uint8, w*h*3)
	tmp := make([]uint8, w*h*3)
	for y := 0; y < h; y++ {
		srcRow := source.Pix[(work.Min.Y+y-source.Rect.Min.Y)*source.Stride:]
		dstRow := cur[y*w*3:]
		for x := 0; x < w; x++ {
			so := (work.Min.X + x - source.Rect.Min.X) * 4
			do := x * 3
			dstRow[do] = srcRow[so]
			dstRow[do+1] = srcRow[so+1]
			dstRow[do+2] = srcRow[so+2]
		}
	}

	boxBlurH := func(src, dst []uint8, r int) {
		win := 2*r + 1
		for y := 0; y < h; y++ {
			rowOff := y * w * 3
			var sr, sg, sb int
			for i := -r; i <= r; i++ {
				cx := max(0, min(w-1, i))
				o := rowOff + cx*3
				sr += int(src[o])
				sg += int(src[o+1])
				sb += int(src[o+2])
			}
			for x := 0; x < w; x++ {
				do := rowOff + x*3
				dst[do] = uint8(sr / win)
				dst[do+1] = uint8(sg / win)
				dst[do+2] = uint8(sb / win)
				addX := min(w-1, x+r+1)
				subX := max(0, x-r)
				ao := rowOff + addX*3
				so := rowOff + subX*3
				sr += int(src[ao]) - int(src[so])
				sg += int(src[ao+1]) - int(src[so+1])
				sb += int(src[ao+2]) - int(src[so+2])
			}
		}
	}
	boxBlurV := func(src, dst []uint8, r int) {
		win := 2*r + 1
		for x := 0; x < w; x++ {
			var sr, sg, sb int
			for i := -r; i <= r; i++ {
				cy := max(0, min(h-1, i))
				o := (cy*w + x) * 3
				sr += int(src[o])
				sg += int(src[o+1])
				sb += int(src[o+2])
			}
			for y := 0; y < h; y++ {
				do := (y*w + x) * 3
				dst[do] = uint8(sr / win)
				dst[do+1] = uint8(sg / win)
				dst[do+2] = uint8(sb / win)
				addY := min(h-1, y+r+1)
				subY := max(0, y-r)
				ao := (addY*w + x) * 3
				so := (subY*w + x) * 3
				sr += int(src[ao]) - int(src[so])
				sg += int(src[ao+1]) - int(src[so+1])
				sb += int(src[ao+2]) - int(src[so+2])
			}
		}
	}

	// 3 passes converge cleanly to a Gaussian profile.
	for range 3 {
		boxBlurH(cur, tmp, radius)
		boxBlurV(tmp, cur, radius)
	}

	for yy := dstArea.Min.Y; yy < dstArea.Max.Y; yy++ {
		sy := yy + offset.Y - work.Min.Y
		if sy < 0 || sy >= h {
			continue
		}
		for xx := dstArea.Min.X; xx < dstArea.Max.X; xx++ {
			sx := xx + offset.X - work.Min.X
			if sx < 0 || sx >= w {
				continue
			}
			o := (sy*w + sx) * 3
			s.blendPixel(xx, yy, cur[o], cur[o+1], cur[o+2], 255)
		}
	}
}

// drawDashedRect draws a clean subtle selection guide box for editable marks.
func drawDashedRect(s *pixelSurface, clip image.Rectangle, r image.Rectangle, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || r.Empty() {
		return
	}
	red, green, blue := unpackRGB(color)
	plot := func(x, y, idx int) {
		if (idx/4)%2 == 0 && image.Pt(x, y).In(clip) {
			s.blendPixel(x, y, red, green, blue, 210)
		}
	}
	for x := r.Min.X; x < r.Max.X; x++ {
		plot(x, r.Min.Y, x-r.Min.X)
		plot(x, r.Max.Y-1, x-r.Min.X)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		plot(r.Min.X, y, y-r.Min.Y)
		plot(r.Max.X-1, y, y-r.Min.Y)
	}
}

// HSV / RGB / Hex helpers for the built-in free color picker.
func rgbToHSV(rgb uint32) (h, s, v float64) {
	r := float64((rgb>>16)&255) / 255.0
	g := float64((rgb>>8)&255) / 255.0
	b := float64(rgb&255) / 255.0
	hi := max(r, max(g, b))
	lo := min(r, min(g, b))
	delta := hi - lo
	v = hi
	if hi > 0 {
		s = delta / hi
	}
	if delta > 1e-9 {
		switch hi {
		case r:
			h = 60.0 * math.Mod((g-b)/delta, 6.0)
		case g:
			h = 60.0 * ((b-r)/delta + 2.0)
		default:
			h = 60.0 * ((r-g)/delta + 4.0)
		}
		if h < 0 {
			h += 360.0
		}
	}
	return h, s, v
}

func hsvToRGB(h, s, v float64) uint32 {
	h = math.Mod(h, 360.0)
	if h < 0 {
		h += 360.0
	}
	s = max(0.0, min(1.0, s))
	v = max(0.0, min(1.0, v))
	c := v * s
	x := c * (1.0 - math.Abs(math.Mod(h/60.0, 2.0)-1.0))
	m := v - c
	var rf, gf, bf float64
	switch {
	case h < 60:
		rf, gf, bf = c, x, 0
	case h < 120:
		rf, gf, bf = x, c, 0
	case h < 180:
		rf, gf, bf = 0, c, x
	case h < 240:
		rf, gf, bf = 0, x, c
	case h < 300:
		rf, gf, bf = x, 0, c
	default:
		rf, gf, bf = c, 0, x
	}
	r := uint32(math.Round((rf + m) * 255))
	g := uint32(math.Round((gf + m) * 255))
	b := uint32(math.Round((bf + m) * 255))
	return (r&255)<<16 | (g&255)<<8 | (b & 255)
}

func formatHexColor(rgb uint32) string {
	return fmt.Sprintf("#%06X", rgb&0xffffff)
}

func parseHexColor(input string) (uint32, bool) {
	text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "#"))
	if len(text) == 3 {
		text = string([]byte{text[0], text[0], text[1], text[1], text[2], text[2]})
	}
	if len(text) != 6 {
		return 0, false
	}
	v, err := strconv.ParseUint(text, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v) & 0xffffff, true
}

// drawAAColorWheel draws a smooth rainbow hue ring with an optional center dot.
func drawAAColorWheel(s *pixelSurface, clip image.Rectangle, r image.Rectangle, centerColor uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || r.Empty() {
		return
	}
	cx := float64(r.Min.X+r.Max.X) * 0.5
	cy := float64(r.Min.Y+r.Max.Y) * 0.5
	outer := float64(min(r.Dx(), r.Dy())) * 0.46
	inner := outer * 0.52
	pad := int(math.Ceil(outer + 2))
	x0 := max(clip.Min.X, int(math.Floor(cx))-pad)
	x1 := min(clip.Max.X-1, int(math.Ceil(cx))+pad)
	y0 := max(clip.Min.Y, int(math.Floor(cy))-pad)
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy))+pad)
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			dist := math.Hypot(dx, dy)
			ringD := max(dist-outer, inner-dist)
			if cov := coverageFromDist(ringD); cov != 0 {
				angle := math.Atan2(dy, dx) * 180.0 / math.Pi
				if angle < 0 {
					angle += 360.0
				}
				red, green, blue := unpackRGB(hsvToRGB(angle, 0.92, 0.98))
				s.blendPixel(x, y, red, green, blue, cov)
			}
		}
	}
	fillAACircle(s, clip, cx, cy, inner*0.72, centerColor)
}

func drawSVSquare(s *pixelSurface, clip image.Rectangle, r image.Rectangle, hue float64) {
	box := r.Intersect(clip).Intersect(s.bounds)
	if box.Empty() || r.Dx() <= 1 || r.Dy() <= 1 {
		return
	}
	w := float64(r.Dx() - 1)
	h := float64(r.Dy() - 1)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		val := 1.0 - float64(y-r.Min.Y)/h
		for x := box.Min.X; x < box.Max.X; x++ {
			sat := float64(x-r.Min.X) / w
			red, green, blue := unpackRGB(hsvToRGB(hue, sat, val))
			s.blendPixel(x, y, red, green, blue, 255)
		}
	}
}

func drawHueBar(s *pixelSurface, clip image.Rectangle, r image.Rectangle) {
	box := r.Intersect(clip).Intersect(s.bounds)
	if box.Empty() || r.Dx() <= 1 {
		return
	}
	w := float64(r.Dx() - 1)
	for x := box.Min.X; x < box.Max.X; x++ {
		hue := float64(x-r.Min.X) / w * 360.0
		red, green, blue := unpackRGB(hsvToRGB(hue, 1.0, 1.0))
		for y := box.Min.Y; y < box.Max.Y; y++ {
			s.blendPixel(x, y, red, green, blue, 255)
		}
	}
}
