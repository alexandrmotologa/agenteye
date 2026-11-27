package vlm

import (
	"math"
	"regexp"
	"strings"
	"unicode"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "on": true, "in": true, "to": true,
	"for": true, "of": true, "and": true, "with": true, "as": true, "into": true,
	"click": true, "tap": true, "press": true, "select": true, "fill": true,
	"type": true, "enter": true, "input": true, "verify": true, "check": true,
	"assert": true, "see": true, "button": true, "field": true, "box": true,
	"link": true, "item": true, "element": true, "that": true, "is": true,
}

var quotedValueRe = regexp.MustCompile(`["']([^"']+)["']`)

// GroundHeuristic resolves a natural-language step against live DOM elements without external API calls.
func GroundHeuristic(instruction string, actionHint string, snap *browser.PageSnapshot) *GroundedAction {
	action := inferActionFromText(instruction, actionHint)
	value := extractActionValue(instruction, action)
	queryTokens := meaningfulTokens(stripQuoted(instruction))
	rawTokens := meaningfulTokens(instruction)
	if len(queryTokens) == 0 {
		queryTokens = rawTokens
	}

	// If filling a value and we have quoted text, avoid matching the value itself as the field label.
	if action == "fill" && value != "" {
		withoutVal := strings.ReplaceAll(strings.ToLower(instruction), strings.ToLower(value), " ")
		t := meaningfulTokens(withoutVal)
		if len(t) > 0 {
			queryTokens = t
		}
	}

	var bestEl *browser.DOMElement
	bestScore := -1.0

	for i := range snap.Elements {
		el := &snap.Elements[i]
		if !el.Visible || el.Box.Area() <= 0 {
			continue
		}
		score := scoreCandidate(el, action, queryTokens, instruction)
		if score > bestScore {
			bestScore = score
			bestEl = el
		}
	}

	if bestEl == nil {
		return &GroundedAction{
			Instruction:  instruction,
			Action:       action,
			Value:        value,
			Assertion:    value,
			Confidence:   0,
			ProviderUsed: string(ProviderHeuristic),
			Reasoning:    "no visible DOM element matched instruction",
		}
	}

	conf := math.Min(0.98, math.Max(0.25, bestScore/10.0))
	giou := 1.0
	return &GroundedAction{
		Instruction:  instruction,
		Action:       action,
		Value:        value,
		Assertion:    firstNonEmpty(value, bestEl.Text),
		Target:       bestEl,
		SoMID:        bestEl.Index,
		PredictedBox: bestEl.Box,
		GIoUScore:    giou,
		Confidence:   math.Round(conf*100) / 100,
		ProviderUsed: string(ProviderHeuristic),
		Reasoning:    "matched via semantic token overlap and ARIA role scoring",
	}
}

func scoreCandidate(el *browser.DOMElement, action string, queryTokens []string, fullInstruction string) float64 {
	score := 0.0

	// Role alignment bonus
	switch action {
	case "fill":
		if el.Tag == "input" || el.Tag == "textarea" || el.Role == "textbox" {
			if el.InputType != "submit" && el.InputType != "button" && el.InputType != "checkbox" {
				score += 3.5
			}
		} else {
			score -= 2.5
		}
	case "select":
		if el.Tag == "select" || el.Role == "combobox" {
			score += 4.0
		} else {
			score -= 2.0
		}
	case "click", "hover":
		if el.Interactive {
			score += 2.5
		}
		if el.Tag == "button" || el.Role == "button" || el.Tag == "a" || el.Role == "link" {
			score += 1.2
		}
	case "assert_text", "assert_visible":
		if el.Text != "" || el.Name != "" {
			score += 1.5
		}
	}

	fields := []struct {
		text   string
		weight float64
	}{
		{el.TestID, 3.2},
		{el.AriaLabel, 3.0},
		{el.Placeholder, 3.0},
		{el.Name, 2.8},
		{el.ID, 2.2},
		{el.Text, 2.4},
		{el.Classes, 0.8},
	}

	instrLower := strings.ToLower(fullInstruction)
	for _, f := range fields {
		if f.text == "" {
			continue
		}
		fl := strings.ToLower(f.text)
		if strings.Contains(instrLower, fl) && len(fl) >= 3 {
			score += f.weight * 1.8
		}
		fTokens := meaningfulTokens(fl)
		for _, qt := range queryTokens {
			for _, ft := range fTokens {
				switch {
				case qt == ft:
					score += f.weight * 1.4
				case strings.HasPrefix(ft, qt) || strings.HasPrefix(qt, ft):
					if len(qt) >= 3 && len(ft) >= 3 {
						score += f.weight * 0.9
					}
				case strings.Contains(ft, qt) || strings.Contains(qt, ft):
					if len(qt) >= 4 && len(ft) >= 4 {
						score += f.weight * 0.6
					}
				}
			}
		}
	}

	// Penalize disabled nodes
	if el.Disabled {
		score -= 2.0
	}
	return score
}

func inferActionFromText(instruction, hint string) string {
	if hint != "" {
		return hint
	}
	low := strings.ToLower(instruction)
	switch {
	case strings.Contains(low, "verify") || strings.Contains(low, "assert") || strings.Contains(low, "check that") || strings.Contains(low, "confirm"):
		if strings.Contains(low, "url") {
			return "assert_url"
		}
		return "assert_text"
	case strings.Contains(low, "select ") || strings.Contains(low, "choose "):
		return "select"
	case strings.Contains(low, "fill ") || strings.Contains(low, "type ") || strings.Contains(low, "enter ") || strings.Contains(low, "apply promo") || strings.Contains(low, "apply coupon"):
		return "fill"
	case strings.Contains(low, "press "):
		return "press"
	case strings.Contains(low, "hover "):
		return "hover"
	default:
		return "click"
	}
}

func extractActionValue(instruction, action string) string {
	if m := quotedValueRe.FindStringSubmatch(instruction); len(m) == 2 {
		return m[1]
	}
	low := strings.ToLower(instruction)
	for _, marker := range []string{" with ", " as ", " code ", " to "} {
		if idx := strings.Index(low, marker); idx >= 0 {
			rest := strings.TrimSpace(instruction[idx+len(marker):])
			fields := strings.Fields(rest)
			if len(fields) > 0 && (action == "fill" || action == "select" || action == "press") {
				return strings.Trim(fields[0], ",.;")
			}
			if action == "assert_text" && rest != "" {
				return strings.Trim(rest, ". ")
			}
		}
	}
	// Detect uppercase promo/token codes like SAVE20
	for _, f := range strings.Fields(instruction) {
		clean := strings.Trim(f, ",.;:\"'")
		if len(clean) >= 4 && isUpperAlphaNum(clean) {
			return clean
		}
	}
	return ""
}

func isUpperAlphaNum(s string) bool {
	hasLetter := false
	hasDigit := false
	for _, r := range s {
		if unicode.IsUpper(r) {
			hasLetter = true
		} else if unicode.IsDigit(r) {
			hasDigit = true
		} else {
			return false
		}
	}
	return hasLetter && hasDigit
}

func stripQuoted(s string) string {
	return quotedValueRe.ReplaceAllString(s, " ")
}

func meaningfulTokens(s string) []string {
	parts := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) <= 1 || stopWords[p] {
			continue
		}
		out = append(out, p)
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
