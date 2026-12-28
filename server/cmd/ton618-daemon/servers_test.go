package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMgr struct {
	mu        sync.Mutex
	label     string
	installed bool
	enabled   bool
	running   bool
	spec      serviceSpec
	starts    int
	stops     int
	restarts  int
	removed   int
}

func (f *fakeMgr) Kind() string     { return "launchd" }
func (f *fakeMgr) Describe() string { return "LaunchAgent " + f.label }
func (f *fakeMgr) UnitPath() string { return "/fake/LaunchAgents/" + f.label + ".plist" }
func (f *fakeMgr) Notes() []string  { return nil }

func (f *fakeMgr) Install(spec serviceSpec) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	changed := !f.installed || f.spec.ConfigPath != spec.ConfigPath || f.spec.Label != spec.Label || !f.running
	f.spec = spec
	f.installed = true
	f.enabled = true
	f.running = true
	return changed, nil
}

func (f *fakeMgr) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.installed {
		return errServiceNotInstalled
	}
	f.enabled = true
	f.running = true
	f.starts++
	return nil
}

func (f *fakeMgr) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.installed {
		return errServiceNotInstalled
	}
	f.enabled = false
	f.running = false
	f.stops++
	return nil
}

func (f *fakeMgr) Restart() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.installed {
		return errServiceNotInstalled
	}
	f.enabled = true
	f.running = true
	f.restarts++
	return nil
}

func (f *fakeMgr) Uninstall() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed = false
	f.enabled = false
	f.running = false
	f.removed++
	return nil
}

func (f *fakeMgr) Status() (serviceStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return serviceStatus{Installed: f.installed, Enabled: f.enabled, Running: f.running}, nil
}

func captureStdout(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	return code, buf.String()
}

func TestServerSlugAndLabelSafety(t *testing.T) {
	cases := []struct {
		url      string
		want     string
		wantHash bool
	}{
		{"https://app.example.com", "app.example.com", false},
		{"wss://App.Example.com/ws/nodes", "app.example.com", false},
		{"http://app.example.com", "", true},
		{"https://app.example.com:8443", "", true},
		{"https://app.example.com/team", "", true},
		{"http://127.0.0.1:8618", "", true},
		{"https://a--b.example.com", "", true},
	}
	seen := map[string]string{}
	for _, tc := range cases {
		got, err := serverSlug(tc.url)
		if err != nil {
			t.Fatalf("serverSlug(%q): %v", tc.url, err)
		}
		if tc.want != "" && got != tc.want {
			t.Errorf("serverSlug(%q) = %q, want %q", tc.url, got, tc.want)
		}
		if tc.wantHash && !strings.Contains(got, "--") {
			t.Errorf("serverSlug(%q) = %q, expected hash suffix", tc.url, got)
		}
		if strings.Contains(got, "/") || strings.Contains(got, "..") {
			t.Errorf("unsafe slug %q for %q", got, tc.url)
		}
		lbl := perServerLabel(defaultServiceLabel, got)
		if err := validLabel(lbl); err != nil {
			t.Errorf("invalid label %q for %q: %v", lbl, tc.url, err)
		}
		canon, _ := normalizeServerArg(tc.url)
		if prev, dup := seen[got]; dup && prev != canon {
			t.Errorf("slug collision %q between %q and %q", got, prev, canon)
		}
		seen[got] = canon
	}
	if _, err := serverSlug("ftp://bad.example"); err == nil {
		t.Error("expected ftp URL to fail")
	}
}

func TestMultiServerIsolationAndLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TON618_DAEMON_CONFIG", "")
	t.Setenv("TON618_SERVICE_LABEL", "")

	managers := map[string]*fakeMgr{}
	var mu sync.Mutex
	oldOpen := openServiceManager
	openServiceManager = func(label string) (serviceManager, error) {
		if err := validLabel(label); err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		if m, ok := managers[label]; ok {
			return m, nil
		}
		m := &fakeMgr{label: label}
		managers[label] = m
		return m, nil
	}
	t.Cleanup(func() { openServiceManager = oldOpen })
	oldBin := resolveDaemonBinary
	resolveDaemonBinary = func() (string, error) { return "/fake/ton618-daemon", nil }
	t.Cleanup(func() { resolveDaemonBinary = oldBin })

	// 1. Existing single-server CLI pairing stays in ~/.ton618/daemon.json + ai.ton618.daemon.
	legacyPath := filepath.Join(home, ".ton618", "daemon.json")
	if err := writeSavedConfig(legacyPath, savedConfig{
		Server: "https://alpha.example",
		NodeID: "device-alpha",
		Token:  "ton_nt_alpha",
		Kind:   "device",
		Name:   "Work Mac",
	}); err != nil {
		t.Fatal(err)
	}
	if code := runStart([]string{"--wait", "0"}); code != 0 {
		t.Fatalf("start alpha exited %d", code)
	}
	if m := managers[defaultServiceLabel]; m == nil || !m.installed || !m.running {
		t.Fatalf("expected legacy service %s to be installed and running", defaultServiceLabel)
	}

	// 2. Desktop installing for a SECOND server (beta) must NOT overwrite alpha or return exit 4.
	t.Setenv("TON618_NODE_TOKEN", "ton_nt_beta")
	code, out := captureStdout(t, func() int {
		return runInstall([]string{
			"--server", "https://beta.example",
			"--node-id", "device-beta",
			"--name", "Work Mac",
			"--managed-by", "desktop",
			"--wait", "0",
		})
	})
	if code != 0 {
		t.Fatalf("install beta exited %d, out=%s", code, out)
	}
	var betaRep statusReport
	if err := json.Unmarshal([]byte(out), &betaRep); err != nil {
		t.Fatalf("parse beta status JSON: %v\n%s", err, out)
	}
	wantBetaLabel := defaultServiceLabel + ".beta.example"
	wantBetaCfg := filepath.Join(home, ".ton618", "daemons", "beta.example.json")
	if betaRep.Label != wantBetaLabel || betaRep.ConfigPath != wantBetaCfg || betaRep.Server != "https://beta.example" {
		t.Fatalf("unexpected beta report: %+v", betaRep)
	}
	if m := managers[wantBetaLabel]; m == nil || !m.installed || !m.running || m.spec.ConfigPath != wantBetaCfg {
		t.Fatalf("expected per-server service %s with config %s", wantBetaLabel, wantBetaCfg)
	}
	// Verify launchd plist for per-server service has RunAtLoad, KeepAlive and isolated config/label.
	plist := launchdPlist(managers[wantBetaLabel].spec)
	for _, want := range []string{
		"<string>" + wantBetaLabel + "</string>",
		"<string>" + wantBetaCfg + "</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<true/>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("beta plist missing %q", want)
		}
	}
	// Alpha's config and service are completely untouched.
	alphaCfg, err := loadSavedConfig(legacyPath)
	if err != nil || alphaCfg.Server != "https://alpha.example" || alphaCfg.NodeID != "device-alpha" {
		t.Fatalf("alpha pairing clobbered: %+v, err=%v", alphaCfg, err)
	}

	// 3. Desktop installing against alpha (same server, different nodeId, CLI-owned) still exits 4.
	t.Setenv("TON618_NODE_TOKEN", "ton_nt_alpha_desktop")
	if code := runInstall([]string{
		"--server", "https://alpha.example",
		"--node-id", "device-alpha-desktop",
		"--name", "Work Mac",
		"--managed-by", "desktop",
		"--wait", "0",
	}); code != 4 {
		t.Fatalf("expected exit 4 when CLI owns same server, got %d", code)
	}

	// 4. status --json without --server lists both servers; --server returns only that server.
	t.Setenv("TON618_NODE_TOKEN", "")
	code, allJSON := captureStdout(t, func() int { return runStatus([]string{"--json"}) })
	if code != 0 {
		t.Fatalf("status --json exited %d", code)
	}
	var allRep statusReport
	if err := json.Unmarshal([]byte(allJSON), &allRep); err != nil {
		t.Fatalf("unmarshal all status: %v", err)
	}
	if len(allRep.Servers) != 2 {
		t.Fatalf("expected 2 servers in status, got %d", len(allRep.Servers))
	}

	code, onlyBeta := captureStdout(t, func() int { return runStatus([]string{"--json", "--server", "wss://beta.example/ws/nodes"}) })
	if code != 0 {
		t.Fatalf("status --server beta exited %d", code)
	}
	var oneRep statusReport
	if err := json.Unmarshal([]byte(onlyBeta), &oneRep); err != nil {
		t.Fatalf("unmarshal beta status: %v", err)
	}
	if oneRep.Server != "https://beta.example" || len(oneRep.Servers) != 0 {
		t.Fatalf("expected single beta status, got %+v", oneRep)
	}

	// 5. stop --server beta stops ONLY beta; alpha keeps running.
	if code := runStop([]string{"--server", "https://beta.example"}); code != 0 {
		t.Fatalf("stop beta exited %d", code)
	}
	if managers[wantBetaLabel].running || !managers[defaultServiceLabel].running {
		t.Fatalf("expected beta stopped and alpha running: beta=%v alpha=%v", managers[wantBetaLabel].running, managers[defaultServiceLabel].running)
	}

	// 6. start without --server starts both back up.
	if code := runStart([]string{"--wait", "0"}); code != 0 {
		t.Fatalf("start all exited %d", code)
	}
	if !managers[wantBetaLabel].running || !managers[defaultServiceLabel].running {
		t.Fatalf("expected both services running after start")
	}

	// 7. uninstall without --server or --all refuses when multiple servers exist.
	if code := runUninstall(nil); code != 2 {
		t.Fatalf("expected exit 2 for ambiguous uninstall, got %d", code)
	}
	// uninstall --server beta removes ONLY beta.
	if code := runUninstall([]string{"--server", "https://beta.example"}); code != 0 {
		t.Fatalf("uninstall beta exited %d", code)
	}
	if _, err := os.Stat(wantBetaCfg); !os.IsNotExist(err) {
		t.Fatalf("beta config should be removed, err=%v", err)
	}
	if _, err := loadSavedConfig(legacyPath); err != nil {
		t.Fatalf("alpha config should remain intact: %v", err)
	}
	if !managers[defaultServiceLabel].running || managers[wantBetaLabel].installed {
		t.Fatalf("expected alpha running and beta uninstalled")
	}

	// 8. Explicit TON618_DAEMON_CONFIG stays pinned to that exact path (never redirects to daemons/).
	customCfg := filepath.Join(home, "custom-daemon.json")
	t.Setenv("TON618_DAEMON_CONFIG", customCfg)
	t.Setenv("TON618_SERVICE_LABEL", "ai.ton618.daemon.custom")
	t.Setenv("TON618_NODE_TOKEN", "ton_nt_custom")
	code, customOut := captureStdout(t, func() int {
		return runInstall([]string{
			"--server", "https://gamma.example",
			"--node-id", "device-gamma",
			"--name", "Work Mac",
			"--managed-by", "desktop",
			"--wait", "0",
		})
	})
	if code != 0 {
		t.Fatalf("install custom exited %d, out=%s", code, customOut)
	}
	if _, err := loadSavedConfig(customCfg); err != nil {
		t.Fatalf("expected custom config at %s: %v", customCfg, err)
	}
	if m := managers["ai.ton618.daemon.custom"]; m == nil || !m.installed || m.spec.ConfigPath != customCfg {
		t.Fatalf("expected custom service label to stay pinned to %s", customCfg)
	}
}

func TestMultiServerOverridesNeverSplitAcrossServers(t *testing.T) {
	for _, mode := range []string{"server_and_label", "server_and_config", "inherited_other_config"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("TON618_DAEMON_CONFIG", "")
			t.Setenv("TON618_SERVICE_LABEL", "")

			managers := map[string]*fakeMgr{}
			oldOpen, oldBin := openServiceManager, resolveDaemonBinary
			openServiceManager = func(label string) (serviceManager, error) {
				if managers[label] == nil {
					managers[label] = &fakeMgr{label: label}
				}
				return managers[label], nil
			}
			resolveDaemonBinary = func() (string, error) { return "/fake/ton618-daemon", nil }
			t.Cleanup(func() { openServiceManager, resolveDaemonBinary = oldOpen, oldBin })

			t.Setenv("TON618_NODE_TOKEN", "tok-alpha")
			if rc, _ := captureStdout(t, func() int {
				return runInstall([]string{"--server", "https://alpha.example", "--node-id", "alpha", "--managed-by", "desktop", "--wait", "0"})
			}); rc != 0 {
				t.Fatalf("install alpha: %d", rc)
			}
			t.Setenv("TON618_NODE_TOKEN", "tok-beta")
			if rc, _ := captureStdout(t, func() int {
				return runInstall([]string{"--server", "https://beta.example", "--node-id", "beta", "--managed-by", "desktop", "--wait", "0"})
			}); rc != 0 {
				t.Fatalf("install beta: %d", rc)
			}
			t.Setenv("TON618_NODE_TOKEN", "")

			alphaCfg := legacyDefaultConfigPath()
			betaCfg := perServerConfigPath("beta.example")
			betaLabel := perServerLabel(defaultServiceLabel, "beta.example")
			args := []string{"--server", "https://beta.example"}
			wantExit := 0
			switch mode {
			case "server_and_label":
				args = append(args, "--label", betaLabel)
			case "server_and_config":
				args = append(args, "--config", betaCfg)
			case "inherited_other_config":
				t.Setenv("TON618_DAEMON_CONFIG", alphaCfg)
				wantExit = 1
			}
			rc := runUninstall(args)
			if rc != wantExit {
				t.Fatalf("mode %s: exit=%d, want %d", mode, rc, wantExit)
			}
			// Alpha must NEVER be touched in any mode.
			if _, err := os.Stat(alphaCfg); err != nil || !managers[defaultServiceLabel].running {
				t.Fatalf("mode %s touched alpha: cfgErr=%v running=%v", mode, err, managers[defaultServiceLabel].running)
			}
			if wantExit == 0 {
				if _, err := os.Stat(betaCfg); !os.IsNotExist(err) || managers[betaLabel].running {
					t.Fatalf("mode %s left beta behind: cfgErr=%v running=%v", mode, err, managers[betaLabel].running)
				}
			}
		})
	}
}

func TestDefaultPortCanonicalizationMatchesExistingPairing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TON618_DAEMON_CONFIG", "")
	t.Setenv("TON618_SERVICE_LABEL", "")
	oldOpen, oldBin := openServiceManager, resolveDaemonBinary
	openServiceManager = func(label string) (serviceManager, error) { return &fakeMgr{label: label}, nil }
	resolveDaemonBinary = func() (string, error) { return "/fake/ton618-daemon", nil }
	t.Cleanup(func() { openServiceManager, resolveDaemonBinary = oldOpen, oldBin })

	if err := writeSavedConfig(legacyDefaultConfigPath(), savedConfig{
		Server: "https://one.example:443", NodeID: "cli-one", Token: "tok-cli", Kind: "device",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TON618_NODE_TOKEN", "tok-desk")
	if rc, _ := captureStdout(t, func() int {
		return runInstall([]string{"--server", "https://one.example", "--node-id", "desk-one", "--managed-by", "desktop", "--wait", "0"})
	}); rc != 4 {
		t.Fatalf("expected exit 4 when saved CLI pairing uses explicit :443, got %d", rc)
	}
}

func TestPairReResolvesAfterApprovalUnderRegistryLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TON618_DAEMON_CONFIG", "")
	t.Setenv("TON618_SERVICE_LABEL", "")
	t.Setenv("TON618_NODE_TOKEN", "")

	managers := map[string]*fakeMgr{}
	oldOpen, oldBin := openServiceManager, resolveDaemonBinary
	openServiceManager = func(label string) (serviceManager, error) {
		if managers[label] == nil {
			managers[label] = &fakeMgr{label: label}
		}
		return managers[label], nil
	}
	resolveDaemonBinary = func() (string, error) { return "/fake/ton618-daemon", nil }
	t.Cleanup(func() { openServiceManager, resolveDaemonBinary = oldOpen, oldBin })

	pollStarted := make(chan struct{})
	releasePoll := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/devices/pair/start":
			_ = json.NewEncoder(w).Encode(pairStartResponse{PairingID: "p1", Approved: true})
		case "/api/devices/pair/poll":
			close(pollStarted)
			<-releasePoll
			_ = json.NewEncoder(w).Encode(pairPollResponse{Status: "approved", NodeID: "cli-node", Token: "tok-cli"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pairDone := make(chan int, 1)
	go func() {
		pairDone <- runPairTo([]string{"--server", srv.URL, "--no-run"}, io.Discard)
	}()

	select {
	case <-pollStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("pair never reached poll")
	}

	// While CLI pair waits for approval, Desktop claims the legacy slot for another server.
	t.Setenv("TON618_NODE_TOKEN", "tok-desktop")
	if rc, _ := captureStdout(t, func() int {
		return runInstall([]string{"--server", "https://desktop.example", "--node-id", "desktop-node", "--managed-by", "desktop", "--wait", "0"})
	}); rc != 0 {
		t.Fatalf("desktop install exited %d", rc)
	}

	close(releasePoll)
	if rc := <-pairDone; rc != 0 {
		t.Fatalf("cli pair exited %d", rc)
	}

	all := discoverDaemonTargets(defaultServiceLabel)
	if len(all) != 2 {
		t.Fatalf("expected 2 distinct pairings after concurrent pair/install, got %d", len(all))
	}
	deskCfg, err := loadSavedConfig(managers[defaultServiceLabel].spec.ConfigPath)
	if err != nil || deskCfg.NodeID != "desktop-node" || deskCfg.Server != "https://desktop.example" {
		t.Fatalf("desktop pairing was overwritten: %+v, err=%v", deskCfg, err)
	}
}

func TestInstallRefusesOverwriteOfDifferentDesktopServerOnPinnedConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TON618_DAEMON_CONFIG", "")
	t.Setenv("TON618_SERVICE_LABEL", "")

	managers := map[string]*fakeMgr{}
	oldOpen, oldBin := openServiceManager, resolveDaemonBinary
	openServiceManager = func(label string) (serviceManager, error) {
		if managers[label] == nil {
			managers[label] = &fakeMgr{label: label}
		}
		return managers[label], nil
	}
	resolveDaemonBinary = func() (string, error) { return "/fake/ton618-daemon", nil }
	t.Cleanup(func() { openServiceManager, resolveDaemonBinary = oldOpen, oldBin })

	t.Setenv("TON618_NODE_TOKEN", "tok-alpha-1")
	if rc, _ := captureStdout(t, func() int {
		return runInstall([]string{"--server", "https://alpha.example", "--node-id", "alpha", "--managed-by", "desktop", "--wait", "0"})
	}); rc != 0 {
		t.Fatalf("install alpha: %d", rc)
	}
	alphaPath := legacyDefaultConfigPath()
	// Pinning Alpha's config while installing Beta must fail without touching Alpha or restarting Alpha.
	t.Setenv("TON618_DAEMON_CONFIG", alphaPath)
	t.Setenv("TON618_NODE_TOKEN", "tok-beta-1")
	if rc, _ := captureStdout(t, func() int {
		return runInstall([]string{"--server", "https://beta.example", "--node-id", "beta", "--managed-by", "desktop", "--wait", "0"})
	}); rc == 0 {
		t.Fatalf("expected non-zero exit when pinned config belongs to another desktop server")
	}
	cfg, err := loadSavedConfig(alphaPath)
	if err != nil || cfg.Server != "https://alpha.example" || cfg.NodeID != "alpha" || managers[defaultServiceLabel].restarts != 0 {
		t.Fatalf("alpha was modified or restarted: cfg=%+v err=%v restarts=%d", cfg, err, managers[defaultServiceLabel].restarts)
	}
	// Same-server renewal on the pinned config still succeeds.
	t.Setenv("TON618_NODE_TOKEN", "tok-alpha-2")
	if rc, _ := captureStdout(t, func() int {
		return runInstall([]string{"--server", "https://alpha.example", "--node-id", "alpha", "--managed-by", "desktop", "--wait", "0"})
	}); rc != 0 {
		t.Fatalf("expected same-server renewal to succeed, got %d", rc)
	}
	cfg, _ = loadSavedConfig(alphaPath)
	if cfg.Token != "tok-alpha-2" {
		t.Fatalf("expected renewed token, got %q", cfg.Token)
	}
}
