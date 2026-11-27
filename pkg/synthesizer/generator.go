package synthesizer

import (
	"context"
	"fmt"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

// SynthesisResult captures the live execution trace and emitted Playwright TypeScript code.
type SynthesisResult struct {
	URL       string                `json:"url"`
	Story     string                `json:"story"`
	Steps     []RecordedStep        `json:"steps"`
	SpecCode  string                `json:"spec_code"`
	POMCode   string                `json:"pom_code,omitempty"`
	POMClass  string                `json:"pom_class,omitempty"`
	FinalSnap *browser.PageSnapshot `json:"-"`
}

// StepObserver receives live step updates (for Cockpit WebSocket streaming).
type StepObserver func(step RecordedStep, snap *browser.PageSnapshot, grounded *vlm.GroundedAction)

// Synthesize navigates to targetURL, grounds and executes each story step live, and generates Playwright code.
func Synthesize(
	ctx context.Context,
	ctrl browser.Controller,
	grounder *vlm.Client,
	targetURL string,
	story string,
	testName string,
	pomClass string,
	observer StepObserver,
) (*SynthesisResult, error) {
	if err := ctrl.Navigate(ctx, targetURL); err != nil {
		return nil, fmt.Errorf("navigate %s: %w", targetURL, err)
	}

	planned := PlanStory(story)
	if len(planned) == 0 {
		return nil, fmt.Errorf("no actionable steps parsed from story")
	}

	recorded := make([]RecordedStep, 0, len(planned))
	var lastSnap *browser.PageSnapshot

	for _, ps := range planned {
		snap, err := ctrl.Snapshot(ctx)
		if err != nil {
			return nil, fmt.Errorf("snapshot before step %d: %w", ps.Order, err)
		}
		lastSnap = snap

		grounded, err := grounder.GroundStep(ctx, snap, ps.Instruction, ps.Action)
		if err != nil {
			return nil, fmt.Errorf("ground step %d (%s): %w", ps.Order, ps.Instruction, err)
		}

		// Execute live action in headless Chrome to verify state transitions.
		if grounded.Action != "assert_url" {
			if grounded.Target == nil {
				return nil, fmt.Errorf("could not locate UI target for step %d: %q", ps.Order, ps.Instruction)
			}
			cx, cy := grounded.Target.Box.Center()
			switch grounded.Action {
			case "fill":
				val := firstNonEmpty(ps.Value, grounded.Value)
				if err := ctrl.Fill(ctx, cx, cy, grounded.Target.CSSSelector, val); err != nil {
					return nil, fmt.Errorf("execute fill step %d: %w", ps.Order, err)
				}
				grounded.Value = val
			case "select":
				val := firstNonEmpty(ps.Value, grounded.Value)
				if err := ctrl.SelectOption(ctx, grounded.Target.CSSSelector, val); err != nil {
					return nil, fmt.Errorf("execute select step %d: %w", ps.Order, err)
				}
				grounded.Value = val
			case "press":
				key := firstNonEmpty(ps.Value, grounded.Value, "Enter")
				if err := ctrl.Click(ctx, cx, cy); err != nil {
					return nil, err
				}
				if err := ctrl.PressKey(ctx, key); err != nil {
					return nil, err
				}
				grounded.Value = key
			case "hover":
				if err := ctrl.Hover(ctx, cx, cy); err != nil {
					return nil, err
				}
			case "assert_text":
				expected := firstNonEmpty(ps.Value, grounded.Assertion, grounded.Target.Text)
				if expected != "" && !strings.Contains(strings.ToLower(grounded.Target.Text), strings.ToLower(expected)) {
					// Re-verify across full page text in case assertion text is in a sibling/nested container.
					var bodyText string
					_ = ctrl.Evaluate(ctx, "document.body.innerText", &bodyText)
					if !strings.Contains(strings.ToLower(bodyText), strings.ToLower(expected)) {
						return nil, fmt.Errorf("assertion failed at step %d: expected %q on page", ps.Order, expected)
					}
				}
				grounded.Value = expected
			case "assert_visible":
				if !grounded.Target.Visible {
					return nil, fmt.Errorf("assertion failed at step %d: target element is hidden", ps.Order)
				}
			default:
				if err := ctrl.Click(ctx, cx, cy); err != nil {
					return nil, fmt.Errorf("execute click step %d: %w", ps.Order, err)
				}
			}
		} else {
			curURL, err := ctrl.CurrentURL(ctx)
			if err == nil && ps.Value != "" && !strings.Contains(curURL, ps.Value) {
				return nil, fmt.Errorf("URL assertion failed at step %d: %q does not contain %q", ps.Order, curURL, ps.Value)
			}
			grounded.Value = ps.Value
		}

		var ranked browser.DOMElement
		if grounded.Target != nil {
			ranked = *grounded.Target
		}
		bestLoc := BestLocator(ranked, snap.Elements)
		if grounded.Action == "assert_url" {
			bestLoc = RankedLocator{Strategy: StrategyCSS, Expression: "page", Resilience: 1.0}
		}

		rec := RecordedStep{
			Order:        ps.Order,
			Instruction:  ps.Instruction,
			Action:       grounded.Action,
			Value:        firstNonEmpty(grounded.Value, ps.Value),
			Locator:      bestLoc,
			ProviderUsed: grounded.ProviderUsed,
			GIoUScore:    grounded.GIoUScore,
		}
		recorded = append(recorded, rec)

		if observer != nil {
			afterSnap, err := ctrl.Snapshot(ctx)
			if err == nil {
				lastSnap = afterSnap
			}
			observer(rec, lastSnap, grounded)
		}
	}

	if testName == "" {
		testName = story
		if len(testName) > 64 {
			testName = testName[:64]
		}
	}

	specCode := RenderPlaywrightSpec(testName, targetURL, story, recorded, pomClass)
	var pomCode string
	if pomClass != "" {
		pomCode = RenderPageObject(pomClass, recorded)
	}

	return &SynthesisResult{
		URL:       targetURL,
		Story:     story,
		Steps:     recorded,
		SpecCode:  specCode,
		POMCode:   pomCode,
		POMClass:  pomClass,
		FinalSnap: lastSnap,
	}, nil
}
