package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config represents project-level defaults loaded from .agenteye/config.json.
type Config struct {
	BaseURL      string   `json:"base_url"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model,omitempty"`
	Viewports    []string `json:"viewports"`
	SuiteDir     string   `json:"suite_dir"`
	RepoSlug     string   `json:"repo,omitempty"`
	AuthState    string   `json:"auth_state,omitempty"`
	BaselineDir  string   `json:"baseline_dir"`
	CockpitPort  int      `json:"cockpit_port"`
	MemoryBudget float64  `json:"memory_budget_mb"`
}

// Default returns sensible defaults for a new agenteye workspace.
func Default() Config {
	return Config{
		BaseURL:      "http://127.0.0.1:4173",
		Provider:     "auto",
		Viewports:    []string{"390x844", "1440x900", "1920x1080"},
		SuiteDir:     "./examples/shop-e2e",
		BaselineDir:  ".agenteye/baselines",
		CockpitPort:  8484,
		MemoryBudget: 25.0,
	}
}

// Load reads .agenteye/config.json if present, otherwise returns Default().
func Load(path string) (Config, error) {
	if path == "" {
		path = filepath.Join(".agenteye", "config.json")
	}
	cfg := Default()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Save writes cfg to path (creating parent directories as needed).
func Save(path string, cfg Config) error {
	if path == "" {
		path = filepath.Join(".agenteye", "config.json")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0644)
}
