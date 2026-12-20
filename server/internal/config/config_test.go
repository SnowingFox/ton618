package config_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestResolveMachineAddr(t *testing.T) {
	for _, tc := range []struct{ raw, main, want string }{
		// Default: an ephemeral port on the main host, never main port + N (a derived port
		// can be invalid or owned by another process).
		{"", "127.0.0.1:8618", "127.0.0.1:0"},
		{"", "0.0.0.0:9000", "0.0.0.0:0"},
		{"", "[::1]:8618", "[::1]:0"},
		{"", "127.0.0.1:65530", "127.0.0.1:0"},
		{"", "garbage", "127.0.0.1:0"},
		{"127.0.0.1:8671", "127.0.0.1:8661", "127.0.0.1:8671"},
		{"off", "127.0.0.1:8618", ""},
		{" OFF ", "127.0.0.1:8618", ""},
		{"none", "127.0.0.1:8618", ""},
		{"false", "127.0.0.1:8618", ""},
	} {
		if got := config.ResolveMachineAddr(tc.raw, tc.main); got != tc.want {
			t.Fatalf("ResolveMachineAddr(%q, %q) = %q, want %q", tc.raw, tc.main, got, tc.want)
		}
	}
}

func TestMachineURLs(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cfg           config.Config
		wantHTTP, wsU string
	}{
		{"machine listener on loopback", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"},
			"http://127.0.0.1:8628", "ws://127.0.0.1:8628/ws/nodes"},
		{"wildcard bind", config.Config{Addr: "0.0.0.0:8618", MachineAddr: "0.0.0.0:8628"},
			"http://127.0.0.1:8628", "ws://127.0.0.1:8628/ws/nodes"},
		{"localhost", config.Config{Addr: "localhost:8618", MachineAddr: "localhost:8628"},
			"http://localhost:8628", "ws://localhost:8628/ws/nodes"},
		{"explicit LAN address kept", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "10.0.0.5:8628"},
			"http://10.0.0.5:8628", "ws://10.0.0.5:8628/ws/nodes"},
		{"listener off falls back to main", config.Config{Addr: "127.0.0.1:8618"},
			"http://127.0.0.1:8618", "ws://127.0.0.1:8618/ws/nodes"},
		{"public URL wins (remote/cloudflare machines)", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628", PublicURL: "https://ton.example.com/"},
			"https://ton.example.com", "wss://ton.example.com/ws/nodes"},
	} {
		if got := tc.cfg.MachineBaseURL(); got != tc.wantHTTP {
			t.Fatalf("%s: MachineBaseURL = %q, want %q", tc.name, got, tc.wantHTTP)
		}
		if got := tc.cfg.MachineWSURL(); got != tc.wsU {
			t.Fatalf("%s: MachineWSURL = %q, want %q", tc.name, got, tc.wsU)
		}
	}
	cfg := config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"}
	cfg.Machines.ServerWSURL = "ws://custom:1/ws/nodes"
	if got := cfg.MachineWSURL(); got != "ws://custom:1/ws/nodes" {
		t.Fatalf("TON618_MACHINE_SERVER_WS override: %q", got)
	}
}

func TestLoadMachineAddr(t *testing.T) {
	t.Setenv("TON618_ADDR", "127.0.0.1:8661")
	t.Setenv("TON618_MACHINE_ADDR", "")
	if got := config.Load().MachineAddr; got != "127.0.0.1:0" {
		t.Fatalf("default: %q", got)
	}
	t.Setenv("TON618_MACHINE_ADDR", "off")
	if got := config.Load().MachineAddr; got != "" {
		t.Fatalf("off: %q", got)
	}
}

func TestListenMachineRemembersEphemeralPort(t *testing.T) {
	state := filepath.Join(t.TempDir(), "machine-addr.json")
	ln, addr, err := config.ListenMachine("127.0.0.1:0", "127.0.0.1:8662", state)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") || strings.HasSuffix(addr, ":0") {
		t.Fatalf("bound address %q", addr)
	}
	_ = ln.Close()
	// The next boot reuses the remembered port (sleeping machines keep their URL).
	ln2, addr2, err := config.ListenMachine("127.0.0.1:0", "127.0.0.1:8662", state)
	if err != nil {
		t.Fatal(err)
	}
	if addr2 != addr {
		t.Fatalf("second boot bound %q, want remembered %q", addr2, addr)
	}
	// Taken: a fresh ephemeral port, remembered instead.
	ln3, addr3, err := config.ListenMachine("127.0.0.1:0", "127.0.0.1:8662", state)
	if err != nil {
		t.Fatal(err)
	}
	defer ln3.Close()
	_ = ln2.Close()
	if addr3 == addr {
		t.Fatalf("port in use but reused %q", addr3)
	}
	raw, _ := os.ReadFile(state)
	if !strings.Contains(string(raw), addr3) {
		t.Fatalf("state %s does not remember %s", raw, addr3)
	}
	// An explicit port is bound as is.
	if _, _, err := config.ListenMachine(addr3, "127.0.0.1:8662", state); err == nil {
		t.Fatal("explicit busy port should fail")
	}
}

func TestMachineURLUsesPublishedAddr(t *testing.T) {
	cfg := config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:0"}
	config.PublishMachineAddr("")
	if got := cfg.MachineBaseURL(); got != "http://127.0.0.1:8618" {
		t.Fatalf("before bind: %q", got)
	}
	config.PublishMachineAddr("127.0.0.1:54321")
	t.Cleanup(func() { config.PublishMachineAddr("") })
	if got := cfg.MachineBaseURL(); got != "http://127.0.0.1:54321" {
		t.Fatalf("after bind: %q", got)
	}
	if got := cfg.MachineWSURL(); got != "ws://127.0.0.1:54321/ws/nodes" {
		t.Fatalf("ws after bind: %q", got)
	}
}

func TestResolveLocalTrust(t *testing.T) {
	// TON-207: secret by default whatever else is enabled; loopback only on request.
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", config.LocalTrustSecret},
		{"loopback", config.LocalTrustLoopback},
		{" Loopback ", config.LocalTrustLoopback},
		{" Secret ", config.LocalTrustSecret},
		{"lopback", config.LocalTrustSecret}, // typos fail closed
	} {
		if got := config.ResolveLocalTrust(tc.raw); got != tc.want {
			t.Fatalf("ResolveLocalTrust(%q) = %q want %q", tc.raw, got, tc.want)
		}
	}
	// Machines default to off and the docker provider name is ignored.
	t.Setenv("TON618_MACHINES_ENABLED", "")
	t.Setenv("TON618_MACHINE_DEFAULT_PROVIDER", "docker")
	if c := config.Load(); c.Machines.Enabled || c.Machines.DefaultProvider != "" || c.LocalTrust != config.LocalTrustSecret {
		t.Fatalf("defaults: machines=%v provider=%q trust=%q", c.Machines.Enabled, c.Machines.DefaultProvider, c.LocalTrust)
	}
	t.Setenv("TON618_LOCAL_SECRET_FILE", "/tmp/x-secret")
	if got := config.Load().LocalSecretFile; got != "/tmp/x-secret" {
		t.Fatalf("secret file: %q", got)
	}
}

// docker-compose.yml runs the server in a container where the host's browser arrives from the
// docker bridge: it must use secret trust with a persisted secret, never trust the bridge.
func TestDockerComposeLocalTrust(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docker-compose.yml"))
	if err != nil {
		t.Skipf("docker-compose.yml: %v", err)
	}
	compose := string(raw)
	for _, want := range []string{"TON618_LOCAL_TRUST: ${TON618_LOCAL_TRUST:-secret}", "TON618_LOCAL_SECRET_FILE: /var/lib/ton618/local-secret", "ton618_state:/var/lib/ton618"} {
		if !strings.Contains(compose, want) {
			t.Fatalf("docker-compose.yml lacks %q", want)
		}
	}
	if regexp.MustCompile(`(?m)^\s+TON618_AUTH_TRUSTED_NETWORKS:`).MatchString(compose) {
		t.Fatal("docker-compose.yml must not trust the bridge network (every container on it would be the owner)")
	}
	t.Setenv("TON618_LOCAL_TRUST", "secret")
	t.Setenv("TON618_LOCAL_SECRET_FILE", "/var/lib/ton618/local-secret")
	if cfg := config.Load(); cfg.LocalTrust != config.LocalTrustSecret || cfg.LocalSecretFile != "/var/lib/ton618/local-secret" {
		t.Fatalf("compose env: %q %q", cfg.LocalTrust, cfg.LocalSecretFile)
	}
}

// TON-263: docker-compose.yml must bind published ports to 127.0.0.1 by default so Postgres
// (default credentials ton618:ton618) and ton618-server are not exposed on 0.0.0.0.
func TestDockerComposeLoopbackBinds(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docker-compose.yml"))
	if err != nil {
		t.Skipf("docker-compose.yml: %v", err)
	}
	compose := string(raw)
	for _, want := range []string{
		`"${POSTGRES_BIND:-127.0.0.1}:${POSTGRES_PORT:-5438}:5432"`,
		`"${TON618_BIND:-127.0.0.1}:${TON618_PORT:-8618}:8618"`,
	} {
		if !strings.Contains(compose, want) {
			t.Fatalf("docker-compose.yml lacks loopback port binding %s", want)
		}
	}
	inPorts := false
	portsIndent := 0
	portCount := 0
	for _, line := range strings.Split(compose, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if trimmed == "ports:" {
			inPorts = true
			portsIndent = indent
			continue
		}
		if inPorts {
			if indent <= portsIndent {
				inPorts = false
				continue
			}
			if strings.HasPrefix(trimmed, "- ") {
				portCount++
				spec := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'`)
				if !strings.Contains(spec, "127.0.0.1") || strings.Contains(spec, "0.0.0.0") {
					t.Fatalf("docker-compose.yml port mapping %q must bind 127.0.0.1 by default", spec)
				}
			}
		}
	}
	if portCount < 2 {
		t.Fatalf("expected at least 2 port mappings in docker-compose.yml, found %d", portCount)
	}
}

func TestLoadGitHubAppConfig(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	noFile := func(string) ([]byte, error) { return nil, os.ErrNotExist }
	full := map[string]string{
		"TON618_GITHUB_APP_ID": "123", "TON618_GITHUB_APP_SLUG": "ton618", "TON618_GITHUB_APP_CLIENT_ID": "Iv1.x",
		"TON618_GITHUB_APP_CLIENT_SECRET": "s", "TON618_GITHUB_APP_PRIVATE_KEY": `-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----`,
	}
	g := config.LoadGitHubAppConfig(env(full), noFile)
	if !g.Configured() || g.AppID != 123 || g.Problem != "" || !strings.Contains(g.PrivateKey, "KEY-----\nabc\n-----END") {
		t.Fatalf("full = %+v", g)
	}
	if g := config.LoadGitHubAppConfig(env(map[string]string{}), noFile); g.Configured() || g.Problem != "" {
		t.Fatalf("empty = %+v", g)
	}
	partial := map[string]string{"TON618_GITHUB_APP_ID": "123", "TON618_GITHUB_APP_SLUG": "ton618"}
	if g := config.LoadGitHubAppConfig(env(partial), noFile); g.Configured() || !strings.Contains(g.Problem, "TON618_GITHUB_APP_CLIENT_ID") {
		t.Fatalf("partial = %+v", g)
	}
	keyFile := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(keyFile, []byte("-----BEGIN RSA PRIVATE KEY-----\nfile\n-----END RSA PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile := map[string]string{}
	for k, v := range full {
		fromFile[k] = v
	}
	delete(fromFile, "TON618_GITHUB_APP_PRIVATE_KEY")
	fromFile["TON618_GITHUB_APP_PRIVATE_KEY_FILE"] = keyFile
	if g := config.LoadGitHubAppConfig(env(fromFile), os.ReadFile); !g.Configured() || !strings.Contains(g.PrivateKey, "\nfile\n") {
		t.Fatalf("key file = %+v", g)
	}
}

func TestTrustCFConnectingIPDefaultFalse(t *testing.T) {
	t.Setenv("TON618_TRUST_CF_CONNECTING_IP", "")
	if cfg := config.Load(); cfg.TrustCFConnectingIP {
		t.Fatal("TrustCFConnectingIP must default to false")
	}
	t.Setenv("TON618_TRUST_CF_CONNECTING_IP", "true")
	if cfg := config.Load(); !cfg.TrustCFConnectingIP {
		t.Fatal("TrustCFConnectingIP must be true when TON618_TRUST_CF_CONNECTING_IP=true")
	}
}
