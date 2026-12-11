package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	MaxReadFileBytes  = 4 << 20  // 4 MiB
	MaxHTTPBodyBytes  = 4 << 20  // 4 MiB
	MaxProxyBodyBytes = 32 << 20 // 32 MiB for model API request/response payloads
)

// ProxyHTTPRequest describes a loopback-only HTTP request proxied through a NodeRuntime.
type ProxyHTTPRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
}

// ProxyHTTPResponse carries the result of a proxied loopback HTTP call.
// When Stream is non-nil (e.g. EmbeddedLocalNode SSE streaming), callers must read and close Stream.
type ProxyHTTPResponse struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       []byte            `json:"body,omitempty"`
	Stream     io.ReadCloser     `json:"-"`
}

// NodeRuntime abstracts host access so EmbeddedLocalNode (native single-binary mode)
// and RemoteDaemonNode (WebSocket tunnel from ton618-daemon) share the exact same contract.
type NodeRuntime interface {
	Info() protocol.NodeInfo
	Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error)
	ReadFile(ctx context.Context, path string) ([]byte, error)
	HTTPGetLocal(ctx context.Context, rawURL string) ([]byte, int, error)
	ProxyHTTP(ctx context.Context, req ProxyHTTPRequest) (*ProxyHTTPResponse, error)
	DiscoverSSH(ctx context.Context) ([]protocol.SSHConfigHost, error)
	DiscoverDocker(ctx context.Context) ([]protocol.DockerContainerInfo, error)
}

func isHopByHopHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailers", "transfer-encoding", "upgrade", "host", "content-length":
		return true
	default:
		return false
	}
}

var deniedMagpieFiles = map[string]bool{
	"logins.json":       true,
	"logins.json.bak":   true,
	"plugin-auth.json":  true,
	"caller-keys.json":  true,
	"codex-title-key":   true,
	"auth.json":         true,
	"credentials.json":  true,
}

// ValidateAllowlistedReadPath restricts ReadFile to safe non-secret discovery paths:
// ~/.config/magpie/*.json (excluding auth/credential files) and ~/.ssh/config (+ ~/.ssh/config.d/*.conf).
func ValidateAllowlistedReadPath(rawPath string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return ValidateAllowlistedReadPathForHome(home, rawPath)
}

// ValidateAllowlistedReadPathForHome validates rawPath against an explicit home directory (useful in tests).
func ValidateAllowlistedReadPathForHome(homeDir, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", errors.New("path is required")
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("invalid null byte in path")
	}

	if p == "~" {
		p = homeDir
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(homeDir, p[2:])
	} else {
		p = config.ExpandHome(p)
	}

	absHome, err := filepath.Abs(homeDir)
	if err != nil {
		return "", fmt.Errorf("abs home dir: %w", err)
	}
	absPath, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", fmt.Errorf("abs path: %w", err)
	}

	// Resolve symlinks on the target (or its parent directory if the file does not exist yet)
	// so symlinked roots like macOS /var -> /private/var canonicalize identically while blocking symlink escapes.
	checkPath := absPath
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		checkPath = resolved
	} else if resolvedDir, dirErr := filepath.EvalSymlinks(filepath.Dir(absPath)); dirErr == nil {
		checkPath = filepath.Join(resolvedDir, filepath.Base(absPath))
	}
	checkHome := absHome
	if resolvedHome, err := filepath.EvalSymlinks(absHome); err == nil {
		checkHome = resolvedHome
	}

	magpieDir := filepath.Join(checkHome, ".config", "magpie")
	sshDir := filepath.Join(checkHome, ".ssh")
	sshConfig := filepath.Join(sshDir, "config")
	sshConfigD := filepath.Join(sshDir, "config.d")

	// 1. ~/.config/magpie/*.json (flat directory, excluding credential/token files)
	if filepath.Dir(checkPath) == magpieDir {
		base := strings.ToLower(filepath.Base(checkPath))
		if strings.HasSuffix(base, ".json") && !deniedMagpieFiles[base] && !strings.Contains(base, "secret") && !strings.Contains(base, "token") {
			return checkPath, nil
		}
		return "", fmt.Errorf("path %q is not an allowlisted magpie file", rawPath)
	}

	// 2. ~/.ssh/config
	if checkPath == sshConfig {
		return checkPath, nil
	}

	// 3. ~/.ssh/config.d/*.conf (only .conf/.config files, never private keys)
	if filepath.Dir(checkPath) == sshConfigD {
		base := strings.ToLower(filepath.Base(checkPath))
		if strings.HasSuffix(base, ".conf") || strings.HasSuffix(base, ".config") {
			return checkPath, nil
		}
	}

	return "", fmt.Errorf("path %q is outside allowlisted discovery paths", rawPath)
}

// ValidateLocalHTTPURL ensures HTTPGetLocal only talks to local loopback gateways
// (and optionally host.docker.internal for embedded Docker server mode).
func ValidateLocalHTTPURL(rawURL string, allowDockerHost bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme != "http" {
		return fmt.Errorf("only http:// local URLs are allowed, got scheme %q", u.Scheme)
	}
	if u.User != nil {
		return errors.New("credentials in URL are not allowed")
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return nil
	case "host.docker.internal":
		if allowDockerHost {
			return nil
		}
	}
	return fmt.Errorf("host %q is not an allowed local loopback address", host)
}
