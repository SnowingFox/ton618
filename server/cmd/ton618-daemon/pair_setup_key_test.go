package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type fakeRedeemPairServer struct {
	mu           sync.Mutex
	redeemCalls  int
	pairCalls    int
	lastAuth     string
	lastSetupKey string
	redeemStatus int
	redeemBody   string
	nextNodeID   string
	nextToken    string
}

func (f *fakeRedeemPairServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/devices/setup-keys/redeem":
		f.redeemCalls++
		f.lastAuth = r.Header.Get("Authorization")
		var in map[string]string
		_ = json.Unmarshal(body, &in)
		f.lastSetupKey = in["setupKey"]
		status := f.redeemStatus
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		if f.redeemBody != "" {
			_, _ = w.Write([]byte(f.redeemBody))
		} else {
			_, _ = w.Write([]byte(`{"setupKeyId":"sk-1","nodeId":"device-existing","name":"Studio Mac","alreadyPaired":true}`))
		}
	case "/api/devices/pair/start":
		f.pairCalls++
		var in map[string]string
		_ = json.Unmarshal(body, &in)
		f.lastSetupKey = in["setupKey"]
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"pairingId":"p-new","code":"ABCD-2345","pollSecret":"sec-new","expiresAt":"2026-12-21T23:59:59Z","approved":true}`))
	case "/api/devices/pair/poll":
		nodeID := f.nextNodeID
		if nodeID == "" {
			nodeID = "device-fresh"
		}
		tok := f.nextToken
		if tok == "" {
			tok = "ton_nt_fresh"
		}
		_, _ = w.Write([]byte(`{"status":"approved","nodeId":"` + nodeID + `","token":"` + tok + `"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func seedDaemonConfig(t *testing.T, serverURL string) string {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "daemon.json")
	cfg := savedConfig{
		Server: serverURL,
		NodeID: "device-existing",
		Token:  "ton_nt_existing",
		Kind:   "device",
		Name:   "Studio Mac",
	}
	if err := writeSavedConfig(cfgPath, cfg); err != nil {
		t.Fatalf("writeSavedConfig: %v", err)
	}
	return cfgPath
}

func TestRunPairAlreadyPairedRedeemsSetupKey(t *testing.T) {
	fake := &fakeRedeemPairServer{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	cfgPath := seedDaemonConfig(t, srv.URL)
	t.Setenv("TON618_SETUP_KEY", "")

	var out bytes.Buffer
	code := runPairTo([]string{"--server", srv.URL, "--key", "ton_dk_valid", "--config", cfgPath, "--no-run"}, &out)
	if code != 0 {
		t.Fatalf("runPair exit = %d, want 0", code)
	}
	if fake.redeemCalls != 1 || fake.pairCalls != 0 {
		t.Fatalf("redeemCalls=%d pairCalls=%d, want 1, 0", fake.redeemCalls, fake.pairCalls)
	}
	if fake.lastAuth != "Bearer ton_nt_existing" || fake.lastSetupKey != "ton_dk_valid" {
		t.Fatalf("auth=%q setupKey=%q", fake.lastAuth, fake.lastSetupKey)
	}
	if !strings.Contains(out.String(), "already paired") || !strings.Contains(out.String(), "Studio Mac") || strings.Contains(out.String(), "Switching this computer") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
	loaded, err := loadSavedConfig(cfgPath)
	if err != nil || loaded.NodeID != "device-existing" || loaded.Token != "ton_nt_existing" {
		t.Fatalf("existing config should be preserved: %+v (%v)", loaded, err)
	}
}

func TestRunPairAlreadyPairedEnvSetupKey(t *testing.T) {
	fake := &fakeRedeemPairServer{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	cfgPath := seedDaemonConfig(t, srv.URL)
	t.Setenv("TON618_SETUP_KEY", "ton_dk_from_env")

	var out bytes.Buffer
	code := runPairTo([]string{"--server", srv.URL, "--config", cfgPath, "--no-run"}, &out)
	if code != 0 {
		t.Fatalf("runPair exit = %d, want 0", code)
	}
	if fake.redeemCalls != 1 || fake.lastSetupKey != "ton_dk_from_env" || fake.pairCalls != 0 {
		t.Fatalf("redeemCalls=%d pairCalls=%d key=%q", fake.redeemCalls, fake.pairCalls, fake.lastSetupKey)
	}
}

func TestRunPairAlreadyPairedRejectsInvalidSetupKey(t *testing.T) {
	fake := &fakeRedeemPairServer{
		redeemStatus: http.StatusUnauthorized,
		redeemBody:   `{"code":"invalid_setup_key","message":"this setup key expired or was already used"}`,
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	cfgPath := seedDaemonConfig(t, srv.URL)
	t.Setenv("TON618_SETUP_KEY", "")

	var out bytes.Buffer
	code := runPairTo([]string{"--server", srv.URL, "--key", "ton_dk_expired", "--config", cfgPath, "--no-run"}, &out)
	if code == 0 {
		t.Fatalf("expected non-zero exit for expired/used setup key")
	}
	if fake.redeemCalls != 1 || fake.pairCalls != 0 {
		t.Fatalf("redeemCalls=%d pairCalls=%d, want 1, 0", fake.redeemCalls, fake.pairCalls)
	}
	loaded, err := loadSavedConfig(cfgPath)
	if err != nil || loaded.NodeID != "device-existing" || loaded.Token != "ton_nt_existing" {
		t.Fatalf("existing config must not be overwritten on invalid key: %+v (%v)", loaded, err)
	}
}

func TestRunPairAlreadyPairedRevokedOrForeignRePairs(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantSwitch bool
	}{
		{
			name:   "revoked node token",
			status: http.StatusUnauthorized,
			body:   `{"code":"unauthorized","message":"token revoked"}`,
		},
		{
			name:   "revoked node row",
			status: http.StatusUnauthorized,
			body:   `{"code":"node_revoked","message":"this computer's pairing was revoked"}`,
		},
		{
			name:       "foreign workspace or user switches computer",
			status:     http.StatusForbidden,
			body:       `{"code":"setup_key_mismatch","message":"this setup key belongs to another workspace or user"}`,
			wantSwitch: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeRedeemPairServer{
				redeemStatus: tc.status,
				redeemBody:   tc.body,
				nextNodeID:   "device-repaired",
				nextToken:    "ton_nt_repaired",
			}
			srv := httptest.NewServer(fake)
			defer srv.Close()

			cfgPath := seedDaemonConfig(t, srv.URL)
			t.Setenv("TON618_SETUP_KEY", "")

			var out bytes.Buffer
			code := runPairTo([]string{"--server", srv.URL, "--key", "ton_dk_fresh", "--config", cfgPath, "--no-run"}, &out)
			if code != 0 {
				t.Fatalf("runPair exit = %d, want 0", code)
			}
			if fake.redeemCalls != 1 || fake.pairCalls != 1 {
				t.Fatalf("redeemCalls=%d pairCalls=%d, want 1, 1", fake.redeemCalls, fake.pairCalls)
			}
			wantLine := "Switching this computer from device-existing (" + srv.URL + ") to the new account"
			if tc.wantSwitch && !strings.Contains(out.String(), wantLine) {
				t.Fatalf("stdout missing switch line %q: %q", wantLine, out.String())
			}
			if !tc.wantSwitch && strings.Contains(out.String(), "Switching this computer") {
				t.Fatalf("revoked re-pair should not print switch line: %q", out.String())
			}
			loaded, err := loadSavedConfig(cfgPath)
			if err != nil || loaded.NodeID != "device-repaired" || loaded.Token != "ton_nt_repaired" {
				t.Fatalf("expected fresh pairing saved, got %+v (%v)", loaded, err)
			}
		})
	}
}

func TestRunPairForceRePairsDirectly(t *testing.T) {
	fake := &fakeRedeemPairServer{
		nextNodeID: "device-forced",
		nextToken:  "ton_nt_forced",
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	cfgPath := seedDaemonConfig(t, srv.URL)
	t.Setenv("TON618_SETUP_KEY", "")

	var out bytes.Buffer
	code := runPairTo([]string{"--server", srv.URL, "--key", "ton_dk_force", "--force", "--config", cfgPath, "--no-run"}, &out)
	if code != 0 {
		t.Fatalf("runPair --force exit = %d, want 0", code)
	}
	if fake.redeemCalls != 0 || fake.pairCalls != 1 {
		t.Fatalf("redeemCalls=%d pairCalls=%d, want 0, 1", fake.redeemCalls, fake.pairCalls)
	}
	loaded, err := loadSavedConfig(cfgPath)
	if err != nil || loaded.NodeID != "device-forced" || loaded.Token != "ton_nt_forced" {
		t.Fatalf("expected forced fresh pairing saved, got %+v (%v)", loaded, err)
	}
}

func TestRunPairAlreadyPairedWithoutKeyAndLegacyServer(t *testing.T) {
	t.Run("without setup key skips redeem", func(t *testing.T) {
		fake := &fakeRedeemPairServer{}
		srv := httptest.NewServer(fake)
		defer srv.Close()

		cfgPath := seedDaemonConfig(t, srv.URL)
		t.Setenv("TON618_SETUP_KEY", "")

		var out bytes.Buffer
		if code := runPairTo([]string{"--server", srv.URL, "--config", cfgPath, "--no-run"}, &out); code != 0 {
			t.Fatalf("exit = %d", code)
		}
		if fake.redeemCalls != 0 || fake.pairCalls != 0 {
			t.Fatalf("redeemCalls=%d pairCalls=%d, want 0, 0", fake.redeemCalls, fake.pairCalls)
		}
	})

	t.Run("legacy server without redeem endpoint keeps pairing", func(t *testing.T) {
		fake := &fakeRedeemPairServer{
			redeemStatus: http.StatusForbidden,
			redeemBody:   `{"code":"forbidden","message":"node tokens cannot call the REST API"}`,
		}
		srv := httptest.NewServer(fake)
		defer srv.Close()

		cfgPath := seedDaemonConfig(t, srv.URL)
		t.Setenv("TON618_SETUP_KEY", "")

		var out bytes.Buffer
		if code := runPairTo([]string{"--server", srv.URL, "--key", "ton_dk_legacy", "--config", cfgPath, "--no-run"}, &out); code != 0 {
			t.Fatalf("exit = %d, want 0", code)
		}
		if fake.redeemCalls != 1 || fake.pairCalls != 0 {
			t.Fatalf("redeemCalls=%d pairCalls=%d, want 1, 0", fake.redeemCalls, fake.pairCalls)
		}
	})
}
