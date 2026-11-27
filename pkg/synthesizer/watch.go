package synthesizer

import (
	"fmt"
	"sync"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// WatchRecorder converts live browser user interactions into ranked Playwright RecordedSteps.
type WatchRecorder struct {
	mu       sync.Mutex
	startURL string
	testName string
	pomClass string
	steps    []RecordedStep
}

// NewWatchRecorder creates a live recorder session.
func NewWatchRecorder(startURL, testName, pomClass string) *WatchRecorder {
	if testName == "" {
		testName = "Recorded user journey"
	}
	return &WatchRecorder{
		startURL: startURL,
		testName: testName,
		pomClass: pomClass,
	}
}

// Record converts a WatchEvent and current page elements into a ranked RecordedStep.
func (w *WatchRecorder) Record(evt browser.WatchEvent, pageElements []browser.DOMElement) RecordedStep {
	w.mu.Lock()
	defer w.mu.Unlock()

	best := BestLocator(evt.Target, pageElements)
	label := firstNonEmpty(evt.Target.Name, evt.Target.Text, evt.Target.Placeholder, evt.Target.CSSSelector)
	instr := fmt.Sprintf("%s %s", evt.Action, label)
	if evt.Value != "" {
		instr = fmt.Sprintf("%s %q on %s", evt.Action, evt.Value, label)
	}

	step := RecordedStep{
		Order:        len(w.steps) + 1,
		Instruction:  instr,
		Action:       evt.Action,
		Value:        evt.Value,
		Locator:      best,
		ProviderUsed: "watch",
		GIoUScore:    1.0,
	}
	w.steps = append(w.steps, step)
	return step
}

// RenderSpec emits the complete Playwright TypeScript test accumulated so far.
func (w *WatchRecorder) RenderSpec() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return RenderPlaywrightSpec(w.testName, w.startURL, "Recorded interactively via agenteye watch", w.steps, w.pomClass)
}

// Steps returns a snapshot of recorded steps.
func (w *WatchRecorder) Steps() []RecordedStep {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]RecordedStep, len(w.steps))
	copy(out, w.steps)
	return out
}
