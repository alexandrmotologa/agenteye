package vlm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// NextStepDecision represents one closed-loop VLM decision based on the current live page.
type NextStepDecision struct {
	Done        bool      `json:"done"`
	Instruction string    `json:"instruction"`
	Action      string    `json:"action"`
	SoMID       int       `json:"som_id,omitempty"`
	BBox        []float64 `json:"bbox,omitempty"`
	Value       string    `json:"value,omitempty"`
	Assertion   string    `json:"assertion,omitempty"`
	Reasoning   string    `json:"reasoning,omitempty"`
}

// PlanNextStep asks a multimodal VLM for the single next action given the goal, history, and live viewport.
func (c *Client) PlanNextStep(ctx context.Context, snap *browser.PageSnapshot, goal string, completedSteps []string) (*NextStepDecision, *GroundedAction, error) {
	if c.cfg.Provider == ProviderHeuristic {
		return nil, nil, fmt.Errorf("adaptive closed-loop requires an active VLM provider (ollama, anthropic, or openai)")
	}

	imgBytes := snap.Screenshot
	effectiveSnap := snap
	if c.cfg.Provider == ProviderAnthropic || c.cfg.Provider == ProviderOpenAI {
		scrubbedElems, scrubbedImg := ScrubSnapshotForCloudVLM(snap, imgBytes)
		imgBytes = scrubbedImg
		snapCopy := *snap
		snapCopy.Elements = scrubbedElems
		effectiveSnap = &snapCopy
	}

	prompt := buildAdaptiveStepPrompt(goal, completedSteps, effectiveSnap)
	if c.cfg.UseSoM && len(imgBytes) > 0 {
		if annotated, err := RenderSetOfMark(imgBytes, effectiveSnap.Elements); err == nil {
			imgBytes = annotated
		}
	}

	raw, err := c.callVisionModel(ctx, prompt, imgBytes)
	if err != nil {
		return nil, nil, err
	}

	cleaned := strings.TrimSpace(raw)
	if m := jsonFenceRegex.FindStringSubmatch(cleaned); len(m) == 2 {
		cleaned = strings.TrimSpace(m[1])
	}
	start := strings.Index(cleaned, "{")
	end := strings.LastIndex(cleaned, "}")
	if start < 0 || end <= start {
		return nil, nil, fmt.Errorf("invalid adaptive VLM JSON: %q", truncateStr(cleaned, 160))
	}

	var dec NextStepDecision
	if err := json.Unmarshal([]byte(cleaned[start:end+1]), &dec); err != nil {
		return nil, nil, err
	}
	if dec.Done {
		return &dec, nil, nil
	}

	parsed := &RawVLMOutput{
		Action:    dec.Action,
		SoMID:     dec.SoMID,
		BBox:      dec.BBox,
		Value:     dec.Value,
		Assertion: dec.Assertion,
		Reasoning: dec.Reasoning,
	}
	grounded := c.alignPrediction(dec.Instruction, dec.Action, parsed, snap)
	return &dec, grounded, nil
}

func buildAdaptiveStepPrompt(goal string, completed []string, snap *browser.PageSnapshot) string {
	var sb strings.Builder
	sb.WriteString("You are an autonomous browser QA agent operating in a closed loop.\n")
	sb.WriteString(fmt.Sprintf("Overall Goal: %q\n", goal))
	sb.WriteString(fmt.Sprintf("Current URL: %s\n", snap.URL))
	if len(completed) > 0 {
		sb.WriteString("Completed Steps:\n")
		for i, s := range completed {
			sb.WriteString(fmt.Sprintf("  %d. %s\n", i+1, s))
		}
	}
	sb.WriteString("\nVisible Interactive Elements:\n")
	count := 0
	for _, el := range snap.Elements {
		if !el.Visible {
			continue
		}
		lbl := el.Name
		if lbl == "" {
			lbl = el.Text
		}
		sb.WriteString(fmt.Sprintf("[%d] <%s> role=%q name=%q box=[%.0f,%.0f,%.0f,%.0f]\n",
			el.Index, el.Tag, el.Role, lbl, el.Box.X, el.Box.Y, el.Box.Width, el.Box.Height))
		count++
		if count >= 80 {
			break
		}
	}
	sb.WriteString("\nDecide ONLY the next single action (handle cookie banners/modals if blocking, or set done=true when goal is verified).\n")
	sb.WriteString(`Respond ONLY with JSON: {"done":false,"instruction":"short description","action":"click|fill|select|press|assert_text|assert_url","som_id":1,"bbox":[x0,y0,x1,y1],"value":"","assertion":"","reasoning":""}`)
	return sb.String()
}
