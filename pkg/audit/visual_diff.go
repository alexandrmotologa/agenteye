package audit

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"runtime"
	"runtime/debug"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// VisualDiffResult quantifies perceptual image differences and highlights changed regions.
type VisualDiffResult struct {
	Width          int            `json:"width"`
	Height         int            `json:"height"`
	MeanAbsError   float64        `json:"mean_abs_error"`
	SSIM           float64        `json:"ssim"`
	ChangedPercent float64        `json:"changed_percent"`
	ChangedRegions []browser.Rect `json:"changed_regions"`
	DiffPNG        []byte         `json:"-"`
}

// CompareImages compares baseline and current screenshots, computing MAE, block SSIM, and an annotated PNG diff.
func CompareImages(baselineBytes, currentBytes []byte) (*VisualDiffResult, error) {
	baseImg, _, err := image.Decode(bytes.NewReader(baselineBytes))
	if err != nil {
		return nil, fmt.Errorf("decode baseline image: %w", err)
	}
	currImg, _, err := image.Decode(bytes.NewReader(currentBytes))
	if err != nil {
		return nil, fmt.Errorf("decode current image: %w", err)
	}

	bBounds := baseImg.Bounds()
	cBounds := currImg.Bounds()
	w := minInt(bBounds.Dx(), cBounds.Dx())
	h := minInt(bBounds.Dy(), cBounds.Dy())
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid image dimensions %dx%d", w, h)
	}

	diffCanvas := image.NewRGBA(image.Rect(0, 0, w, h))
	var sumAbsDiff float64
	changedPixels := 0
	totalPixels := w * h

	// Track changed 16x16 blocks for region bounding boxes and SSIM calculation.
	const blockSize = 16
	gridW := (w + blockSize - 1) / blockSize
	gridH := (h + blockSize - 1) / blockSize
	blockChanged := make([]bool, gridW*gridH)

	baseLuma := make([]uint8, totalPixels)
	currLuma := make([]uint8, totalPixels)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r1, g1, b1, _ := baseImg.At(bBounds.Min.X+x, bBounds.Min.Y+y).RGBA()
			r2, g2, b2, _ := currImg.At(cBounds.Min.X+x, cBounds.Min.Y+y).RGBA()

			dr := math.Abs(float64(r1>>8) - float64(r2>>8))
			dg := math.Abs(float64(g1>>8) - float64(g2>>8))
			db := math.Abs(float64(b1>>8) - float64(b2>>8))
			pxDiff := (dr + dg + db) / (3.0 * 255.0)
			sumAbsDiff += pxDiff

			idx := y*w + x
			l1 := uint8(0.299*float64(r1>>8) + 0.587*float64(g1>>8) + 0.114*float64(b1>>8))
			l2 := uint8(0.299*float64(r2>>8) + 0.587*float64(g2>>8) + 0.114*float64(b2>>8))
			baseLuma[idx] = l1
			currLuma[idx] = l2

			if pxDiff > 0.08 {
				changedPixels++
				diffCanvas.SetRGBA(x, y, color.RGBA{R: 236, G: 72, B: 153, A: 255}) // Magenta highlight
				bx := x / blockSize
				by := y / blockSize
				blockChanged[by*gridW+bx] = true
			} else {
				// Dimmed grayscale context
				gray := uint8(float64(l2) * 0.45)
				diffCanvas.SetRGBA(x, y, color.RGBA{R: gray, G: gray, B: gray, A: 255})
			}
		}
	}

	ssim := computeBlockSSIM(baseLuma, currLuma, w, h, blockSize)
	regions := collectChangedRegions(blockChanged, gridW, gridH, blockSize, w, h)

	var out bytes.Buffer
	if err := png.Encode(&out, diffCanvas); err != nil {
		return nil, err
	}
	baseLuma = nil
	currLuma = nil
	diffCanvas = nil
	runtime.GC()
	debug.FreeOSMemory()

	return &VisualDiffResult{
		Width:          w,
		Height:         h,
		MeanAbsError:   math.Round((sumAbsDiff/float64(totalPixels))*10000) / 10000,
		SSIM:           math.Round(ssim*10000) / 10000,
		ChangedPercent: math.Round((float64(changedPixels)/float64(totalPixels))*10000) / 100,
		ChangedRegions: regions,
		DiffPNG:        out.Bytes(),
	}, nil
}

func computeBlockSSIM(a, b []uint8, w, h, blockSize int) float64 {
	const (
		c1 = (0.01 * 255) * (0.01 * 255)
		c2 = (0.03 * 255) * (0.03 * 255)
	)
	var sumSSIM float64
	blocks := 0

	for by := 0; by < h; by += blockSize {
		for bx := 0; bx < w; bx += blockSize {
			bw := minInt(blockSize, w-bx)
			bh := minInt(blockSize, h-by)
			n := float64(bw * bh)
			if n < 4 {
				continue
			}

			var meanA, meanB float64
			for y := 0; y < bh; y++ {
				row := (by+y)*w + bx
				for x := 0; x < bw; x++ {
					meanA += float64(a[row+x])
					meanB += float64(b[row+x])
				}
			}
			meanA /= n
			meanB /= n

			var varA, varB, covAB float64
			for y := 0; y < bh; y++ {
				row := (by+y)*w + bx
				for x := 0; x < bw; x++ {
					da := float64(a[row+x]) - meanA
					db := float64(b[row+x]) - meanB
					varA += da * da
					varB += db * db
					covAB += da * db
				}
			}
			varA /= n - 1
			varB /= n - 1
			covAB /= n - 1

			num := (2*meanA*meanB + c1) * (2*covAB + c2)
			den := (meanA*meanA + meanB*meanB + c1) * (varA + varB + c2)
			if den > 0 {
				sumSSIM += num / den
				blocks++
			}
		}
	}
	if blocks == 0 {
		return 1.0
	}
	return sumSSIM / float64(blocks)
}

func collectChangedRegions(grid []bool, gw, gh, blockSize, imgW, imgH int) []browser.Rect {
	visited := make([]bool, len(grid))
	var regions []browser.Rect

	for y := 0; y < gh; y++ {
		for x := 0; x < gw; x++ {
			idx := y*gw + x
			if !grid[idx] || visited[idx] {
				continue
			}
			// BFS connected blocks
			minX, maxX, minY, maxY := x, x, y, y
			queue := [][2]int{{x, y}}
			visited[idx] = true
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				cx, cy := cur[0], cur[1]
				if cx < minX {
					minX = cx
				}
				if cx > maxX {
					maxX = cx
				}
				if cy < minY {
					minY = cy
				}
				if cy > maxY {
					maxY = cy
				}
				for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nx, ny := cx+d[0], cy+d[1]
					if nx >= 0 && nx < gw && ny >= 0 && ny < gh {
						nIdx := ny*gw + nx
						if grid[nIdx] && !visited[nIdx] {
							visited[nIdx] = true
							queue = append(queue, [2]int{nx, ny})
						}
					}
				}
			}
			rx := float64(minX * blockSize)
			ry := float64(minY * blockSize)
			rx1 := float64(minInt((maxX+1)*blockSize, imgW))
			ry1 := float64(minInt((maxY+1)*blockSize, imgH))
			regions = append(regions, browser.Rect{
				X:      rx,
				Y:      ry,
				Width:  rx1 - rx,
				Height: ry1 - ry,
			})
		}
	}
	return regions
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
