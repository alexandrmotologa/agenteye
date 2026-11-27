package synthesizer

import (
	"context"
	"fmt"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

// SynthesizeAdaptive runs a closed-loop Observe->Think->Act cycle when an active VLM is configured,
// falling back to deterministic multi-step planning in heuristic mode.
func SynthesizeAdaptive(
	ctx context.Context,
	ctrl browser.Controller,
	grounder *vlm.Client,
	targetURL string,
	story string,
	testName string,
	pomClass string,
	maxSteps int,
	observer StepObserver,
) (*SynthesisResult, error) {
	if grounder.ActiveProvider() == vlm.ProviderHeuristic {
		return Synthesize(ctx, ctrl, grounder, targetURL, story, testName, pomClass, observer)
	}
	if maxSteps <= 0 {
		maxSteps = 12
	}
	if err := ctrl.Navigate(ctx, targetURL); err != nil {
		return nil, fmt.Errorf("navigate %s: %w", targetURL, err)
	}

	var completed []string
	var recorded []RecordedStep
	var lastSnap *browser.PageSnapshot

	for stepNum := 1; stepNum <= maxSteps; stepNum++ {
		snap, err := ctrl.Snapshot(ctx)
		if err != nil {
			return nil, err
		}
		lastSnap = snap

		dec, grounded, err := grounder.PlanNextStep(ctx, snap, story, completed)
		if err != nil {
			return Synthesize(ctx, ctrl, grounder, targetURL, story, testName, pomClass, observer)
		}
		if dec.Done {
			break
		}
		if grounded == nil || (grounded.Action != "assert_url" && grounded.Target == nil) {
			break
		}

		if grounded.Action != "assert_url" {
			cx, cy := grounded.Target.Box.Center()
			switch grounded.Action {
			case "fill":
				_ = ctrl.Fill(ctx, cx, cy, grounded.Target.CSSSelector, dec.Value)
			case "select":
				_ = ctrl.SelectOption(ctx, grounded.Target.CSSSelector, dec.Value)
			case "press":
				_ = ctrl.Click(ctx, cx, cy)
				_ = ctrl.PressKey(ctx, firstNonEmpty(dec.Value, "Enter"))
			case "assert_text":
				expected := firstNonEmpty(dec.Assertion, dec.Value)
				var bodyText string
				_ = ctrl.Evaluate(ctx, "document.body.innerText", &bodyText)
				if expected != "" && !strings.Contains(strings.ToLower(bodyText), strings.ToLower(expected)) {
					return nil, fmt.Errorf("adaptive assertion failed: %q missing", expected)
				}
			default:
				_ = ctrl.Click(ctx, cx, cy)
			}
		}

		var targetEl browser.DOMElement
		if grounded.Target != nil {
			targetEl = *grounded.Target
		}
		bestLoc := BestLocator(targetEl, snap.Elements)
		rec := RecordedStep{
			Order:        stepNum,
			Instruction:  firstNonEmpty(dec.Instruction, dec.Reasoning),
			Action:       grounded.Action,
			Value:        firstNonEmpty(dec.Value, dec.Assertion),
			Locator:      bestLoc,
			ProviderUsed: grounded.ProviderUsed,
			GIoUScore:    grounded.GIoUScore,
		}
		recorded = append(recorded, rec)
		completed = append(completed, rec.Instruction)

		if observer != nil {
			afterSnap, _ := ctrl.Snapshot(ctx)
			if afterSnap != nil {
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
