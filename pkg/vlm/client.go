package vlm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// Client orchestrates multimodal VLM inference and deterministic semantic grounding.
type Client struct {
	cfg        Config
	httpClient *http.Client
}

// NewClient creates a VLM grounding client resolving defaults from environment variables.
func NewClient(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 45 * time.Second
	}
	if cfg.Provider == "" {
		cfg.Provider = ProviderAuto
	}
	if cfg.APIKey == "" {
		switch cfg.Provider {
		case ProviderAnthropic:
			cfg.APIKey = os.Getenv("ANTHROPIC_API_KEY")
		case ProviderOpenAI:
			cfg.APIKey = os.Getenv("OPENAI_API_KEY")
		case ProviderAuto:
			if k := os.Getenv("ANTHROPIC_API_KEY"); k != "" {
				cfg.Provider = ProviderAnthropic
				cfg.APIKey = k
			} else if k := os.Getenv("OPENAI_API_KEY"); k != "" {
				cfg.Provider = ProviderOpenAI
				cfg.APIKey = k
			} else if h := os.Getenv("OLLAMA_HOST"); h != "" || os.Getenv("AGENTEYE_OLLAMA_MODEL") != "" {
				cfg.Provider = ProviderOllama
			} else {
				cfg.Provider = ProviderHeuristic
			}
		}
	}

	if cfg.Provider == ProviderOllama && cfg.Endpoint == "" {
		cfg.Endpoint = os.Getenv("OLLAMA_HOST")
		if cfg.Endpoint == "" {
			cfg.Endpoint = "http://127.0.0.1:11434"
		}
	}
	if cfg.Provider == ProviderAnthropic && cfg.Endpoint == "" {
		cfg.Endpoint = "https://api.anthropic.com/v1/messages"
	}
	if cfg.Provider == ProviderOpenAI && cfg.Endpoint == "" {
		cfg.Endpoint = "https://api.openai.com/v1/chat/completions"
	}

	if cfg.Model == "" {
		switch cfg.Provider {
		case ProviderOllama:
			cfg.Model = firstNonEmpty(os.Getenv("AGENTEYE_OLLAMA_MODEL"), "qwen2.5vl:7b")
		case ProviderAnthropic:
			cfg.Model = "claude-3-5-sonnet-20241022"
		case ProviderOpenAI:
			cfg.Model = "gpt-4o"
		}
	}

	return &Client{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: cfg.Timeout},
	}
}

// ActiveProvider returns the resolved provider name.
func (c *Client) ActiveProvider() Provider {
	return c.cfg.Provider
}

// GroundStep resolves a natural language step onto a live PageSnapshot element.
func (c *Client) GroundStep(ctx context.Context, snap *browser.PageSnapshot, instruction string, actionHint string) (*GroundedAction, error) {
	if c.cfg.Provider == ProviderHeuristic {
		return GroundHeuristic(instruction, actionHint, snap), nil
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
	prompt := BuildGroundingPrompt(instruction, effectiveSnap)
	if c.cfg.UseSoM && len(imgBytes) > 0 {
		if annotated, err := RenderSetOfMark(imgBytes, effectiveSnap.Elements); err == nil {
			imgBytes = annotated
		}
	}

	rawText, err := c.callVisionModel(ctx, prompt, imgBytes)
	if err != nil {
		// Graceful fallback to semantic heuristic if model endpoint is unreachable
		fb := GroundHeuristic(instruction, actionHint, snap)
		fb.Reasoning = fmt.Sprintf("VLM error (%v); fallback heuristic used", err)
		return fb, nil
	}

	parsed, err := ParseActionResponse(rawText)
	if err != nil {
		fb := GroundHeuristic(instruction, actionHint, snap)
		fb.Reasoning = fmt.Sprintf("VLM parse fallback (%v)", err)
		return fb, nil
	}

	return c.alignPrediction(instruction, actionHint, parsed, snap), nil
}

// RelocateElement visually finds a moved/restyled element after a Playwright locator failure.
func (c *Client) RelocateElement(ctx context.Context, snap *browser.PageSnapshot, failedLocator string, oldContext string) (*GroundedAction, error) {
	if c.cfg.Provider == ProviderHeuristic {
		query := strings.TrimSpace(oldContext + " " + cleanLocatorKeywords(failedLocator))
		res := GroundHeuristic(query, "click", snap)
		res.Reasoning = "relocated using accessibility/semantic fingerprint similarity"
		return res, nil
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
	prompt := BuildRelocationPrompt(failedLocator, oldContext, effectiveSnap)
	if c.cfg.UseSoM && len(imgBytes) > 0 {
		if annotated, err := RenderSetOfMark(imgBytes, effectiveSnap.Elements); err == nil {
			imgBytes = annotated
		}
	}

	rawText, err := c.callVisionModel(ctx, prompt, imgBytes)
	if err != nil {
		query := strings.TrimSpace(oldContext + " " + cleanLocatorKeywords(failedLocator))
		res := GroundHeuristic(query, "click", snap)
		res.Reasoning = fmt.Sprintf("VLM relocation fallback (%v)", err)
		return res, nil
	}

	parsed, err := ParseActionResponse(rawText)
	if err != nil {
		query := strings.TrimSpace(oldContext + " " + cleanLocatorKeywords(failedLocator))
		return GroundHeuristic(query, "click", snap), nil
	}
	return c.alignPrediction(failedLocator, "click", parsed, snap), nil
}

func (c *Client) alignPrediction(instruction, actionHint string, parsed *RawVLMOutput, snap *browser.PageSnapshot) *GroundedAction {
	var target *browser.DOMElement
	var predBox browser.Rect
	giouScore := 0.0

	if box, ok := NormalizedToPixel(parsed.BBox, snap.Viewport.Width, snap.Viewport.Height); ok {
		predBox = box
		target, giouScore = MatchByGIoU(predBox, snap.Elements)
	}

	// If SoM ID is specified and GIoU was weak or bbox absent, use SoM index directly.
	if parsed.SoMID > 0 && (target == nil || giouScore < 0.15) {
		for i := range snap.Elements {
			if snap.Elements[i].Index == parsed.SoMID {
				target = &snap.Elements[i]
				if predBox.Area() > 0 {
					giouScore = GIoU(predBox, target.Box)
				} else {
					predBox = target.Box
					giouScore = 1.0
				}
				break
			}
		}
	}

	if target == nil {
		fb := GroundHeuristic(instruction, actionHint, snap)
		fb.Reasoning = "VLM prediction missed visible DOM; fallback semantic grounding used"
		return fb
	}

	action := firstNonEmpty(parsed.Action, actionHint, "click")
	conf := 0.5 + 0.5*maxFloat(0, giouScore)
	return &GroundedAction{
		Instruction:  instruction,
		Action:       action,
		Value:        parsed.Value,
		Assertion:    parsed.Assertion,
		Target:       target,
		SoMID:        target.Index,
		PredictedBox: predBox,
		GIoUScore:    giouScore,
		Confidence:   conf,
		Reasoning:    parsed.Reasoning,
		ProviderUsed: string(c.cfg.Provider),
	}
}

func (c *Client) callVisionModel(ctx context.Context, prompt string, imgBytes []byte) (string, error) {
	b64 := base64.StdEncoding.EncodeToString(imgBytes)

	switch c.cfg.Provider {
	case ProviderOllama:
		body := map[string]any{
			"model":  c.cfg.Model,
			"stream": false,
			"messages": []map[string]any{
				{
					"role":    "user",
					"content": prompt,
					"images":  []string{b64},
				},
			},
		}
		var resp struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if err := c.postJSON(ctx, strings.TrimRight(c.cfg.Endpoint, "/")+"/api/chat", nil, body, &resp); err != nil {
			return "", err
		}
		return resp.Message.Content, nil

	case ProviderAnthropic:
		headers := map[string]string{
			"x-api-key":         c.cfg.APIKey,
			"anthropic-version": "2023-06-01",
		}
		body := map[string]any{
			"model":      c.cfg.Model,
			"max_tokens": 512,
			"messages": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{
							"type": "image",
							"source": map[string]string{
								"type":       "base64",
								"media_type": "image/png",
								"data":       b64,
							},
						},
						{
							"type": "text",
							"text": prompt,
						},
					},
				},
			},
		}
		var resp struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := c.postJSON(ctx, c.cfg.Endpoint, headers, body, &resp); err != nil {
			return "", err
		}
		if len(resp.Content) == 0 {
			return "", fmt.Errorf("empty anthropic response")
		}
		return resp.Content[0].Text, nil

	case ProviderOpenAI:
		headers := map[string]string{
			"Authorization": "Bearer " + c.cfg.APIKey,
		}
		body := map[string]any{
			"model":      c.cfg.Model,
			"max_tokens": 512,
			"messages": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{
							"type": "text",
							"text": prompt,
						},
						{
							"type": "image_url",
							"image_url": map[string]string{
								"url": "data:image/png;base64," + b64,
							},
						},
					},
				},
			},
		}
		var resp struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := c.postJSON(ctx, c.cfg.Endpoint, headers, body, &resp); err != nil {
			return "", err
		}
		if len(resp.Choices) == 0 {
			return "", fmt.Errorf("empty openai response")
		}
		return resp.Choices[0].Message.Content, nil
	}

	return "", fmt.Errorf("unsupported provider %q", c.cfg.Provider)
}

func (c *Client) postJSON(ctx context.Context, url string, headers map[string]string, payload any, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, truncateStr(string(respBytes), 240))
	}
	return json.Unmarshal(respBytes, out)
}

func cleanLocatorKeywords(loc string) string {
	replacer := strings.NewReplacer(
		"page.", " ", "getByRole", " ", "getByTestId", " ", "getByText", " ",
		"getByLabel", " ", "getByPlaceholder", " ", "locator", " ",
		"(", " ", ")", " ", "{", " ", "}", " ", "[", " ", "]", " ",
		"'", " ", "\"", " ", "name:", " ", "data-testid=", " ",
		"#", " ", ".", " ", "_", " ", "-", " ", "=", " ",
	)
	return strings.TrimSpace(replacer.Replace(loc))
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
