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

	if _, err := Load(); err == nil {
		t.Fatal("expected error for placeholder API key")
	}
}
