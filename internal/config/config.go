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
	// DashboardEnabled turns on the optional mobile dashboard (/dashboard).
	// Off by default; set WEBTERM_DASHBOARD=true to enable.
	DashboardEnabled bool

	// Update check against GitHub (on by default; WEBTERM_UPDATE_CHECK=false turns it off).
	UpdateCheck  bool
	UpdateRepo   string // owner/repo, default tad0616/webTerm (WEBTERM_UPDATE_REPO)
	UpdateBranch string // default master (WEBTERM_UPDATE_BRANCH)
	// UpdateAPIBase overrides https://api.github.com (GitHub Enterprise: https://host/api/v3).
	UpdateAPIBase string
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
	dashboard := envBool("WEBTERM_DASHBOARD")
	updateCheck := true
	if v := strings.TrimSpace(os.Getenv("WEBTERM_UPDATE_CHECK")); v != "" {
		updateCheck = envBool("WEBTERM_UPDATE_CHECK")
	}
	updateRepo := strings.Trim(strings.TrimSpace(os.Getenv("WEBTERM_UPDATE_REPO")), "/")
	if updateRepo == "" {
		updateRepo = "tad0616/webTerm"
	}
	updateBranch := strings.TrimSpace(os.Getenv("WEBTERM_UPDATE_BRANCH"))
	if updateBranch == "" {
		updateBranch = "master"
	}

	return &Config{
		Addr:         addr,
		DataDir:      dataDir,
		DBPath:       filepath.Join(dataDir, "webterm.db"),
		MasterKey:    masterKey,
		SecureCookie: secureCookie,
		DevMode:      devMode,

		DashboardEnabled: dashboard,
		UpdateCheck:      updateCheck,
		UpdateRepo:       updateRepo,
		UpdateBranch:     updateBranch,
		UpdateAPIBase:    os.Getenv("WEBTERM_UPDATE_API"),
	}, nil
}

// envBool accepts true/1/yes/on (case-insensitive).
func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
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
