package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultAddr        = "127.0.0.1:8618"
	DefaultDatabaseURL = "postgres://ton618:ton618@127.0.0.1:5438/ton618?sslmode=disable"
	DefaultAuthMode    = "local"
	DefaultHarness     = "claude-code"
)

// Config holds runtime configuration for ton618-server and related components.
type Config struct {
	Addr              string
	DatabaseURL       string
	AuthMode          string // "local" | "jwt"
	EmbeddedLocalNode bool
	DefaultHarness    string // "claude-code" | "codex" | "opencode"
	WebDist           string
	MagpieURL         string
	SSHControlDir     string
	WorktreeRoot      string
}

// Load reads Config from environment variables using local-first defaults.
func Load() Config {
	cfg := Config{
		Addr:              envOr("TON618_ADDR", DefaultAddr),
		DatabaseURL:       envOr("DATABASE_URL", DefaultDatabaseURL),
		AuthMode:          normalizeAuthMode(envOr("TON618_AUTH_MODE", DefaultAuthMode)),
		EmbeddedLocalNode: envBool("TON618_EMBEDDED_LOCAL_NODE", true),
		DefaultHarness:    normalizeHarness(envOr("TON618_DEFAULT_HARNESS", DefaultHarness)),
		WebDist:           strings.TrimSpace(os.Getenv("TON618_WEB_DIST")),
		MagpieURL:         strings.TrimSpace(os.Getenv("TON618_MAGPIE_URL")),
		SSHControlDir:     ExpandHome(envOr("TON618_SSH_CONTROL_DIR", DefaultSSHControlDir())),
		WorktreeRoot:      ExpandHome(envOr("TON618_WORKTREE_ROOT", "~/.ton618/worktrees")),
	}
	if cfg.WebDist != "" {
		cfg.WebDist = ExpandHome(cfg.WebDist)
	}
	return cfg
}

// DefaultSSHControlDir returns a short /tmp path suitable for macOS's 104-byte Unix sun_path limit.
func DefaultSSHControlDir() string {
	return fmt.Sprintf("/tmp/ton618-ssh-%d", os.Getuid())
}

// ExpandHome replaces a leading "~" or "~/" with the current user's home directory.
func ExpandHome(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return trimmed
	}
	if strings.HasPrefix(trimmed, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func normalizeAuthMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "jwt":
		return "jwt"
	default:
		return "local"
	}
}

func normalizeHarness(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "codex":
		return "codex"
	case "opencode":
		return "opencode"
	default:
		return "claude-code"
	}
}
