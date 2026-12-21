package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type setupKeyRedeemOutcome int

const (
	redeemOutcomeMatched setupKeyRedeemOutcome = iota
	redeemOutcomeSwitchAccount
	redeemOutcomeRevoked
	redeemOutcomeUnsupported
)

type setupKeyRedeemResult struct {
	Outcome    setupKeyRedeemOutcome
	NodeID     string
	DeviceName string
	Reason     string
}

type setupKeyRedeemResponse struct {
	NodeID        string `json:"nodeId"`
	Name          string `json:"name"`
	AlreadyPaired bool   `json:"alreadyPaired"`
}

func sameServer(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "/")) }
	return norm(a) == norm(b)
}

// redeemSetupKey calls POST /api/devices/setup-keys/redeem with the existing node token and the
// new setup key so the server can mark the key used and link it to this device (TON-334).
//   - 200 OK: key matched this node's workspace and owner → keep existing pairing.
//   - 403 setup_key_mismatch: key belongs to a different user or workspace → switch this
//     computer to a fresh pairing with the new key.
//   - 401 (except invalid_setup_key): existing node was revoked/expired → pair fresh with the key.
//   - 404 or legacy 403 "node tokens cannot call the REST API": older server without this
//     endpoint → keep existing pairing without overwriting config.
//   - 401 invalid_setup_key or any other error: fail cleanly without touching daemon.json.
func (p pairer) redeemSetupKey(ctx context.Context, nodeToken, setupKey string) (setupKeyRedeemResult, error) {
	raw, err := json.Marshal(map[string]string{"setupKey": setupKey})
	if err != nil {
		return setupKeyRedeemResult{}, err
	}
	const path = "/api/devices/setup-keys/redeem"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.server, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return setupKeyRedeemResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(nodeToken))

	client := p.http
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return setupKeyRedeemResult{}, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var okResp setupKeyRedeemResponse
		if err := json.Unmarshal(data, &okResp); err != nil {
			return setupKeyRedeemResult{}, fmt.Errorf("%s: parse response: %w", path, err)
		}
		return setupKeyRedeemResult{
			Outcome:    redeemOutcomeMatched,
			NodeID:     okResp.NodeID,
			DeviceName: okResp.Name,
		}, nil
	}

	var apiErr struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &apiErr)
	msg := strings.TrimSpace(apiErr.Message)
	if msg == "" {
		msg = strings.TrimSpace(string(data))
	}

	switch {
	case resp.StatusCode == http.StatusNotFound,
		resp.StatusCode == http.StatusForbidden && strings.Contains(msg, "node tokens cannot call the REST API"):
		return setupKeyRedeemResult{Outcome: redeemOutcomeUnsupported, Reason: msg}, nil
	case resp.StatusCode == http.StatusUnauthorized && apiErr.Code != "invalid_setup_key":
		return setupKeyRedeemResult{Outcome: redeemOutcomeRevoked, Reason: msg}, nil
	case resp.StatusCode == http.StatusForbidden && apiErr.Code == "setup_key_mismatch":
		return setupKeyRedeemResult{Outcome: redeemOutcomeSwitchAccount, Reason: msg}, nil
	default:
		return setupKeyRedeemResult{}, fmt.Errorf("%s %s: %s", path, resp.Status, msg)
	}
}

// tryKeepExistingPairing handles `ton618-daemon pair` when this computer is already paired with
// the same server and `--force` was not passed.
//   - keep == true: keep the existing pairing (or return non-zero exitCode on error).
//   - keep == false: fall through to pair fresh with the new setup key (revoked node or key
//     belonging to a different account/workspace).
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
	res, err := p.redeemSetupKey(ctx, existing.Token, setupKey)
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
	case redeemOutcomeRevoked:
		if res.Reason != "" {
			fmt.Fprintf(out, "Existing pairing %s is no longer active (%s); pairing fresh.\n", existing.NodeID, res.Reason)
		} else {
			fmt.Fprintf(out, "Existing pairing %s is no longer active; pairing fresh.\n", existing.NodeID)
		}
		return 0, false
	default:
		return fatalf("pair: unexpected setup key redemption outcome"), true
	}
}
