//go:build windows

package main

import (
	"context"
	"image"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func rgbRef(rgb uint32) uintptr { return uintptr((rgb&255)<<16 | rgb&0xff00 | (rgb>>16)&255) }
func refRGB(c uintptr) uint32   { return uint32((c&255)<<16 | c&0xff00 | (c>>16)&255) }

func defaultTheme() pluginsdk.Theme {
	return pluginsdk.Theme{Background: refRGB(systemColor(5)), Surface: refRGB(systemColor(15)), SurfaceHover: refRGB(systemColor(13)), Border: refRGB(systemColor(16)), Text: refRGB(systemColor(8)), TextMuted: refRGB(systemColor(17)), Accent: refRGB(systemColor(13)), AccentText: refRGB(systemColor(14)), Danger: refRGB(systemColor(8)), Inverse: refRGB(systemColor(8)), InverseText: refRGB(systemColor(5)), Radius: 8, Spacing: 4}
}

func (h handler) SetTheme(ctx context.Context, theme pluginsdk.Theme) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return h.desktop.post(func() { h.desktop.applyTheme(theme) })
}

func (d *desktop) applyTheme(theme pluginsdk.Theme) {
	d.theme = theme
	if d.scrolling != nil && d.scrolling.capturePinsHidden {
		d.scrolling.themeDeferred = true
		d.scrolling.material = applySurfaceMaterial(d.scrolling.hwnd, theme)
		d.scrolling.updatePreviewRegion()
		invalidate(d.scrolling.outline)
		return
	}
	if d.selection != nil {
		d.selection.panelCache.close()
		d.selection.panelCache = nil
		invalidate(d.selection.hwnd)
	}
	if d.scrolling != nil {
		d.scrolling.material = applySurfaceMaterial(d.scrolling.hwnd, theme)
		d.scrolling.updatePreviewRegion()
		invalidate(d.scrolling.outline)
	}
	if d.recording != nil {
		d.recording.applyMaterial()
	}
	for _, hwnd := range d.pinOrder {
		p := d.pins[hwnd]
		p.shadowBitmap.close()
		p.shadowBitmap = nil
		p.syncWindow()
		invalidate(p.hwnd)
	}
	if d.selection != nil {
		windowAt(d.selection.hwnd, d.selection.desktopBounds, false)
	}
	if d.scrolling != nil {
		windowAt(d.scrolling.hwnd, d.scrolling.bounds, false)
	}
	for p := d.menuRoot; p != nil; p = p.child {
		p.applyMaterial()
		windowAt(p.hwnd, p.bounds, false)
		invalidate(p.hwnd)
	}
}

func uiScale(hwnd uintptr) float64 { return max(1, float64(call(user32, "GetDpiForWindow", hwnd))/96) }
func px(n int, scale float64) int  { return int(float64(n)*scale + 0.5) }

func roundPanel(dc uintptr, r image.Rectangle, radius int, background, border uint32) {
	if r.Empty() {
		return
	}
	local := image.Rect(0, 0, r.Dx(), r.Dy())
	if blendOverlayDC(dc, r, func(s *pixelSurface) {
		drawAARoundPanel(s, local, local, float64(radius), background, border)
	}) {
		return
	}
	brush := call(gdi32, "CreateSolidBrush", rgbRef(background))
	pen := call(gdi32, "CreatePen", 0, 1, rgbRef(border))
	oldBrush := call(gdi32, "SelectObject", dc, brush)
	oldPen := call(gdi32, "SelectObject", dc, pen)
	call(gdi32, "RoundRect", dc, coord(r.Min.X), coord(r.Min.Y), coord(r.Max.X), coord(r.Max.Y), radius*2, radius*2)
	call(gdi32, "SelectObject", dc, oldBrush)
	call(gdi32, "SelectObject", dc, oldPen)
	call(gdi32, "DeleteObject", brush)
	call(gdi32, "DeleteObject", pen)
}

func roundPanelOn(dc uintptr, surf *pixelSurface, clip, r image.Rectangle, radius int, background, border uint32) {
	if r.Empty() {
		return
	}
	if surf != nil {
		call(gdi32, "GdiFlush")
		drawAARoundPanel(surf, clip, r, float64(radius), background, border)
		return
	}
	roundPanel(dc, r, radius, background, border)
}

func line(dc uintptr, a, b image.Point, c uint32, width int) {
	pen := call(gdi32, "CreatePen", 0, max(1, width), rgbRef(c))
	old := call(gdi32, "SelectObject", dc, pen)
	call(gdi32, "MoveToEx", dc, coord(a.X), coord(a.Y), 0)
	call(gdi32, "LineTo", dc, coord(b.X), coord(b.Y))
	call(gdi32, "SelectObject", dc, old)
	call(gdi32, "DeleteObject", pen)
}

// Small stroke icons share a 20-unit canvas; rendered with analytical AA.
func icon(dc uintptr, name string, r image.Rectangle, c uint32) {
	if name == "" || r.Empty() {
		return
	}
	local := image.Rect(0, 0, r.Dx(), r.Dy())
	_ = blendOverlayDC(dc, r, func(s *pixelSurface) {
		drawIcon(s, local, name, local, c)
	})
}

func iconOn(dc uintptr, surf *pixelSurface, clip image.Rectangle, name string, r image.Rectangle, c uint32) {
	if name == "" || r.Empty() {
		return
	}
	if surf != nil {
		call(gdi32, "GdiFlush")
		drawIcon(surf, clip, name, r, c)
		return
	}
	icon(dc, name, r, c)
}
