package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// CaptureScreenshot grabs the current viewport via CDP Page.captureScreenshot and measures latency.
func (c *CDPClient) CaptureScreenshot(ctx context.Context, format string, quality int) ([]byte, time.Duration, error) {
	if format == "" {
		format = "png"
	}
	params := map[string]any{
		"format":      format,
		"fromSurface": true,
	}
	if format == "jpeg" {
		if quality <= 0 || quality > 100 {
			quality = 80
		}
		params["quality"] = quality
	}

	start := time.Now()
	var res struct {
		Data string `json:"data"`
	}
	if err := c.Call(ctx, "Page.captureScreenshot", params, &res); err != nil {
		return nil, 0, fmt.Errorf("captureScreenshot: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return nil, 0, fmt.Errorf("decode screenshot base64: %w", err)
	}
	return raw, time.Since(start), nil
}

// StartScreencast streams compressed JPEG frames from Chrome to onFrame for the live Cockpit canvas.
func (c *CDPClient) StartScreencast(ctx context.Context, maxWidth, maxHeight, quality int, onFrame func(jpegBytes []byte)) error {
	if maxWidth <= 0 {
		maxWidth = 1280
	}
	if maxHeight <= 0 {
		maxHeight = 800
	}
	if quality <= 0 {
		quality = 70
	}

	c.Subscribe("Page.screencastFrame", func(_ string, params json.RawMessage) {
		var frame struct {
			Data      string `json:"data"`
			SessionID int    `json:"sessionId"`
		}
		if err := json.Unmarshal(params, &frame); err != nil {
			return
		}
		// Acknowledge immediately so Chrome keeps pushing frames.
		ackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = c.Call(ackCtx, "Page.screencastFrameAck", map[string]any{
			"sessionId": frame.SessionID,
		}, nil)
		cancel()

		if decoded, err := base64.StdEncoding.DecodeString(frame.Data); err == nil && onFrame != nil {
			onFrame(decoded)
		}
	})

	return c.Call(ctx, "Page.startScreencast", map[string]any{
		"format":        "jpeg",
		"quality":       quality,
		"maxWidth":      maxWidth,
		"maxHeight":     maxHeight,
		"everyNthFrame": 1,
	}, nil)
}

// StopScreencast stops live frame streaming.
func (c *CDPClient) StopScreencast(ctx context.Context) error {
	return c.Call(ctx, "Page.stopScreencast", nil, nil)
}

// Snapshot captures both DOM/layout telemetry and a PNG screenshot in one operation.
func (c *CDPClient) Snapshot(ctx context.Context) (*PageSnapshot, error) {
	metrics, elems, err := c.ExtractDOM(ctx)
	if err != nil {
		return nil, err
	}
	imgBytes, latency, err := c.CaptureScreenshot(ctx, "png", 0)
	if err != nil {
		return nil, err
	}
	return &PageSnapshot{
		URL:           metrics.URL,
		Title:         metrics.Title,
		Viewport:      c.viewport,
		Metrics:       *metrics,
		Elements:      elems,
		RuntimeIssues: c.DrainRuntimeIssues(),
		Screenshot:    imgBytes,
		Format:        "png",
		CapturedAt:    time.Now().UTC(),
		CaptureTime:   latency,
	}, nil
}
