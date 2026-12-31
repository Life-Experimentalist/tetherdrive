package main

import (
	"image"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Drawing for the panel: shapes are smoothed here, pixel by pixel, and the text
// is left to Windows. Sizes are in units of 1/96 inch and grow with the screen.

var (
	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pCreateFont         = gdi32.NewProc("CreateFontW")
	pSetBkMode          = gdi32.NewProc("SetBkMode")
	pSetTextColor       = gdi32.NewProc("SetTextColor")
	pGdiFlush           = gdi32.NewProc("GdiFlush")
	pDrawText           = user32.NewProc("DrawTextW")
)

type rgb uint32 // 0xRRGGBB

func (c rgb) ref() uintptr { return uintptr(c>>16 | c&0xff00 | c&0xff<<16) }

type box struct{ x, y, w, h float64 }

type rect struct{ L, T, R, B int32 }

type font int

const (
	fBody font = iota
	fStrong
	fTitle
	fSmall
	fIcon
	fCount
)

const (
	dtLeft, dtCenter, dtVCenter, dtWordBreak = 0x0, 0x1, 0x4, 0x10
	dtSingle, dtCalcRect, dtNoPrefix         = 0x20, 0x400, 0x800
	dtEndEllipsis                            = 0x8000
)

type canvas struct {
	dc, bmp, old uintptr
	px           []byte // BGRA, top row first
	w, h         int
	scale        float64
	fonts        [fCount]uintptr
}

// newerWindows says whether this is Windows 11, which has newer fonts.
func newerWindows() bool { return windows.RtlGetVersion().BuildNumber >= 22000 }

func makeFont(face string, size float64, weight int, scale float64) uintptr {
	const clearType = 5
	h := -int32(math.Round(size * scale))
	f, _, _ := pCreateFont.Call(uintptr(h), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, clearType, 0,
		uintptr(unsafe.Pointer(u16(face))))
	return f
}

func newCanvas(scale float64) *canvas {
	c := &canvas{scale: scale}
	c.dc, _, _ = pCreateCompatibleDC.Call(0)
	pSetBkMode.Call(c.dc, 1) // text leaves the background alone
	text, strong, icons := "Segoe UI", "Segoe UI Semibold", "Segoe MDL2 Assets"
	weight := 400
	if newerWindows() {
		text, strong, icons = "Segoe UI Variable Text", "Segoe UI Variable Text", "Segoe Fluent Icons"
		weight = 600
	}
	c.fonts[fBody] = makeFont(text, 14, 400, scale)
	c.fonts[fStrong] = makeFont(strong, 14, weight, scale)
	c.fonts[fTitle] = makeFont(strong, 17, weight, scale)
	c.fonts[fSmall] = makeFont(text, 12, 400, scale)
	c.fonts[fIcon] = makeFont(icons, 15, 400, scale)
	return c
}

func (c *canvas) free() {
	if c.old != 0 {
		pSelectObject.Call(c.dc, c.old)
		pDeleteObject.Call(c.bmp)
	}
	pDeleteDC.Call(c.dc) // lets go of the selected font
	for _, f := range c.fonts {
		pDeleteObject.Call(f)
	}
	*c = canvas{}
}

func (c *canvas) n(v float64) int { return int(math.Round(v * c.scale)) }

// size makes the picture w by h pixels.
func (c *canvas) size(w, h int) {
	if w == c.w && h == c.h && c.bmp != 0 {
		return
	}
	header := struct {
		Size                   uint32
		Width, Height          int32
		Planes, Bits           uint16
		Compression, ImageSize uint32
		XPels, YPels           int32
		Used, Important        uint32
		Colors                 [1]uint32
	}{Width: int32(w), Height: int32(-h), Planes: 1, Bits: 32}
	header.Size = 40
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(c.dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return // the old picture stays
	}
	old, _, _ := pSelectObject.Call(c.dc, bmp)
	if c.bmp == 0 {
		c.old = old
	} else {
		pDeleteObject.Call(c.bmp)
	}
	c.bmp, c.w, c.h = bmp, w, h
	c.px = unsafe.Slice((*byte)(bits), w*h*4)
}

// cover mixes col into one pixel.
func (c *canvas) cover(x, y int, col rgb, a float64) {
	i := (y*c.w + x) * 4
	for k, v := range [3]float64{float64(col & 0xff), float64(col >> 8 & 0xff), float64(col >> 16 & 0xff)} {
		c.px[i+k] = byte(float64(c.px[i+k])*(1-a) + v*a + 0.5)
	}
}

// shape paints where dist, in pixels, is negative, with a smooth edge.
func (c *canvas) shape(b box, col rgb, dist func(x, y float64) float64) {
	pGdiFlush.Call()
	x0, y0 := max(c.n(b.x)-2, 0), max(c.n(b.y)-2, 0)
	x1, y1 := min(c.n(b.x+b.w)+2, c.w), min(c.n(b.y+b.h)+2, c.h)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a := 0.5 - dist(float64(x)+0.5, float64(y)+0.5); a > 0 {
				c.cover(x, y, col, min(a, 1))
			}
		}
	}
}

// rounded gives the distance to the edge of a box with rounded corners.
func (c *canvas) rounded(b box, r float64) func(x, y float64) float64 {
	s := c.scale
	hw, hh := b.w*s/2, b.h*s/2
	cx, cy := b.x*s+hw, b.y*s+hh
	radius := min(r*s, hw, hh)
	return func(x, y float64) float64 {
		dx, dy := math.Abs(x-cx)-hw+radius, math.Abs(y-cy)-hh+radius
		return math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - radius
	}
}

func (c *canvas) fill(b box, r float64, col rgb) { c.shape(b, col, c.rounded(b, r)) }

// stroke draws the edge of a rounded box, inside it.
func (c *canvas) stroke(b box, r, width float64, col rgb) {
	d, half := c.rounded(b, r), width*c.scale/2
	c.shape(b, col, func(x, y float64) float64 { return math.Abs(d(x, y)+half) - half })
}

// line draws a line with round ends.
func (c *canvas) line(x0, y0, x1, y1, width float64, col rgb) {
	s := c.scale
	ax, ay, dx, dy := x0*s, y0*s, (x1-x0)*s, (y1-y0)*s
	b := box{min(x0, x1) - width, min(y0, y1) - width, math.Abs(x1-x0) + 2*width, math.Abs(y1-y0) + 2*width}
	c.shape(b, col, func(x, y float64) float64 {
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = min(max(((x-ax)*dx+(y-ay)*dy)/l, 0), 1)
		}
		return math.Hypot(x-ax-t*dx, y-ay-t*dy) - width*s/2
	})
}

func (c *canvas) text(s string, f font, col rgb, b box, flags uintptr) {
	r := rect{int32(c.n(b.x)), int32(c.n(b.y)), int32(c.n(b.x + b.w)), int32(c.n(b.y + b.h))}
	p := u16(s)
	pSelectObject.Call(c.dc, c.fonts[f])
	pSetTextColor.Call(c.dc, col.ref())
	pDrawText.Call(c.dc, uintptr(unsafe.Pointer(p)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags|dtNoPrefix)
}

// height says how tall s is when wrapped to the width w.
func (c *canvas) height(s string, f font, w float64) float64 {
	r := rect{R: int32(c.n(w))}
	p := u16(s)
	pSelectObject.Call(c.dc, c.fonts[f])
	pDrawText.Call(c.dc, uintptr(unsafe.Pointer(p)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), dtWordBreak|dtCalcRect|dtNoPrefix)
	return math.Ceil(float64(r.B) / c.scale)
}

func (c *canvas) image() *image.RGBA {
	pGdiFlush.Call()
	img := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	for i := 0; i < len(c.px); i += 4 {
		copy(img.Pix[i:], []byte{c.px[i+2], c.px[i+1], c.px[i], 255})
	}
	return img
}
