// Package config loads runtime settings for ngdtin979agent.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultBaseURL is the Bansos OpenAI-compatible API base URL.
	DefaultBaseURL = "https://bansos.gratis/v1"
	// PlannerModel is the fixed Orchestrator planner and Swarm coordinator/verifier model.
	PlannerModel = "claude-fable-5.2"
	// ExecutorModel is the fixed Orchestrator executor and Swarm worker model.
	ExecutorModel = "gpt-6.2-astra"
	// DefaultRPM stays safely below the Bansos 20 RPM rate limit.
	DefaultRPM = 18
)

// Compile-time embedded defaults injected via -ldflags during cloud builds.
var (
	EmbeddedBaseURL = DefaultBaseURL
	EmbeddedAPIKey  = ""
)

// Config holds resolved runtime credentials and endpoint configuration.
type Config struct {
	BaseURL    string `json:"base_url"`
	APIKey     string `json:"api_key"`
	SourcePath string `json:"-"`
}

// CandidatePaths returns config file lookup paths in priority order.
func CandidatePaths() []string {
	var paths []string
	if envPath := strings.TrimSpace(os.Getenv("NGDTIN979_CONFIG")); envPath != "" {
		paths = append(paths, envPath)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, ".config", "ngdtin979agent", "config.json"))
	}
	termuxCfg := "/data/data/com.termux/files/home/.config/ngdtin979agent/config.json"
	rootCfg := "/root/.config/ngdtin979agent/config.json"
	for _, fallback := range []string{termuxCfg, rootCfg} {
		if !containsString(paths, fallback) {
			paths = append(paths, fallback)
		}
	}
	return paths
}

// Load resolves configuration from compile-time defaults, optional config file, and env overrides.
func Load() (Config, error) {
	base := strings.TrimSpace(EmbeddedBaseURL)
	if base == "" {
		base = DefaultBaseURL
	}
	cfg := Config{
		BaseURL: base,
		APIKey:  strings.TrimSpace(EmbeddedAPIKey),
	}
	if cfg.APIKey != "" {
		cfg.SourcePath = "embedded"
	}

	for _, candidate := range CandidatePaths() {
		raw, err := os.ReadFile(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
				continue
			}
			return Config{}, fmt.Errorf("read config %s: %w", candidate, err)
		}
		var disk struct {
			BaseURL string `json:"base_url"`
			APIKey  string `json:"api_key"`
		}
		if err := json.Unmarshal(raw, &disk); err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", candidate, err)
		}
		if strings.TrimSpace(disk.BaseURL) != "" {
			cfg.BaseURL = strings.TrimSpace(disk.BaseURL)
		}
		if strings.TrimSpace(disk.APIKey) != "" {
			cfg.APIKey = strings.TrimSpace(disk.APIKey)
		}
		cfg.SourcePath = candidate
		break
	}

	if envURL := strings.TrimSpace(os.Getenv("BANSOS_BASE_URL")); envURL != "" {
		cfg.BaseURL = envURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	for _, envName := range []string{"BANSOS_API_KEY", "NGDTIN979_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			cfg.APIKey = v
			break
		}
	}

	if cfg.APIKey == "" || strings.HasPrefix(cfg.APIKey, "sk-YOUR_") {
		return Config{}, fmt.Errorf(
			"missing Bansos API key: set BANSOS_API_KEY or create %s with {\"base_url\": %q, \"api_key\": \"sk-...\"}",
			CandidatePaths()[0], DefaultBaseURL,
		)
	}
	return cfg, nil
}

func containsString(items []string, target string) bool {
	for _, it := range items {
		if it == target {
			return true
		}
	}
	return false
}
