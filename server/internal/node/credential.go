package node

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultDaemonSocket is where a machine daemon listens for local helper requests
// (`ton618-daemon credential`). Override with $TON618_DAEMON_SOCK.
const DefaultDaemonSocket = "/var/lib/ton618/daemon.sock"

// DaemonSocketPath returns $TON618_DAEMON_SOCK or DefaultDaemonSocket.
func DaemonSocketPath() string {
	if p := strings.TrimSpace(os.Getenv("TON618_DAEMON_SOCK")); p != "" {
		return p
	}
	return DefaultDaemonSocket
}

// GitCredentialInput is what git writes to a credential helper: `key=value` lines ending at a
// blank line or EOF. Only the fields the broker needs are kept; repeated or unknown keys
// (capability[], wwwauth[], ...) are ignored.
type GitCredentialInput struct {
	Protocol string
	Host     string
	Path     string
	Username string
}

// ParseGitCredential reads git credential helper input.
func ParseGitCredential(r io.Reader) (GitCredentialInput, error) {
	var in GitCredentialInput
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return in, fmt.Errorf("invalid credential line %q", line)
		}
		switch key {
		case "protocol":
			in.Protocol = value
		case "host":
			in.Host = value
		case "path":
			in.Path = value
		case "username":
			in.Username = value
		case "url":
			// git may send a full url instead of protocol/host/path.
			if proto, rest, ok := strings.Cut(value, "://"); ok {
				in.Protocol = proto
				host, path, _ := strings.Cut(rest, "/")
				if at := strings.LastIndex(host, "@"); at >= 0 {
					host = host[at+1:]
				}
				in.Host = host
				in.Path = path
			}
		}
	}
	if err := sc.Err(); err != nil {
		return in, err
	}
	return in, nil
}

// FormatGitCredential renders a credential for git (`username=…`, `password=…`, and
// `password_expiry_utc=` when known).
func FormatGitCredential(c CredentialResultPayload) string {
	var b strings.Builder
	if c.Username != "" {
		b.WriteString("username=" + c.Username + "\n")
	}
	if c.Password != "" {
		b.WriteString("password=" + c.Password + "\n")
	}
	if c.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, c.ExpiresAt); err == nil {
			b.WriteString(fmt.Sprintf("password_expiry_utc=%d\n", t.Unix()))
		}
	}
	return b.String()
}

// RepoFromCredentialPath normalises a git credential path (`owner/name.git`, `/owner/name/`)
// to `owner/name`. It returns "" when the path does not name a repository.
func RepoFromCredentialPath(path string) string {
	p := strings.Trim(strings.TrimSpace(path), "/")
	p = strings.TrimSuffix(p, ".git")
	parts := strings.Split(p, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
}

// FullRepoPathFromCredentialPath normalises a git credential path while preserving nested
// namespaces (`group/subgroup/repo.git` → `group/subgroup/repo`, stripping trailing `.git` or
// git smart-HTTP suffixes like `/info/refs` and `/git-upload-pack`). Returns "" when invalid.
func FullRepoPathFromCredentialPath(path string) string {
	p := strings.Trim(strings.TrimSpace(path), "/")
	if p == "" {
		return ""
	}
	for _, sfx := range []string{"/info/refs", "/git-upload-pack", "/git-receive-pack"} {
		if idx := strings.Index(p, sfx); idx > 0 {
			p = p[:idx]
		}
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	parts := strings.Split(p, "/")
	if len(parts) < 2 {
		return ""
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
	}
	return strings.Join(parts, "/")
}

// socketRequest is one newline-delimited JSON request on the daemon socket.
type socketRequest struct {
	Op          string                     `json:"op"` // "credential" | "git_identity"
	Credential  CredentialRequestPayload   `json:"credential"`
	GitIdentity *GitIdentityRequestPayload `json:"gitIdentity,omitempty"`
}

// socketResponse answers a socketRequest.
type socketResponse struct {
	Credential  *CredentialResultPayload `json:"credential,omitempty"`
	GitIdentity *GitIdentityPayload      `json:"gitIdentity,omitempty"`
	Error       string                   `json:"error,omitempty"`
}

// CredentialRequester forwards a credential request to the server.
type CredentialRequester func(ctx context.Context, req CredentialRequestPayload) (CredentialResultPayload, error)

// ServeDaemonSocket listens on a unix socket (mode 0600) and answers local helper requests
// until ctx is cancelled. A stale socket file from a previous daemon is replaced.
func ServeDaemonSocket(ctx context.Context, path string, request CredentialRequester) error {
	return ServeDaemonSocketHandlers(ctx, path, DaemonSocketHandlers{Credential: request})
}

// ServeDaemonSocketHandlers is ServeDaemonSocket with every helper op (credential,
// git_identity). A nil handler answers that op with an error.
func ServeDaemonSocketHandlers(ctx context.Context, path string, h DaemonSocketHandlers) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create socket dir: %w", err)
	}
	if conn, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		return fmt.Errorf("daemon socket %s is already served by another process", path)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	defer os.Remove(path)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			continue
		}
		go serveSocketConn(ctx, conn, h)
	}
}

func serveSocketConn(ctx context.Context, conn net.Conn, h DaemonSocketHandlers) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(45 * time.Second))
	var req socketRequest
	if err := json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&req); err != nil {
		_ = json.NewEncoder(conn).Encode(socketResponse{Error: "invalid request: " + err.Error()})
		return
	}
	var resp socketResponse
	switch req.Op {
	case "credential":
		if h.Credential == nil {
			resp.Error = "credentials are not available on this daemon"
			break
		}
		reqCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		cred, err := h.Credential(reqCtx, req.Credential)
		cancel()
		if err != nil {
			resp.Error = err.Error()
		} else {
			resp.Credential = &cred
		}
	case "git_identity":
		if h.GitIdentity == nil || req.GitIdentity == nil {
			resp.Error = "git identity is not available on this daemon"
			break
		}
		reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		id, err := h.GitIdentity(reqCtx, *req.GitIdentity)
		cancel()
		if err != nil {
			resp.Error = err.Error()
		} else {
			resp.GitIdentity = &id
		}
	default:
		resp.Error = fmt.Sprintf("unknown op %q", req.Op)
	}
	_ = json.NewEncoder(conn).Encode(resp)
}

// RequestCredentialViaSocket asks the local machine daemon (socket at path) for a credential.
func RequestCredentialViaSocket(ctx context.Context, path string, req CredentialRequestPayload) (CredentialResultPayload, error) {
	var resp socketResponse
	if err := socketRoundTrip(ctx, path, socketRequest{Op: "credential", Credential: req}, &resp); err != nil {
		return CredentialResultPayload{}, err
	}
	if resp.Error != "" {
		return CredentialResultPayload{}, errors.New(resp.Error)
	}
	if resp.Credential == nil {
		return CredentialResultPayload{}, errors.New("daemon returned no credential")
	}
	return *resp.Credential, nil
}

func socketRoundTrip(ctx context.Context, path string, req socketRequest, resp *socketResponse) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return fmt.Errorf("ton618 daemon is not reachable at %s: %w", path, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	if err := json.NewDecoder(conn).Decode(resp); err != nil {
		return fmt.Errorf("read daemon reply: %w", err)
	}
	return nil
}

// ResolveReadRootPath validates that rawPath is an absolute path inside one of roots
// (symlinks resolved, so a link cannot escape a root).
func ResolveReadRootPath(roots []string, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" || !filepath.IsAbs(p) {
		return "", fmt.Errorf("path %q must be absolute", rawPath)
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("invalid null byte in path")
	}
	clean := filepath.Clean(p)
	resolved := clean
	if r, err := filepath.EvalSymlinks(clean); err == nil {
		resolved = r
	}
	sorted := append([]string(nil), roots...)
	sort.Strings(sorted)
	for _, root := range sorted {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" || root == "." || !filepath.IsAbs(root) {
			continue
		}
		if r, err := filepath.EvalSymlinks(root); err == nil {
			root = r
		}
		if resolved == root || strings.HasPrefix(resolved, root+string(filepath.Separator)) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("path %q is outside the readable roots", rawPath)
}
