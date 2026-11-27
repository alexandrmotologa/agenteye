package healer

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// LocatorOccurrence represents a parsed Playwright locator call inside a TypeScript file.
type LocatorOccurrence struct {
	StartOffset int
	EndOffset   int
	Line        int
	Expression  string
}

// ParsedSpecStep holds an executable step parsed from an existing .spec.ts file for failure replay.
type ParsedSpecStep struct {
	Line       int
	Action     string
	Expression string
	Value      string
}

var (
	locatorPrefixRe = regexp.MustCompile(`(?:this\.)?page\.(locator|getByRole|getByTestId|getByText|getByLabel|getByPlaceholder|getByAltText|getByTitle)\s*\(`)
	gotoRe          = regexp.MustCompile(`page\.goto\(\s*(?:'([^']+)'|"([^"]+)"|` + "`([^`]+)`" + `)`)
)

// FindLocatorCalls scans TypeScript source accurately (ignoring strings and comments) for Playwright locator calls.
func FindLocatorCalls(src string) []LocatorOccurrence {
	var out []LocatorOccurrence
	n := len(src)
	i := 0
	line := 1

	for i < n {
		// Track line numbers
		if src[i] == '\n' {
			line++
			i++
			continue
		}
		// Skip line comments
		if i+1 < n && src[i] == '/' && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Skip block comments
		if i+1 < n && src[i] == '/' && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			i += 2
			continue
		}
		// Skip string literals
		if src[i] == '\'' || src[i] == '"' || src[i] == '`' {
			quote := src[i]
			i++
			for i < n && src[i] != quote {
				if src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == '\n' {
					line++
				}
				i++
			}
			i++
			continue
		}

		// Check if a locator call starts at offset i
		if loc := locatorPrefixRe.FindStringIndex(src[i:]); loc != nil && loc[0] == 0 {
			openParenIdx := i + loc[1] - 1
			closeParenIdx := findMatchingParen(src, openParenIdx)
			if closeParenIdx > openParenIdx {
				expr := src[i : closeParenIdx+1]
				out = append(out, LocatorOccurrence{
					StartOffset: i,
					EndOffset:   closeParenIdx + 1,
					Line:        line,
					Expression:  expr,
				})
				// Advance past expression while keeping accurate line count
				for k := i; k <= closeParenIdx; k++ {
					if src[k] == '\n' {
						line++
					}
				}
				i = closeParenIdx + 1
				continue
			}
		}

		i++
	}
	return out
}

func findMatchingParen(src string, openIdx int) int {
	depth := 0
	n := len(src)
	for i := openIdx; i < n; i++ {
		ch := src[i]
		if ch == '\'' || ch == '"' || ch == '`' {
			q := ch
			i++
			for i < n && src[i] != q {
				if src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				i++
			}
			continue
		}
		if ch == '(' {
			depth++
		} else if ch == ')' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// PatchLocatorInSource replaces the failing locator call near targetLine (or matching failedExpr) with newExpr.
func PatchLocatorInSource(src string, targetLine int, failedExpr string, newExpr string) (updated string, oldExpr string, diff string, err error) {
	occs := FindLocatorCalls(src)
	if len(occs) == 0 {
		return "", "", "", fmt.Errorf("no Playwright locator calls found in source")
	}

	var chosen *LocatorOccurrence
	normalizedFail := normalizeWS(failedExpr)

	// Pass 1: exact expression match near targetLine (or anywhere if unique)
	bestDist := 1 << 30
	for i := range occs {
		occ := &occs[i]
		normOcc := normalizeWS(occ.Expression)
		matchesExpr := normalizedFail != "" && (normOcc == normalizedFail || strings.Contains(normOcc, normalizedFail) || strings.Contains(normalizedFail, normOcc))
		if matchesExpr {
			dist := absInt(occ.Line - targetLine)
			if targetLine <= 0 || dist < bestDist {
				bestDist = dist
				chosen = occ
			}
		}
	}

	// Pass 2: closest locator to targetLine if Playwright reported a raw selector substring
	if chosen == nil && targetLine > 0 {
		for i := range occs {
			occ := &occs[i]
			dist := absInt(occ.Line - targetLine)
			if dist <= 2 && dist < bestDist {
				bestDist = dist
				chosen = occ
			}
		}
	}

	if chosen == nil {
		return "", "", "", fmt.Errorf("failed locator %q (line %d) not matched in source", failedExpr, targetLine)
	}

	// Preserve `this.page.` prefix if the original expression used Page Object style.
	replacement := newExpr
	if strings.HasPrefix(chosen.Expression, "this.page.") && strings.HasPrefix(newExpr, "page.") {
		replacement = "this." + newExpr
	}

	updated = src[:chosen.StartOffset] + replacement + src[chosen.EndOffset:]
	diff = buildUnifiedDiff(src, updated, chosen.Line)
	return updated, chosen.Expression, diff, nil
}

// PatchStrictModeInSource appends .first() to an ambiguous locator call when strict mode fails.
func PatchStrictModeInSource(src string, targetLine int, failedExpr string) (updated string, oldExpr string, newExpr string, diff string, err error) {
	occs := FindLocatorCalls(src)
	var chosen *LocatorOccurrence
	normFail := normalizeWS(failedExpr)
	bestDist := 1 << 30
	for i := range occs {
		occ := &occs[i]
		normOcc := normalizeWS(occ.Expression)
		if (normFail != "" && strings.Contains(normOcc, normFail)) || (targetLine > 0 && absInt(occ.Line-targetLine) <= 2) {
			dist := absInt(occ.Line - targetLine)
			if targetLine <= 0 || dist < bestDist {
				bestDist = dist
				chosen = occ
			}
		}
	}
	if chosen == nil {
		return "", "", "", "", fmt.Errorf("strict mode locator not matched near line %d", targetLine)
	}
	if strings.HasSuffix(src[chosen.EndOffset:], ".first()") || strings.Contains(src[chosen.EndOffset:minInt(len(src), chosen.EndOffset+12)], ".first()") {
		return "", "", "", "", fmt.Errorf("locator already uses .first()")
	}
	newExpr = chosen.Expression + ".first()"
	updated = src[:chosen.StartOffset] + newExpr + src[chosen.EndOffset:]
	diff = buildUnifiedDiff(src, updated, chosen.Line)
	return updated, chosen.Expression, newExpr, diff, nil
}

// PatchStabilityWaitInSource inserts an explicit web-first enabled check before an unstable click/fill line.
func PatchStabilityWaitInSource(src string, targetLine int, failedExpr string) (updated string, oldExpr string, newExpr string, diff string, err error) {
	lines := strings.Split(src, "\n")
	if targetLine <= 0 || targetLine > len(lines) {
		return "", "", "", "", fmt.Errorf("invalid target line %d", targetLine)
	}
	occs := FindLocatorCalls(src)
	var chosen *LocatorOccurrence
	for i := range occs {
		if occs[i].Line == targetLine {
			chosen = &occs[i]
			break
		}
	}
	if chosen == nil {
		return "", "", "", "", fmt.Errorf("no locator found at line %d", targetLine)
	}

	line := lines[targetLine-1]
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	waitStmt := fmt.Sprintf("%sawait expect(%s).toBeEnabled();", indent, chosen.Expression)
	if targetLine >= 2 && strings.TrimSpace(lines[targetLine-2]) == strings.TrimSpace(waitStmt) {
		return "", "", "", "", fmt.Errorf("stability wait already present")
	}

	patched := make([]string, 0, len(lines)+1)
	patched = append(patched, lines[:targetLine-1]...)
	patched = append(patched, waitStmt)
	patched = append(patched, lines[targetLine-1:]...)
	updated = strings.Join(patched, "\n")
	diff = buildUnifiedDiff(src, updated, targetLine)
	return updated, chosen.Expression, waitStmt, diff, nil
}

// PatchLocatorInFile reads a TypeScript test file, patches the broken locator, and writes it back atomically.
func PatchLocatorInFile(filePath string, targetLine int, failedExpr string, newExpr string) (oldExpr string, diff string, err error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return "", "", fmt.Errorf("read %s: %w", filePath, err)
	}
	updated, old, udiff, err := PatchLocatorInSource(string(raw), targetLine, failedExpr, newExpr)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filePath, []byte(updated), 0644); err != nil {
		return "", "", fmt.Errorf("write %s: %w", filePath, err)
	}
	return old, udiff, nil
}

// ExtractGotoURL extracts the initial page.goto('...') URL from a TypeScript Playwright spec.
func ExtractGotoURL(src string) string {
	if m := gotoRe.FindStringSubmatch(src); len(m) >= 4 {
		for _, g := range m[1:] {
			if g != "" {
				return g
			}
		}
	}
	return ""
}

// ExtractStepsBeforeLine collects locator actions occurring strictly before stopLine for browser state replay.
func ExtractStepsBeforeLine(src string, stopLine int) []ParsedSpecStep {
	occs := FindLocatorCalls(src)
	var steps []ParsedSpecStep
	lines := strings.Split(src, "\n")

	for _, occ := range occs {
		if stopLine > 0 && occ.Line >= stopLine {
			break
		}
		if occ.Line-1 < 0 || occ.Line-1 >= len(lines) {
			continue
		}
		lineText := lines[occ.Line-1]
		if strings.Contains(lineText, "expect(") {
			continue
		}
		if idx := strings.Index(lineText, ".fill("); idx >= 0 {
			val := extractFirstQuotedArg(lineText[idx+6:])
			steps = append(steps, ParsedSpecStep{Line: occ.Line, Action: "fill", Expression: occ.Expression, Value: val})
		} else if idx := strings.Index(lineText, ".selectOption("); idx >= 0 {
			val := extractFirstQuotedArg(lineText[idx+14:])
			steps = append(steps, ParsedSpecStep{Line: occ.Line, Action: "select", Expression: occ.Expression, Value: val})
		} else if strings.Contains(lineText, ".click(") {
			steps = append(steps, ParsedSpecStep{Line: occ.Line, Action: "click", Expression: occ.Expression})
		}
	}
	return steps
}

func extractFirstQuotedArg(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' || s[i] == '"' {
			q := s[i]
			end := i + 1
			for end < len(s) && s[end] != q {
				if s[end] == '\\' && end+1 < len(s) {
					end += 2
					continue
				}
				end++
			}
			if end < len(s) {
				return s[i+1 : end]
			}
		}
	}
	return ""
}

func buildUnifiedDiff(before, after string, centerLine int) string {
	bLines := strings.Split(before, "\n")
	aLines := strings.Split(after, "\n")
	start := maxInt(0, centerLine-3)
	endB := minInt(len(bLines), centerLine+2)
	endA := minInt(len(aLines), centerLine+2)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", start+1, endB-start, start+1, endA-start))
	for i := start; i < endB; i++ {
		if i < len(aLines) && bLines[i] == aLines[i] {
			sb.WriteString(" " + bLines[i] + "\n")
		} else {
			sb.WriteString("-" + bLines[i] + "\n")
			if i < len(aLines) {
				sb.WriteString("+" + aLines[i] + "\n")
			}
		}
	}
	return sb.String()
}

func normalizeWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
