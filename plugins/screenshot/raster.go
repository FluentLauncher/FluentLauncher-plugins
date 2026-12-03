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
	clip = clip.Intersect(s.bounds)
	if clip.Empty() {
		return
	}
	r, g, b := unpackRGB(color)
	radius := max(0.5, width*0.5)
	dx, dy := bx-ax, by-ay
	segLen := math.Hypot(dx, dy)
	if segLen < 1.5 {
		fillAACircle(s, clip, ax, ay, radius, color)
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
	r2 := radius * radius
	outerR2 := (radius + 0.75) * (radius + 0.75)
	innerR := radius - 0.75
	innerR2 := innerR * innerR
	hasInner := innerR > 0
	capMargin := 0.75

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
			vx, vy := px-ax, py-ay
			proj := vx*ux + vy*uy
			// Interior of the straight segment: exact analytical 256-level box coverage!
			if proj >= capMargin && proj <= segLen-capMargin {
				sd := vx*nx + vy*ny
				area := halfPlaneBoxArea(sd-radius, nx, ny) - halfPlaneBoxArea(sd+radius, nx, ny)
				if area > 0 {
					cov := uint8(min(255, max(0, int(math.Round(area*255.0)))))
					s.blendPixel(x, y, r, g, b, cov)
				}
				continue
			}
			// Round endcaps: exact 16-sample rotated-grid coverage.
			d2 := distPointToSegmentSq(px, py, ax, ay, bx, by)
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				s.blendPixel(x, y, r, g, b, 255)
				continue
			}
			hits := 0
			for k := 0; k < 64; k++ {
				sp := subpixelGrid[k]
				if distPointToSegmentSq(px+sp.x, py+sp.y, ax, ay, bx, by) <= r2 {
					hits++
				}
			}
			if hits > 0 {
				s.blendPixel(x, y, r, g, b, uint8((hits*255+32)/64))
			}
		}
	}
}

func fillAACircle(s *pixelSurface, clip image.Rectangle, cx, cy, radius float64, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || radius <= 0 {
		return
	}
	pad := radius + 1.5
	x0 := max(clip.Min.X, int(math.Floor(cx-pad)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+pad)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+pad)))
	r, g, b := unpackRGB(color)
	r2 := radius * radius
	innerR := radius - 0.72
	outerR := radius + 0.72
	innerR2 := innerR * innerR
	outerR2 := outerR * outerR
	hasInner := innerR > 0
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d2 := dx*dx + dy*dy
			if d2 >= outerR2 {
				continue
			}
			if hasInner && d2 <= innerR2 {
				s.blendPixel(x, y, r, g, b, 255)
				continue
			}
			hits := 0
			for k := 0; k < 64; k++ {
				sp := subpixelGrid[k]
				sx, sy := dx+sp.x, dy+sp.y
				if sx*sx+sy*sy <= r2 {
					hits++
				}
			}
			if hits > 0 {
				s.blendPixel(x, y, r, g, b, uint8((hits*255+32)/64))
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
	pad := rOut + 1.5
	x0 := max(clip.Min.X, int(math.Floor(cx-pad)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+pad)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+pad)))
	r, g, b := unpackRGB(color)
	rOut2, rIn2 := rOut*rOut, rIn*rIn
	bandOuter := rOut + 0.72
	bandInner := max(0.0, rIn-0.72)
	solidOuter := rOut - 0.72
	solidInner := rIn + 0.72
	hasSolid := solidOuter > solidInner
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			dist := math.Hypot(dx, dy)
			if dist >= bandOuter || (rIn > 0 && dist <= bandInner) {
				continue
			}
			if hasSolid && dist <= solidOuter && dist >= solidInner {
				s.blendPixel(x, y, r, g, b, 255)
				continue
			}
			hits := 0
			for k := 0; k < 64; k++ {
				sp := subpixelGrid[k]
				sx, sy := dx+sp.x, dy+sp.y
				d2 := sx*sx + sy*sy
				if d2 <= rOut2 && (rIn == 0 || d2 >= rIn2) {
					hits++
				}
			}
			if hits > 0 {
				s.blendPixel(x, y, r, g, b, uint8((hits*255+32)/64))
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
			for k := 0; k < 64; k++ {
				sp := subpixelGrid[k]
				sx, sy := dx+sp.x, dy+sp.y
				sx2, sy2 := sx*sx, sy*sy
				if sx2*invRxOut2+sy2*invRyOut2 <= 1.0 && (solidCenter || sx2*invRxIn2+sy2*invRyIn2 >= 1.0) {
					hits++
				}
			}
			if hits > 0 {
				s.blendPixel(x, y, red, green, blue, uint8((hits*255+32)/64))
			}
		}
	}
}

// smoothPenPoints filters mouse staircase micro-jitter, applies corner-preserving
// Laplacian smoothing, and subdivides via quadratic midpoint Bezier curves while
// keeping start and end anchored at the user's exact endpoints.
func smoothPenPoints(pts []image.Point) []fpoint {
	n := len(pts)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return []fpoint{{float64(pts[0].X) + 0.5, float64(pts[0].Y) + 0.5}}
	}
	filtered := make([]fpoint, 0, n)
	filtered = append(filtered, fpoint{float64(pts[0].X) + 0.5, float64(pts[0].Y) + 0.5})
	for i := 1; i < n-1; i++ {
		p := fpoint{float64(pts[i].X) + 0.5, float64(pts[i].Y) + 0.5}
		prev := filtered[len(filtered)-1]
		if math.Hypot(p.x-prev.x, p.y-prev.y) >= 3.2 {
			filtered = append(filtered, p)
		}
	}
	last := fpoint{float64(pts[n-1].X) + 0.5, float64(pts[n-1].Y) + 0.5}
	if len(filtered) == 1 || math.Hypot(last.x-filtered[len(filtered)-1].x, last.y-filtered[len(filtered)-1].y) >= 0.5 {
		filtered = append(filtered, last)
	} else {
		filtered[len(filtered)-1] = last
	}
	if len(filtered) <= 2 {
		return filtered
	}
	// Two light corner-preserving smoothing passes remove integer-pixel mouse wobble
	// while preserving intentional sharp turns (e.g. checkmarks or 'Z').
	smoothed := append([]fpoint(nil), filtered...)
	scratch := make([]fpoint, len(filtered))
	for pass := 0; pass < 2; pass++ {
		copy(scratch, smoothed)
		for i := 1; i < len(smoothed)-1; i++ {
			a, b, c := smoothed[i-1], smoothed[i], smoothed[i+1]
			v1x, v1y := b.x-a.x, b.y-a.y
			v2x, v2y := c.x-b.x, c.y-b.y
			l1, l2 := math.Hypot(v1x, v1y), math.Hypot(v2x, v2y)
			if l1 > 1e-6 && l2 > 1e-6 {
				cosTurn := (v1x*v2x + v1y*v2y) / (l1 * l2)
				if cosTurn < 0.35 {
					continue // sharp intentional corner (> ~70 deg)
				}
			}
			scratch[i] = fpoint{
				x: 0.25*a.x + 0.5*b.x + 0.25*c.x,
				y: 0.25*a.y + 0.5*b.y + 0.25*c.y,
			}
		}
		copy(smoothed, scratch)
	}

	out := make([]fpoint, 0, len(smoothed)*5)
	out = append(out, smoothed[0])
	prevMid := fpoint{(smoothed[0].x + smoothed[1].x) * 0.5, (smoothed[0].y + smoothed[1].y) * 0.5}
	out = append(out, prevMid)
	for i := 1; i < len(smoothed)-1; i++ {
		ctrl := smoothed[i]
		nextMid := fpoint{(ctrl.x + smoothed[i+1].x) * 0.5, (ctrl.y + smoothed[i+1].y) * 0.5}
		chord := math.Hypot(nextMid.x-prevMid.x, nextMid.y-prevMid.y)
		ctrlLen := math.Hypot(ctrl.x-prevMid.x, ctrl.y-prevMid.y) + math.Hypot(nextMid.x-ctrl.x, nextMid.y-ctrl.y)
		steps := max(3, min(20, int(math.Ceil(max(chord, ctrlLen)/1.8))))
		for step := 1; step <= steps; step++ {
			t := float64(step) / float64(steps)
			u := 1.0 - t
			px := u*u*prevMid.x + 2*u*t*ctrl.x + t*t*nextMid.x
			py := u*u*prevMid.y + 2*u*t*ctrl.y + t*t*nextMid.y
			out = append(out, fpoint{px, py})
		}
		prevMid = nextMid
	}
	out = append(out, smoothed[len(smoothed)-1])
	return out
}

func drawAAPen(s *pixelSurface, clip image.Rectangle, raw []image.Point, offset image.Point, width int, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || len(raw) == 0 {
		return
	}
	shifted := make([]image.Point, len(raw))
	for i, p := range raw {
		shifted[i] = p.Sub(offset)
	}
	pts := smoothPenPoints(shifted)
	radius := max(0.75, float64(max(1, width))*0.5)
	if len(pts) == 1 {
		fillAACircle(s, clip, pts[0].x, pts[0].y, radius, color)
		return
	}
	minX, maxX := pts[0].x, pts[0].x
	minY, maxY := pts[0].y, pts[0].y
	for _, p := range pts[1:] {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
	}
	pad := int(math.Ceil(radius + 2))
	box := image.Rect(int(math.Floor(minX))-pad, int(math.Floor(minY))-pad, int(math.Ceil(maxX))+pad, int(math.Ceil(maxY))+pad).Intersect(clip)
	if box.Empty() {
		return
	}
	// Exact 64-bit subpixel union mask up to 1M pixels (~8MB).
	if int64(box.Dx())*int64(box.Dy()) <= 1_000_000 {
		mask := newSubpixelMask(box)
		for i := 1; i < len(pts); i++ {
			rasterSegmentBits(box, pts[i-1].x, pts[i-1].y, pts[i].x, pts[i].y, radius, mask.orBits)
		}
		mask.composite(s, color)
		return
	}
	red, green, blue := unpackRGB(color)
	for i := 1; i < len(pts); i++ {
		rasterSegmentBits(box, pts[i-1].x, pts[i-1].y, pts[i].x, pts[i].y, radius, func(x, y int, mask uint64) {
			s.blendPixel(x, y, red, green, blue, coverageFromBits(mask))
		})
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
// filled barbed arrowhead) composited through an exact 16-sample subpixel mask.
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
	rasterHead := func(emit func(x, y int, mask uint64)) {
		hx0 := max(box.Min.X, int(math.Floor(min(tip.x, min(left.x, right.x))-2)))
		hx1 := min(box.Max.X-1, int(math.Ceil(max(tip.x, max(left.x, right.x))+2)))
		hy0 := max(box.Min.Y, int(math.Floor(min(tip.y, min(left.y, right.y))-2)))
		hy1 := min(box.Max.Y-1, int(math.Ceil(max(tip.y, max(left.y, right.y))+2)))
		for y := hy0; y <= hy1; y++ {
			py := float64(y) + 0.5
			for x := hx0; x <= hx1; x++ {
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
	if int64(box.Dx())*int64(box.Dy()) <= 1_000_000 {
		mask := newSubpixelMask(box)
		if dist > notchLen*0.5 {
			rasterSegmentBits(box, ax, ay, shaftEnd.x, shaftEnd.y, radius, mask.orBits)
		}
		rasterHead(mask.orBits)
		mask.composite(s, color)
		return
	}
	red, green, blue := unpackRGB(color)
	emit := func(x, y int, mask uint64) { s.blendPixel(x, y, red, green, blue, coverageFromBits(mask)) }
	if dist > notchLen*0.5 {
		rasterSegmentBits(box, ax, ay, shaftEnd.x, shaftEnd.y, radius, emit)
	}
	rasterHead(emit)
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
