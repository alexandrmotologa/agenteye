package audit

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// DefectKind categorizes visual layout regressions detected on a live viewport.
type DefectKind string

const (
	DefectTextWrap            DefectKind = "text_wrapping"
	DefectElementOverlap      DefectKind = "element_overlap"
	DefectTextTruncation      DefectKind = "text_truncation"
	DefectViewportOverflow    DefectKind = "viewport_overflow"
	DefectHorizontalScroll    DefectKind = "horizontal_page_overflow"
	DefectZeroSizeInteractive DefectKind = "zero_size_interactive"
	DefectWCAGContrast        DefectKind = "wcag_contrast"
	DefectConsoleError        DefectKind = "console_error"
	DefectNetworkError        DefectKind = "network_error"
)

// VisualDefect describes a concrete geometric or CSS invariant violation.
type VisualDefect struct {
	Kind        DefectKind   `json:"kind"`
	Severity    string       `json:"severity"`
	Viewport    string       `json:"viewport"`
	Message     string       `json:"message"`
	ElementA    string       `json:"element_a"`
	ElementB    string       `json:"element_b,omitempty"`
	BoxA        browser.Rect `json:"box_a"`
	BoxB        browser.Rect `json:"box_b,omitempty"`
	MetricValue float64      `json:"metric_value,omitempty"`
}

// ViewportReport summarizes defects detected at one screen resolution.
type ViewportReport struct {
	Viewport  browser.Viewport `json:"viewport"`
	URL       string           `json:"url"`
	Defects   []VisualDefect   `json:"defects"`
	CaptureMs int64            `json:"capture_ms"`
	Elements  int              `json:"elements_checked"`
}

// AuditReport aggregates multi-viewport audit findings.
type AuditReport struct {
	URL         string           `json:"url"`
	AuditedAt   time.Time        `json:"audited_at"`
	TotalIssues int              `json:"total_issues"`
	Viewports   []ViewportReport `json:"viewports"`
}

// AuditSnapshot inspects a single PageSnapshot for visual layout defects.
func AuditSnapshot(snap *browser.PageSnapshot) ViewportReport {
	vpName := snap.Viewport.Name
	if vpName == "" {
		vpName = fmt.Sprintf("%dx%d", snap.Viewport.Width, snap.Viewport.Height)
	}
	var defects []VisualDefect

	// 1. Document-level horizontal overflow
	if snap.Metrics.ScrollWidth > snap.Metrics.ViewportWidth+2 {
		defects = append(defects, VisualDefect{
			Kind:        DefectHorizontalScroll,
			Severity:    "high",
			Viewport:    vpName,
			Message:     fmt.Sprintf("Document scrollWidth (%.0fpx) exceeds viewport width (%.0fpx)", snap.Metrics.ScrollWidth, snap.Metrics.ViewportWidth),
			ElementA:    "document.documentElement",
			BoxA:        browser.Rect{X: 0, Y: 0, Width: snap.Metrics.ScrollWidth, Height: snap.Metrics.ViewportHeight},
			MetricValue: snap.Metrics.ScrollWidth - snap.Metrics.ViewportWidth,
		})
	}

	interactive := make([]browser.DOMElement, 0, len(snap.Elements))
	for _, el := range snap.Elements {
		if !el.Visible {
			continue
		}

		// 2. Zero-area interactive controls
		if el.Interactive && (el.Box.Width < 2 || el.Box.Height < 2) {
			defects = append(defects, VisualDefect{
				Kind:     DefectZeroSizeInteractive,
				Severity: "high",
				Viewport: vpName,
				Message:  fmt.Sprintf("Interactive <%s> %q has collapsed bounds (%.1fx%.1f)", el.Tag, el.Name, el.Box.Width, el.Box.Height),
				ElementA: el.CSSSelector,
				BoxA:     el.Box,
			})
			continue
		}

		// 3. Text wrapping invariant on actionable controls: H_content(e) > 1.4 * h_line(e)
		if isSingleLineActionable(el) && el.Text != "" && el.LineHeight > 0 {
			padV := el.PaddingV
			if padV == 0 {
				// Fallback allowance when PaddingV wasn't provided by synthetic snapshots
				padV = 16
			}
			contentHeight := el.Box.Height - padV
			if contentHeight > 1.4*el.LineHeight+2 {
				defects = append(defects, VisualDefect{
					Kind:        DefectTextWrap,
					Severity:    "high",
					Viewport:    vpName,
					Message:     fmt.Sprintf("Actionable <%s> %q wraps text (content %.1fpx vs line-height %.1fpx)", el.Tag, el.Name, contentHeight, el.LineHeight),
					ElementA:    el.CSSSelector,
					BoxA:        el.Box,
					MetricValue: contentHeight / el.LineHeight,
				})
			}
		}

		// 4. Text truncation / clipping inside fixed-width controls
		if isSingleLineActionable(el) && el.ClientWidth > 0 && el.ScrollWidth > el.ClientWidth+3 {
			if el.OverflowX == "hidden" || el.OverflowX == "clip" || el.TextOverflow == "ellipsis" {
				defects = append(defects, VisualDefect{
					Kind:        DefectTextTruncation,
					Severity:    "medium",
					Viewport:    vpName,
					Message:     fmt.Sprintf("Element <%s> %q clips label (scrollWidth %.0fpx > clientWidth %.0fpx)", el.Tag, el.Name, el.ScrollWidth, el.ClientWidth),
					ElementA:    el.CSSSelector,
					BoxA:        el.Box,
					MetricValue: el.ScrollWidth - el.ClientWidth,
				})
			}
		}

		// 5. Element extends outside horizontal viewport bounds
		if el.Interactive && (el.Box.X < -2 || el.Box.X+el.Box.Width > snap.Metrics.ViewportWidth+2) {
			defects = append(defects, VisualDefect{
				Kind:     DefectViewportOverflow,
				Severity: "high",
				Viewport: vpName,
				Message:  fmt.Sprintf("Interactive <%s> %q overflows viewport edge [%.0f..%.0f] (vw=%.0f)", el.Tag, el.Name, el.Box.X, el.Box.X+el.Box.Width, snap.Metrics.ViewportWidth),
				ElementA: el.CSSSelector,
				BoxA:     el.Box,
			})
		}

		// 5b. WCAG 2.1 contrast check when opaque foreground & background CSS colors are present
		if el.Text != "" && el.TextColor != "" && el.BackgroundColor != "" {
			if ratio, ok := ComputeCSSContrast(el.TextColor, el.BackgroundColor); ok {
				threshold := 4.5
				if el.FontSize >= 24.0 {
					threshold = 3.0
				}
				if ratio < threshold {
					defects = append(defects, VisualDefect{
						Kind:        DefectWCAGContrast,
						Severity:    "medium",
						Viewport:    vpName,
						Message:     fmt.Sprintf("Low WCAG contrast %.2f:1 (min %.1f:1) on <%s> %q", ratio, threshold, el.Tag, firstLabel(el)),
						ElementA:    el.CSSSelector,
						BoxA:        el.Box,
						MetricValue: math.Round(ratio*100) / 100,
					})
				}
			}
		}

		if el.Interactive && el.Box.Area() > 0 {
			interactive = append(interactive, el)
		}
	}

	// 5c. Runtime console, JS exception, and HTTP >= 400 telemetry captured via CDP
	for _, ri := range snap.RuntimeIssues {
		kind := DefectConsoleError
		sev := "high"
		if ri.Kind == "network_error" {
			kind = DefectNetworkError
		}
		defects = append(defects, VisualDefect{
			Kind:        kind,
			Severity:    sev,
			Viewport:    vpName,
			Message:     fmt.Sprintf("%s: %s (%s)", ri.Kind, ri.Message, ri.URL),
			ElementA:    ri.URL,
			MetricValue: float64(ri.Status),
		})
	}

	// 6. Pairwise interactive element overlap: |B(ei) ∩ B(ej)| / min(|B(ei)|, |B(ej)|) > 0.05
	for i := 0; i < len(interactive); i++ {
		for j := i + 1; j < len(interactive); j++ {
			a, b := interactive[i], interactive[j]
			if isAncestorOrSame(a, b) {
				continue
			}
			ratio := overlapRatio(a.Box, b.Box)
			if ratio > 0.05 {
				defects = append(defects, VisualDefect{
					Kind:        DefectElementOverlap,
					Severity:    "critical",
					Viewport:    vpName,
					Message:     fmt.Sprintf("Interactive elements %q and %q overlap by %.1f%%", firstLabel(a), firstLabel(b), ratio*100),
					ElementA:    a.CSSSelector,
					ElementB:    b.CSSSelector,
					BoxA:        a.Box,
					BoxB:        b.Box,
					MetricValue: math.Round(ratio*1000) / 1000,
				})
			}
		}
	}

	return ViewportReport{
		Viewport:  snap.Viewport,
		URL:       snap.URL,
		Defects:   defects,
		CaptureMs: snap.CaptureTime.Milliseconds(),
		Elements:  len(snap.Elements),
	}
}

// AuditViewports navigates to targetURL and evaluates visual invariants across all provided viewports.
func AuditViewports(ctx context.Context, ctrl browser.Controller, targetURL string, viewports []browser.Viewport) (*AuditReport, error) {
	if len(viewports) == 0 {
		viewports = []browser.Viewport{
			{Name: "mobile", Width: 390, Height: 844, Scale: 2, Mobile: true},
			{Name: "desktop", Width: 1440, Height: 900, Scale: 1, Mobile: false},
			{Name: "wide", Width: 1920, Height: 1080, Scale: 1, Mobile: false},
		}
	}

	if err := ctrl.Navigate(ctx, targetURL); err != nil {
		return nil, err
	}

	report := &AuditReport{
		URL:       targetURL,
		AuditedAt: time.Now().UTC(),
		Viewports: make([]ViewportReport, 0, len(viewports)),
	}

	for _, vp := range viewports {
		if err := ctrl.SetViewport(ctx, vp); err != nil {
			return nil, fmt.Errorf("set viewport %dx%d: %w", vp.Width, vp.Height, err)
		}
		time.Sleep(120 * time.Millisecond)
		snap, err := ctrl.Snapshot(ctx)
		if err != nil {
			return nil, fmt.Errorf("snapshot %dx%d: %w", vp.Width, vp.Height, err)
		}
		vr := AuditSnapshot(snap)
		report.TotalIssues += len(vr.Defects)
		report.Viewports = append(report.Viewports, vr)
	}

	return report, nil
}

func isSingleLineActionable(el browser.DOMElement) bool {
	if el.Tag == "button" || el.Role == "button" || el.Role == "tab" || el.Role == "menuitem" {
		return true
	}
	if el.Tag == "input" && (el.InputType == "submit" || el.InputType == "button") {
		return true
	}
	if strings.Contains(el.Classes, "badge") || strings.Contains(el.Classes, "tab") || strings.Contains(el.Classes, "btn") {
		return true
	}
	return false
}

func isAncestorOrSame(a, b browser.DOMElement) bool {
	if a.XPath == b.XPath {
		return true
	}
	if a.XPath != "" && b.XPath != "" {
		if strings.HasPrefix(b.XPath, a.XPath+"/") || strings.HasPrefix(a.XPath, b.XPath+"/") {
			return true
		}
	}
	return false
}

func overlapRatio(a, b browser.Rect) float64 {
	x0 := math.Max(a.X, b.X)
	y0 := math.Max(a.Y, b.Y)
	x1 := math.Min(a.X+a.Width, b.X+b.Width)
	y1 := math.Min(a.Y+a.Height, b.Y+b.Height)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	inter := (x1 - x0) * (y1 - y0)
	minArea := math.Min(a.Area(), b.Area())
	if minArea <= 0 {
		return 0
	}
	return inter / minArea
}

func firstLabel(el browser.DOMElement) string {
	if el.Name != "" {
		return el.Name
	}
	if el.Text != "" {
		return el.Text
	}
	return el.CSSSelector
}

// ComputeCSSContrast parses CSS rgb()/rgba() strings and computes WCAG 2.1 contrast ratio.
// Returns ok=false if either color is missing or transparent (alpha < 0.85).
func ComputeCSSContrast(fgCSS, bgCSS string) (float64, bool) {
	fr, fg, fb, fa, ok1 := parseCSSColor(fgCSS)
	br, bg, bb, ba, ok2 := parseCSSColor(bgCSS)
	if !ok1 || !ok2 || fa < 0.85 || ba < 0.85 {
		return 0, false
	}
	l1 := relativeLuminance(fr, fg, fb)
	l2 := relativeLuminance(br, bg, bb)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05), true
}

func parseCSSColor(s string) (r, g, b, a float64, ok bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	var inner string
	switch {
	case strings.HasPrefix(s, "rgba(") && strings.HasSuffix(s, ")"):
		inner = strings.TrimSuffix(strings.TrimPrefix(s, "rgba("), ")")
	case strings.HasPrefix(s, "rgb(") && strings.HasSuffix(s, ")"):
		inner = strings.TrimSuffix(strings.TrimPrefix(s, "rgb("), ")")
	default:
		return 0, 0, 0, 0, false
	}
	parts := strings.Split(inner, ",")
	if len(parts) < 3 {
		return 0, 0, 0, 0, false
	}
	var err error
	r, err = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	g, err = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	b, err = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	a = 1.0
	if len(parts) >= 4 {
		a, err = strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
		if err != nil {
			return 0, 0, 0, 0, false
		}
	}
	return r, g, b, a, true
}

func relativeLuminance(r8, g8, b8 float64) float64 {
	norm := func(c float64) float64 {
		v := c / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*norm(r8) + 0.7152*norm(g8) + 0.0722*norm(b8)
}
