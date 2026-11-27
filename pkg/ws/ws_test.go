package ws

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWebSocketRoundTripAndLargePayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Upgrade(w, r)
		if err != nil {
			t.Errorf("Upgrade failed: %v", err)
			return
		}
		defer conn.Close()

		for {
			op, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteFrame(op, msg); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, wsURL)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Small text message
	if err := client.WriteText([]byte("hello agenteye")); err != nil {
		t.Fatalf("WriteText failed: %v", err)
	}
	op, got, err := client.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage failed: %v", err)
	}
	if op != OpText || string(got) != "hello agenteye" {
		t.Fatalf("unexpected echo: op=%d msg=%q", op, string(got))
	}

	// Extended 64-bit length payload (> 70 KB) simulating base64 CDP screenshot
	large := bytes.Repeat([]byte("A"), 75*1024)
	if err := client.WriteText(large); err != nil {
		t.Fatalf("WriteText large failed: %v", err)
	}
	op, got, err = client.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage large failed: %v", err)
	}
	if op != OpText || !bytes.Equal(got, large) {
		t.Fatalf("large payload mismatch: got %d bytes, want %d", len(got), len(large))
	}
}
