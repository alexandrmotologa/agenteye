package synthesizer

import (
	"strings"
	"testing"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

func TestLocatorResilienceScoringAndStoryPlanner(t *testing.T) {
	elems := []browser.DOMElement{
		{
			Index:       1,
			Tag:         "button",
			Role:        "button",
			Name:        "Checkout",
			Text:        "Checkout",
			TestID:      "checkout-btn",
			CSSSelector: "div > div > div > button:nth-of-type(3)",
			XPath:       "/html/body/div[1]/div[2]/div[1]/button[3]",
			Depth:       8,
		},
	}

	ranked := ScoreAndRankLocators(elems[0], elems)
	if len(ranked) < 4 {
		t.Fatalf("expected >=4 ranked strategies, got %d", len(ranked))
	}
	if ranked[0].Strategy != StrategyRole {
		t.Fatalf("expected Role strategy first, got %s (resilience=%.2f)", ranked[0].Strategy, ranked[0].Resilience)
	}
	if ranked[0].Resilience < 0.85 {
		t.Fatalf("expected Role resilience >= 0.85, got %.2f", ranked[0].Resilience)
	}
	for _, r := range ranked {
		if r.Strategy == StrategyCSS && r.Resilience >= ranked[0].Resilience {
			t.Fatalf("CSS nth-of-type should score below Role: css=%.2f role=%.2f", r.Resilience, ranked[0].Resilience)
		}
	}

	steps := PlanStory(`Enter "SAVE20" in promo code, click Apply Discount, and verify total shows "$80"`)
	if len(steps) != 3 {
		t.Fatalf("expected 3 planned steps, got %d: %+v", len(steps), steps)
	}
	if steps[0].Action != "fill" || steps[0].Value != "SAVE20" {
		t.Fatalf("unexpected step 0: %+v", steps[0])
	}
	if steps[1].Action != "click" {
		t.Fatalf("unexpected step 1: %+v", steps[1])
	}
	if steps[2].Action != "assert_text" || steps[2].Value != "$80" {
		t.Fatalf("unexpected step 2: %+v", steps[2])
	}

	spec := RenderPlaywrightSpec("Checkout flow", "http://localhost:3000", "promo checkout", []RecordedStep{
		{Order: 1, Instruction: steps[0].Instruction, Action: "fill", Value: "SAVE20", Locator: ranked[0]},
	}, "CheckoutPage")
	if !strings.Contains(spec, "new CheckoutPage(page)") {
		t.Fatalf("expected POM invocation in spec:\n%s", spec)
	}
}
