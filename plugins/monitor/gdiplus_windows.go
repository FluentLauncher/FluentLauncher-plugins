//go:build windows

package main

import (
	"errors"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gdiplusMod = windows.NewLazySystemDLL("gdiplus.dll")

	procGdiplusStartup               = gdiplusMod.NewProc("GdiplusStartup")
	procGdiplusShutdown              = gdiplusMod.NewProc("GdiplusShutdown")
	procGdipCreateBitmapFromScan0    = gdiplusMod.NewProc("GdipCreateBitmapFromScan0")
	procGdipGetImageGraphicsContext  = gdiplusMod.NewProc("GdipGetImageGraphicsContext")
	procGdipDeleteGraphics           = gdiplusMod.NewProc("GdipDeleteGraphics")
	procGdipDisposeImage             = gdiplusMod.NewProc("GdipDisposeImage")
	procGdipSetTextRenderingHint     = gdiplusMod.NewProc("GdipSetTextRenderingHint")
	procGdipCreateSolidFill          = gdiplusMod.NewProc("GdipCreateSolidFill")
	procGdipDeleteBrush              = gdiplusMod.NewProc("GdipDeleteBrush")
	procGdipCreateFontFromLogfontW   = gdiplusMod.NewProc("GdipCreateFontFromLogfontW")
	procGdipDeleteFont               = gdiplusMod.NewProc("GdipDeleteFont")
	procGdipCreateStringFormat       = gdiplusMod.NewProc("GdipCreateStringFormat")
	procGdipSetStringFormatAlign     = gdiplusMod.NewProc("GdipSetStringFormatAlign")
	procGdipSetStringFormatLineAlign = gdiplusMod.NewProc("GdipSetStringFormatLineAlign")
	procGdipSetStringFormatFlags     = gdiplusMod.NewProc("GdipSetStringFormatFlags")
	procGdipDeleteStringFormat       = gdiplusMod.NewProc("GdipDeleteStringFormat")
	procGdipDrawString               = gdiplusMod.NewProc("GdipDrawString")
	procGdipMeasureString            = gdiplusMod.NewProc("GdipMeasureString")
)

const (
	pixelFormat32bppPARGB          = 0x000E200B
	textRenderingHintAntiAliasGrid = 3
	stringFormatNoWrap             = 0x00001000
	stringAlignNear                = 0
	stringAlignCenter              = 1
	stringAlignFar                 = 2
)

type gdiplusStartupInput struct {
	GdiplusVersion           uint32
	_                        uint32
	DebugEventCallback       uintptr
	SuppressBackgroundThread uint32
	SuppressExternalCodecs   uint32
}

type rectF struct {
	X, Y, W, H float32
}

type logFontW struct {
	Height         int32
	Width          int32
	Escapement     int32
	Orientation    int32
	Weight         int32
	Italic         byte
	Underline      byte
	StrikeOut      byte
	CharSet        byte
	OutPrecision   byte
	ClipPrecision  byte
	Quality        byte
	PitchAndFamily byte
	FaceName       [32]uint16
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type gdiplusSession struct {
	token uintptr
}

func startGdiplus() *gdiplusSession {
	in := gdiplusStartupInput{GdiplusVersion: 1}
	var token uintptr
	if r0, _, _ := procGdiplusStartup.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&in)), 0); r0 == 0 {
		return &gdiplusSession{token: token}
	}
	return nil
}

func (s *gdiplusSession) close() {
	if s != nil && s.token != 0 {
		_, _, _ = procGdiplusShutdown.Call(s.token)
		s.token = 0
	}
}

// layeredSurface holds a reusable 32-bit premultiplied ARGB DIB for zero-copy UpdateLayeredWindow rendering.
type layeredSurface struct {
	w, h   int
	hbmp   uintptr
	bits   unsafe.Pointer
	pix    []byte
	screen uintptr
	memDC  uintptr
	oldBmp uintptr
	tp     *textPainter
}

func newLayeredSurface(w, h int) (*layeredSurface, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("invalid layered surface size")
	}
	screen := call(user32Mod, "GetDC", 0)
	memDC := call(gdi32Mod, "CreateCompatibleDC", screen)
	bi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:    int32(w),
			Height:   -int32(h), // top-down DIB
			Planes:   1,
			BitCount: 32,
		},
	}
	var bits unsafe.Pointer
	hbmp := call(gdi32Mod, "CreateDIBSection", memDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbmp == 0 || bits == nil {
		call(gdi32Mod, "DeleteDC", memDC)
		call(user32Mod, "ReleaseDC", 0, screen)
		return nil, errors.New("CreateDIBSection failed")
	}
	oldBmp := call(gdi32Mod, "SelectObject", memDC, hbmp)
	pix := unsafe.Slice((*byte)(bits), w*h*4)
	return &layeredSurface{
		w: w, h: h, hbmp: hbmp, bits: bits, pix: pix,
		screen: screen, memDC: memDC, oldBmp: oldBmp,
	}, nil
}

func (s *layeredSurface) close() {
	if s == nil {
		return
	}
	if s.tp != nil {
		s.tp.dispose()
		s.tp = nil
	}
	if s.memDC != 0 {
		if s.oldBmp != 0 {
			call(gdi32Mod, "SelectObject", s.memDC, s.oldBmp)
		}
		call(gdi32Mod, "DeleteDC", s.memDC)
		s.memDC = 0
	}
	if s.hbmp != 0 {
		call(gdi32Mod, "DeleteObject", s.hbmp)
		s.hbmp = 0
	}
	if s.screen != 0 {
		call(user32Mod, "ReleaseDC", 0, s.screen)
		s.screen = 0
	}
}

func (s *layeredSurface) canvas() *bgraCanvas {
	return newBGRACanvas(s.w, s.h, s.pix)
}

func (s *layeredSurface) present(hwnd uintptr, pos image.Point) {
	if s == nil || hwnd == 0 {
		return
	}
	dst := winPoint{int32(pos.X), int32(pos.Y)}
	sz := winPoint{int32(s.w), int32(s.h)}
	src := winPoint{0, 0}
	blend := [4]byte{0, 0, 255, 1} // AC_SRC_OVER, source alpha 255, AC_SRC_ALPHA
	call(user32Mod, "UpdateLayeredWindow",
		hwnd, s.screen,
		uintptr(unsafe.Pointer(&dst)),
		uintptr(unsafe.Pointer(&sz)),
		s.memDC,
		uintptr(unsafe.Pointer(&src)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		2, // ULW_ALPHA
	)
}

// presentInPlace updates the layered bitmap and size without moving the window,
// ideal for WS_CHILD | WS_EX_LAYERED windows positioned via SetWindowPos.
func (s *layeredSurface) presentInPlace(hwnd uintptr) {
	if s == nil || hwnd == 0 {
		return
	}
	sz := winPoint{int32(s.w), int32(s.h)}
	src := winPoint{0, 0}
	blend := [4]byte{0, 0, 255, 1}
	call(user32Mod, "UpdateLayeredWindow",
		hwnd, s.screen,
		0,
		uintptr(unsafe.Pointer(&sz)),
		s.memDC,
		uintptr(unsafe.Pointer(&src)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		2,
	)
}

type textPainter struct {
	surface  *layeredSurface
	gpBitmap uintptr
	graphics uintptr
	fonts    map[fontKey]uintptr
	brushes  map[uint32]uintptr
	formats  [3]uintptr // near, center, far
}

type fontKey struct {
	face   string
	pxSize int32
	weight int32
}

// beginText lazily initializes and reuses the surface's persistent GDI+ context,
// fonts, string formats, and solid brushes across frames until surface.close().
func (s *layeredSurface) beginText() *textPainter {
	if s == nil {
		return nil
	}
	if s.tp != nil {
		return s.tp
	}
	var gpBmp, gpGfx uintptr
	r0, _, _ := procGdipCreateBitmapFromScan0.Call(
		uintptr(s.w), uintptr(s.h), uintptr(s.w*4),
		pixelFormat32bppPARGB, uintptr(s.bits),
		uintptr(unsafe.Pointer(&gpBmp)),
	)
	if r0 != 0 || gpBmp == 0 {
		return nil
	}
	r0, _, _ = procGdipGetImageGraphicsContext.Call(gpBmp, uintptr(unsafe.Pointer(&gpGfx)))
	if r0 != 0 || gpGfx == 0 {
		_, _, _ = procGdipDisposeImage.Call(gpBmp)
		return nil
	}
	_, _, _ = procGdipSetTextRenderingHint.Call(gpGfx, textRenderingHintAntiAliasGrid)
	tp := &textPainter{
		surface:  s,
		gpBitmap: gpBmp,
		graphics: gpGfx,
		fonts:    make(map[fontKey]uintptr, 8),
		brushes:  make(map[uint32]uintptr, 16),
	}
	for i := range 3 {
		var sf uintptr
		if r0, _, _ := procGdipCreateStringFormat.Call(stringFormatNoWrap, 0, uintptr(unsafe.Pointer(&sf))); r0 == 0 && sf != 0 {
			_, _, _ = procGdipSetStringFormatAlign.Call(sf, uintptr(i))
			_, _, _ = procGdipSetStringFormatLineAlign.Call(sf, stringAlignCenter)
			tp.formats[i] = sf
		}
	}
	s.tp = tp
	return tp
}

// end is a no-op because GDI+ resources stay attached to layeredSurface and are
// released by layeredSurface.close() when the surface is resized or destroyed.
func (tp *textPainter) end() {}

func (tp *textPainter) dispose() {
	if tp == nil {
		return
	}
	for _, b := range tp.brushes {
		if b != 0 {
			_, _, _ = procGdipDeleteBrush.Call(b)
		}
	}
	clear(tp.brushes)
	for _, f := range tp.fonts {
		_, _, _ = procGdipDeleteFont.Call(f)
	}
	clear(tp.fonts)
	for i, sf := range tp.formats {
		if sf != 0 {
			_, _, _ = procGdipDeleteStringFormat.Call(sf)
			tp.formats[i] = 0
		}
	}
	if tp.graphics != 0 {
		_, _, _ = procGdipDeleteGraphics.Call(tp.graphics)
		tp.graphics = 0
	}
	if tp.gpBitmap != 0 {
		_, _, _ = procGdipDisposeImage.Call(tp.gpBitmap)
		tp.gpBitmap = 0
	}
}

func (tp *textPainter) brush(argb uint32) uintptr {
	if b, ok := tp.brushes[argb]; ok {
		return b
	}
	var brush uintptr
	if r0, _, _ := procGdipCreateSolidFill.Call(uintptr(argb), uintptr(unsafe.Pointer(&brush))); r0 != 0 || brush == 0 {
		return 0
	}
	if len(tp.brushes) >= 64 {
		for k, old := range tp.brushes {
			_, _, _ = procGdipDeleteBrush.Call(old)
			delete(tp.brushes, k)
		}
	}
	tp.brushes[argb] = brush
	return brush
}

func (tp *textPainter) font(face string, pxSize int, bold bool) uintptr {
	weight := int32(400)
	if bold {
		weight = 600
	}
	key := fontKey{face: face, pxSize: int32(pxSize), weight: weight}
	if f, ok := tp.fonts[key]; ok {
		return f
	}
	var lf logFontW
	lf.Height = -int32(max(8, pxSize))
	lf.Weight = weight
	lf.CharSet = 1 // DEFAULT_CHARSET
	lf.Quality = 5 // CLEARTYPE_QUALITY
	u16, _ := windows.UTF16FromString(face)
	copy(lf.FaceName[:], u16)
	var f uintptr
	if r0, _, _ := procGdipCreateFontFromLogfontW.Call(tp.surface.memDC, uintptr(unsafe.Pointer(&lf)), uintptr(unsafe.Pointer(&f))); r0 == 0 && f != 0 {
		tp.fonts[key] = f
		return f
	}
	return 0
}

func (tp *textPainter) draw(text string, x, y, w, h float32, pxSize int, bold bool, rgb uint32, alpha uint8, align int) {
	if tp == nil || text == "" {
		return
	}
	f := tp.font("Segoe UI Variable Text", pxSize, bold)
	if f == 0 {
		f = tp.font("Microsoft YaHei UI", pxSize, bold)
	}
	if f == 0 {
		return
	}
	argb := uint32(alpha)<<24 | (rgb & 0x00FFFFFF)
	brush := tp.brush(argb)
	if brush == 0 {
		return
	}

	u16, err := windows.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return
	}
	if align < 0 || align > 2 {
		align = stringAlignNear
	}
	rect := rectF{X: x, Y: y, W: w, H: h}
	_, _, _ = procGdipDrawString.Call(
		tp.graphics,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		f,
		uintptr(unsafe.Pointer(&rect)),
		tp.formats[align],
		brush,
	)
}
