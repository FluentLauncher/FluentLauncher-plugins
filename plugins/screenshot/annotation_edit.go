package main

import (
	"image"
	"math"
)

type annotation struct {
	kind       string
	points     []image.Point
	color      uint32
	width      int
	text       string
	fontHeight int // Explicit size only for the scaled live preview.
}

type handleKind int

const (
	handleNone handleKind = iota
	handleBody
	handleStart
	handleEnd
	handleNW
	handleN
	handleNE
	handleE
	handleSE
	handleS
	handleSW
	handleW
)

type annotationHandle struct {
	kind handleKind
	pos  image.Point
}

func (m annotation) clone() annotation {
	c := m
	if len(m.points) > 0 {
		c.points = append([]image.Point(nil), m.points...)
	}
	return c
}

func cloneMarks(marks []annotation) []annotation {
	if len(marks) == 0 {
		return nil
	}
	out := make([]annotation, len(marks))
	for i, m := range marks {
		out[i] = m.clone()
	}
	return out
}

func (m annotation) pointBounds() image.Rectangle {
	if len(m.points) == 0 {
		return image.Rectangle{}
	}
	minX, maxX := m.points[0].X, m.points[0].X
	minY, maxY := m.points[0].Y, m.points[0].Y
	for _, p := range m.points[1:] {
		minX, maxX = min(minX, p.X), max(maxX, p.X)
		minY, maxY = min(minY, p.Y), max(maxY, p.Y)
	}
	return image.Rect(minX, minY, maxX, maxY)
}

func (m annotation) bounds(textRect image.Rectangle) image.Rectangle {
	if len(m.points) == 0 {
		return image.Rectangle{}
	}
	switch m.kind {
	case "text":
		if !textRect.Empty() {
			return textRect
		}
		p := m.points[0]
		h := m.fontHeight
		if h == 0 {
			h = max(18, m.width*6)
		}
		return image.Rect(p.X, p.Y, p.X+max(24, len([]rune(m.text))*h/2), p.Y+h+4)
	case "number":
		p := m.points[0]
		r := max(11, m.width*4)
		return image.Rect(p.X-r, p.Y-r, p.X+r+1, p.Y+r+1)
	case "pen", "highlighter":
		b := m.pointBounds()
		if b.Dx() < 2 {
			b.Max.X = b.Min.X + 2
		}
		if b.Dy() < 2 {
			b.Max.Y = b.Min.Y + 2
		}
		return b
	default:
		return orderedRect(m.points[0], m.points[len(m.points)-1])
	}
}

// visualBounds returns a conservative bounding box covering all pixels painted
// by the annotation (including stroke width, arrowhead wings, and AA fringe).
func (m annotation) visualBounds(textRect image.Rectangle) image.Rectangle {
	if len(m.points) == 0 {
		return image.Rectangle{}
	}
	w := max(1, m.width)
	pad := max(4, (w+1)/2+4)
	switch m.kind {
	case "text":
		return m.bounds(textRect).Inset(-4)
	case "number":
		return m.bounds(image.Rectangle{}).Inset(-4)
	case "pen":
		b := m.pointBounds()
		return image.Rect(b.Min.X-pad, b.Min.Y-pad, b.Max.X+1+pad, b.Max.Y+1+pad)
	case "highlighter":
		hw := max(14, w*5)
		hpad := max(8, (hw+1)/2+4)
		b := m.pointBounds()
		return image.Rect(b.Min.X-hpad, b.Min.Y-hpad, b.Max.X+1+hpad, b.Max.Y+1+hpad)
	case "line":
		r := orderedRect(m.points[0], m.points[len(m.points)-1])
		return image.Rect(r.Min.X-pad, r.Min.Y-pad, r.Max.X+1+pad, r.Max.Y+1+pad)
	case "arrow":
		a := m.points[0]
		b := m.points[len(m.points)-1]
		ax, ay := float64(a.X)+0.5, float64(a.Y)+0.5
		bx, by := float64(b.X)+0.5, float64(b.Y)+0.5
		dx, dy := bx-ax, by-ay
		dist := math.Hypot(dx, dy)
		radius := max(0.75, float64(w)*0.5)
		minX, maxX := min(ax, bx), max(ax, bx)
		minY, maxY := min(ay, by), max(ay, by)
		if dist >= 1.5 {
			ux, uy := dx/dist, dy/dist
			vx, vy := -uy, ux
			headLen := max(12.0, float64(w)*4.5)
			if headLen > dist*0.75 {
				headLen = dist * 0.75
			}
			headHalfW := max(radius*2.1, headLen*0.42)
			lx, ly := bx-ux*headLen+vx*headHalfW, by-uy*headLen+vy*headHalfW
			rx, ry := bx-ux*headLen-vx*headHalfW, by-uy*headLen-vy*headHalfW
			minX = min(minX, min(lx, rx))
			maxX = max(maxX, max(lx, rx))
			minY = min(minY, min(ly, ry))
			maxY = max(maxY, max(ly, ry))
		}
		p := int(math.Ceil(radius)) + 4
		return image.Rect(int(math.Floor(minX))-p, int(math.Floor(minY))-p, int(math.Ceil(maxX))+p+1, int(math.Ceil(maxY))+p+1)
	default:
		r := orderedRect(m.points[0], m.points[len(m.points)-1])
		return image.Rect(r.Min.X-pad, r.Min.Y-pad, r.Max.X+1+pad, r.Max.Y+1+pad)
	}
}

func (m annotation) handles(textRect image.Rectangle) []annotationHandle {
	if len(m.points) == 0 {
		return nil
	}
	switch m.kind {
	case "line", "arrow":
		a := m.points[0]
		b := m.points[len(m.points)-1]
		return []annotationHandle{
			{kind: handleStart, pos: a},
			{kind: handleEnd, pos: b},
		}
	case "rect", "ellipse", "mosaic", "blur":
		r := orderedRect(m.points[0], m.points[len(m.points)-1])
		mx, my := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
		return []annotationHandle{
			{kind: handleNW, pos: image.Pt(r.Min.X, r.Min.Y)},
			{kind: handleN, pos: image.Pt(mx, r.Min.Y)},
			{kind: handleNE, pos: image.Pt(r.Max.X, r.Min.Y)},
			{kind: handleE, pos: image.Pt(r.Max.X, my)},
			{kind: handleSE, pos: image.Pt(r.Max.X, r.Max.Y)},
			{kind: handleS, pos: image.Pt(mx, r.Max.Y)},
			{kind: handleSW, pos: image.Pt(r.Min.X, r.Max.Y)},
			{kind: handleW, pos: image.Pt(r.Min.X, my)},
		}
	case "pen", "highlighter":
		r := m.bounds(textRect)
		return []annotationHandle{
			{kind: handleNW, pos: image.Pt(r.Min.X, r.Min.Y)},
			{kind: handleNE, pos: image.Pt(r.Max.X, r.Min.Y)},
			{kind: handleSE, pos: image.Pt(r.Max.X, r.Max.Y)},
			{kind: handleSW, pos: image.Pt(r.Min.X, r.Max.Y)},
		}
	default:
		return nil
	}
}

func (m annotation) hitHandle(p image.Point, textRect image.Rectangle, tol int) handleKind {
	best := handleNone
	bestDist := float64(tol + 1)
	for _, h := range m.handles(textRect) {
		d := math.Hypot(float64(p.X-h.pos.X), float64(p.Y-h.pos.Y))
		if d <= float64(tol) && d < bestDist {
			bestDist = d
			best = h.kind
		}
	}
	return best
}

func (m annotation) hitBody(p image.Point, textRect image.Rectangle, tol int) bool {
	if len(m.points) == 0 {
		return false
	}
	hitTol := max(float64(tol), float64(m.width)*0.5+4.5)
	px, py := float64(p.X)+0.5, float64(p.Y)+0.5
	switch m.kind {
	case "line":
		a, b := m.points[0], m.points[len(m.points)-1]
		return distPointToSegment(px, py, float64(a.X)+0.5, float64(a.Y)+0.5, float64(b.X)+0.5, float64(b.Y)+0.5) <= hitTol
	case "arrow":
		a, b := m.points[0], m.points[len(m.points)-1]
		ax, ay := float64(a.X)+0.5, float64(a.Y)+0.5
		bx, by := float64(b.X)+0.5, float64(b.Y)+0.5
		if distPointToSegment(px, py, ax, ay, bx, by) <= hitTol {
			return true
		}
		// Also accept clicks inside the arrowhead wings.
		dist := math.Hypot(bx-ax, by-ay)
		if dist < 2 {
			return false
		}
		ux, uy := (bx-ax)/dist, (by-ay)/dist
		vx, vy := -uy, ux
		headLen := min(dist*0.75, max(12.0, float64(m.width)*4.5))
		headHalfW := max(float64(m.width), headLen*0.42)
		head := []fpoint{
			{bx, by},
			{bx - ux*headLen + vx*headHalfW, by - uy*headLen + vy*headHalfW},
			{bx - ux*headLen*0.74, by - uy*headLen*0.74},
			{bx - ux*headLen - vx*headHalfW, by - uy*headLen - vy*headHalfW},
		}
		return polygonSignedDist(px, py, head) <= float64(tol)
	case "rect":
		// Hollow border hit-test so users can draw new shapes inside a rectangle.
		r := orderedRect(m.points[0], m.points[len(m.points)-1])
		outer := r.Inset(-int(math.Ceil(hitTol)))
		if !p.In(outer) {
			return false
		}
		innerPad := int(math.Ceil(hitTol)) + max(1, m.width)
		inner := r.Inset(innerPad)
		if !inner.Empty() && p.In(inner) {
			return false
		}
		return true
	case "ellipse":
		r := orderedRect(m.points[0], m.points[len(m.points)-1])
		if r.Empty() {
			return false
		}
		half := max(0.5, float64(max(1, m.width))*0.5)
		cx, cy := float64(r.Min.X+r.Max.X)*0.5, float64(r.Min.Y+r.Max.Y)*0.5
		rx, ry := max(1.0, float64(r.Dx())*0.5-half), max(1.0, float64(r.Dy())*0.5-half)
		dx, dy := px-cx, py-cy
		invRx2, invRy2 := 1.0/(rx*rx), 1.0/(ry*ry)
		f := dx*dx*invRx2 + dy*dy*invRy2 - 1.0
		grad := math.Hypot(2.0*dx*invRx2, 2.0*dy*invRy2)
		if grad < 1e-6 {
			return min(rx, ry) <= hitTol
		}
		sd := f / grad
		if rx <= hitTol || ry <= hitTol {
			return sd <= hitTol
		}
		return math.Abs(sd) <= hitTol
	case "pen", "highlighter":
		curTol := hitTol
		if m.kind == "highlighter" {
			curTol = max(hitTol, float64(max(14, m.width*5))*0.5+4.5)
		}
		if len(m.points) == 1 {
			return math.Hypot(px-(float64(m.points[0].X)+0.5), py-(float64(m.points[0].Y)+0.5)) <= curTol
		}
		box := m.pointBounds().Inset(-int(math.Ceil(curTol)) - 2)
		if !p.In(box) {
			return false
		}
		for i := 1; i < len(m.points); i++ {
			a, b := m.points[i-1], m.points[i]
			if distPointToSegment(px, py, float64(a.X)+0.5, float64(a.Y)+0.5, float64(b.X)+0.5, float64(b.Y)+0.5) <= curTol {
				return true
			}
		}
		return false
	case "mosaic", "blur":
		r := orderedRect(m.points[0], m.points[len(m.points)-1])
		return p.In(r.Inset(-4))
	case "text":
		return p.In(m.bounds(textRect).Inset(-4))
	case "number":
		a := m.points[0]
		rad := float64(max(11, m.width*4)) + float64(tol)
		return math.Hypot(px-(float64(a.X)+0.5), py-(float64(a.Y)+0.5)) <= rad
	default:
		return false
	}
}

func clampPoint(p image.Point, bounds image.Rectangle) image.Point {
	if bounds.Empty() {
		return p
	}
	return image.Pt(
		max(bounds.Min.X, min(p.X, bounds.Max.X-1)),
		max(bounds.Min.Y, min(p.Y, bounds.Max.Y-1)),
	)
}

func clampEdgePoint(p image.Point, bounds image.Rectangle) image.Point {
	if bounds.Empty() {
		return p
	}
	return image.Pt(
		max(bounds.Min.X, min(p.X, bounds.Max.X)),
		max(bounds.Min.Y, min(p.Y, bounds.Max.Y)),
	)
}

// constrainDraftPoint applies Shift-key alignment: 15-degree angle snapping for
// line/arrow and 1:1 square/circle locking for rect/ellipse.
func constrainDraftPoint(kind string, start, p image.Point, bounds image.Rectangle) image.Point {
	dx := float64(p.X - start.X)
	dy := float64(p.Y - start.Y)
	switch kind {
	case "line", "arrow":
		dist := math.Hypot(dx, dy)
		if dist < 1 {
			return clampPoint(p, bounds)
		}
		step := math.Pi / 12.0 // 15 degrees
		angle := math.Round(math.Atan2(dy, dx)/step) * step
		snapped := image.Pt(
			start.X+int(math.Round(dist*math.Cos(angle))),
			start.Y+int(math.Round(dist*math.Sin(angle))),
		)
		return clampPoint(snapped, bounds)
	case "rect", "ellipse":
		side := max(abs(p.X-start.X), abs(p.Y-start.Y))
		sx, sy := 1, 1
		if p.X < start.X {
			sx = -1
		}
		if p.Y < start.Y {
			sy = -1
		}
		// Keep square within bounds without skewing aspect ratio.
		if !bounds.Empty() {
			if sx > 0 {
				side = min(side, bounds.Max.X-1-start.X)
			} else {
				side = min(side, start.X-bounds.Min.X)
			}
			if sy > 0 {
				side = min(side, bounds.Max.Y-1-start.Y)
			} else {
				side = min(side, start.Y-bounds.Min.Y)
			}
		}
		side = max(0, side)
		return image.Pt(start.X+sx*side, start.Y+sy*side)
	default:
		return clampPoint(p, bounds)
	}
}

func (m *annotation) translate(dx, dy int, textRect, bounds image.Rectangle) bool {
	if len(m.points) == 0 || (dx == 0 && dy == 0) {
		return false
	}
	if !bounds.Empty() {
		b := m.bounds(textRect)
		dx = max(bounds.Min.X-b.Min.X, min(dx, bounds.Max.X-b.Max.X))
		dy = max(bounds.Min.Y-b.Min.Y, min(dy, bounds.Max.Y-b.Max.Y))
		if dx == 0 && dy == 0 {
			return false
		}
	}
	delta := image.Pt(dx, dy)
	for i := range m.points {
		m.points[i] = m.points[i].Add(delta)
	}
	return true
}

func (m *annotation) applyHandleDrag(orig annotation, kind handleKind, p image.Point, bounds image.Rectangle, constrain bool) {
	if len(orig.points) == 0 {
		return
	}
	switch orig.kind {
	case "line", "arrow":
		a, b := orig.points[0], orig.points[len(orig.points)-1]
		if kind == handleStart {
			if constrain {
				a = constrainDraftPoint(orig.kind, b, p, bounds)
			} else {
				a = clampPoint(p, bounds)
			}
		} else if kind == handleEnd {
			if constrain {
				b = constrainDraftPoint(orig.kind, a, p, bounds)
			} else {
				b = clampPoint(p, bounds)
			}
		}
		m.points = []image.Point{a, b}
	case "rect", "ellipse", "mosaic", "blur":
		r := orderedRect(orig.points[0], orig.points[len(orig.points)-1])
		clamped := clampEdgePoint(p, bounds)
		var anchor image.Point
		isCorner := false
		switch kind {
		case handleNW:
			anchor, isCorner = image.Pt(r.Max.X, r.Max.Y), true
			r.Min.X, r.Min.Y = clamped.X, clamped.Y
		case handleN:
			r.Min.Y = clamped.Y
		case handleNE:
			anchor, isCorner = image.Pt(r.Min.X, r.Max.Y), true
			r.Max.X, r.Min.Y = clamped.X, clamped.Y
		case handleE:
			r.Max.X = clamped.X
		case handleSE:
			anchor, isCorner = image.Pt(r.Min.X, r.Min.Y), true
			r.Max.X, r.Max.Y = clamped.X, clamped.Y
		case handleS:
			r.Max.Y = clamped.Y
		case handleSW:
			anchor, isCorner = image.Pt(r.Max.X, r.Min.Y), true
			r.Min.X, r.Max.Y = clamped.X, clamped.Y
		case handleW:
			r.Min.X = clamped.X
		}
		if constrain && isCorner && (orig.kind == "rect" || orig.kind == "ellipse") {
			snapped := constrainDraftPoint(orig.kind, anchor, clamped, bounds)
			r = orderedRect(anchor, snapped)
		} else {
			r = orderedRect(r.Min, r.Max)
			if !bounds.Empty() {
				r = r.Intersect(bounds)
			}
		}
		if r.Dx() < 2 {
			r.Max.X = min(bounds.Max.X, r.Min.X+2)
		}
		if r.Dy() < 2 {
			r.Max.Y = min(bounds.Max.Y, r.Min.Y+2)
		}
		m.points = []image.Point{r.Min, r.Max}
	case "pen", "highlighter":
		origBox := orig.bounds(image.Rectangle{})
		r := origBox
		clamped := clampPoint(p, bounds)
		const minSide = 8
		switch kind {
		case handleNW:
			r.Min.X = min(clamped.X, origBox.Max.X-minSide)
			r.Min.Y = min(clamped.Y, origBox.Max.Y-minSide)
		case handleNE:
			r.Max.X = max(clamped.X, origBox.Min.X+minSide)
			r.Min.Y = min(clamped.Y, origBox.Max.Y-minSide)
		case handleSE:
			r.Max.X = max(clamped.X, origBox.Min.X+minSide)
			r.Max.Y = max(clamped.Y, origBox.Min.Y+minSide)
		case handleSW:
			r.Min.X = min(clamped.X, origBox.Max.X-minSide)
			r.Max.Y = max(clamped.Y, origBox.Min.Y+minSide)
		}
		if !bounds.Empty() {
			r = r.Intersect(bounds)
		}
		if r.Dx() < 2 || r.Dy() < 2 {
			return
		}
		ow := max(1, origBox.Dx())
		oh := max(1, origBox.Dy())
		scaled := make([]image.Point, len(orig.points))
		for i, pt := range orig.points {
			nx := r.Min.X + int(math.Round(float64(pt.X-origBox.Min.X)*float64(r.Dx())/float64(ow)))
			ny := r.Min.Y + int(math.Round(float64(pt.Y-origBox.Min.Y)*float64(r.Dy())/float64(oh)))
			scaled[i] = clampPoint(image.Pt(nx, ny), bounds)
		}
		m.points = scaled
	}
}
