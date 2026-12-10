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
	// XPiki exposes an OpenAI-compatible endpoint while using Anthropic models.
	DefaultBaseURL = "https://api.xpiki.com/v1"
	// Planner handles architecture and verification; Executor handles implementation.
	PlannerModel  = "claude-opus-5-5"
	ExecutorModel = "claude-sonnet-5-5"
	// DefaultRPM stays safely below the XPiki 20 RPM rate limit.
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

	// Also understand the native OpenCode provider file so the CLI can share
	// the user's XPiki configuration without duplicating credentials.
	if cfg.APIKey == "" {
		if home, homeErr := os.UserHomeDir(); homeErr == nil && home != "" {
			opencodePath := filepath.Join(home, ".config", "opencode", "opencode.json")
			if raw, readErr := os.ReadFile(opencodePath); readErr == nil {
				var native struct {
					Provider map[string]struct {
						Options struct {
							BaseURL string `json:"baseURL"`
							APIKey  string `json:"apiKey"`
						} `json:"options"`
					} `json:"provider"`
				}
				if json.Unmarshal(raw, &native) == nil {
					if xpiki, ok := native.Provider["xpiki"]; ok {
						if strings.TrimSpace(xpiki.Options.BaseURL) != "" {
							cfg.BaseURL = strings.TrimRight(strings.TrimSpace(xpiki.Options.BaseURL), "/")
						}
						if strings.TrimSpace(xpiki.Options.APIKey) != "" {
							cfg.APIKey = strings.TrimSpace(xpiki.Options.APIKey)
							cfg.SourcePath = opencodePath
						}
					}
				}
			}
		}
	}

	for _, envName := range []string{"XPIKI_BASE_URL", "BANSOS_BASE_URL"} {
		if envURL := strings.TrimSpace(os.Getenv(envName)); envURL != "" {
			cfg.BaseURL = envURL
			break
		}
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	for _, envName := range []string{"BANSOS_API_KEY", "NGDTIN979_API_KEY", "XPIKI_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			cfg.APIKey = v
			break
		}
	}

	if cfg.APIKey == "" || strings.HasPrefix(cfg.APIKey, "sk-YOUR_") {
		return Config{}, fmt.Errorf(
			"missing XPiki API key: set XPIKI_API_KEY (or BANSOS_API_KEY for compatibility) or create %s with {\"base_url\": %q, \"api_key\": \"sk-...\"}",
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
