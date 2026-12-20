package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newTemplateTestServer(t *testing.T, templatesJSON string) (*Server, *Store) {
	t.Helper()
	dir := t.TempDir()
	keysFile := filepath.Join(dir, "api-keys")
	if err := os.WriteFile(keysFile, []byte("e2b_testkey\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tplFile := filepath.Join(dir, "templates.json")
	if err := os.WriteFile(tplFile, []byte(templatesJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Domain:        "sandbox.test",
		StateDir:      dir,
		KeysFile:      keysFile,
		TemplatesFile: tplFile,
		DefaultCPU:    4,
		DefaultMemMB:  8192,
		DefaultDiskMB: 40960,
		MaxRunning:    10,
		CPUBudget:     64,
		MemBudgetMB:   65536,
		Passthrough:   map[string]string{},
	}
	m := NewManager(cfg, nil, store, nil)
	return NewServer(cfg, m), store
}

func TestTemplateAliasCapabilities(t *testing.T) {
	srv, _ := newTemplateTestServer(t, `{
	  "ton618-agent": {
	    "image": "e2b-template/ubuntu-24-04:latest",
	    "cpuCount": 4,
	    "memoryMB": 8192,
	    "diskSizeMB": 40960,
	    "os": "ubuntu-24.04",
	    "capabilities": {"pty": true, "desktop": true, "ports": true}
	  },
	  "legacy": {
	    "image": "e2b-template/legacy:latest",
	    "cpuCount": 4,
	    "memoryMB": 8192
	  }
	}`)

	req := httptest.NewRequest(http.MethodGet, "/templates/aliases/ton618-agent", nil)
	req.Header.Set("X-API-Key", "e2b_testkey")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		TemplateID   string               `json:"templateID"`
		Public       bool                 `json:"public"`
		OS           string               `json:"os"`
		CPUCount     int                  `json:"cpuCount"`
		MemoryMB     int                  `json:"memoryMB"`
		DiskSizeMB   int                  `json:"diskSizeMB"`
		Capabilities TemplateCapabilities `json:"capabilities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.TemplateID != "ton618-agent" || got.OS != "ubuntu-24.04" || got.CPUCount != 4 || got.MemoryMB != 8192 || got.DiskSizeMB != 40960 {
		t.Fatalf("unexpected template metadata: %+v", got)
	}
	if !got.Capabilities.PTY || !got.Capabilities.Desktop || !got.Capabilities.Ports || got.Capabilities.DesktopPort != 6080 {
		t.Fatalf("unexpected capabilities: %+v", got.Capabilities)
	}

	// Legacy template without explicit capabilities defaults to PTY + Ports, Desktop=false.
	req2 := httptest.NewRequest(http.MethodGet, "/templates/aliases/legacy", nil)
	req2.Header.Set("X-API-Key", "e2b_testkey")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("legacy status = %d", rec2.Code)
	}
	var got2 struct {
		Capabilities TemplateCapabilities `json:"capabilities"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &got2); err != nil {
		t.Fatal(err)
	}
	if !got2.Capabilities.PTY || !got2.Capabilities.Ports || got2.Capabilities.Desktop {
		t.Fatalf("unexpected legacy capabilities: %+v", got2.Capabilities)
	}
}

func TestSandboxDetailIncludesTrafficAccessToken(t *testing.T) {
	srv, store := newTemplateTestServer(t, `{"base":{"image":"e2b-template/ubuntu-24-04:latest"}}`)
	store.data.Sandboxes["sbx123"] = &Sandbox{
		ID:         "sbx123",
		TemplateID: "ton618-agent",
		State:      "running",
		EnvdToken:  "envd_tok",
		TrafficTok: "traffic_tok_secret",
		StartedAt:  time.Now().UTC(),
		EndAt:      time.Now().UTC().Add(time.Hour),
	}
	req := httptest.NewRequest(http.MethodGet, "/sandboxes/sbx123", nil)
	req.Header.Set("X-API-Key", "e2b_testkey")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["trafficAccessToken"] != "traffic_tok_secret" {
		t.Fatalf("trafficAccessToken = %v, want traffic_tok_secret", got["trafficAccessToken"])
	}
}

func TestProxySandboxWebSocketUpgradeAndTrafficToken(t *testing.T) {
	// Mock backend simulating websockify inside a sandbox: speaks HTTP 101 upgrade and echoes an RFB banner.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	backendPort, _ := strconv.Atoi(portStr)

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if strings.ToLower(req.Header.Get("Upgrade")) != "websocket" {
					_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
					return
				}
				// Verify traffic token was stripped before forwarding into the sandbox.
				if req.Header.Get("e2b-traffic-access-token") != "" {
					_, _ = io.WriteString(conn, "HTTP/1.1 500 Internal Server Error\r\nContent-Length: 4\r\n\r\nleak")
					return
				}
				_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: dummy\r\n\r\n")
				_, _ = io.WriteString(conn, "RFB 003.008\n")
				line, _ := br.ReadString('\n')
				_, _ = io.WriteString(conn, "ECHO:"+line)
			}(c)
		}
	}()

	srv, store := newTemplateTestServer(t, `{"base":{"image":"e2b-template/ubuntu-24-04:latest"}}`)
	store.data.Sandboxes["wsbox1"] = &Sandbox{
		ID:         "wsbox1",
		TemplateID: "ton618-agent",
		State:      "running",
		IP:         "127.0.0.1",
		EnvdToken:  "envd_tok",
		TrafficTok: "tok_ws_123",
		StartedAt:  time.Now().UTC(),
		EndAt:      time.Now().UTC().Add(time.Hour),
	}

	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Missing traffic token -> 403.
	req403, _ := http.NewRequest(http.MethodGet, ts.URL+"/websockify", nil)
	req403.Header.Set("E2b-Sandbox-Id", "wsbox1")
	req403.Header.Set("E2b-Sandbox-Port", strconv.Itoa(backendPort))
	resp403, err := http.DefaultClient.Do(req403)
	if err != nil {
		t.Fatal(err)
	}
	resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("without traffic token: status = %d, want 403", resp403.StatusCode)
	}

	// Valid traffic token + WebSocket upgrade -> 101 + full-duplex tunnel.
	addr := strings.TrimPrefix(ts.URL, "http://")
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	rawReq := "GET /websockify HTTP/1.1\r\n" +
		"Host: " + addr + "\r\n" +
		"Connection: Upgrade\r\n" +
		"Upgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"Sec-WebSocket-Key: dG9uNjE4dGVzdA==\r\n" +
		"E2b-Sandbox-Id: wsbox1\r\n" +
		"E2b-Sandbox-Port: " + strconv.Itoa(backendPort) + "\r\n" +
		"e2b-traffic-access-token: tok_ws_123\r\n\r\n"
	if _, err := io.WriteString(conn, rawReq); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade status = %d, want 101", resp.StatusCode)
	}
	banner, err := br.ReadString('\n')
	if err != nil || banner != "RFB 003.008\n" {
		t.Fatalf("banner = %q, err = %v", banner, err)
	}
	if _, err := io.WriteString(conn, "client-hello\n"); err != nil {
		t.Fatal(err)
	}
	echo, err := br.ReadString('\n')
	if err != nil || echo != "ECHO:client-hello\n" {
		t.Fatalf("echo = %q, err = %v", echo, err)
	}
}

func TestResolveHostname(t *testing.T) {
	if got := resolveHostname("", nil, ""); got != "cloud" {
		t.Fatalf("default hostname = %q, want cloud", got)
	}
	if got := resolveHostname("", map[string]string{"ton618.hostname": "Machine-01"}, "cloud"); got != "machine-01" {
		t.Fatalf("metadata hostname = %q, want machine-01", got)
	}
	if got := resolveHostname("devbox", map[string]string{"ton618.hostname": "other"}, "cloud"); got != "devbox" {
		t.Fatalf("explicit hostname = %q, want devbox", got)
	}
	for _, bad := range []string{"-bad", "bad-", "bad.host", "bad host", "bad;rm"} {
		if got := resolveHostname(bad, nil, "cloud"); got != "cloud" {
			t.Fatalf("invalid hostname %q -> %q, want cloud", bad, got)
		}
	}
}

func TestConnectRelayAllowlistAndRelays(t *testing.T) {
	cr, err := parseConnectRelay(
		"172.31.0.1:18443",
		"http://proxy.example.com:8118",
		"github.com,*.githubusercontent.com",
	)
	if err != nil || cr == nil {
		t.Fatalf("parseConnectRelay failed: cr=%v err=%v", cr, err)
	}
	if !cr.allowed("github.com") || !cr.allowed("raw.githubusercontent.com") {
		t.Fatal("expected github.com and raw.githubusercontent.com to be allowed")
	}
	for _, denied := range []string{"169.254.169.254", "10.0.0.1", "githubusercontent.com", "evil.example.com"} {
		if cr.allowed(denied) {
			t.Fatalf("expected %q to be denied", denied)
		}
	}

	relays := parseRelays("172.31.0.1:18618=https://ton618.example.com,172.31.0.1:18873=https://registry.npmjs.org|ro|rewrite|paths=*")
	if len(relays) != 2 {
		t.Fatalf("len(relays) = %d, want 2", len(relays))
	}
	if relays[0].ReadOnly || !relays[1].ReadOnly || !relays[1].RewriteBody {
		t.Fatalf("unexpected relay flags: %+v", relays)
	}
}

func TestDefaultFirewallDNSIsPublic(t *testing.T) {
	t.Setenv("E2BD_SANDBOX_DNS", "")
	fw := NewFirewall(&Config{})
	dns := fw.DNS()
	if len(dns) != 2 || dns[0] != "1.1.1.1" || dns[1] != "8.8.8.8" {
		t.Fatalf("default DNS = %v, want [1.1.1.1 8.8.8.8]", dns)
	}
}
