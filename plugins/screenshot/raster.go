package main

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
)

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
		s.pix[o] = uint8((uint32(b)*a + uint32(s.pix[o])*inv + 127) / 255)
		s.pix[o+1] = uint8((uint32(g)*a + uint32(s.pix[o+1])*inv + 127) / 255)
		s.pix[o+2] = uint8((uint32(r)*a + uint32(s.pix[o+2])*inv + 127) / 255)
		s.pix[o+3] = 255
	} else {
		s.pix[o] = uint8((uint32(r)*a + uint32(s.pix[o])*inv + 127) / 255)
		s.pix[o+1] = uint8((uint32(g)*a + uint32(s.pix[o+1])*inv + 127) / 255)
		s.pix[o+2] = uint8((uint32(b)*a + uint32(s.pix[o+2])*inv + 127) / 255)
		s.pix[o+3] = 255
	}
}

func (s *pixelSurface) blendAlpha(x, y int, c uint32, alpha uint8) {
	s.blendPixel(x, y, uint8(c>>16), uint8(c>>8), uint8(c), alpha)
}

func unpackRGB(c uint32) (uint8, uint8, uint8) {
	return uint8((c >> 16) & 255), uint8((c >> 8) & 255), uint8(c & 255)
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

func distPointToSegment(px, py, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	wx, wy := px-ax, py-ay
	l2 := vx*vx + vy*vy
	if l2 <= 1e-9 {
		return math.Hypot(wx, wy)
	}
	t := (wx*vx + wy*vy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(ax+t*vx), py-(ay+t*vy))
}

// coverageMask accumulates max per-pixel coverage for composite shapes so
// overlapping stroke joints and arrowheads never double-blend their AA fringes.
type coverageMask struct {
	bounds image.Rectangle
	data   []uint8
}

func newCoverageMask(bounds image.Rectangle) *coverageMask {
	if bounds.Empty() {
		return nil
	}
	return &coverageMask{
		bounds: bounds,
		data:   make([]uint8, bounds.Dx()*bounds.Dy()),
	}
}

func (m *coverageMask) setMax(x, y int, cov uint8) {
	if cov == 0 || !image.Pt(x, y).In(m.bounds) {
		return
	}
	i := (y-m.bounds.Min.Y)*m.bounds.Dx() + (x - m.bounds.Min.X)
	if cov > m.data[i] {
		m.data[i] = cov
	}
}

func (m *coverageMask) composite(s *pixelSurface, color uint32) {
	if m == nil {
		return
	}
	r, g, b := unpackRGB(color)
	w := m.bounds.Dx()
	for y := m.bounds.Min.Y; y < m.bounds.Max.Y; y++ {
		row := m.data[(y-m.bounds.Min.Y)*w:]
		for x := 0; x < w; x++ {
			if cov := row[x]; cov != 0 {
				s.blendPixel(m.bounds.Min.X+x, y, r, g, b, cov)
			}
		}
	}
}

// rasterSegmentInto visits only the tight scanline strip around a capsule
// segment, keeping even full-screen diagonal strokes sub-millisecond.
func rasterSegmentInto(clip image.Rectangle, ax, ay, bx, by, radius float64, emit func(x, y int, cov uint8)) {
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
	// For non-horizontal lines, tighten x bounds per scanline using the slope.
	useSlope := absDy > 1.0 && math.Abs(dx) > 4.0
	var xMargin float64
	if useSlope {
		segLen := math.Hypot(dx, dy)
		// Horizontal half-extent at a given y for a capsule of half-width pad.
		xMargin = pad*(segLen/absDy) + 2.0
	}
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
			d := distPointToSegment(float64(x)+0.5, py, ax, ay, bx, by) - radius
			if cov := coverageFromDist(d); cov != 0 {
				emit(x, y, cov)
			}
		}
	}
}

func drawAASegment(s *pixelSurface, clip image.Rectangle, ax, ay, bx, by, width float64, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() {
		return
	}
	r, g, b := unpackRGB(color)
	radius := max(0.5, width*0.5)
	rasterSegmentInto(clip, ax, ay, bx, by, radius, func(x, y int, cov uint8) {
		s.blendPixel(x, y, r, g, b, cov)
	})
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
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy) - radius
			if cov := coverageFromDist(d); cov != 0 {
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
	pad := radius + half + 1.5
	x0 := max(clip.Min.X, int(math.Floor(cx-pad)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+pad)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+pad)))
	r, g, b := unpackRGB(color)
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Abs(math.Hypot(dx, dy)-radius) - half
			if cov := coverageFromDist(d); cov != 0 {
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

// strokeAAEllipse rasterizes an anti-aliased ellipse outline inset to fit r.
func strokeAAEllipse(s *pixelSurface, clip image.Rectangle, r image.Rectangle, width int, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() || r.Empty() {
		return
	}
	half := max(0.5, float64(max(1, width))*0.5)
	cx := float64(r.Min.X+r.Max.X) * 0.5
	cy := float64(r.Min.Y+r.Max.Y) * 0.5
	rx := max(0.5, float64(r.Dx())*0.5-half)
	ry := max(0.5, float64(r.Dy())*0.5-half)
	pad := half + 1.5
	x0 := max(clip.Min.X, int(math.Floor(cx-rx-pad)))
	x1 := min(clip.Max.X-1, int(math.Ceil(cx+rx+pad)))
	y0 := max(clip.Min.Y, int(math.Floor(cy-ry-pad)))
	y1 := min(clip.Max.Y-1, int(math.Ceil(cy+ry+pad)))
	red, green, blue := unpackRGB(color)
	invRx2 := 1.0 / (rx * rx)
	invRy2 := 1.0 / (ry * ry)
	// Fast path for tiny ellipses: solid fill inside outer ellipse.
	solidCenter := rx <= half || ry <= half
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			// Gradient-normalized implicit distance to ellipse boundary.
			f := dx*dx*invRx2 + dy*dy*invRy2 - 1.0
			gx := 2.0 * dx * invRx2
			gy := 2.0 * dy * invRy2
			grad := math.Hypot(gx, gy)
			var sd float64
			if grad < 1e-6 {
				sd = -min(rx, ry)
			} else {
				sd = f / grad
			}
			var dist float64
			if solidCenter {
				dist = sd - half
			} else {
				dist = math.Abs(sd) - half
			}
			if cov := coverageFromDist(dist); cov != 0 {
				s.blendPixel(x, y, red, green, blue, cov)
			}
		}
	}
}

// smoothPenPoints turns raw mouse coordinates into a smooth quadratic midpoint
// Bezier polyline while keeping start and end anchored exactly at the user's
// first and last points.
func smoothPenPoints(pts []image.Point) []fpoint {
	n := len(pts)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return []fpoint{{float64(pts[0].X) + 0.5, float64(pts[0].Y) + 0.5}}
	}
	// First collapse consecutive duplicates and tiny 1px staircase jitter while
	// keeping the endpoints exact.
	filtered := make([]fpoint, 0, n)
	filtered = append(filtered, fpoint{float64(pts[0].X) + 0.5, float64(pts[0].Y) + 0.5})
	for i := 1; i < n-1; i++ {
		p := fpoint{float64(pts[i].X) + 0.5, float64(pts[i].Y) + 0.5}
		prev := filtered[len(filtered)-1]
		if math.Hypot(p.x-prev.x, p.y-prev.y) >= 2.2 {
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
	out := make([]fpoint, 0, len(filtered)*4)
	out = append(out, filtered[0])
	// Segment from P0 to midpoint(P0, P1).
	prevMid := fpoint{(filtered[0].x + filtered[1].x) * 0.5, (filtered[0].y + filtered[1].y) * 0.5}
	out = append(out, prevMid)
	for i := 1; i < len(filtered)-1; i++ {
		ctrl := filtered[i]
		nextMid := fpoint{(ctrl.x + filtered[i+1].x) * 0.5, (ctrl.y + filtered[i+1].y) * 0.5}
		chord := math.Hypot(nextMid.x-prevMid.x, nextMid.y-prevMid.y)
		ctrlLen := math.Hypot(ctrl.x-prevMid.x, ctrl.y-prevMid.y) + math.Hypot(nextMid.x-ctrl.x, nextMid.y-ctrl.y)
		steps := max(2, min(16, int(math.Ceil(max(chord, ctrlLen)/2.5))))
		for step := 1; step <= steps; step++ {
			t := float64(step) / float64(steps)
			u := 1.0 - t
			px := u*u*prevMid.x + 2*u*t*ctrl.x + t*t*nextMid.x
			py := u*u*prevMid.y + 2*u*t*ctrl.y + t*t*nextMid.y
			out = append(out, fpoint{px, py})
		}
		prevMid = nextMid
	}
	out = append(out, filtered[len(filtered)-1])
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
	// Use a tight coverage mask for seamless joints up to 4M pixels (~4MB).
	if int64(box.Dx())*int64(box.Dy()) <= 4_000_000 {
		mask := newCoverageMask(box)
		for i := 1; i < len(pts); i++ {
			rasterSegmentInto(box, pts[i-1].x, pts[i-1].y, pts[i].x, pts[i].y, radius, mask.setMax)
		}
		mask.composite(s, color)
		return
	}
	red, green, blue := unpackRGB(color)
	for i := 1; i < len(pts); i++ {
		rasterSegmentInto(box, pts[i-1].x, pts[i-1].y, pts[i].x, pts[i].y, radius, func(x, y int, cov uint8) {
			s.blendPixel(x, y, red, green, blue, cov)
		})
	}
}

// pointInPolySignedDist computes signed distance to a simple convex/star polygon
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

// drawAAArrow draws a sleek anti-aliased arrow (smooth shaft + filled barbed
// arrowhead) composited through a single coverage mask for seamless junctions.
func drawAAArrow(s *pixelSurface, clip image.Rectangle, a, b image.Point, width int, color uint32) {
	clip = clip.Intersect(s.bounds)
	if clip.Empty() {
		return
	}
	ax, ay := float64(a.X)+0.5, float64(a.Y)+0.5
	bx, by := float64(b.X)+0.5, float64(b.Y)+0.5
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
	rasterHead := func(emit func(x, y int, cov uint8)) {
		hx0 := max(box.Min.X, int(math.Floor(min(tip.x, min(left.x, right.x))-2)))
		hx1 := min(box.Max.X-1, int(math.Ceil(max(tip.x, max(left.x, right.x))+2)))
		hy0 := max(box.Min.Y, int(math.Floor(min(tip.y, min(left.y, right.y))-2)))
		hy1 := min(box.Max.Y-1, int(math.Ceil(max(tip.y, max(left.y, right.y))+2)))
		for y := hy0; y <= hy1; y++ {
			py := float64(y) + 0.5
			for x := hx0; x <= hx1; x++ {
				d := polygonSignedDist(float64(x)+0.5, py, head)
				if cov := coverageFromDist(d); cov != 0 {
					emit(x, y, cov)
				}
			}
		}
	}
	if int64(box.Dx())*int64(box.Dy()) <= 4_000_000 {
		mask := newCoverageMask(box)
		if dist > notchLen*0.5 {
			rasterSegmentInto(box, ax, ay, shaftEnd.x, shaftEnd.y, radius, mask.setMax)
		}
		rasterHead(mask.setMax)
		mask.composite(s, color)
		return
	}
	red, green, blue := unpackRGB(color)
	emit := func(x, y int, cov uint8) { s.blendPixel(x, y, red, green, blue, cov) }
	if dist > notchLen*0.5 {
		rasterSegmentInto(box, ax, ay, shaftEnd.x, shaftEnd.y, radius, emit)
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
