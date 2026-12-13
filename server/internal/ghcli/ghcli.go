// Package ghcli runs the GitHub CLI (`gh`) on an execution target and parses its output. The
// API's /github/* handlers and the grants GitHub connector share it, so both read the host's
// `gh` login the same way. Tokens printed by `gh auth token` are returned to the caller only;
// nothing here logs or stores them.
package ghcli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// DefaultHost is the only GitHub host the connector and the repo pickers use.
const DefaultHost = "github.com"

var (
	authLoginRe  = regexp.MustCompile(`(?i)Logged in to\s+\S+\s+(?:account|as)\s+([^\s()]+)`)
	loggedInRe   = regexp.MustCompile(`(?i)Logged in to\s+(\S+)\s+(?:account|as)\s+([^\s()]+)`)
	failedRe     = regexp.MustCompile(`(?i)Failed to log in to\s+(\S+)\s+(?:account|as|using token)\s+([^\s()]+)`)
	activeRe     = regexp.MustCompile(`(?i)Active account:\s*(true|false)`)
	tokenScopeRe = regexp.MustCompile(`(?i)Token scopes:\s*(.*)$`)
)

// Account is one login listed by `gh auth status`.
type Account struct {
	Host   string
	Login  string
	Active bool
	// OK is false when gh reports the stored token as invalid ("Failed to log in").
	OK     bool
	Scopes []string
}

// ProbeStatus runs `gh auth status` (falling back to `gh api user` for the login) on tgt.
func ProbeStatus(ctx context.Context, tgt target.ExecutionTarget) protocol.GitHubStatus {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    []string{"auth", "status"},
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return protocol.GitHubStatus{
			Available:     false,
			Installed:     false,
			Authenticated: false,
			Error:         "gh CLI unavailable: " + err.Error(),
		}
	}
	combined := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if res.ExitCode != 0 {
		errMsg := combined
		if errMsg == "" {
			errMsg = fmt.Sprintf("gh auth status exited with status %d", res.ExitCode)
		}
		return protocol.GitHubStatus{
			Available:     false,
			Installed:     true,
			Authenticated: false,
			Error:         FirstLine(errMsg),
		}
	}

	login := ParseAuthLogin(combined)
	if login == "" {
		login, _ = APIUserLogin(ctx, tgt)
	}

	return protocol.GitHubStatus{
		Available:     true,
		Installed:     true,
		Authenticated: true,
		Login:         login,
		Username:      login,
	}
}

// APIUserLogin returns the login of the active account via `gh api user`.
func APIUserLogin(ctx context.Context, tgt target.ExecutionTarget) (string, error) {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    []string{"api", "user", "--jq", ".login"},
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return "", err
	}
	if res == nil || res.ExitCode != 0 {
		return "", commandError("gh api user", res)
	}
	return strings.TrimSpace(strings.Split(res.Stdout, "\n")[0]), nil
}

// UserID returns the numeric id of a GitHub login via `gh api users/<login>`.
func UserID(ctx context.Context, tgt target.ExecutionTarget, login string) (int64, error) {
	if !loginRe.MatchString(login) {
		return 0, fmt.Errorf("invalid GitHub login %q", login)
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    []string{"api", "users/" + login, "--jq", ".id"},
		Timeout: 8 * time.Second,
	})
	if err != nil {
		return 0, err
	}
	if res == nil || res.ExitCode != 0 {
		return 0, commandError("gh api users/"+login, res)
	}
	id, err := strconv.ParseInt(strings.TrimSpace(strings.Split(res.Stdout, "\n")[0]), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("gh api users/%s printed no id", login)
	}
	return id, nil
}

var loginRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// ParseAuthLogin returns the first login named in `gh auth status` output.
func ParseAuthLogin(output string) string {
	if m := authLoginRe.FindStringSubmatch(output); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// ParseAuthStatus lists every account in `gh auth status` output (gh ≥ 2.40 prints one block
// per account; older versions print "Logged in to <host> as <login>" with "✓ Token scopes").
func ParseAuthStatus(output string) []Account {
	var out []Account
	cur := -1
	for _, raw := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := loggedInRe.FindStringSubmatch(line); len(m) == 3 {
			out = append(out, Account{Host: strings.ToLower(m[1]), Login: m[2], OK: true, Active: true})
			cur = len(out) - 1
			continue
		}
		if m := failedRe.FindStringSubmatch(line); len(m) == 3 {
			out = append(out, Account{Host: strings.ToLower(m[1]), Login: m[2], OK: false, Active: true})
			cur = len(out) - 1
			continue
		}
		if cur < 0 {
			continue
		}
		if m := activeRe.FindStringSubmatch(line); len(m) == 2 {
			out[cur].Active = strings.EqualFold(m[1], "true")
			continue
		}
		if m := tokenScopeRe.FindStringSubmatch(line); len(m) == 2 {
			out[cur].Scopes = ParseScopes(m[1])
		}
	}
	return out
}

// ParseScopes splits a "Token scopes:" value ("'repo', 'gist'" or "repo, gist").
func ParseScopes(v string) []string {
	scopes := []string{}
	for _, part := range strings.Split(v, ",") {
		s := strings.Trim(strings.TrimSpace(part), `'"`)
		if s == "" || s == "none" {
			continue
		}
		scopes = append(scopes, s)
	}
	return scopes
}

// AuthStatus runs `gh auth status` and returns the accounts it lists. gh exits non-zero when
// any account has a problem, so the output is parsed regardless of the exit code; an error is
// returned only when gh can't run at all.
func AuthStatus(ctx context.Context, tgt target.ExecutionTarget) ([]Account, error) {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    []string{"auth", "status"},
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("gh CLI unavailable: %w", err)
	}
	if res == nil {
		return nil, errors.New("gh auth status returned no result")
	}
	if res.ExitCode == 127 {
		return nil, fmt.Errorf("gh CLI unavailable: %s", FirstLine(res.Stderr))
	}
	return ParseAuthStatus(res.Stdout + "\n" + res.Stderr), nil
}

// Token returns the OAuth token gh holds for login on host (`gh auth token`). Older gh
// versions without --user fall back only if the token belongs to the requested login.
func Token(ctx context.Context, tgt target.ExecutionTarget, host, login string) (string, error) {
	if host == "" {
		host = DefaultHost
	}
	args := []string{"auth", "token", "--hostname", host}
	if login != "" {
		args = append(args, "--user", login)
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "gh", Args: args, Timeout: 6 * time.Second})
	if err != nil {
		return "", fmt.Errorf("gh CLI unavailable: %w", err)
	}
	fallback := false
	if res != nil && res.ExitCode != 0 && login != "" && strings.Contains(strings.ToLower(res.Stderr), "unknown flag") {
		fallback = true
		res, err = tgt.ExecOnce(ctx, target.ExecRequest{
			Command: "gh",
			Args:    []string{"auth", "token", "--hostname", host},
			Timeout: 6 * time.Second,
		})
		if err != nil {
			return "", fmt.Errorf("gh CLI unavailable: %w", err)
		}
	}
	if res == nil || res.ExitCode != 0 {
		return "", commandError("gh auth token", res)
	}
	token := strings.TrimSpace(res.Stdout)
	if token == "" || strings.ContainsAny(token, " \n\t") {
		return "", errors.New("gh auth token printed no token")
	}
	if fallback {
		// Verify this exact token, not whichever account is currently active in gh.
		identity, err := tgt.ExecOnce(ctx, target.ExecRequest{
			Command: "gh",
			Args:    []string{"api", "user", "--hostname", host, "--jq", ".login"},
			Env:     map[string]string{"GH_TOKEN": token, "GH_ENTERPRISE_TOKEN": token},
			Timeout: 6 * time.Second,
		})
		if err != nil || identity == nil || identity.ExitCode != 0 {
			return "", errors.New("cannot verify gh auth token fallback account")
		}
		if actual := strings.TrimSpace(identity.Stdout); !strings.EqualFold(actual, login) {
			return "", fmt.Errorf("gh auth token fallback account %q does not match requested login %q", actual, login)
		}
	}
	return token, nil
}

// FirstLine returns the first non-blank line of s, trimmed.
func FirstLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func commandError(what string, res *target.ExecResult) error {
	if res == nil {
		return fmt.Errorf("%s returned no result", what)
	}
	if msg := FirstLine(res.Stderr); msg != "" {
		return fmt.Errorf("%s: %s", what, msg)
	}
	return fmt.Errorf("%s exited with status %d", what, res.ExitCode)
}
