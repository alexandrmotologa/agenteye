package healer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// HealingEvent records a single autonomous test repair, its visual diff, and optional PR URL.
type HealingEvent struct {
	ID               string    `json:"id"`
	Timestamp        time.Time `json:"timestamp"`
	TestFile         string    `json:"test_file"`
	TestTitle        string    `json:"test_title"`
	Line             int       `json:"line"`
	OldLocator       string    `json:"old_locator"`
	NewLocator       string    `json:"new_locator"`
	Strategy         string    `json:"strategy"`
	Resilience       float64   `json:"resilience"`
	GIoUScore        float64   `json:"giou_score"`
	ProviderUsed     string    `json:"provider_used"`
	Reasoning        string    `json:"reasoning"`
	CodeDiff         string    `json:"code_diff"`
	VerifiedGreen    bool      `json:"verified_green"`
	BeforeScreenshot string    `json:"before_screenshot,omitempty"`
	AfterScreenshot  string    `json:"after_screenshot,omitempty"`
	DiffScreenshot   string    `json:"diff_screenshot,omitempty"`
	DiffGIF          string    `json:"diff_gif,omitempty"`
	VisualSSIM       float64   `json:"visual_ssim,omitempty"`
	PRUrl            string    `json:"pr_url,omitempty"`
}

// MemoryStore persists HealingEvent history in .agenteye/memory.json.
type MemoryStore struct {
	path   string
	mu     sync.Mutex
	events []HealingEvent
}

// OpenMemoryStore loads or initializes a healing memory store at path (defaults to .agenteye/memory.json).
func OpenMemoryStore(path string) (*MemoryStore, error) {
	if path == "" {
		path = filepath.Join(".agenteye", "memory.json")
	}
	ms := &MemoryStore{path: path}
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		_ = json.Unmarshal(data, &ms.events)
	}
	return ms, nil
}

// Append records a new HealingEvent and persists the store to disk.
func (m *MemoryStore) Append(ev HealingEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	m.events = append(m.events, ev)

	if err := os.MkdirAll(filepath.Dir(m.path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m.events, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.path, raw, 0644)
}

// List returns all recorded healing events (newest first).
func (m *MemoryStore) List() []HealingEvent {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]HealingEvent, len(m.events))
	for i := range m.events {
		out[i] = m.events[len(m.events)-1-i]
	}
	return out
}
