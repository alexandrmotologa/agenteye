package cockpit

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/healer"
	"github.com/alexandrmotologa/agenteye/pkg/ws"
)

func TestCockpitServerHTTPAndWebSocket(t *testing.T) {
	srv, err := NewServer(Options{
		Port:        0, // ephemeral port
		MemoryPath:  filepath.Join(t.TempDir(), "memory.json"),
		ArtifactDir: filepath.Join(t.TempDir(), "artifacts"),
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	baseURL, err := srv.Start(ctx)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Close(context.Background())

	// 1. Embedded index.html
	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", resp.StatusCode)
	}

	// 2. WebSocket init + live broadcast
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/ws"
	conn, err := ws.Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("ws.Dial failed: %v", err)
	}
	defer conn.Close()

	_, initRaw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read init ws message failed: %v", err)
	}
	var initMsg map[string]any
	if err := json.Unmarshal(initRaw, &initMsg); err != nil || initMsg["type"] != "init" {
		t.Fatalf("unexpected init ws payload: %s", string(initRaw))
	}

	// 3. Broadcast healing event
	srv.PublishHealing(healer.HealingEvent{
		ID:         "heal-test-1",
		TestFile:   "checkout.spec.ts",
		OldLocator: "page.locator('#old')",
		NewLocator: "page.getByRole('button', { name: 'Pay' })",
		Strategy:   "Role",
		Resilience: 0.95,
	})

	_, healRaw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read healing ws message failed: %v", err)
	}
	if !strings.Contains(string(healRaw), "heal-test-1") {
		t.Fatalf("expected healing event on ws, got %s", string(healRaw))
	}

	// 4. Snapshot publish + /api/state check
	srv.PublishSnapshot(&browser.PageSnapshot{
		URL:      "http://localhost:3000",
		Viewport: browser.Viewport{Name: "desktop", Width: 1440, Height: 900},
		Metrics:  browser.PageMetrics{ViewportWidth: 1440, ViewportHeight: 900, ScrollWidth: 1440},
		Elements: []browser.DOMElement{
			{Index: 1, Tag: "button", Role: "button", Name: "Pay", Text: "Pay", Interactive: true, Visible: true, Box: browser.Rect{X: 10, Y: 10, Width: 80, Height: 36}, LineHeight: 16},
		},
		Screenshot: []byte("fake-png"),
	}, nil)

	stateResp, err := http.Get(baseURL + "/api/state")
	if err != nil {
		t.Fatalf("GET /api/state failed: %v", err)
	}
	defer stateResp.Body.Close()
	var st CockpitState
	if err := json.NewDecoder(stateResp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if st.URL != "http://localhost:3000" || len(st.Boxes) != 1 {
		t.Fatalf("unexpected cockpit state: url=%q boxes=%d", st.URL, len(st.Boxes))
	}
	_ = time.Millisecond
}
