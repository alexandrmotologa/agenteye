package vlm

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"regexp"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

var (
	secretTokenRe = regexp.MustCompile(`(?i)(?:sk-[a-z0-9]{16,}|gh[pousr]_[a-z0-9]{16,}|bearer\s+[a-z0-9._-]{16,}|\b\d{4}[- ]?\d{4}[- ]?\d{4}[- ]?\d{4}\b)`)
	emailMaskRe   = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)
)

// ScrubSnapshotForCloudVLM redacts sensitive inputs (passwords, tokens, PII) from DOM metadata and screenshots
// before sending payloads to external cloud vision models.
func ScrubSnapshotForCloudVLM(snap *browser.PageSnapshot, imgBytes []byte) ([]browser.DOMElement, []byte) {
	if snap == nil {
		return nil, imgBytes
	}
	cleaned := make([]browser.DOMElement, len(snap.Elements))
	var sensitiveBoxes []browser.Rect

	for i, el := range snap.Elements {
		copyEl := el
		if isSensitiveElement(copyEl) {
			copyEl.Value = "[REDACTED]"
			if copyEl.Text != "" && (copyEl.Tag == "input" || copyEl.Tag == "textarea") {
				copyEl.Text = "[REDACTED]"
			}
			if copyEl.Visible && copyEl.Box.Area() > 0 {
				sensitiveBoxes = append(sensitiveBoxes, copyEl.Box)
			}
		} else {
			copyEl.Value = scrubString(copyEl.Value)
			copyEl.Text = scrubString(copyEl.Text)
			copyEl.Name = scrubString(copyEl.Name)
		}
		cleaned[i] = copyEl
	}

	if len(sensitiveBoxes) == 0 || len(imgBytes) == 0 {
		return cleaned, imgBytes
	}

	src, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return cleaned, imgBytes
	}
	b := src.Bounds()
	canvas := image.NewRGBA(b)
	draw.Draw(canvas, b, src, b.Min, draw.Src)

	maskColor := color.RGBA{R: 15, G: 23, B: 42, A: 255}
	for _, box := range sensitiveBoxes {
		x0 := clampInt(int(box.X), b.Min.X, b.Max.X-1)
		y0 := clampInt(int(box.Y), b.Min.Y, b.Max.Y-1)
		x1 := clampInt(int(box.X+box.Width), b.Min.X, b.Max.X-1)
		y1 := clampInt(int(box.Y+box.Height), b.Min.Y, b.Max.Y-1)
		fillRect(canvas, x0, y0, x1, y1, maskColor)
	}

	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return cleaned, imgBytes
	}
	return cleaned, out.Bytes()
}

func isSensitiveElement(el browser.DOMElement) bool {
	if strings.EqualFold(el.InputType, "password") {
		return true
	}
	low := strings.ToLower(el.Name + " " + el.ID + " " + el.TestID + " " + el.Placeholder + " " + el.Classes)
	for _, kw := range []string{"password", "passwd", "secret", "api-key", "apikey", "token", "cvv", "ssn", "credit-card", "card-number", "sensitive"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func scrubString(s string) string {
	if s == "" {
		return s
	}
	s = secretTokenRe.ReplaceAllString(s, "[REDACTED_TOKEN]")
	s = emailMaskRe.ReplaceAllString(s, "[REDACTED_EMAIL]")
	return s
}
