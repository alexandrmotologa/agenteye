package vlm

import (
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
)

// Provider identifies the vision-language or local grounding backend.
type Provider string

const (
	ProviderAuto      Provider = "auto"
	ProviderOllama    Provider = "ollama"
	ProviderAnthropic Provider = "anthropic"
	ProviderOpenAI    Provider = "openai"
	ProviderHeuristic Provider = "heuristic"
)

// Config configures multimodal VLM API access and grounding behavior.
type Config struct {
	Provider Provider      `json:"provider"`
	Model    string        `json:"model"`
	Endpoint string        `json:"endpoint"`
	APIKey   string        `json:"-"`
	Timeout  time.Duration `json:"timeout"`
	UseSoM   bool          `json:"use_som"`
}

// NormalizedBox represents predicted coordinates [x0, y0, x1, y1] on either 0..1 or 0..1000 scale.
type NormalizedBox struct {
	X0 float64 `json:"x0"`
	Y0 float64 `json:"y0"`
	X1 float64 `json:"x1"`
	Y1 float64 `json:"x1_alias,omitempty"`
}

// RawVLMOutput captures structured model predictions before DOM GIoU alignment.
type RawVLMOutput struct {
	Action    string    `json:"action"`
	SoMID     int       `json:"som_id,omitempty"`
	BBox      []float64 `json:"bbox,omitempty"`
	Value     string    `json:"value,omitempty"`
	Assertion string    `json:"assertion,omitempty"`
	Reasoning string    `json:"reasoning,omitempty"`
}

// GroundedAction represents a resolved browser action anchored to a real DOM node via GIoU/SoM.
type GroundedAction struct {
	Instruction  string              `json:"instruction"`
	Action       string              `json:"action"`
	Value        string              `json:"value,omitempty"`
	Assertion    string              `json:"assertion,omitempty"`
	Target       *browser.DOMElement `json:"target,omitempty"`
	SoMID        int                 `json:"som_id,omitempty"`
	PredictedBox browser.Rect        `json:"predicted_box"`
	GIoUScore    float64             `json:"giou_score"`
	Confidence   float64             `json:"confidence"`
	Reasoning    string              `json:"reasoning,omitempty"`
	ProviderUsed string              `json:"provider_used"`
}

// PlannedStep represents one atomic step extracted from a natural language story.
type PlannedStep struct {
	Order       int    `json:"order"`
	Action      string `json:"action"`
	Instruction string `json:"instruction"`
	TargetHint  string `json:"target_hint,omitempty"`
	Value       string `json:"value,omitempty"`
}
