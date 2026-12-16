package target_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// testSSHServer is a tiny in-process SSH server: it accepts one authorized key and answers
// "exec" requests by echoing the command on stdout and exiting with the status after
// "exit:" when the command ends with it (else 0).
type testSSHServer struct {
	addr    string
	hostKey ssh.Signer
	mu      sync.Mutex
	cmds    []string
	ln      net.Listener
}

func newKeyPair(t *testing.T) ([]byte, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(block), signer
}

func startTestSSHServer(t *testing.T, authorized ssh.PublicKey) *testSSHServer {
	t.Helper()
	_, hostSigner := newKeyPair(t)
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), authorized.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &testSSHServer{addr: ln.Addr().String(), hostKey: hostSigner, ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(c, cfg)
		}
	}()
	return srv
}

func (s *testSSHServer) serve(c net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer ch.Close()
			for req := range creqs {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				n := binary.BigEndian.Uint32(req.Payload[:4])
				cmd := string(req.Payload[4 : 4+n])
				_ = req.Reply(true, nil)
				s.mu.Lock()
				s.cmds = append(s.cmds, cmd)
				s.mu.Unlock()
				stdin, _ := io.ReadAll(io.LimitReader(ch, 1<<16))
				_, _ = io.WriteString(ch, cmd)
				if len(stdin) > 0 {
					_, _ = ch.Write(stdin)
				}
				code := 0
				if i := strings.LastIndex(cmd, "exit:"); i >= 0 {
					code, _ = strconv.Atoi(strings.Trim(cmd[i+5:], "' "))
				}
				status := make([]byte, 4)
				binary.BigEndian.PutUint32(status, uint32(code))
				_, _ = ch.SendRequest("exit-status", false, status)
				return
			}
		}()
	}
}

func (s *testSSHServer) hostPort(t *testing.T) (string, int) {
	host, port, _ := net.SplitHostPort(s.addr)
	p, _ := strconv.Atoi(port)
	return host, p
}

func TestParseSSHPrivateKeyNormalizesAndRejects(t *testing.T) {
	key, signer := newKeyPair(t)
	norm, got, err := target.ParseSSHPrivateKey(key, nil)
	if err != nil || got == nil || !bytes.Equal(got.PublicKey().Marshal(), signer.PublicKey().Marshal()) {
		t.Fatalf("parse ed25519 key: %v", err)
	}
	if !bytes.Contains(norm, []byte("OPENSSH PRIVATE KEY")) {
		t.Fatalf("normalized key is not OpenSSH: %q", norm[:40])
	}

	// A passphrase-protected key needs its passphrase, and is stored without it.
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	locked := pem.EncodeToMemory(block)
	if _, _, err := target.ParseSSHPrivateKey(locked, nil); !errors.Is(err, target.ErrSSHKeyNeedsPassword) {
		t.Fatalf("locked key without passphrase: %v", err)
	}
	open, _, err := target.ParseSSHPrivateKey(locked, []byte("hunter2"))
	if err != nil {
		t.Fatalf("locked key with passphrase: %v", err)
	}
	if _, _, err := target.ParseSSHPrivateKey(open, nil); err != nil {
		t.Fatalf("stored key still needs a passphrase: %v", err)
	}

	for _, bad := range [][]byte{nil, []byte("   "), []byte("ssh-ed25519 AAAA public-key"), bytes.Repeat([]byte("x"), target.MaxSSHPrivateKeyBytes+1)} {
		if _, _, err := target.ParseSSHPrivateKey(bad, nil); err == nil {
			t.Errorf("accepted %q as a private key", bad)
		}
	}
}

func TestValidateSSHHostInput(t *testing.T) {
	for _, tc := range []struct {
		host string
		port int
		user string
		ok   bool
	}{
		{"devbox.example.com", 22, "ubuntu", true},
		{"10.0.0.5", 2222, "first.last", true},
		{"[2001:db8::1]", 22, "root", true},
		{"", 22, "u", false},
		{"devbox", 22, "", false},
		{"-oProxyCommand=id", 22, "u", false},
		{"user@devbox", 22, "u", false},
		{"devbox", 70000, "u", false},
		{"devbox", 22, "-oProxyCommand=x", false},
		{"dev box", 22, "u", false},
	} {
		err := target.ValidateSSHHostInput(tc.host, tc.port, tc.user)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateSSHHostInput(%q, %d, %q) = %v, want ok=%v", tc.host, tc.port, tc.user, err, tc.ok)
		}
	}
}

// The connection test reports the host key; a pinned key that doesn't match fails with
// "Host key changed"; a key the host doesn't know fails with "Key not accepted".
func TestSSHConnectionTestPinsHostKey(t *testing.T) {
	key, signer := newKeyPair(t)
	srv := startTestSSHServer(t, signer.PublicKey())
	host, port := srv.hostPort(t)
	ctx := context.Background()

	res, err := target.TestSSHConnection(ctx, host, port, "dev", key, "")
	if err != nil {
		t.Fatalf("test connection: %v", err)
	}
	if res.HostKey != target.MarshalHostKey(srv.hostKey.PublicKey()) || !strings.HasPrefix(res.HostKeyFingerprint, "ED25519 SHA256:") {
		t.Fatalf("host key = %q (%q)", res.HostKey, res.HostKeyFingerprint)
	}
	if res.KeyFingerprint != target.SSHKeyFingerprint(signer.PublicKey()) {
		t.Fatalf("key fingerprint = %q", res.KeyFingerprint)
	}
	if _, err := target.TestSSHConnection(ctx, host, port, "dev", key, res.HostKey); err != nil {
		t.Fatalf("pinned host key refused: %v", err)
	}

	_, other := newKeyPair(t)
	if _, err := target.TestSSHConnection(ctx, host, port, "dev", key, target.MarshalHostKey(other.PublicKey())); !errors.Is(err, target.ErrSSHHostKeyChanged) {
		t.Fatalf("a different pinned host key: %v", err)
	}
	strangerKey, _ := newKeyPair(t)
	if _, err := target.TestSSHConnection(ctx, host, port, "dev", strangerKey, ""); !errors.Is(err, target.ErrSSHKeyRejected) {
		t.Fatalf("unknown key: %v", err)
	}
	if _, err := target.TestSSHConnection(ctx, "127.0.0.1", 1, "dev", key, ""); !errors.Is(err, target.ErrSSHUnreachable) {
		t.Fatalf("closed port: %v", err)
	}
}

// A stored SSH host runs commands with its key over the pinned connection: exit codes,
// stdout and stdin come back as from any target, and a host without a key never dials.
func TestSSHTargetExecWithStoredKey(t *testing.T) {
	key, signer := newKeyPair(t)
	srv := startTestSSHServer(t, signer.PublicKey())
	host, port := srv.hostPort(t)
	cfg := &protocol.SSHTargetConfig{Host: host, Port: port, User: "dev", HostKey: target.MarshalHostKey(srv.hostKey.PublicKey())}

	if _, err := target.NewSSHTarget(cfg, nil, "", nil); !errors.Is(err, target.ErrSSHNeedsKey) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := target.NewSSHTarget(&protocol.SSHTargetConfig{Host: host, Port: port, User: "dev"}, key, "", nil); !errors.Is(err, target.ErrSSHNeedsKey) {
		t.Fatalf("no pinned host key: %v", err)
	}

	st, err := target.NewSSHTarget(cfg, key, "~/work", map[string]string{"A": "1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := st.ExecOnce(ctx, target.ExecRequest{Command: "echo", Args: []string{"hi"}, Stdin: []byte("in")})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "sh -lc") || !strings.Contains(res.Stdout, "echo") || !strings.HasSuffix(res.Stdout, "in") {
		t.Fatalf("exec = %+v", res)
	}
	if !strings.Contains(res.Stdout, "A=") {
		t.Fatalf("base env not passed: %q", res.Stdout)
	}
	res, err = st.ExecOnce(ctx, target.ExecRequest{Command: "false; echo exit:3", Shell: true})
	if err != nil || res.ExitCode != 3 {
		t.Fatalf("exit code = %+v err=%v", res, err)
	}

	proc, err := st.ExecStream(ctx, target.ExecRequest{Command: "cat; echo exit:7", Shell: true})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = proc.Stdin.Write([]byte("streamed"))
	_ = proc.Stdin.Close()
	out, _ := io.ReadAll(proc.Stdout)
	werr := proc.Wait()
	if !strings.HasSuffix(string(out), "streamed") {
		t.Fatalf("stream stdout = %q", out)
	}
	if werr == nil || werr.Error() != "exit status 7" {
		t.Fatalf("stream wait = %v", werr)
	}
	if h := st.CheckHealth(ctx); !h.Healthy {
		t.Fatalf("health = %+v", h)
	}

	// A host whose key changed after pinning is refused, with the row's words.
	_, other := newKeyPair(t)
	moved, err := target.NewSSHTarget(&protocol.SSHTargetConfig{Host: host, Port: port, User: "dev", HostKey: target.MarshalHostKey(other.PublicKey())}, key, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if h := moved.CheckHealth(ctx); h.Healthy || h.Message != "Host key changed" {
		t.Fatalf("changed host key health = %+v", h)
	}
}

// SSH targets are never built by a device (daemon or embedded node): no device's ssh, config
// or agent is used.
func TestFactoryRefusesSSHTargets(t *testing.T) {
	f := target.NewFactory("", "")
	if _, err := f.Build(protocol.ExecutionTarget{Kind: protocol.TargetKindSSH, SSH: &protocol.SSHTargetConfig{Host: "devbox", User: "u"}}); !errors.Is(err, target.ErrSSHFromServerOnly) {
		t.Fatalf("factory built an ssh target: %v", err)
	}
}
