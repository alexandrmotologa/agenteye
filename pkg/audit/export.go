package audit

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// RouteSlug converts a URL into a safe filesystem directory name for baseline storage.
func RouteSlug(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "default"
	}
	s := strings.Trim(u.Host+u.Path, "/")
	if s == "" {
		return "root"
	}
	replacer := strings.NewReplacer(":", "_", "/", "_", "\\", "_", "?", "_", "&", "_", "=", "_")
	return replacer.Replace(s)
}

// BaselinePath returns the canonical PNG path inside baselineRoot for a URL and viewport.
func BaselinePath(baselineRoot, rawURL string, width, height int) string {
	if baselineRoot == "" {
		baselineRoot = filepath.Join(".agenteye", "baselines")
	}
	return filepath.Join(baselineRoot, RouteSlug(rawURL), fmt.Sprintf("%dx%d.png", width, height))
}

// SaveBaseline writes a viewport screenshot to the managed baseline directory.
func SaveBaseline(baselineRoot, rawURL string, width, height int, pngBytes []byte) (string, error) {
	p := BaselinePath(baselineRoot, rawURL, width, height)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, pngBytes, 0644); err != nil {
		return "", err
	}
	return p, nil
}

// RenderSARIF exports an AuditReport to SARIF v2.1.0 JSON compatible with GitHub Code Scanning.
func RenderSARIF(rep *AuditReport) ([]byte, error) {
	type sarifMsg struct {
		Text string `json:"text"`
	}
	type sarifResult struct {
		RuleID    string   `json:"ruleId"`
		Level     string   `json:"level"`
		Message   sarifMsg `json:"message"`
		Locations []any    `json:"locations,omitempty"`
	}

	results := make([]sarifResult, 0, rep.TotalIssues)
	for _, vr := range rep.Viewports {
		for _, d := range vr.Defects {
			lvl := "warning"
			if d.Severity == "critical" || d.Severity == "high" {
				lvl = "error"
			}
			results = append(results, sarifResult{
				RuleID: string(d.Kind),
				Level:  lvl,
				Message: sarifMsg{
					Text: fmt.Sprintf("[%s %s] %s (%s)", d.Viewport, d.ElementA, d.Message, rep.URL),
				},
			})
		}
	}

	doc := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{
			map[string]any{
				"tool": map[string]any{
					"driver": map[string]any{
						"name":           "agenteye",
						"informationUri": "https://github.com/alexandrmotologa/agenteye",
					},
				},
				"results": results,
			},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

// RenderHTMLReport generates a standalone dark-tech HTML visual audit report.
func RenderHTMLReport(rep *AuditReport) []byte {
	var rows strings.Builder
	for _, vr := range rep.Viewports {
		for _, d := range vr.Defects {
			rows.WriteString(fmt.Sprintf(
				"<tr><td>%s</td><td><code>%s</code></td><td>%s</td><td><code>%s</code></td><td>%s</td></tr>\n",
				html.EscapeString(d.Severity),
				html.EscapeString(string(d.Kind)),
				html.EscapeString(d.Viewport),
				html.EscapeString(d.ElementA),
				html.EscapeString(d.Message),
			))
		}
	}
	if rows.Len() == 0 {
		rows.WriteString(`<tr><td colspan="5">No defects detected across audited viewports.</td></tr>`)
	}

	out := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>agenteye Visual Audit Report</title>
<style>
  body{font-family:system-ui,sans-serif;background:#0b0f17;color:#f3f4f6;margin:0;padding:32px}
  .wrap{max-width:1080px;margin:0 auto}
  h1{font-size:22px;margin:0 0 8px}
  .meta{color:#9ca3af;font-size:13px;margin-bottom:20px}
  table{width:100%%;border-collapse:collapse;background:#111827;border:1px solid #1f2937}
  th,td{text-align:left;padding:10px 12px;border-bottom:1px solid #1f2937;font-size:13px}
  th{color:#9ca3af;font-weight:500}
  code{font-family:ui-monospace,monospace;color:#38bdf8}
</style>
</head>
<body>
<div class="wrap">
  <h1>agenteye Visual Audit Report</h1>
  <div class="meta">URL: <code>%s</code> · Viewports: %d · Total Defects: <strong>%d</strong></div>
  <table>
    <thead><tr><th>Severity</th><th>Kind</th><th>Viewport</th><th>Selector</th><th>Message</th></tr></thead>
    <tbody>%s</tbody>
  </table>
</div>
</body>
</html>`, html.EscapeString(rep.URL), len(rep.Viewports), rep.TotalIssues, rows.String())
	return []byte(out)
}
