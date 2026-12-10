package target_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestParseSSHConfigWithIncludesAndWildcards(t *testing.T) {
	dir := t.TempDir()
	confD := filepath.Join(dir, "config.d")
	if err := os.MkdirAll(confD, 0o700); err != nil {
		t.Fatal(err)
	}

	mainConfig := `
# Global comments and includes
Include config.d/*.conf

Host *
    ServerAliveInterval 60
    IdentityFile ~/.ssh/id_default

Host devbox-cn # inline comment
    HostName 10.10.0.10
    User devuser
    Port 2222
    GSSAPIAuthentication yes
    ForwardAgent=yes

Host *.internal !bastion.internal
    User ignored

Host gpu-box-1 gpu-box-2
    HostName 10.20.0.5
    ProxyJump=bastion-eu
`
	inc1 := `
# Included devbox config (with circular include back to main config)
Include ../config

Host staging-box
    HostName=staging.example.internal
    User deploy
    Port=2200
    IdentityFile /tmp/test_key
`
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(mainConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confD, "01-staging.conf"), []byte(inc1), 0o600); err != nil {
		t.Fatal(err)
	}

	hosts, err := target.ParseSSHConfigWithOptions(context.Background(), filepath.Join(dir, "config"), false)
	if err != nil {
		t.Fatalf("ParseSSHConfigWithOptions failed: %v", err)
	}

	if len(hosts) != 4 {
		t.Fatalf("expected 4 concrete hosts (skipping wildcards), got %d: %+v", len(hosts), hosts)
	}

	byAlias := make(map[string]protocol.SSHConfigHost, len(hosts))
	for _, h := range hosts {
		byAlias[h.Alias] = h
	}

	staging, ok := byAlias["staging-box"]
	if !ok {
		t.Fatalf("missing staging-box from Include directive")
	}
	if staging.HostName != "staging.example.internal" || staging.User != "deploy" || staging.Port != 2200 || staging.IdentityFile != "/tmp/test_key" {
		t.Fatalf("unexpected staging-box: %+v", staging)
	}

	devbox, ok := byAlias["devbox-cn"]
	if !ok {
		t.Fatalf("missing devbox-cn")
	}
	if devbox.HostName != "10.10.0.10" || devbox.User != "devuser" || devbox.Port != 2222 {
		t.Fatalf("unexpected devbox-cn: %+v", devbox)
	}

	gpu1, ok := byAlias["gpu-box-1"]
	if !ok || gpu1.ProxyJump != "bastion-eu" || gpu1.HostName != "10.20.0.5" {
		t.Fatalf("unexpected gpu-box-1: %+v", gpu1)
	}
	gpu2, ok := byAlias["gpu-box-2"]
	if !ok || gpu2.ProxyJump != "bastion-eu" {
		t.Fatalf("unexpected gpu-box-2: %+v", gpu2)
	}
}

func TestParseSSHMinusGOutput(t *testing.T) {
	sample := `
user alice
hostname 192.0.2.100
port 2202
identityfile ~/.ssh/id_ed25519
identityfile ~/.ssh/id_rsa
proxyjump jump.example.internal
proxycommand none
gssapiauthentication yes
forwardagent no
`
	h := target.ParseSSHMinusGOutput("devbox-01", sample)
	if h.Alias != "devbox-01" {
		t.Fatalf("unexpected alias: %s", h.Alias)
	}
	if h.HostName != "192.0.2.100" || h.User != "alice" || h.Port != 2202 {
		t.Fatalf("unexpected host/user/port: %+v", h)
	}
	if !strings.HasSuffix(h.IdentityFile, ".ssh/id_ed25519") {
		t.Fatalf("expected first identityfile, got %q", h.IdentityFile)
	}
	if h.ProxyJump != "jump.example.internal" {
		t.Fatalf("unexpected proxyJump: %+v", h)
	}
}

func TestSSHControlPathLengthValidationAndArgs(t *testing.T) {
	if err := target.ValidateSSHControlDir("/tmp/ton618-ssh-501"); err != nil {
		t.Fatalf("expected valid short control dir, got error: %v", err)
	}

	tooLong := "/Users/someone/very/deep/nested/application/support/directory/ton618-ssh-control"
	if err := target.ValidateSSHControlDir(tooLong); err == nil {
		t.Fatalf("expected error for control dir exceeding macOS sun_path budget")
	}

	st, err := target.NewSSHTarget(&protocol.SSHTargetConfig{
		Host:      "devbox-cn",
		User:      "alice",
		Port:      2222,
		ProxyJump: "bastion",
	}, "", nil, "/tmp/ton618-ssh-501", "")
	if err != nil {
		t.Fatalf("NewSSHTarget: %v", err)
	}

	args := strings.Join(st.BaseSSHArgs(), " ")
	for _, want := range []string{
		"ControlMaster=auto",
		"ControlPersist=300",
		"ControlPath=/tmp/ton618-ssh-501/%C",
		"BatchMode=yes",
		"GSSAPIAuthentication=yes",
		"ConnectTimeout=10",
		"ServerAliveInterval=15",
		"ServerAliveCountMax=3",
		"-p 2222",
		"-l alice",
		"-J bastion",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing expected OpenSSH option %q in args: %s", want, args)
		}
	}
}

func TestShellQuote(t *testing.T) {
	got := target.ShellQuote("it's a $test `cmd`")
	want := `'it'\''s a $test ` + "`cmd`" + `'`
	if got != want {
		t.Fatalf("ShellQuote mismatch:\n got: %s\nwant: %s", got, want)
	}
}
