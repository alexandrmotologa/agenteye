package audit

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"runtime"
	"runtime/debug"
)

// BuildBeforeAfterGIF encodes two screenshots into a compact animated before/after GIF in pure Go.
func BuildBeforeAfterGIF(beforeBytes, afterBytes []byte, delayCentisec int) ([]byte, error) {
	if delayCentisec <= 0 {
		delayCentisec = 110
	}
	bImg, _, err := image.Decode(bytes.NewReader(beforeBytes))
	if err != nil {
		return nil, fmt.Errorf("decode before frame: %w", err)
	}
	aImg, _, err := image.Decode(bytes.NewReader(afterBytes))
	if err != nil {
		return nil, fmt.Errorf("decode after frame: %w", err)
	}

	const maxW = 720
	frame1 := toPalettedScaled(bImg, maxW, color.RGBA{R: 244, G: 63, B: 94, A: 255})
	frame2 := toPalettedScaled(aImg, maxW, color.RGBA{R: 16, G: 185, B: 129, A: 255})

	// Ensure identical canvas dimensions across frames for valid GIF encoding.
	w := minInt(frame1.Bounds().Dx(), frame2.Bounds().Dx())
	h := minInt(frame1.Bounds().Dy(), frame2.Bounds().Dy())
	crop := image.Rect(0, 0, w, h)
	f1 := frame1.SubImage(crop).(*image.Paletted)
	f2 := frame2.SubImage(crop).(*image.Paletted)

	var out bytes.Buffer
	err = gif.EncodeAll(&out, &gif.GIF{
		Image: []*image.Paletted{f1, f2},
		Delay: []int{delayCentisec, delayCentisec},
	})

	bImg = nil
	aImg = nil
	frame1 = nil
	frame2 = nil
	runtime.GC()
	debug.FreeOSMemory()

	if err != nil {
		return nil, fmt.Errorf("encode gif: %w", err)
	}
	return out.Bytes(), nil
}

func toPalettedScaled(src image.Image, maxW int, accentBorder color.RGBA) *image.Paletted {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	tw, th := sw, sh
	if sw > maxW && maxW > 0 {
		tw = maxW
		th = (sh * maxW) / sw
		if th < 1 {
			th = 1
		}
	}

	dst := image.NewPaletted(image.Rect(0, 0, tw, th), palette.Plan9)
	if tw == sw && th == sh {
		draw.FloydSteinberg.Draw(dst, dst.Bounds(), src, sb.Min)
	} else {
		// Fast nearest-neighbor downsample directly into RGBA then quantize to keep memory tiny.
		scaled := image.NewRGBA(image.Rect(0, 0, tw, th))
		for y := 0; y < th; y++ {
			sy := sb.Min.Y + (y*sh)/th
			for x := 0; x < tw; x++ {
				sx := sb.Min.X + (x*sw)/tw
				scaled.Set(x, y, src.At(sx, sy))
			}
		}
		draw.FloydSteinberg.Draw(dst, dst.Bounds(), scaled, image.Point{})
	}

	// Draw 4px status accent bar along the top edge (rose = before, emerald = after).
	barH := minInt(4, th)
	idx := uint8(dst.Palette.Index(accentBorder))
	for y := 0; y < barH; y++ {
		for x := 0; x < tw; x++ {
			dst.SetColorIndex(x, y, idx)
		}
	}
	return dst
}
