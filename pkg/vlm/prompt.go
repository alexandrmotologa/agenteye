package vlm

import (
	"fmt"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// BuildGroundingPrompt builds the multimodal prompt with Set-of-Mark element metadata.
func BuildGroundingPrompt(instruction string, snap *browser.PageSnapshot) string {
	var sb strings.Builder
	sb.WriteString("You are a multimodal browser automation grounding agent.\n")
	sb.WriteString("Given the annotated viewport screenshot (numbered Set-of-Mark boxes) and candidate DOM elements, ")
	sb.WriteString("select the exact UI element for the requested user step.\n\n")
	sb.WriteString(fmt.Sprintf("URL: %s\n", snap.URL))
	sb.WriteString(fmt.Sprintf("Viewport: %dx%d\n", snap.Viewport.Width, snap.Viewport.Height))
	sb.WriteString(fmt.Sprintf("Requested Step: %q\n\n", instruction))
	sb.WriteString("Candidate Elements (id | tag | role | accessible_name | box[x,y,w,h]):\n")

	limit := 0
	for _, el := range snap.Elements {
		if !el.Visible {
			continue
		}
		label := el.Name
		if label == "" {
			label = el.Text
		}
		if len(label) > 64 {
			label = label[:64]
		}
		sb.WriteString(fmt.Sprintf("[%d] <%s> role=%q name=%q placeholder=%q testid=%q box=[%.0f,%.0f,%.0f,%.0f]\n",
			el.Index, el.Tag, el.Role, label, el.Placeholder, el.TestID,
			el.Box.X, el.Box.Y, el.Box.Width, el.Box.Height))
		limit++
		if limit >= 80 {
			break
		}
	}

	sb.WriteString("\nRespond ONLY with valid JSON in this exact schema:\n")
	sb.WriteString(`{"action":"click|fill|select|press|hover|assert_text|assert_visible","som_id":1,"bbox":[x0,y0,x1,y1],"value":"","assertion":"","reasoning":""}`)
	sb.WriteString("\nNote: bbox uses normalized 0..1000 coordinates [x0, y0, x1, y1].")
	return sb.String()
}

// BuildRelocationPrompt creates a prompt for visually locating a broken selector on a mutated page.
func BuildRelocationPrompt(failedLocator string, previousContext string, snap *browser.PageSnapshot) string {
	var sb strings.Builder
	sb.WriteString("You are an autonomous Playwright self-healing agent.\n")
	sb.WriteString("A Playwright test failed because the target selector no longer matches on the updated UI.\n")
	sb.WriteString(fmt.Sprintf("Failed Locator: %s\n", failedLocator))
	if previousContext != "" {
		sb.WriteString(fmt.Sprintf("Previous Element Context: %s\n", previousContext))
	}
	sb.WriteString(fmt.Sprintf("Current Page URL: %s\n\n", snap.URL))
	sb.WriteString("Inspect the screenshot and candidate elements to find the relocated or restyled element.\n")
	sb.WriteString("Candidate Elements:\n")

	count := 0
	for _, el := range snap.Elements {
		if !el.Visible || !el.Interactive {
			continue
		}
		label := el.Name
		if label == "" {
			label = el.Text
		}
		sb.WriteString(fmt.Sprintf("[%d] <%s> role=%q name=%q testid=%q id=%q box=[%.0f,%.0f,%.0f,%.0f]\n",
			el.Index, el.Tag, el.Role, label, el.TestID, el.ID,
			el.Box.X, el.Box.Y, el.Box.Width, el.Box.Height))
		count++
		if count >= 80 {
			break
		}
	}

	sb.WriteString("\nRespond ONLY with valid JSON:\n")
	sb.WriteString(`{"action":"click","som_id":1,"bbox":[x0,y0,x1,y1],"reasoning":"explanation of what moved or changed"}`)
	return sb.String()
}

// BuildStoryPlanPrompt prompts an LLM/VLM to break a natural language story into atomic steps.
func BuildStoryPlanPrompt(story string) string {
	return fmt.Sprintf(`Break the following end-to-end test story into sequential atomic browser steps.
Story: %q

Allowed actions: click, fill, select, press, hover, assert_text, assert_visible, assert_url.
Respond ONLY with a JSON array of objects:
[{"order":1,"action":"fill","instruction":"Enter promo code SAVE20","target_hint":"promo code","value":"SAVE20"}]`, story)
}
