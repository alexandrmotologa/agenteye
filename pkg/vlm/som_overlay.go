package vlm

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

var somPalette = []color.RGBA{
	{R: 16, G: 185, B: 129, A: 255}, // Emerald
	{R: 59, G: 130, B: 246, A: 255}, // Blue
	{R: 245, G: 158, B: 11, A: 255}, // Amber
	{R: 236, G: 72, B: 153, A: 255}, // Pink
	{R: 139, G: 92, B: 246, A: 255}, // Violet
	{R: 6, G: 182, B: 212, A: 255},  // Cyan
}

// RenderSetOfMark overlays numbered bounding boxes onto a PNG/JPEG screenshot for VLM grounding.
func RenderSetOfMark(imgBytes []byte, elements []browser.DOMElement) ([]byte, error) {
	if len(imgBytes) == 0 {
		return nil, fmt.Errorf("empty screenshot")
	}
	src, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, fmt.Errorf("decode image for SoM: %w", err)
	}

	bounds := src.Bounds()
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, src, bounds.Min, draw.Src)

	for i, el := range elements {
		if !el.Visible || !el.Interactive || el.Box.Area() <= 0 {
			continue
		}
		col := somPalette[i%len(somPalette)]
		x0 := clampInt(int(el.Box.X), bounds.Min.X, bounds.Max.X-1)
		y0 := clampInt(int(el.Box.Y), bounds.Min.Y, bounds.Max.Y-1)
		x1 := clampInt(int(el.Box.X+el.Box.Width), bounds.Min.X, bounds.Max.X-1)
		y1 := clampInt(int(el.Box.Y+el.Box.Height), bounds.Min.Y, bounds.Max.Y-1)

		drawRectOutline(canvas, x0, y0, x1, y1, 2, col)

		label := fmt.Sprintf("%d", el.Index)
		tagW := len(label)*6 + 6
		tagH := 11
		tagY := y0 - tagH
		if tagY < bounds.Min.Y {
			tagY = y0
		}
		fillRect(canvas, x0, tagY, minInt(x0+tagW, bounds.Max.X-1), minInt(tagY+tagH, bounds.Max.Y-1), col)
		drawString5x7(canvas, x0+3, tagY+2, label, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	}

	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func drawRectOutline(img *image.RGBA, x0, y0, x1, y1, thickness int, c color.RGBA) {
	for t := 0; t < thickness; t++ {
		for x := x0; x <= x1; x++ {
			if y0+t <= y1 {
				img.SetRGBA(x, y0+t, c)
			}
			if y1-t >= y0 {
				img.SetRGBA(x, y1-t, c)
			}
		}
		for y := y0; y <= y1; y++ {
			if x0+t <= x1 {
				img.SetRGBA(x0+t, y, c)
			}
			if x1-t >= x0 {
				img.SetRGBA(x1-t, y, c)
			}
		}
	}
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

// Compact 5x7 digit glyphs (0-9) for crisp SoM badges with zero font file dependencies.
var digitGlyphs = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
}

func drawString5x7(img *image.RGBA, x, y int, s string, c color.RGBA) {
	b := img.Bounds()
	cx := x
	for _, r := range s {
		glyph, ok := digitGlyphs[r]
		if ok {
			for row := 0; row < 7; row++ {
				bits := glyph[row]
				for col := 0; col < 5; col++ {
					if (bits>>(4-col))&1 == 1 {
						px, py := cx+col, y+row
						if px >= b.Min.X && px < b.Max.X && py >= b.Min.Y && py < b.Max.Y {
							img.SetRGBA(px, py, c)
						}
					}
				}
			}
		}
		cx += 6
	}
}
