package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

type setupKeyRedeemOutcome int

const (
	redeemOutcomeMatched setupKeyRedeemOutcome = iota
	redeemOutcomeSwitchAccount
	redeemOutcomeUnsupported
)

type setupKeyRedeemResult struct {
	Outcome    setupKeyRedeemOutcome
	NodeID     string
	DeviceName string
}

type setupKeyRedeemResponse struct {
	SetupKeyID    string `json:"setupKeyId"`
	NodeID        string `json:"nodeId"`
	Name          string `json:"name"`
	AlreadyPaired bool   `json:"alreadyPaired"`
}

// canonicalServerURL parses raw into a normalized http(s) origin + case-preserved base path
// (M7: scheme and host are case-insensitive; default ports :80/:443 are normalized away to match
// URL parsers; base path case is preserved; userinfo/query/fragment are rejected).
func canonicalServerURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	if port != "" {
		hostPort += ":" + port
	}
	path := strings.TrimRight(u.Path, "/")
	return scheme + "://" + hostPort + path, true
}

func sameServer(a, b string) bool {
	ca, okA := canonicalServerURL(a)
	cb, okB := canonicalServerURL(b)
	return okA && okB && ca == cb
}

// sanitizeDisplayLabel strips control characters and caps length before printing server-supplied
// labels to the terminal (M7).
func sanitizeDisplayLabel(s string) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) {
			continue
		}
		if count >= 120 {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

// noRedirectClient copies base (or creates a default client) with redirects disabled so the
// saved node token is never forwarded to another destination (M7).
func noRedirectClient(base *http.Client) *http.Client {
	cp := http.Client{Timeout: 20 * time.Second}
	if base != nil {
		cp = *base
		if cp.Timeout <= 0 {
			cp.Timeout = 20 * time.Second
		}
	}
	cp.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cp
}

// redeemSetupKey calls POST /api/devices/setup-keys/redeem pinned to existing.Server with
// redirects disabled, authenticating with existing.Token and sending setupKey (TON-334).
//   - 200 OK with alreadyPaired==true and nodeId==existing.NodeID → confirmed match (L1).
//   - 403 setup_key_mismatch → switch this computer to a fresh pairing with the new key (M1).
//   - 404 or legacy 403 "node tokens cannot call the REST API" → older server without this
//     endpoint → keep existing pairing without overwriting config.
//   - All other responses (including 401 revoked/ambiguous, 409 scope conflict, incomplete 2xx,
//     3xx redirects, 429, 5xx) → return a stable local diagnostic error and preserve daemon.json.
func (p pairer) redeemSetupKey(ctx context.Context, existing savedConfig, setupKey string) (setupKeyRedeemResult, error) {
	pinnedServer, ok := canonicalServerURL(existing.Server)
	if !ok {
		return setupKeyRedeemResult{}, errors.New("saved server URL is invalid; run again with --force to pair fresh")
	}
	raw, err := json.Marshal(map[string]string{"setupKey": setupKey})
	if err != nil {
		return setupKeyRedeemResult{}, err
	}
	const path = "/api/devices/setup-keys/redeem"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pinnedServer+path, bytes.NewReader(raw))
	if err != nil {
		return setupKeyRedeemResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(existing.Token))

	resp, err := noRedirectClient(p.http).Do(req)
	if err != nil {
		return setupKeyRedeemResult{}, errors.New("could not reach the server to verify existing pairing; check connectivity and try again")
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return setupKeyRedeemResult{}, errors.New("server redirected setup-key verification; check the --server URL or run again with --force")
	}

	if resp.StatusCode == http.StatusOK {
		var okResp setupKeyRedeemResponse
		if err := json.Unmarshal(data, &okResp); err != nil {
			return setupKeyRedeemResult{}, errors.New("server returned an invalid setup-key verification response; existing pairing was kept")
		}
		if !okResp.AlreadyPaired || okResp.NodeID == "" || okResp.NodeID != existing.NodeID {
			return setupKeyRedeemResult{}, errors.New("server did not confirm this computer's existing pairing; existing pairing was kept")
		}
		return setupKeyRedeemResult{
			Outcome:    redeemOutcomeMatched,
			NodeID:     okResp.NodeID,
			DeviceName: sanitizeDisplayLabel(okResp.Name),
		}, nil
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return setupKeyRedeemResult{}, errors.New("server did not confirm this computer's existing pairing; existing pairing was kept")
	}

	var apiErr struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &apiErr)

	switch {
	case resp.StatusCode == http.StatusNotFound,
		resp.StatusCode == http.StatusForbidden && apiErr.Code == "forbidden" && strings.TrimSpace(apiErr.Message) == "node tokens cannot call the REST API":
		return setupKeyRedeemResult{Outcome: redeemOutcomeUnsupported}, nil
	case resp.StatusCode == http.StatusForbidden && apiErr.Code == "setup_key_mismatch":
		return setupKeyRedeemResult{Outcome: redeemOutcomeSwitchAccount}, nil
	case resp.StatusCode == http.StatusUnauthorized && apiErr.Code == "invalid_setup_key":
		return setupKeyRedeemResult{}, errors.New("this setup key expired or was already used; copy a fresh command from Add a device")
	case resp.StatusCode == http.StatusUnauthorized && apiErr.Code == "node_revoked":
		return setupKeyRedeemResult{}, errors.New("this computer's previous pairing was revoked; run again with --force to pair fresh")
	case resp.StatusCode == http.StatusUnauthorized:
		return setupKeyRedeemResult{}, errors.New("could not verify this computer's existing pairing with the server; run again with --force to pair fresh")
	case resp.StatusCode == http.StatusConflict && apiErr.Code == "setup_key_scope_conflict":
		return setupKeyRedeemResult{}, errors.New("this computer is already paired with different sharing settings; update sharing on Devices or run again with --force")
	case resp.StatusCode == http.StatusForbidden && apiErr.Code == "device_access_denied":
		return setupKeyRedeemResult{}, errors.New("this computer is already paired to a workspace device you no longer have access to; ask an admin or run again with --force")
	case resp.StatusCode == http.StatusForbidden && apiErr.Code == "forbidden":
		return setupKeyRedeemResult{}, errors.New("this setup key cannot be used for sharing; copy a fresh command from Add a device")
	case resp.StatusCode == http.StatusBadRequest && apiErr.Code == "invalid_device_members":
		return setupKeyRedeemResult{}, errors.New("the invited members on this setup key are no longer valid; copy a fresh command from Add a device")
	case resp.StatusCode == http.StatusTooManyRequests:
		return setupKeyRedeemResult{}, errors.New("too many pairing requests; try again in a minute")
	default:
		return setupKeyRedeemResult{}, fmt.Errorf("could not verify existing pairing with server (HTTP %d); try again or run with --force", resp.StatusCode)
	}
}

// tryKeepExistingPairing handles `ton618-daemon pair` when this computer is already paired with
// the same server and `--force` was not passed.
//   - keep == true: keep the existing pairing (or return non-zero exitCode on error).
//   - keep == false: fall through to pair fresh with the new setup key (explicit 403
//     setup_key_mismatch only).
func tryKeepExistingPairing(
	ctx context.Context,
	p pairer,
	existing savedConfig,
	setupKey string,
	out io.Writer,
) (exitCode int, keep bool) {
	if setupKey == "" {
		fmt.Fprintf(out, "This computer is already paired with %s as %s.\n", existing.Server, existing.NodeID)
		return 0, true
	}
	res, err := p.redeemSetupKey(ctx, existing, setupKey)
	if err != nil {
		return fatalf("pair: %v", err), true
	}
	switch res.Outcome {
	case redeemOutcomeMatched:
		if res.DeviceName != "" {
			fmt.Fprintf(out, "This computer is already paired with %s as %s (%s).\n", existing.Server, res.DeviceName, existing.NodeID)
		} else {
			fmt.Fprintf(out, "This computer is already paired with %s as %s.\n", existing.Server, existing.NodeID)
		}
		return 0, true
	case redeemOutcomeUnsupported:
		fmt.Fprintf(out, "This computer is already paired with %s as %s.\n", existing.Server, existing.NodeID)
		return 0, true
	case redeemOutcomeSwitchAccount:
		fmt.Fprintf(out, "Switching this computer from %s (%s) to the new account...\n", existing.NodeID, existing.Server)
		return 0, false
	default:
		return fatalf("pair: unexpected setup key redemption outcome"), true
	}
}
