package vlm

import (
	"math"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// IoU computes standard Intersection over Union between two rectangles in [0, 1].
func IoU(a, b browser.Rect) float64 {
	inter := intersectionArea(a, b)
	if inter <= 0 {
		return 0
	}
	union := a.Area() + b.Area() - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

// GIoU computes Generalized Intersection over Union in [-1, 1]:
// GIoU(B1, B2) = IoU(B1, B2) - |C \ (B1 U B2)| / |C|
func GIoU(a, b browser.Rect) float64 {
	areaA := a.Area()
	areaB := b.Area()
	if areaA <= 0 || areaB <= 0 {
		return -1
	}

	inter := intersectionArea(a, b)
	union := areaA + areaB - inter
	iou := 0.0
	if union > 0 {
		iou = inter / union
	}

	cx0 := math.Min(a.X, b.X)
	cy0 := math.Min(a.Y, b.Y)
	cx1 := math.Max(a.X+a.Width, b.X+b.Width)
	cy1 := math.Max(a.Y+a.Height, b.Y+b.Height)
	areaC := math.Max(0, cx1-cx0) * math.Max(0, cy1-cy0)
	if areaC <= 0 {
		return iou
	}

	return iou - (areaC-union)/areaC
}

func intersectionArea(a, b browser.Rect) float64 {
	x0 := math.Max(a.X, b.X)
	y0 := math.Max(a.Y, b.Y)
	x1 := math.Min(a.X+a.Width, b.X+b.Width)
	y1 := math.Min(a.Y+a.Height, b.Y+b.Height)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	return (x1 - x0) * (y1 - y0)
}

// NormalizedToPixel converts [x0, y0, x1, y1] coordinates (0..1 or 0..1000 or pixel) into a pixel Rect.
func NormalizedToPixel(coords []float64, viewportW, viewportH int) (browser.Rect, bool) {
	if len(coords) != 4 || viewportW <= 0 || viewportH <= 0 {
		return browser.Rect{}, false
	}
	x0, y0, x1, y1 := coords[0], coords[1], coords[2], coords[3]
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}

	maxCoord := math.Max(math.Max(x0, y0), math.Max(x1, y1))
	switch {
	case maxCoord <= 1.001:
		// 0..1 normalized space
		x0 *= float64(viewportW)
		x1 *= float64(viewportW)
		y0 *= float64(viewportH)
		y1 *= float64(viewportH)
	case maxCoord <= 1000.0 && (x1 > 1.0 || y1 > 1.0):
		// Qwen2.5-VL / standard 0..1000 normalized space
		x0 = (x0 / 1000.0) * float64(viewportW)
		x1 = (x1 / 1000.0) * float64(viewportW)
		y0 = (y0 / 1000.0) * float64(viewportH)
		y1 = (y1 / 1000.0) * float64(viewportH)
	}

	return browser.Rect{
		X:      math.Round(x0*100) / 100,
		Y:      math.Round(y0*100) / 100,
		Width:  math.Round(math.Max(1, x1-x0)*100) / 100,
		Height: math.Round(math.Max(1, y1-y0)*100) / 100,
	}, true
}

// MatchByGIoU finds the candidate DOM element maximizing GIoU with the predicted box.
func MatchByGIoU(predicted browser.Rect, candidates []browser.DOMElement) (*browser.DOMElement, float64) {
	var best *browser.DOMElement
	bestScore := -2.0

	for i := range candidates {
		c := &candidates[i]
		if !c.Visible || c.Box.Area() <= 0 {
			continue
		}
		score := GIoU(predicted, c.Box)
		// Slight preference for interactive nodes when GIoU ties closely.
		if c.Interactive {
			score += 0.02
		}
		if score > bestScore {
			bestScore = score
			best = c
		}
	}
	if best == nil {
		return nil, -1
	}
	rawScore := GIoU(predicted, best.Box)
	return best, rawScore
}
