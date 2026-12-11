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
			"http://host.docker.internal:8628", "ws://host.docker.internal:8628/ws/nodes"},
		{"wildcard bind", config.Config{Addr: "0.0.0.0:8618", MachineAddr: "0.0.0.0:8628"},
			"http://host.docker.internal:8628", "ws://host.docker.internal:8628/ws/nodes"},
		{"localhost", config.Config{Addr: "localhost:8618", MachineAddr: "localhost:8628"},
			"http://host.docker.internal:8628", "ws://host.docker.internal:8628/ws/nodes"},
		{"explicit LAN address kept", config.Config{Addr: "127.0.0.1:8618", MachineAddr: "10.0.0.5:8628"},
			"http://10.0.0.5:8628", "ws://10.0.0.5:8628/ws/nodes"},
		{"listener off falls back to main", config.Config{Addr: "127.0.0.1:8618"},
			"http://host.docker.internal:8618", "ws://host.docker.internal:8618/ws/nodes"},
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
	if got := cfg.MachineBaseURL(); got != "http://host.docker.internal:8618" {
		t.Fatalf("before bind: %q", got)
	}
	config.PublishMachineAddr("127.0.0.1:54321")
	t.Cleanup(func() { config.PublishMachineAddr("") })
	if got := cfg.MachineBaseURL(); got != "http://host.docker.internal:54321" {
		t.Fatalf("after bind: %q", got)
	}
	if got := cfg.MachineWSURL(); got != "ws://host.docker.internal:54321/ws/nodes" {
		t.Fatalf("ws after bind: %q", got)
	}
}

func TestResolveLocalTrust(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		machines bool
		want     string
	}{
		{"", true, config.LocalTrustSecret},
		{"", false, config.LocalTrustLoopback},
		{"loopback", true, config.LocalTrustLoopback},
		{" Secret ", false, config.LocalTrustSecret},
		{"lopback", false, config.LocalTrustSecret}, // typos fail closed
	} {
		if got := config.ResolveLocalTrust(tc.raw, tc.machines); got != tc.want {
			t.Fatalf("ResolveLocalTrust(%q, %v) = %q want %q", tc.raw, tc.machines, got, tc.want)
		}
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

func TestLoadAgent37Config(t *testing.T) {
	for _, k := range []string{"TON618_AGENT37_API_KEY", "TON618_AGENT37_URL", "TON618_AGENT37_TEMPLATE", "TON618_AGENT37_REGION", "TON618_AGENT37_TYPE", "TON618_AGENT37_WEBHOOK_SECRET"} {
		t.Setenv(k, "")
	}
	a := config.Load().Agent37
	if a.Enabled() || a.BaseURL != "https://api.agent37.com/v1" || a.Template != "ton618-machine" || a.Region != "us" || a.Type != "default" || a.WebhookSecret != "" {
		t.Fatalf("defaults: %+v", a)
	}
	t.Setenv("TON618_AGENT37_API_KEY", " sk_live_x ")
	t.Setenv("TON618_AGENT37_URL", "http://127.0.0.1:9999/v1/")
	t.Setenv("TON618_AGENT37_TEMPLATE", "ton618-machine@4")
	t.Setenv("TON618_AGENT37_REGION", "eu")
	t.Setenv("TON618_AGENT37_TYPE", "vm")
	t.Setenv("TON618_AGENT37_WEBHOOK_SECRET", "whsec_abc")
	a = config.Load().Agent37
	if !a.Enabled() || a.APIKey != "sk_live_x" || a.BaseURL != "http://127.0.0.1:9999/v1" || a.Template != "ton618-machine@4" ||
		a.Region != "eu" || a.Type != "vm" || a.WebhookSecret != "whsec_abc" {
		t.Fatalf("set: %+v", a)
	}
}
