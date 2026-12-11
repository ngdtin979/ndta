package config

import (
	"os"
	"path/filepath"
	"testing"
)

func isolateConfigEnv(t *testing.T, configPath string) {
	t.Helper()
	t.Setenv("NGDTIN979_CONFIG", configPath)
	t.Setenv("XPIKI_API_KEY", "")
	t.Setenv("XPIKI_BASE_URL", "")
	t.Setenv("HOME", t.TempDir())
}

func TestLoadFromFileAndEnvironmentOverrides(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	content := `{"base_url":"https://example.invalid/v1/","api_key":"sk-file-key"}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	isolateConfigEnv(t, cfgPath)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.BaseURL != "https://example.invalid/v1" || cfg.APIKey != "sk-file-key" {
		t.Fatalf("unexpected file config: %+v", cfg)
	}

	t.Setenv("XPIKI_API_KEY", "sk-env-key")
	t.Setenv("XPIKI_BASE_URL", "https://env.invalid/v1/")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load with environment overrides failed: %v", err)
	}
	if cfg.BaseURL != "https://env.invalid/v1" || cfg.APIKey != "sk-env-key" {
		t.Fatalf("unexpected environment overrides: %+v", cfg)
	}
}

func TestLoadOpenCodeXPikiProvider(t *testing.T) {
	home := t.TempDir()
	opencodeDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(opencodeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	content := `{"provider":{"xpiki":{"options":{"baseURL":"https://opencode.invalid/v1/","apiKey":"sk-opencode-key"}}}}`
	if err := os.WriteFile(filepath.Join(opencodeDir, "opencode.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	isolateConfigEnv(t, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", home)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load from OpenCode config failed: %v", err)
	}
	if cfg.BaseURL != "https://opencode.invalid/v1" || cfg.APIKey != "sk-opencode-key" {
		t.Fatalf("unexpected OpenCode config: %+v", cfg)
	}
}

func TestLoadMissingKeyErrorsCleanly(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"api_key":"sk-YOUR_XPIKI_API_KEY"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	isolateConfigEnv(t, cfgPath)

	if _, err := Load(); err == nil {
		t.Fatal("expected error for placeholder API key")
	}
}

func TestLoadUsesEmbeddedEndpointWithoutEmbeddingCredentials(t *testing.T) {
	isolateConfigEnv(t, filepath.Join(t.TempDir(), "missing.json"))
	previous := EmbeddedBaseURL
	EmbeddedBaseURL = "https://embedded.invalid/v1/"
	defer func() { EmbeddedBaseURL = previous }()
	t.Setenv("XPIKI_API_KEY", "sk-runtime-key")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.BaseURL != "https://embedded.invalid/v1" || cfg.APIKey != "sk-runtime-key" {
		t.Fatalf("unexpected embedded endpoint config: %+v", cfg)
	}
}
