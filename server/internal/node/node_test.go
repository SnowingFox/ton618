package node_test

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestAllowlistedReadPathAndLocalURLSecurity(t *testing.T) {
	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}

	allowed := []string{
		"~/.config/magpie/gateway.json",
		"~/.config/magpie/quotas.json",
	}
	for _, p := range allowed {
		if _, err := node.ValidateAllowlistedReadPathForHome(home, p); err != nil {
			t.Fatalf("expected %q to be allowed, got error: %v", p, err)
		}
	}

	denied := []string{
		"~/.config/magpie/logins.json",
		"~/.config/magpie/plugin-auth.json",
		"~/.ssh/id_ed25519",
		"~/.ssh/id_rsa",
		// TON-160: no device's ssh config is read either.
		"~/.ssh/config",
		"~/.ssh/config.d/work.conf",
		"/etc/passwd",
		"~/.config/magpie/../../.ssh/id_ed25519",
	}
	for _, p := range denied {
		if got, err := node.ValidateAllowlistedReadPathForHome(home, p); err == nil {
			t.Fatalf("expected %q to be denied, but resolved to %q", p, got)
		}
	}

	// Local HTTP URL allowlist checks
	if err := node.ValidateLocalHTTPURL("http://127.0.0.1:3425/v1/models", false); err != nil {
		t.Fatalf("expected 127.0.0.1 allowed: %v", err)
	}
	if err := node.ValidateLocalHTTPURL("http://localhost:3425/v1/models", false); err != nil {
		t.Fatalf("expected localhost allowed: %v", err)
	}
	if err := node.ValidateLocalHTTPURL("http://169.254.169.254/latest/meta-data", false); err == nil {
		t.Fatalf("expected metadata IP to be rejected")
	}
	if err := node.ValidateLocalHTTPURL("https://example.com/v1/models", false); err == nil {
		t.Fatalf("expected remote domain to be rejected")
	}
}

func TestDaemonTunnelEndToEnd(t *testing.T) {
	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(magpieDir, "gateway.json"), []byte(`{"addr":"127.0.0.1:3425"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Local HTTP test server simulating Magpie on 127.0.0.1
	magpieStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"auto/claude-opus-5-5"}]}`))
	}))
	defer magpieStub.Close()

	// NodeHub WebSocket server
	connectedCh := make(chan protocol.NodeInfo, 4)
	hub := node.NewNodeHub("default", func(info protocol.NodeInfo) {
		if info.Status == protocol.NodeStatusOnline && !info.Embedded {
			select {
			case connectedCh <- info:
			default:
			}
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	wsSrv := httptest.NewServer(mux)
	defer wsSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/ws/nodes"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:     wsURL,
		NodeID:          "daemon-test-1",
		Name:            "Test Edge Mac",
		HomeDirOverride: home,
		Logger:          log.New(io.Discard, "", 0),
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.RunOnce(ctx)
	}()

	select {
	case info := <-connectedCh:
		if info.ID != "daemon-test-1" || info.Name != "Test Edge Mac" {
			t.Fatalf("unexpected registered node info: %+v", info)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for daemon registration")
	}

	rt, ok := hub.GetNode("daemon-test-1")
	if !ok {
		t.Fatalf("expected daemon-test-1 in hub")
	}

	// 1. ReadFile (allowlisted vs denied)
	data, err := rt.ReadFile(ctx, "~/.config/magpie/gateway.json")
	if err != nil || !strings.Contains(string(data), "127.0.0.1:3425") {
		t.Fatalf("remote ReadFile gateway.json failed: data=%q err=%v", string(data), err)
	}
	if _, err := rt.ReadFile(ctx, "~/.config/magpie/logins.json"); err == nil {
		t.Fatalf("expected remote ReadFile logins.json to be rejected")
	}

	// 2. HTTPGetLocal
	body, status, err := rt.HTTPGetLocal(ctx, magpieStub.URL+"/v1/models")
	if err != nil || status != 200 || !strings.Contains(string(body), "auto/claude-opus-5-5") {
		t.Fatalf("remote HTTPGetLocal failed: status=%d body=%q err=%v", status, string(body), err)
	}

	// 2b. ProxyHTTP over WebSocket tunnel (loopback allowlisted)
	proxyResp, err := rt.ProxyHTTP(ctx, node.ProxyHTTPRequest{
		Method:  http.MethodGet,
		URL:     magpieStub.URL + "/v1/models",
		Headers: map[string]string{"Accept": "application/json"},
	})
	if err != nil || proxyResp.StatusCode != 200 {
		t.Fatalf("remote ProxyHTTP failed: resp=%+v err=%v", proxyResp, err)
	}
	proxyBody := proxyResp.Body
	if proxyResp.Stream != nil {
		proxyBody, err = io.ReadAll(proxyResp.Stream)
		_ = proxyResp.Stream.Close()
		if err != nil {
			t.Fatalf("read remote ProxyHTTP stream: %v", err)
		}
	}
	if !strings.Contains(string(proxyBody), "auto/claude-opus-5-5") {
		t.Fatalf("remote ProxyHTTP unexpected body: %q", string(proxyBody))
	}
	if _, err := rt.ProxyHTTP(ctx, node.ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    "https://example.com/v1/models",
	}); err == nil {
		t.Fatalf("expected non-loopback ProxyHTTP URL to be rejected")
	}

	// 3. ExecOnce over remote target
	tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "printf 'from-daemon'",
		Shell:   true,
	})
	if err != nil || res.ExitCode != 0 || res.Stdout != "from-daemon" {
		t.Fatalf("remote ExecOnce failed: res=%+v err=%v", res, err)
	}

	// 4. Bidirectional ExecStream over WebSocket tunnel
	proc, err := tgt.ExecStream(ctx, target.ExecRequest{Command: "cat"})
	if err != nil {
		t.Fatalf("remote ExecStream failed: %v", err)
	}
	if _, err := io.WriteString(proc.Stdin, "ping-over-ws\n"); err != nil {
		t.Fatalf("write remote stdin: %v", err)
	}
	_ = proc.Stdin.Close()

	outBytes, err := io.ReadAll(proc.Stdout)
	if err != nil {
		t.Fatalf("read remote stdout: %v", err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("remote proc.Wait: %v", err)
	}
	if string(outBytes) != "ping-over-ws\n" {
		t.Fatalf("unexpected remote stream output: %q", string(outBytes))
	}

	// Clean shutdown
	cancel()
	select {
	case <-errCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after context cancellation")
	}
}
