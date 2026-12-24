package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// IconBuilder draws the OpenAtlas tray icon programmatically (no external asset needed).
func MakeIcon(size int) []byte {
	if size <= 0 {
		size = 32
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy := float64(size-1)/2, float64(size-1)/2
	radius := float64(size)*0.46
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			d := (dx*dx + dy*dy)
			if d <= radius*radius {
				// Deep blue globe with a subtle vertical gradient.
				t := float64(y) / float64(size)
				r := uint8(24 + 26*t)
				g := uint8(96 + 38*t)
				b := uint8(214 + 26*t)
				// White-ish latitude/longitude arcs for an "atlas" look.
				if abs(dx) < float64(size)*0.045 || abs(dy) < float64(size)*0.045 || abs(abs(dx)-radius*0.55) < float64(size)*0.035 {
					r, g, b = 236, 244, 255
				}
				img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
			}
		}
	}
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()

	// ICO container with one PNG-compressed image entry (supported since Windows Vista).
	var out bytes.Buffer
	// ICONDIR: reserved(0), type(1=icon), count(1)
	out.Write([]byte{0, 0, 1, 0, 1, 0})
	w, h := byte(size), byte(size)
	if size >= 256 {
		w, h = 0, 0
	}
	// ICONDIRENTRY: width, height, colors, reserved, planes(1), bitcount(32), bytes, offset(22)
	out.Write([]byte{w, h, 0, 0, 1, 0, 32, 0})
	sizeBytes := uint32(len(pngBytes))
	out.Write([]byte{byte(sizeBytes), byte(sizeBytes >> 8), byte(sizeBytes >> 16), byte(sizeBytes >> 24)})
	out.Write([]byte{22, 0, 0, 0})
	out.Write(pngBytes)
	return out.Bytes()
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}