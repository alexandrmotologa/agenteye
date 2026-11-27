package synthesizer

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// LocatorStrategy classifies the Playwright locator family.
type LocatorStrategy string

const (
	StrategyRole        LocatorStrategy = "Role"
	StrategyTestID      LocatorStrategy = "TestId"
	StrategyLabel       LocatorStrategy = "Label"
	StrategyPlaceholder LocatorStrategy = "Placeholder"
	StrategyText        LocatorStrategy = "Text"
	StrategyCSS         LocatorStrategy = "CSS"
	StrategyXPath       LocatorStrategy = "XPath"
)

// RankedLocator represents a candidate Playwright locator scored for resilience.
type RankedLocator struct {
	Strategy       LocatorStrategy `json:"strategy"`
	Expression     string          `json:"expression"`
	Resilience     float64         `json:"resilience"`
	Uniqueness     float64         `json:"uniqueness"`
	SemanticPurity float64         `json:"semantic_purity"`
	DepthPenalty   float64         `json:"depth_penalty"`
}

// ScoreAndRankLocators generates and ranks Playwright locators for target using:
// R(L) = w1*Uniqueness(L) + w2*SemanticPurity(L) - w3*Depth(L)
func ScoreAndRankLocators(target browser.DOMElement, pageElements []browser.DOMElement) []RankedLocator {
	const (
		w1 = 0.45
		w2 = 0.45
		w3 = 0.10
	)

	var candidates []RankedLocator

	// 1. Accessibility Role + Name (highest semantic purity)
	if isPlaywrightRole(target.Role) {
		accName := firstNonEmpty(target.AriaLabel, target.Name, target.Text)
		if accName != "" && len(accName) <= 80 {
			expr := fmt.Sprintf("page.getByRole('%s', { name: %s })", target.Role, tsQuote(accName))
			u := uniquenessByRoleName(target.Role, accName, pageElements)
			candidates = append(candidates, RankedLocator{
				Strategy:       StrategyRole,
				Expression:     expr,
				Uniqueness:     u,
				SemanticPurity: 1.0,
				DepthPenalty:   0.0,
			})
		}
	}

	// 2. data-testid
	if target.TestID != "" {
		expr := fmt.Sprintf("page.getByTestId(%s)", tsQuote(target.TestID))
		u := uniquenessByField(pageElements, func(e browser.DOMElement) bool { return e.TestID == target.TestID })
		candidates = append(candidates, RankedLocator{
			Strategy:       StrategyTestID,
			Expression:     expr,
			Uniqueness:     u,
			SemanticPurity: 0.92,
			DepthPenalty:   0.02,
		})
	}

	// 3. Label (for inputs/selects)
	if (target.Tag == "input" || target.Tag == "textarea" || target.Tag == "select") && target.Name != "" && target.Name != target.Placeholder {
		expr := fmt.Sprintf("page.getByLabel(%s)", tsQuote(target.Name))
		u := uniquenessByField(pageElements, func(e browser.DOMElement) bool { return e.Name == target.Name })
		candidates = append(candidates, RankedLocator{
			Strategy:       StrategyLabel,
			Expression:     expr,
			Uniqueness:     u,
			SemanticPurity: 0.90,
			DepthPenalty:   0.02,
		})
	}

	// 4. Placeholder
	if target.Placeholder != "" {
		expr := fmt.Sprintf("page.getByPlaceholder(%s)", tsQuote(target.Placeholder))
		u := uniquenessByField(pageElements, func(e browser.DOMElement) bool { return e.Placeholder == target.Placeholder })
		candidates = append(candidates, RankedLocator{
			Strategy:       StrategyPlaceholder,
			Expression:     expr,
			Uniqueness:     u,
			SemanticPurity: 0.85,
			DepthPenalty:   0.03,
		})
	}

	// 5. Visible Text
	if target.Text != "" && len(target.Text) <= 80 {
		expr := fmt.Sprintf("page.getByText(%s, { exact: true })", tsQuote(target.Text))
		u := uniquenessByField(pageElements, func(e browser.DOMElement) bool { return e.Text == target.Text })
		candidates = append(candidates, RankedLocator{
			Strategy:       StrategyText,
			Expression:     expr,
			Uniqueness:     u,
			SemanticPurity: 0.78,
			DepthPenalty:   0.04,
		})
	}

	// 6. CSS Selector
	if target.CSSSelector != "" {
		expr := fmt.Sprintf("page.locator(%s)", tsQuote(target.CSSSelector))
		u := uniquenessByField(pageElements, func(e browser.DOMElement) bool { return e.CSSSelector == target.CSSSelector })
		purity := 0.55
		if strings.HasPrefix(target.CSSSelector, "#") {
			purity = 0.72
		} else if strings.Contains(target.CSSSelector, "nth-of-type") || strings.Contains(target.CSSSelector, "nth-child") {
			purity = 0.25
		}
		depthNorm := math.Min(1.0, float64(target.Depth)/12.0)
		candidates = append(candidates, RankedLocator{
			Strategy:       StrategyCSS,
			Expression:     expr,
			Uniqueness:     u,
			SemanticPurity: purity,
			DepthPenalty:   depthNorm,
		})
	}

	// 7. XPath fallback
	if target.XPath != "" {
		expr := fmt.Sprintf("page.locator(%s)", tsQuote("xpath="+target.XPath))
		depthNorm := math.Min(1.0, float64(target.Depth)/10.0)
		candidates = append(candidates, RankedLocator{
			Strategy:       StrategyXPath,
			Expression:     expr,
			Uniqueness:     0.8,
			SemanticPurity: 0.20,
			DepthPenalty:   depthNorm,
		})
	}

	for i := range candidates {
		c := &candidates[i]
		score := w1*c.Uniqueness + w2*c.SemanticPurity - w3*c.DepthPenalty
		c.Resilience = math.Round(math.Max(0, math.Min(1.0, score))*100) / 100
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].Resilience > candidates[j].Resilience
	})
	return candidates
}

// BestLocator returns the highest-scoring Playwright locator for target.
func BestLocator(target browser.DOMElement, pageElements []browser.DOMElement) RankedLocator {
	ranked := ScoreAndRankLocators(target, pageElements)
	if len(ranked) == 0 {
		return RankedLocator{
			Strategy:   StrategyCSS,
			Expression: fmt.Sprintf("page.locator(%s)", tsQuote(target.Tag)),
			Resilience: 0.1,
		}
	}
	return ranked[0]
}

func uniquenessByRoleName(role, name string, elements []browser.DOMElement) float64 {
	return uniquenessByField(elements, func(e browser.DOMElement) bool {
		if e.Role != role {
			return false
		}
		en := firstNonEmpty(e.AriaLabel, e.Name, e.Text)
		return strings.EqualFold(en, name)
	})
}

func uniquenessByField(elements []browser.DOMElement, match func(browser.DOMElement) bool) float64 {
	if len(elements) == 0 {
		return 1.0
	}
	count := 0
	for _, e := range elements {
		if match(e) {
			count++
		}
	}
	if count <= 1 {
		return 1.0
	}
	return 1.0 / float64(count)
}

func isPlaywrightRole(role string) bool {
	switch role {
	case "button", "link", "textbox", "checkbox", "radio", "combobox", "tab", "menuitem", "heading", "switch":
		return true
	default:
		return false
	}
}

func tsQuote(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	escaped = strings.ReplaceAll(escaped, "\n", `\n`)
	return "'" + escaped + "'"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
