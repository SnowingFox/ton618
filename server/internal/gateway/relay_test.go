package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestGatewayRelayOfflineReturns503(t *testing.T) {
	hub := node.NewNodeHub("default", nil)
	relay := gateway.NewRelay(gateway.Config{
		NodeHub:      hub,
		RelayBaseURL: "http://127.0.0.1:8618/gateway",
		LocalMode:    true,
	})

	st := relay.Status(context.Background())
	if st.Mode != "relay" || st.DaemonOnline || st.MagpieReachable || st.OfficialAvailable {
		t.Fatalf("unexpected offline gateway status: %+v", st)
	}

	rec := httptest.NewRecorder()
	relay.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gateway/v1/models", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when daemon offline, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "daemon_offline") {
		t.Fatalf("expected daemon_offline error body, got %s", rec.Body.String())
	}
}

func TestGatewayRelayEmbeddedSSEAndModels(t *testing.T) {
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"auto/claude-opus-5-5"}]}`))
		case "/v1/messages":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"text\":\"hello\"}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = w.Write([]byte("event: message_stop\ndata: {}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer magpie.Close()

	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	gwAddr := strings.TrimPrefix(magpie.URL, "http://")
	if err := os.WriteFile(filepath.Join(magpieDir, "gateway.json"), []byte(`{"addr":"`+gwAddr+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	embedded := node.NewEmbeddedLocalNode("local-node", "default", "/tmp/galaxia-ssh-gwtest", filepath.Join(home, "wt"))
	embedded.SetHomeDirOverride(home)

	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(embedded)

	relay := gateway.NewRelay(gateway.Config{
		NodeHub:      hub,
		RelayBaseURL: "http://127.0.0.1:8618/gateway",
		LocalMode:    true,
	})

	st := relay.Status(context.Background())
	if !st.DaemonOnline || !st.MagpieReachable || st.ActiveNodeID != "local-node" || st.MagpieURL != magpie.URL {
		t.Fatalf("unexpected online status: %+v", st)
	}

	// GET /gateway/v1/models
	rec := httptest.NewRecorder()
	relay.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gateway/v1/models", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "auto/claude-opus-5-5") {
		t.Fatalf("GET /gateway/v1/models failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// POST /gateway/v1/messages (SSE pass-through)
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/gateway/v1/messages", bytes.NewBufferString(`{"model":"auto/claude-opus-5-5","stream":true}`))
	req.Header.Set("Content-Type", "application/json")
	relay.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(rec.Body.String(), "content_block_delta") {
		t.Fatalf("POST /gateway/v1/messages SSE failed: status=%d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	// RelayURLForTarget returns "" for local, rewritten host.docker.internal for docker, and base for ssh.
	if u := relay.RelayURLForTarget(context.Background(), protocol.TargetKindLocal); u != "" {
		t.Fatalf("expected empty relay url for local target, got %q", u)
	}
	if u := relay.RelayURLForTarget(context.Background(), protocol.TargetKindDocker); u != "http://host.docker.internal:8618/gateway" {
		t.Fatalf("expected docker relay url rewritten to host.docker.internal, got %q", u)
	}
	if u := relay.RelayURLForTarget(context.Background(), protocol.TargetKindSSH); u != "http://127.0.0.1:8618/gateway" {
		t.Fatalf("expected ssh relay url, got %q", u)
	}
}

func TestGatewayRelayOverRemoteDaemonAndDisconnect(t *testing.T) {
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"auto/gpt-6.2-sol"}]}`))
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"echoModel": reqBody["model"]})
		default:
			http.NotFound(w, r)
		}
	}))
	defer magpie.Close()

	home := t.TempDir()
	magpieDir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(magpieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	gwAddr := strings.TrimPrefix(magpie.URL, "http://")
	if err := os.WriteFile(filepath.Join(magpieDir, "gateway.json"), []byte(`{"addr":"`+gwAddr+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	connectedCh := make(chan protocol.NodeInfo, 2)
	disconnectedCh := make(chan protocol.NodeInfo, 2)
	hub := node.NewNodeHub("default", func(info protocol.NodeInfo) {
		if info.Status == protocol.NodeStatusOnline {
			connectedCh <- info
		} else {
			disconnectedCh <- info
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	wsSrv := httptest.NewServer(mux)
	defer wsSrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:     "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/ws/nodes",
		NodeID:          "daemon-relay-test",
		Name:            "MacBook Pro",
		HomeDirOverride: home,
		Logger:          log.New(io.Discard, "", 0),
	})
	go func() { _ = client.RunOnce(ctx) }()

	select {
	case <-connectedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon connect")
	}

	relay := gateway.NewRelay(gateway.Config{
		NodeHub:      hub,
		RelayBaseURL: "http://127.0.0.1:8618/gateway",
		LocalMode:    true,
	})

	// POST /gateway/v1/chat/completions tunneled via node.http_proxy RPC
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/gateway/v1/chat/completions", bytes.NewBufferString(`{"model":"auto/gpt-6.2-sol"}`))
	req.Header.Set("Content-Type", "application/json")
	relay.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "auto/gpt-6.2-sol") {
		t.Fatalf("remote daemon proxy failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Disconnect daemon -> relay immediately returns 503 daemon_offline!
	cancel()
	select {
	case <-disconnectedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon disconnect")
	}

	rec = httptest.NewRecorder()
	relay.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gateway/v1/models", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "daemon_offline") {
		t.Fatalf("expected 503 daemon_offline after disconnect, got %d body=%s", rec.Code, rec.Body.String())
	}
}

// TON-196: MagpieOnNode answers for one node only (the pairing "Magpie found" fact), false for
// unknown nodes and nodes without a Magpie gateway.
func TestMagpieOnNode(t *testing.T) {
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer magpie.Close()

	withMagpie := t.TempDir()
	if err := os.MkdirAll(filepath.Join(withMagpie, ".config", "magpie"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withMagpie, ".config", "magpie", "gateway.json"),
		[]byte(`{"addr":"`+strings.TrimPrefix(magpie.URL, "http://")+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	embedded := node.NewEmbeddedLocalNode("local-node", "default", "/tmp/galaxia-ssh-magpieonnode", filepath.Join(withMagpie, "wt"))
	embedded.SetHomeDirOverride(withMagpie)
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(embedded)
	relay := gateway.NewRelay(gateway.Config{NodeHub: hub, LocalMode: true})

	ctx := context.Background()
	if !relay.MagpieOnNode(ctx, "local-node") {
		t.Fatal("MagpieOnNode(local-node) = false, want true with a reachable gateway.json")
	}
	if relay.MagpieOnNode(ctx, "device-unknown") {
		t.Fatal("MagpieOnNode(unknown) = true, want false")
	}
	if relay.MagpieOnNode(ctx, "") {
		t.Fatal("MagpieOnNode(\"\") = true, want false")
	}
	var nilRelay *gateway.Relay
	if nilRelay.MagpieOnNode(ctx, "local-node") {
		t.Fatal("nil relay must report false")
	}
}
