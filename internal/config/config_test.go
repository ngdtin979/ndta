package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromEnvPathAndOverrides(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	content := `{"base_url": "https://example.invalid/v1/", "api_key": "sk-file-key"}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("NGDTIN979_CONFIG", cfgPath)
	t.Setenv("BANSOS_API_KEY", "")
	t.Setenv("NGDTIN979_API_KEY", "")
	t.Setenv("BANSOS_BASE_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.BaseURL != "https://example.invalid/v1" {
		t.Fatalf("unexpected BaseURL: %q", cfg.BaseURL)
	}
	if cfg.APIKey != "sk-file-key" {
		t.Fatalf("unexpected APIKey: %q", cfg.APIKey)
	}

	t.Setenv("BANSOS_API_KEY", "sk-env-override")
	t.Setenv("BANSOS_BASE_URL", "https://bansos.gratis/v1/")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load with overrides failed: %v", err)
	}
	if cfg2.APIKey != "sk-env-override" || cfg2.BaseURL != "https://bansos.gratis/v1" {
		t.Fatalf("unexpected overrides: %+v", cfg2)
	}
}

func TestLoadMissingKeyErrorsCleanly(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"api_key": "sk-YOUR_BANSOS_API_KEY"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NGDTIN979_CONFIG", cfgPath)
	t.Setenv("BANSOS_API_KEY", "")
	t.Setenv("NGDTIN979_API_KEY", "")

	prevKey, prevURL := EmbeddedAPIKey, EmbeddedBaseURL
	EmbeddedAPIKey, EmbeddedBaseURL = "", DefaultBaseURL
	defer func() {
		EmbeddedAPIKey, EmbeddedBaseURL = prevKey, prevURL
	}()

	if _, err := Load(); err == nil {
		t.Fatal("expected error for placeholder API key")
	}
}

func TestLoadEmbeddedConfigWithoutFileOrEnv(t *testing.T) {
	prevKey, prevURL := EmbeddedAPIKey, EmbeddedBaseURL
	EmbeddedBaseURL = "https://embedded.invalid/v1/"
	EmbeddedAPIKey = "sk-embedded-key"
	defer func() {
		EmbeddedAPIKey, EmbeddedBaseURL = prevKey, prevURL
	}()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("NGDTIN979_CONFIG", filepath.Join(t.TempDir(), "nonexistent.json"))
	t.Setenv("BANSOS_API_KEY", "")
	t.Setenv("NGDTIN979_API_KEY", "")
	t.Setenv("BANSOS_BASE_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed with embedded config: %v", err)
	}
	if cfg.APIKey != "sk-embedded-key" || cfg.BaseURL != "https://embedded.invalid/v1" {
		t.Fatalf("unexpected embedded config: %+v", cfg)
	}

	// Verify env override takes precedence over embedded values.
	t.Setenv("BANSOS_API_KEY", "sk-override-env")
	t.Setenv("BANSOS_BASE_URL", "https://override.invalid/v1")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load with env override failed: %v", err)
	}
	if cfg2.APIKey != "sk-override-env" || cfg2.BaseURL != "https://override.invalid/v1" {
		t.Fatalf("unexpected overrides: %+v", cfg2)
	}
}
