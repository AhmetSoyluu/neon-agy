//go:build desktop

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"unsafe"

	"golang.org/x/sys/windows"
)

type bitmapHeader struct {
	Size                     uint32
	Width, Height            int32
	Planes, Bits             uint16
	Compression, ImageSize   uint32
	XResolution, YResolution int32
	Colors, Important        uint32
}
type iconInfo struct {
	IsIcon, HotX, HotY uint32
	Mask, Color        uintptr
}

var gdi = windows.NewLazySystemDLL("gdi32.dll")

func freeIcons(icons [3]uintptr) {
	for _, h := range icons {
		if h != 0 {
			user32.NewProc("DestroyIcon").Call(h)
		}
	}
}

func makeIcons() ([3]uintptr, error) {
	var icons [3]uintptr
	mark, err := png.Decode(bytes.NewReader(logo))
	if err != nil {
		return icons, err
	}
	size, _, _ := user32.NewProc("GetSystemMetrics").Call(49) // SM_CXSMICON
	size = min(64, max(16, size))
	for i, badge := range []uint32{0xff61acff, 0xff4ff5a7, 0xffffb448} {
		icons[i], err = statusIcon(mark, int(size), badge)
		if err != nil {
			freeIcons(icons)
			return [3]uintptr{}, err
		}
	}
	return icons, nil
}

// Render directly at Windows' small-icon size. Each pixel is a 4x4 area
// sample of the mark with an outlined live indicator in the lower corner.
// Color values in the 32-bit top-down DIB are premultiplied BGRA.
func drawIndicator(dst []uint32, mark image.Image, size int, badge uint32) {
	const scale = 4
	bounds := mark.Bounds()
	unit := size * scale
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a uint32
			for j := 0; j < scale; j++ {
				for i := 0; i < scale; i++ {
					xx, yy := x*scale+i, y*scale+j
					dx, dy := (float64(xx)+.5)/float64(unit)-.79, (float64(yy)+.5)/float64(unit)-.79
					dist := dx*dx + dy*dy
					if dist < .215*.215 {
						col := badge
						if dist > .158*.158 {
							col = 0xff081127
						}
						r += (col >> 16) & 255
						g += (col >> 8) & 255
						b += col & 255
						a += 255
						continue
					}
					rr, gg, bb, aa := mark.At(bounds.Min.X+xx*bounds.Dx()/unit, bounds.Min.Y+yy*bounds.Dy()/unit).RGBA()
					r += rr >> 8
					g += gg >> 8
					b += bb >> 8
					a += aa >> 8
				}
			}
			const div = scale * scale
			dst[y*size+x] = (a/div)<<24 | (r/div)<<16 | (g/div)<<8 | b/div
		}
	}
}

func statusIcon(mark image.Image, size int, badge uint32) (uintptr, error) {
	header := bitmapHeader{Width: int32(size), Height: -int32(size), Planes: 1, Bits: 32}
	header.Size = uint32(unsafe.Sizeof(header))
	var buf *uint32
	color, _, e := gdi.NewProc("CreateDIBSection").Call(0, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&buf)), 0, 0)
	if color == 0 || buf == nil {
		return 0, fmt.Errorf("simge oluşturulamadı: %w", e)
	}
	defer gdi.NewProc("DeleteObject").Call(color)
	drawIndicator(unsafe.Slice(buf, size*size), mark, size, badge)
	mask, _, e := gdi.NewProc("CreateBitmap").Call(uintptr(size), uintptr(size), 1, 1, 0)
	if mask == 0 {
		return 0, fmt.Errorf("simge maskesi oluşturulamadı: %w", e)
	}
	defer gdi.NewProc("DeleteObject").Call(mask)
	info := iconInfo{IsIcon: 1, Mask: mask, Color: color}
	icon, _, e := user32.NewProc("CreateIconIndirect").Call(uintptr(unsafe.Pointer(&info)))
	if icon == 0 {
		return 0, fmt.Errorf("Windows simgesi oluşturulamadı: %w", e)
	}
	return icon, nil
}
