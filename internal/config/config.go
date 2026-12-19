package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config holds runtime configuration for WebTerm.
type Config struct {
	Addr         string
	DataDir      string
	DBPath       string
	MasterKey    []byte
	SecureCookie bool
	DevMode      bool
}

// Load loads configuration from environment variables with safe defaults.
func Load() (*Config, error) {
	addr := strings.TrimSpace(os.Getenv("WEBTERM_ADDR"))
	if addr == "" {
		addr = ":8080"
	}

	dataDir := strings.TrimSpace(os.Getenv("WEBTERM_DATA_DIR"))
	if dataDir == "" {
		dataDir = "./data"
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	masterKey, err := loadOrCreateMasterKey(dataDir)
	if err != nil {
		return nil, err
	}

	secureCookie := strings.EqualFold(os.Getenv("WEBTERM_SECURE_COOKIE"), "true")
	devMode := strings.EqualFold(os.Getenv("WEBTERM_DEV"), "true")

	return &Config{
		Addr:         addr,
		DataDir:      dataDir,
		DBPath:       filepath.Join(dataDir, "webterm.db"),
		MasterKey:    masterKey,
		SecureCookie: secureCookie,
		DevMode:      devMode,
	}, nil
}

func loadOrCreateMasterKey(dataDir string) ([]byte, error) {
	if envKey := strings.TrimSpace(os.Getenv("WEBTERM_MASTER_KEY")); envKey != "" {
		raw, err := hex.DecodeString(envKey)
		if err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("WEBTERM_MASTER_KEY must be a 64-character hex string (32 bytes)")
		}
		return raw, nil
	}

	keyPath := filepath.Join(dataDir, ".master.key")
	if b, err := os.ReadFile(keyPath); err == nil {
		raw, decErr := hex.DecodeString(strings.TrimSpace(string(b)))
		if decErr != nil || len(raw) != 32 {
			return nil, fmt.Errorf("invalid master key in %s", keyPath)
		}
		return raw, nil
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(raw)+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write master key: %w", err)
	}
	return raw, nil
}
