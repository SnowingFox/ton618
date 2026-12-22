package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// savedConfig is ~/.ton618/daemon.json, written by `pair` and read by `run`.
type savedConfig struct {
	Server      string `json:"server"` // http(s)://host:port
	NodeID      string `json:"nodeId"`
	Token       string `json:"token"`
	Kind        string `json:"kind,omitempty"` // device | pool
	Name        string `json:"name,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	PairedAt    string `json:"pairedAt,omitempty"`
	// ManagedBy is "desktop" when the desktop app added this computer and owns the service
	// (it then reports runsAs=desktop and the desktop removes it on sign-out).
	ManagedBy string `json:"managedBy,omitempty"`
}

// defaultConfigPath is ~/.ton618/daemon.json, or $TON618_DAEMON_CONFIG (smoke tests and the
// desktop app's scratch profiles use their own).
func defaultConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("TON618_DAEMON_CONFIG")); v != "" {
		return config.ExpandHome(v)
	}
	return config.ExpandHome("~/.ton618/daemon.json")
}

func loadSavedConfig(path string) (savedConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return savedConfig{}, err
	}
	var cfg savedConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return savedConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Server == "" || cfg.NodeID == "" || cfg.Token == "" {
		return savedConfig{}, fmt.Errorf("%s is incomplete; pair again with `ton618-daemon pair`", path)
	}
	return cfg, nil
}

// writeSavedConfig writes cfg with mode 0600 (it holds the node token).
func writeSavedConfig(path string, cfg savedConfig) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writePrivateFile(path, raw)
}

// writePrivateFile replaces path atomically with mode 0600.
func writePrivateFile(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
