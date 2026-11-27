package browser

import (
	"context"
	"time"
)

// Viewport defines browser dimensions and device scale factor.
type Viewport struct {
	Name   string  `json:"name,omitempty"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale,omitempty"`
	Mobile bool    `json:"mobile,omitempty"`
}

// Rect represents a screen-space bounding rectangle in CSS pixels.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Center returns the midpoint (cx, cy) of the rectangle.
func (r Rect) Center() (float64, float64) {
	return r.X + r.Width/2.0, r.Y + r.Height/2.0
}

// Area returns the area of the rectangle in square CSS pixels.
func (r Rect) Area() float64 {
	if r.Width <= 0 || r.Height <= 0 {
		return 0
	}
	return r.Width * r.Height
}

// DOMElement holds geometric, semantic, and CSS layout telemetry for a live DOM node.
type DOMElement struct {
	Index           int     `json:"index"`
	Tag             string  `json:"tag"`
	ID              string  `json:"id,omitempty"`
	TestID          string  `json:"test_id,omitempty"`
	Role            string  `json:"role,omitempty"`
	Name            string  `json:"name,omitempty"`
	Text            string  `json:"text,omitempty"`
	AriaLabel       string  `json:"aria_label,omitempty"`
	Placeholder     string  `json:"placeholder,omitempty"`
	InputType       string  `json:"input_type,omitempty"`
	Href            string  `json:"href,omitempty"`
	Value           string  `json:"value,omitempty"`
	Classes         string  `json:"classes,omitempty"`
	CSSSelector     string  `json:"css_selector"`
	XPath           string  `json:"xpath"`
	Depth           int     `json:"depth"`
	Box             Rect    `json:"box"`
	Interactive     bool    `json:"interactive"`
	Visible         bool    `json:"visible"`
	Disabled        bool    `json:"disabled,omitempty"`
	LineHeight      float64 `json:"line_height"`
	FontSize        float64 `json:"font_size"`
	PaddingV        float64 `json:"padding_v"`
	ScrollWidth     float64 `json:"scroll_width"`
	ClientWidth     float64 `json:"client_width"`
	ScrollHeight    float64 `json:"scroll_height"`
	ClientHeight    float64 `json:"client_height"`
	WhiteSpace      string  `json:"white_space,omitempty"`
	OverflowX       string  `json:"overflow_x,omitempty"`
	TextOverflow    string  `json:"text_overflow,omitempty"`
	TextColor       string  `json:"text_color,omitempty"`
	BackgroundColor string  `json:"background_color,omitempty"`
}

// PageMetrics captures viewport-level overflow and document dimensions.
type PageMetrics struct {
	URL            string  `json:"url"`
	Title          string  `json:"title"`
	ViewportWidth  float64 `json:"viewport_width"`
	ViewportHeight float64 `json:"viewport_height"`
	ScrollWidth    float64 `json:"scroll_width"`
	ScrollHeight   float64 `json:"scroll_height"`
}

// RuntimeIssue captures a console error, uncaught JS exception, or failed HTTP response (>=400).
type RuntimeIssue struct {
	Kind      string `json:"kind"` // console_error | js_exception | network_error
	Message   string `json:"message"`
	URL       string `json:"url,omitempty"`
	Status    int    `json:"status,omitempty"`
	Timestamp string `json:"timestamp"`
}

// PageSnapshot combines visual capture, DOM elements, runtime issues, and capture latency.
type PageSnapshot struct {
	URL           string         `json:"url"`
	Title         string         `json:"title"`
	Viewport      Viewport       `json:"viewport"`
	Metrics       PageMetrics    `json:"metrics"`
	Elements      []DOMElement   `json:"elements"`
	RuntimeIssues []RuntimeIssue `json:"runtime_issues,omitempty"`
	Screenshot    []byte         `json:"-"`
	Format        string         `json:"format"`
	CapturedAt    time.Time      `json:"captured_at"`
	CaptureTime   time.Duration  `json:"capture_time"`
}

// LaunchOptions configures Chrome/Chromium startup or remote CDP attachment.
type LaunchOptions struct {
	BinaryPath       string
	CDPURL           string
	Headless         bool
	Viewport         Viewport
	Timeout          time.Duration
	StorageStatePath string
}

// Controller defines the browser automation surface used by VLM, audit, and healer packages.
type Controller interface {
	Navigate(ctx context.Context, url string) error
	SetViewport(ctx context.Context, vp Viewport) error
	Snapshot(ctx context.Context) (*PageSnapshot, error)
	CaptureScreenshot(ctx context.Context, format string, quality int) ([]byte, time.Duration, error)
	ExtractDOM(ctx context.Context) (*PageMetrics, []DOMElement, error)
	DrainRuntimeIssues() []RuntimeIssue
	Click(ctx context.Context, x, y float64) error
	Fill(ctx context.Context, x, y float64, selector, text string) error
	TypeText(ctx context.Context, text string) error
	SelectOption(ctx context.Context, selector, value string) error
	PressKey(ctx context.Context, key string) error
	Hover(ctx context.Context, x, y float64) error
	Evaluate(ctx context.Context, expr string, out any) error
	CurrentURL(ctx context.Context) (string, error)
	Close() error
}
