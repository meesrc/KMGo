//go:build linux

package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
)

//go:embed build/appicon.png
var appPNG []byte

// trayIcon shrinks the application icon: tray hosts receive the pixels over
// D-Bus and expect something small.
func trayIcon() []byte {
	const size = 64
	src, err := png.Decode(bytes.NewReader(appPNG))
	if err != nil {
		return appPNG
	}
	b := src.Bounds()
	fx, fy := b.Dx()/size, b.Dy()/size
	if fx < 2 || fy < 2 {
		return appPNG
	}
	dst := image.NewNRGBA64(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			// Box filter on premultiplied values.
			var r, g, bl, a uint64
			for sy := 0; sy < fy; sy++ {
				for sx := 0; sx < fx; sx++ {
					cr, cg, cb, ca := src.At(b.Min.X+x*fx+sx, b.Min.Y+y*fy+sy).RGBA()
					r, g, bl, a = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca)
				}
			}
			n := uint64(fx * fy)
			dst.Set(x, y, color.RGBA64{uint16(r / n), uint16(g / n), uint16(bl / n), uint16(a / n)})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return appPNG
	}
	return out.Bytes()
}
