package vlm

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

func TestGIoUAndNormalizedBoxAlignment(t *testing.T) {
	a := browser.Rect{X: 100, Y: 200, Width: 120, Height: 40}
	b := browser.Rect{X: 110, Y: 205, Width: 115, Height: 38}
	far := browser.Rect{X: 800, Y: 600, Width: 100, Height: 40}

	same := GIoU(a, a)
	if same < 0.999 {
		t.Fatalf("expected identical GIoU ~1.0, got %f", same)
	}
	near := GIoU(a, b)
	if near <= 0.7 {
		t.Fatalf("expected overlapping GIoU > 0.7, got %f", near)
	}
	disjoint := GIoU(a, far)
	if disjoint >= 0 {
		t.Fatalf("expected disjoint GIoU < 0, got %f", disjoint)
	}

	px, ok := NormalizedToPixel([]float64{500, 500, 600, 550}, 1000, 800)
	if !ok || px.X != 500 || px.Y != 400 || px.Width != 100 || px.Height != 40 {
		t.Fatalf("unexpected pixel conversion: %+v ok=%v", px, ok)
	}
}

func TestSetOfMarkAndMockOllamaGrounding(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1000, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 1000; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 20, G: 24, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	snap := &browser.PageSnapshot{
		URL:        "https://shop.local/cart",
		Viewport:   browser.Viewport{Width: 1000, Height: 800},
		Screenshot: buf.Bytes(),
		Elements: []browser.DOMElement{
			{
				Index: 1, Tag: "input", Role: "textbox", Placeholder: "Promo code",
				Box: browser.Rect{X: 100, Y: 200, Width: 240, Height: 40}, Interactive: true, Visible: true,
			},
			{
				Index: 2, Tag: "button", Role: "button", Name: "Checkout", Text: "Checkout",
				Box: browser.Rect{X: 500, Y: 400, Width: 150, Height: 44}, Interactive: true, Visible: true,
			},
		},
	}

	somImg, err := RenderSetOfMark(snap.Screenshot, snap.Elements)
	if err != nil || len(somImg) == 0 {
		t.Fatalf("RenderSetOfMark failed: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{
				"content": `{"action":"click","som_id":2,"bbox":[498,498,652,556],"reasoning":"Checkout button"}`,
			},
		})
	}))
	defer srv.Close()

	client := NewClient(Config{
		Provider: ProviderOllama,
		Endpoint: srv.URL,
		Model:    "qwen2.5vl:7b",
		UseSoM:   true,
	})

	grounded, err := client.GroundStep(context.Background(), snap, "Click Checkout button", "click")
	if err != nil {
		t.Fatalf("GroundStep failed: %v", err)
	}
	if grounded.Target == nil || grounded.Target.Index != 2 {
		t.Fatalf("expected element 2, got %+v", grounded.Target)
	}
	if grounded.GIoUScore < 0.7 {
		t.Fatalf("expected high GIoU score, got %f", grounded.GIoUScore)
	}

	// Test deterministic offline heuristic fallback too
	heur := GroundHeuristic("Enter SAVE20 in Promo code", "fill", snap)
	if heur.Target == nil || heur.Target.Index != 1 || heur.Value != "SAVE20" {
		t.Fatalf("unexpected heuristic result: %+v", heur)
	}

	// Test Privacy Scrubber for cloud VLMs
	snap.Elements = append(snap.Elements, browser.DOMElement{
		Index: 3, Tag: "input", InputType: "password", Name: "Password", Value: "super-secret-123",
		Box: browser.Rect{X: 20, Y: 20, Width: 180, Height: 32}, Visible: true, Interactive: true,
	})
	scrubbedElems, scrubbedPNG := ScrubSnapshotForCloudVLM(snap, snap.Screenshot)
	if scrubbedElems[2].Value != "[REDACTED]" || len(scrubbedPNG) == 0 {
		t.Fatalf("expected password field scrubbed, got %q", scrubbedElems[2].Value)
	}
}
