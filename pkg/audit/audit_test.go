package audit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

func TestAuditSnapshotDefectsAndVisualDiff(t *testing.T) {
	snap := &browser.PageSnapshot{
		URL:      "http://localhost:8080/dashboard",
		Viewport: browser.Viewport{Name: "mobile", Width: 390, Height: 844},
		Metrics: browser.PageMetrics{
			ViewportWidth:  390,
			ViewportHeight: 844,
			ScrollWidth:    430,
		},
		Elements: []browser.DOMElement{
			{
				Index: 1, Tag: "button", Role: "button", Name: "Proceed to Checkout Now", Text: "Proceed to Checkout Now",
				CSSSelector: "#checkout-btn", XPath: "/html/body/div[1]/button[1]",
				Box:        browser.Rect{X: 20, Y: 100, Width: 120, Height: 48},
				LineHeight: 16, FontSize: 14, Interactive: true, Visible: true,
			},
			{
				Index: 2, Tag: "button", Role: "button", Name: "Cancel Order", Text: "Cancel Order",
				CSSSelector: "#cancel-btn", XPath: "/html/body/div[1]/button[2]",
				Box:        browser.Rect{X: 80, Y: 110, Width: 120, Height: 36},
				LineHeight: 16, FontSize: 14, Interactive: true, Visible: true,
			},
		},
	}

	rep := AuditSnapshot(snap)
	if len(rep.Defects) < 3 {
		t.Fatalf("expected at least 3 defects (overflow, text wrap, overlap), got %d: %+v", len(rep.Defects), rep.Defects)
	}

	// Visual diff check
	imgA := image.NewRGBA(image.Rect(0, 0, 64, 64))
	imgB := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			imgA.SetRGBA(x, y, color.RGBA{R: 30, G: 30, B: 30, A: 255})
			if x >= 16 && x < 32 && y >= 16 && y < 32 {
				imgB.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				imgB.SetRGBA(x, y, color.RGBA{R: 30, G: 30, B: 30, A: 255})
			}
		}
	}
	var bufA, bufB bytes.Buffer
	_ = png.Encode(&bufA, imgA)
	_ = png.Encode(&bufB, imgB)

	diff, err := CompareImages(bufA.Bytes(), bufB.Bytes())
	if err != nil {
		t.Fatalf("CompareImages failed: %v", err)
	}
	if len(diff.ChangedRegions) == 0 || diff.ChangedPercent <= 0 || diff.SSIM >= 1.0 {
		t.Fatalf("expected detected visual diff, got %+v", diff)
	}

	// GIF generation check
	gifBytes, err := BuildBeforeAfterGIF(bufA.Bytes(), bufB.Bytes(), 80)
	if err != nil || !bytes.HasPrefix(gifBytes, []byte("GIF89a")) {
		t.Fatalf("expected valid GIF89a output, err=%v len=%d", err, len(gifBytes))
	}

	// WCAG contrast check
	ratio, ok := ComputeCSSContrast("rgb(120, 120, 120)", "rgb(140, 140, 140)")
	if !ok || ratio >= 2.0 {
		t.Fatalf("expected low WCAG contrast ratio, got %.2f ok=%v", ratio, ok)
	}

	// SARIF & HTML export checks
	fullRep := &AuditReport{
		URL:         snap.URL,
		TotalIssues: len(rep.Defects),
		Viewports:   []ViewportReport{rep},
	}
	sarif, err := RenderSARIF(fullRep)
	if err != nil || !bytes.Contains(sarif, []byte(`"2.1.0"`)) {
		t.Fatalf("unexpected SARIF export: err=%v", err)
	}
	htmlOut := RenderHTMLReport(fullRep)
	if !bytes.Contains(htmlOut, []byte("agenteye Visual Audit Report")) {
		t.Fatalf("unexpected HTML export")
	}
}
