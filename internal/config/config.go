// Package config loads server configuration from the environment, with an
// optional .env file for local development (no external dependency needed).
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

type Config struct {
	Port        string
	DatabaseURL string
	// BaseURL is the public origin (e.g. https://snip.example.com) used to
	// build short URLs and QR payloads.
	BaseURL string
	// HashSecret salts visitor IP hashes. Random per boot if unset, which is
	// fine for a single instance (hashes only need to be stable per day).
	HashSecret string
	// ClerkPublishableKey turns on accounts: creating a link then needs a
	// signed-in Clerk user. Empty means no accounts. The frontend build reads
	// the same variable, hence the NEXT_PUBLIC_ name.
	ClerkPublishableKey string
}

func Load() (*Config, error) {
	loadDotenv(".env")

	cfg := &Config{
		Port:        getenv("PORT", "8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		HashSecret:  os.Getenv("HASH_SECRET"),

		ClerkPublishableKey: os.Getenv("NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY"),
	}
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	// Render tells a service its own public URL, so BASE_URL is only needed
	// there for a custom domain.
	cfg.BaseURL = strings.TrimSuffix(
		getenv("BASE_URL", getenv("RENDER_EXTERNAL_URL", "http://localhost:"+cfg.Port)), "/")
	if cfg.HashSecret == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		cfg.HashSecret = hex.EncodeToString(b)
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// loadDotenv sets vars from a KEY=VALUE file without overriding the real
// environment. Quotes around values are stripped; #-lines are comments.
func loadDotenv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if key != "" && os.Getenv(key) == "" {
			os.Setenv(key, val)
		}
	}
}
