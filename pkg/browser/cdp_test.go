package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCDPBrowserIntegration(t *testing.T) {
	if _, err := FindBrowserBinary(); err != nil {
		t.Skipf("browser binary unavailable: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html>
<html>
<body>
  <h1>Checkout Test</h1>
  <input id="promo" placeholder="Promo code" aria-label="Promo code" />
  <button id="apply-btn" data-testid="apply-promo">Apply Discount</button>
  <p id="status">Total: $100</p>
  <script>
    document.getElementById('apply-btn').addEventListener('click', () => {
      const code = document.getElementById('promo').value;
      document.getElementById('status').textContent = code === 'SAVE20' ? 'Total: $80' : 'Total: $100';
    });
  </script>
</body>
</html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	client, err := Launch(ctx, LaunchOptions{
		Headless: true,
		Viewport: Viewport{Name: "desktop", Width: 1280, Height: 720, Scale: 1},
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	defer client.Close()

	if err := client.Navigate(ctx, srv.URL); err != nil {
		t.Fatalf("Navigate failed: %v", err)
	}

	snap, err := client.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Screenshot) == 0 {
		t.Fatal("expected non-empty PNG screenshot")
	}
	if len(snap.Elements) < 3 {
		t.Fatalf("expected at least 3 extracted DOM elements, got %d", len(snap.Elements))
	}

	var inputEl, btnEl *DOMElement
	for i := range snap.Elements {
		el := &snap.Elements[i]
		if el.ID == "promo" {
			inputEl = el
		}
		if el.ID == "apply-btn" {
			btnEl = el
		}
	}
	if inputEl == nil || btnEl == nil {
		t.Fatalf("missing expected elements: input=%v btn=%v", inputEl, btnEl)
	}

	ix, iy := inputEl.Box.Center()
	if err := client.Fill(ctx, ix, iy, inputEl.CSSSelector, "SAVE20"); err != nil {
		t.Fatalf("Fill failed: %v", err)
	}
	bx, by := btnEl.Box.Center()
	if err := client.Click(ctx, bx, by); err != nil {
		t.Fatalf("Click failed: %v", err)
	}

	var statusText string
	if err := client.Evaluate(ctx, "document.getElementById('status').textContent", &statusText); err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if statusText != "Total: $80" {
		t.Fatalf("expected 'Total: $80', got %q", statusText)
	}
}
