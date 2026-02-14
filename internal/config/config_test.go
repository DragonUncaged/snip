package config

import (
	"os"
	"testing"
)

// isolate runs the test in an empty directory (so no stray .env is picked up)
// with the config variables cleared; t.Setenv restores them afterwards.
func isolate(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, k := range []string{"PORT", "DATABASE_URL", "BASE_URL", "HASH_SECRET"} {
		t.Setenv(k, "")
	}
}

func TestLoadRequiresDatabaseURL(t *testing.T) {
	isolate(t)
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded without DATABASE_URL")
	}
}

func TestLoadDefaults(t *testing.T) {
	isolate(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.BaseURL != "http://localhost:8080" {
		t.Errorf("port %q, base URL %q", cfg.Port, cfg.BaseURL)
	}
	if len(cfg.HashSecret) != 32 {
		t.Errorf("generated hash secret %q, want 16 random bytes in hex", cfg.HashSecret)
	}
}

func TestLoadTrimsTrailingSlashFromBaseURL(t *testing.T) {
	isolate(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("PORT", "9000")
	t.Setenv("BASE_URL", "https://snip.example.com/")
	t.Setenv("HASH_SECRET", "fixed")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9000" || cfg.BaseURL != "https://snip.example.com" || cfg.HashSecret != "fixed" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestDotenvFillsGapsWithoutOverridingTheEnvironment(t *testing.T) {
	isolate(t)
	t.Setenv("PORT", "7000")
	env := "# local settings\n" +
		"PORT=1234\n" +
		"DATABASE_URL=\"postgres://localhost/fromfile\"\n" +
		"  BASE_URL = 'https://from.file' \n" +
		"\n" +
		"not a key value line\n"
	if err := os.WriteFile(".env", []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "7000" {
		t.Errorf("port = %q, the real environment should win over .env", cfg.Port)
	}
	if cfg.DatabaseURL != "postgres://localhost/fromfile" || cfg.BaseURL != "https://from.file" {
		t.Errorf("cfg = %+v, want quoted and padded values read from .env", cfg)
	}
}
