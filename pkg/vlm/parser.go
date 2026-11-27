package vlm

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	jsonFenceRegex = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)\\s*```")
	qwenBoxRegex   = regexp.MustCompile(`\((\d+(?:\.\d+)?)\s*,\s*(\d+(?:\.\d+)?)\)\s*,\s*\((\d+(?:\.\d+)?)\s*,\s*(\d+(?:\.\d+)?)\)`)
	bracketBoxRe   = regexp.MustCompile(`\[\s*(\d+(?:\.\d+)?)\s*,\s*(\d+(?:\.\d+)?)\s*,\s*(\d+(?:\.\d+)?)\s*,\s*(\d+(?:\.\d+)?)\s*\]`)
)

// ParseActionResponse extracts structured RawVLMOutput from JSON or Qwen-style bounding box responses.
func ParseActionResponse(raw string) (*RawVLMOutput, error) {
	cleaned := strings.TrimSpace(raw)
	if m := jsonFenceRegex.FindStringSubmatch(cleaned); len(m) == 2 {
		cleaned = strings.TrimSpace(m[1])
	}

	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			candidate := cleaned[start : end+1]
			var out RawVLMOutput
			if err := json.Unmarshal([]byte(candidate), &out); err == nil {
				return &out, nil
			}
		}
	}

	// Fallback: parse raw Qwen2.5-VL coordinate tokens e.g. (120,400),(280,450) or [120,400,280,450]
	if m := qwenBoxRegex.FindStringSubmatch(cleaned); len(m) == 5 {
		bbox := parseFloatSlice(m[1:])
		return &RawVLMOutput{Action: "click", BBox: bbox, Reasoning: "parsed qwen tuple box"}, nil
	}
	if m := bracketBoxRe.FindStringSubmatch(cleaned); len(m) == 5 {
		bbox := parseFloatSlice(m[1:])
		return &RawVLMOutput{Action: "click", BBox: bbox, Reasoning: "parsed bracket box"}, nil
	}

	return nil, fmt.Errorf("could not parse VLM grounding output: %q", truncateStr(cleaned, 180))
}

// ParseStoryPlan extracts a JSON array of PlannedStep items from model output.
func ParseStoryPlan(raw string) ([]PlannedStep, error) {
	cleaned := strings.TrimSpace(raw)
	if m := jsonFenceRegex.FindStringSubmatch(cleaned); len(m) == 2 {
		cleaned = strings.TrimSpace(m[1])
	}
	start := strings.Index(cleaned, "[")
	end := strings.LastIndex(cleaned, "]")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("missing JSON array in story plan")
	}
	var steps []PlannedStep
	if err := json.Unmarshal([]byte(cleaned[start:end+1]), &steps); err != nil {
		return nil, err
	}
	return steps, nil
}

func parseFloatSlice(vals []string) []float64 {
	out := make([]float64, 0, len(vals))
	for _, s := range vals {
		v, err := strconv.ParseFloat(s, 64)
		if err == nil {
			out = append(out, v)
		}
	}
	return out
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
