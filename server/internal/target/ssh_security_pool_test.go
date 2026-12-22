package target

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
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func genSSHTestKey(t *testing.T) ([]byte, ssh.Signer) {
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

// realExecSSHServer is an in-process SSH server that executes incoming "exec" requests via
// local /bin/sh (with a configurable TMPDIR), records every raw exec command string sent over SSH,
// and optionally enforces a strict MaxSessions limit per SSH connection or simulates hung sessions.
type realExecSSHServer struct {
	addr         string
	hostKey      ssh.Signer
	tmpDir       string
	maxSessions  int // 0 = unlimited
	hangOnExec   bool
	ln           net.Listener

	mu           sync.Mutex
	cmds         []string
	dialCount    atomic.Int32
	closedConns  atomic.Int32
	rejectedChan atomic.Int32
	stopCh       chan struct{}
	stopOnce     sync.Once
}

func startRealExecSSHServer(t *testing.T, authorized ssh.PublicKey, maxSessions int, hangOnExec bool) *realExecSSHServer {
	t.Helper()
	_, hostSigner := genSSHTestKey(t)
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
	srv := &realExecSSHServer{
		addr:        ln.Addr().String(),
		hostKey:     hostSigner,
		tmpDir:      t.TempDir(),
		maxSessions: maxSessions,
		hangOnExec:  hangOnExec,
		ln:          ln,
		stopCh:      make(chan struct{}),
	}
	t.Cleanup(func() {
		srv.stopOnce.Do(func() { close(srv.stopCh) })
		_ = ln.Close()
		CloseSSHConnections()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serveConn(c, cfg)
		}
	}()
	return srv
}

func (s *realExecSSHServer) hostPort(t *testing.T) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.addr)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return host, p
}

func (s *realExecSSHServer) recordedCmds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cmds...)
}

func (s *realExecSSHServer) serveConn(raw net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		_ = raw.Close()
		return
	}
	s.dialCount.Add(1)
	defer func() {
		_ = sc.Close()
		s.closedConns.Add(1)
	}()

	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}()

	var activeSessions atomic.Int32
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		if s.maxSessions > 0 && int(activeSessions.Load()) >= s.maxSessions {
			s.rejectedChan.Add(1)
			_ = nc.Reject(ssh.ResourceShortage, "max sessions reached")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		activeSessions.Add(1)
		go func(ch ssh.Channel, creqs <-chan *ssh.Request) {
			defer func() {
				_ = ch.Close()
				activeSessions.Add(-1)
			}()
			for req := range creqs {
				switch req.Type {
				case "exec":
					if len(req.Payload) < 4 {
						_ = req.Reply(false, nil)
						return
					}
					n := binary.BigEndian.Uint32(req.Payload[:4])
					cmdStr := string(req.Payload[4 : 4+n])
					s.mu.Lock()
					s.cmds = append(s.cmds, cmdStr)
					s.mu.Unlock()
					_ = req.Reply(true, nil)

					if s.hangOnExec {
						// Intentionally ignore signals/EOF and keep channel open until server stops.
						_, _ = io.WriteString(ch, "started\n")
						select {
						case <-s.stopCh:
						case <-time.After(30 * time.Second):
						}
						return
					}

					cmd := exec.Command("sh", "-c", cmdStr)
					cmd.Env = append(os.Environ(), "TMPDIR="+s.tmpDir)
					cmd.Stdin = ch
					cmd.Stdout = ch
					cmd.Stderr = ch.Stderr()
					runErr := cmd.Run()
					code := 0
					if runErr != nil {
						var ee *exec.ExitError
						if errors.As(runErr, &ee) {
							code = ee.ExitCode()
						} else {
							code = 1
						}
					}
					status := make([]byte, 4)
					binary.BigEndian.PutUint32(status, uint32(code))
					_, _ = ch.SendRequest("exit-status", false, status)
					return
				case "signal":
					if req.WantReply {
						_ = req.Reply(true, nil)
					}
				default:
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
				}
			}
		}(ch, creqs)
	}
}

// TON-284: SSHTarget must NEVER inline secret env vars (API keys, OAuth tokens, turn tokens,
// bot env vars) into the remote shell command string / argv visible in ps / /proc/pid/cmdline.
// Secrets must still reach the executed process accurately, leave real stdin intact, and leave
// no temporary env files behind on disk.
func TestSSHTargetSecretsOffArgvAndDeliveredCleanly(t *testing.T) {
	key, signer := genSSHTestKey(t)
	srv := startRealExecSSHServer(t, signer.PublicKey(), 0, false)
	host, port := srv.hostPort(t)

	secrets := map[string]string{
		"ANTHROPIC_API_KEY":       "sk-ant-secret-value-999",
		"OPENAI_API_KEY":          "sk-openai-secret-888",
		"CLAUDE_CODE_OAUTH_TOKEN": "oauth-tok-secret-777",
		"TON618_TOKEN":            "turn-tok-secret-666",
		"BOT_MULTILINE_SECRET":    "line1'quoted'$(echo PWN)\n  line2  ",
	}
	baseSecrets := map[string]string{
		"BASE_SECRET_TOKEN": "base-secret-555",
	}

	cfg := &protocol.SSHTargetConfig{
		Host:    host,
		Port:    port,
		User:    "dev",
		HostKey: MarshalHostKey(srv.hostKey.PublicKey()),
	}
	st, err := NewSSHTarget(cfg, key, srv.tmpDir, baseSecrets)
	if err != nil {
		t.Fatal(err)
	}

	// 1. RemoteCommand must not expose ANY secret value in the command line.
	remoteCmd := st.RemoteCommand(ExecRequest{
		Command: "env",
		Env:     secrets,
	})
	for k, v := range secrets {
		if strings.Contains(remoteCmd, v) || strings.Contains(remoteCmd, "sk-ant-secret") {
			t.Fatalf("RemoteCommand leaked secret %s into argv: %s", k, remoteCmd)
		}
	}
	if strings.Contains(remoteCmd, baseSecrets["BASE_SECRET_TOKEN"]) {
		t.Fatalf("RemoteCommand leaked BaseEnv secret into argv: %s", remoteCmd)
	}

	// 2. ExecOnce: secrets arrive in child environment, real stdin arrives intact,
	//    no secret appears in SSH exec payload, and no temp env files remain.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	realStdin := []byte("real-stdin-line1\n\x00binary-tail")
	res, err := st.ExecOnce(ctx, ExecRequest{
		Command: `printf '%s|%s|%s|%s|%s|%s|' "$ANTHROPIC_API_KEY" "$OPENAI_API_KEY" "$CLAUDE_CODE_OAUTH_TOKEN" "$TON618_TOKEN" "$BOT_MULTILINE_SECRET" "$BASE_SECRET_TOKEN"; cat`,
		Shell:   true,
		Env:     secrets,
		Stdin:   realStdin,
	})
	if err != nil {
		t.Fatalf("ExecOnce failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExecOnce exit=%d stderr=%q stdout=%q", res.ExitCode, res.Stderr, res.Stdout)
	}
	wantOut := strings.Join([]string{
		secrets["ANTHROPIC_API_KEY"],
		secrets["OPENAI_API_KEY"],
		secrets["CLAUDE_CODE_OAUTH_TOKEN"],
		secrets["TON618_TOKEN"],
		secrets["BOT_MULTILINE_SECRET"],
		baseSecrets["BASE_SECRET_TOKEN"],
	}, "|") + "|" + string(realStdin)
	if res.Stdout != wantOut {
		t.Fatalf("ExecOnce stdout mismatch:\n got: %q\nwant: %q", res.Stdout, wantOut)
	}

	// While the command runs, no file on the host holds a value (TON-370). The marker is built from
	// parts, so that this command does not contain it.
	disk, err := st.ExecOnce(ctx, ExecRequest{
		Command: `ls -A "$TMPDIR" | wc -l | tr -d ' '; grep -rl "sk-ant-secret-""value-999" "$TMPDIR" . | wc -l | tr -d ' '`,
		Shell:   true,
		Env:     map[string]string{"ANTHROPIC_API_KEY": secrets["ANTHROPIC_API_KEY"], "TMPDIR": t.TempDir()},
	})
	if err != nil || disk.Stdout != "0\n0\n" {
		t.Fatalf("a value is on disk while the command runs: %+v %v", disk, err)
	}

	// 3. ExecStream: interactive streaming stdin works after env prelude, and secrets arrive intact.
	proc, err := st.ExecStream(ctx, ExecRequest{
		Command: `printf '%s|' "$ANTHROPIC_API_KEY"; cat`,
		Shell:   true,
		Env:     secrets,
	})
	if err != nil {
		t.Fatalf("ExecStream failed: %v", err)
	}
	if _, err := proc.Stdin.Write([]byte("stream-payload-1\nstream-payload-2")); err != nil {
		t.Fatalf("write stream stdin: %v", err)
	}
	_ = proc.Stdin.Close()
	streamOut, err := io.ReadAll(proc.Stdout)
	if err != nil {
		t.Fatalf("read stream stdout: %v", err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("stream wait: %v", err)
	}
	wantStreamOut := secrets["ANTHROPIC_API_KEY"] + "|stream-payload-1\nstream-payload-2"
	if string(streamOut) != wantStreamOut {
		t.Fatalf("ExecStream stdout = %q, want %q", string(streamOut), wantStreamOut)
	}

	// 4. Verify ZERO secrets ever appeared in any recorded SSH exec command payload.
	for i, cmd := range srv.recordedCmds() {
		for k, v := range secrets {
			if strings.Contains(cmd, v) || strings.Contains(cmd, "line1'quoted'") {
				t.Fatalf("SSH exec cmd[%d] leaked %s: %s", i, k, cmd)
			}
		}
		if strings.Contains(cmd, baseSecrets["BASE_SECRET_TOKEN"]) {
			t.Fatalf("SSH exec cmd[%d] leaked BASE_SECRET_TOKEN: %s", i, cmd)
		}
	}

	// 5. Verify failing command cleans up any temp env file (no leftover .ton618-env.* in TMPDIR).
	failRes, err := st.ExecOnce(ctx, ExecRequest{
		Command: "exit 42",
		Shell:   true,
		Cwd:     filepath.Join(srv.tmpDir, "does-not-exist"),
		Env:     secrets,
	})
	if err != nil {
		t.Fatalf("ExecOnce failed cd returned transport err: %v", err)
	}
	if failRes.ExitCode == 0 {
		t.Fatalf("expected non-zero exit for missing cwd")
	}
	matches, _ := filepath.Glob(filepath.Join(srv.tmpDir, ".ton618-env.*"))
	if len(matches) > 0 {
		t.Fatalf("leaked temp env files in TMPDIR: %v", matches)
	}
}

// TON-287 part 1: When an SSH host enforces MaxSessions < sshMaxSessionsPerConn (e.g. MaxSessions=2)
// and rejects a 3rd NewSession() with *ssh.OpenChannelError, sshPool must NOT close the shared
// *ssh.Client (which would kill active turns!). Instead it must decrement active, cap the
// connection's capacity, keep the active turns running cleanly, and dial a fresh connection for
// the overflow session.
func TestSSHPoolOpenChannelErrorDoesNotKillActiveTurns(t *testing.T) {
	key, signer := genSSHTestKey(t)
	srv := startRealExecSSHServer(t, signer.PublicKey(), 2, false)
	host, port := srv.hostPort(t)

	cfg := &protocol.SSHTargetConfig{
		Host:    host,
		Port:    port,
		User:    "dev",
		HostKey: MarshalHostKey(srv.hostKey.PublicKey()),
	}
	st, err := NewSSHTarget(cfg, key, srv.tmpDir, nil)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start 2 long-lived streaming turns that stay open on connection #1 (hitting MaxSessions=2).
	p1, err := st.ExecStream(ctx, ExecRequest{Command: "echo ready1; cat", Shell: true})
	if err != nil {
		t.Fatalf("start turn 1: %v", err)
	}
	defer p1.Cancel()
	p2, err := st.ExecStream(ctx, ExecRequest{Command: "echo ready2; cat", Shell: true})
	if err != nil {
		t.Fatalf("start turn 2: %v", err)
	}
	defer p2.Cancel()

	readReady := func(r io.Reader, want string) {
		t.Helper()
		buf := make([]byte, len(want))
		if _, err := io.ReadFull(r, buf); err != nil {
			t.Fatalf("read %q: %v", want, err)
		}
		if string(buf) != want {
			t.Fatalf("got %q, want %q", string(buf), want)
		}
	}
	readReady(p1.Stdout, "ready1\n")
	readReady(p2.Stdout, "ready2\n")

	if got := srv.dialCount.Load(); got != 1 {
		t.Fatalf("expected 1 pooled SSH connection for first 2 turns, got %d", got)
	}

	// Now run a 3rd concurrent command (e.g., git status / health probe).
	// Connection #1 will reject the 3rd channel with *ssh.OpenChannelError (ResourceShortage).
	res, err := st.ExecOnce(ctx, ExecRequest{Command: "echo overflow-ok", Shell: true})
	if err != nil {
		t.Fatalf("3rd concurrent command failed: %v", err)
	}
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "overflow-ok" {
		t.Fatalf("3rd command result = %+v", res)
	}

	// Server must have rejected at least 1 channel on conn #1, dialed conn #2, and NOT closed conn #1!
	if srv.rejectedChan.Load() < 1 {
		t.Fatalf("expected MaxSessions channel rejection on conn #1, got %d", srv.rejectedChan.Load())
	}
	if srv.closedConns.Load() != 0 {
		t.Fatalf("shared SSH connection #1 was closed on OpenChannelError! closedConns=%d", srv.closedConns.Load())
	}
	if srv.dialCount.Load() < 2 {
		t.Fatalf("expected a fresh connection to be dialed for overflow session, dialCount=%d", srv.dialCount.Load())
	}

	// Prove both active turns on conn #1 are STILL ALIVE and finish cleanly!
	if _, err := p1.Stdin.Write([]byte("turn1-still-alive\n")); err != nil {
		t.Fatalf("turn 1 killed: write stdin failed: %v", err)
	}
	_ = p1.Stdin.Close()
	if _, err := p2.Stdin.Write([]byte("turn2-still-alive\n")); err != nil {
		t.Fatalf("turn 2 killed: write stdin failed: %v", err)
	}
	_ = p2.Stdin.Close()

	out1, _ := io.ReadAll(p1.Stdout)
	out2, _ := io.ReadAll(p2.Stdout)
	if err := p1.Wait(); err != nil {
		t.Fatalf("turn 1 failed after overflow: %v (out=%q)", err, string(out1))
	}
	if err := p2.Wait(); err != nil {
		t.Fatalf("turn 2 failed after overflow: %v (out=%q)", err, string(out2))
	}
	if strings.TrimSpace(string(out1)) != "turn1-still-alive" || strings.TrimSpace(string(out2)) != "turn2-still-alive" {
		t.Fatalf("unexpected turn outputs: p1=%q p2=%q", string(out1), string(out2))
	}

	// Because c1's maxSessions was capped to 2, running 2 more concurrent streams plus a 3rd
	// command must NOT trigger any further MaxSessions rejections on c1 and must reuse pooled
	// connections without dialing a 3rd connection.
	rejBefore := srv.rejectedChan.Load()
	dialsBefore := srv.dialCount.Load()
	p3, err := st.ExecStream(ctx, ExecRequest{Command: "echo r3; cat", Shell: true})
	if err != nil {
		t.Fatalf("start p3: %v", err)
	}
	defer p3.Cancel()
	p4, err := st.ExecStream(ctx, ExecRequest{Command: "echo r4; cat", Shell: true})
	if err != nil {
		t.Fatalf("start p4: %v", err)
	}
	defer p4.Cancel()
	readReady(p3.Stdout, "r3\n")
	readReady(p4.Stdout, "r4\n")
	if res, err := st.ExecOnce(ctx, ExecRequest{Command: "echo cap-reused", Shell: true}); err != nil || strings.TrimSpace(res.Stdout) != "cap-reused" {
		t.Fatalf("capped reuse exec = (%+v, %v)", res, err)
	}
	if srv.rejectedChan.Load() != rejBefore {
		t.Fatalf("expected zero additional OpenChannelErrors after capping c1, got %d -> %d", rejBefore, srv.rejectedChan.Load())
	}
	if srv.dialCount.Load() != dialsBefore {
		t.Fatalf("expected pooled reuse without extra dial, dials %d -> %d", dialsBefore, srv.dialCount.Load())
	}
	_ = p3.Stdin.Close()
	_ = p4.Stdin.Close()
	_ = p3.Wait()
	_ = p4.Wait()
}

// TON-287 extra: A true transport drop (EOF / dead client) still removes the dead connection
// and transparently redials a fresh connection on the next session().
func TestSSHPoolTransportDropRedialsFreshConnection(t *testing.T) {
	key, signer := genSSHTestKey(t)
	srv := startRealExecSSHServer(t, signer.PublicKey(), 0, false)
	host, port := srv.hostPort(t)

	var (
		mu       sync.Mutex
		rawConns []net.Conn
		origDial = currentSSHDialer()
	)
	SetSSHDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := origDial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		rawConns = append(rawConns, c)
		mu.Unlock()
		return c, nil
	})
	t.Cleanup(func() {
		SetSSHDialer(origDial)
		CloseSSHConnections()
	})

	cfg := &protocol.SSHTargetConfig{
		Host:    host,
		Port:    port,
		User:    "dev",
		HostKey: MarshalHostKey(srv.hostKey.PublicKey()),
	}
	st, err := NewSSHTarget(cfg, key, srv.tmpDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if res, err := st.ExecOnce(ctx, ExecRequest{Command: "echo first", Shell: true}); err != nil || strings.TrimSpace(res.Stdout) != "first" {
		t.Fatalf("first exec = (%+v, %v)", res, err)
	}

	// Kill the underlying TCP socket to force an EOF transport failure on the pooled client.
	mu.Lock()
	for _, c := range rawConns {
		_ = c.Close()
	}
	mu.Unlock()

	if res, err := st.ExecOnce(ctx, ExecRequest{Command: "echo recovered", Shell: true}); err != nil || strings.TrimSpace(res.Stdout) != "recovered" {
		t.Fatalf("post-drop exec = (%+v, %v)", res, err)
	}
	if srv.dialCount.Load() < 2 {
		t.Fatalf("expected fresh redial after transport drop, dialCount=%d", srv.dialCount.Load())
	}
}

// blackholeConn wraps a net.Conn and, once blackholed, stalls Read/Write until Close() or unblock,
// reproducing a half-open / network-stalled SSH connection where SSH_MSG_CHANNEL_CLOSE receives no reply.
type blackholeConn struct {
	net.Conn
	blackholed atomic.Bool
	unblock    chan struct{}
	once       sync.Once
}

func (b *blackholeConn) Read(p []byte) (int, error) {
	if b.blackholed.Load() {
		<-b.unblock
		return 0, io.EOF
	}
	return b.Conn.Read(p)
}

func (b *blackholeConn) Write(p []byte) (int, error) {
	if b.blackholed.Load() {
		// Accept bytes into the void without delivering to the peer (like a blackholed TCP link).
		return len(p), nil
	}
	return b.Conn.Write(p)
}

func (b *blackholeConn) release() {
	b.once.Do(func() { close(b.unblock) })
}

func (b *blackholeConn) Close() error {
	b.release()
	return b.Conn.Close()
}

// TON-287 part 2: SSHTarget.ExecOnce must bound its wait on <-done after ctx.Done() instead of
// hanging unboundedly when a remote SSH session/link stalls and never acknowledges channel close.
func TestSSHTargetExecOnceBoundedCancelWait(t *testing.T) {
	key, signer := genSSHTestKey(t)
	srv := startRealExecSSHServer(t, signer.PublicKey(), 0, true /* hangOnExec */)
	host, port := srv.hostPort(t)

	// Intercept the dialer so we can blackhole the TCP link once the exec command has started,
	// preventing SSH_MSG_CHANNEL_CLOSE replies from reaching sess.Wait().
	var (
		mu       sync.Mutex
		wrapped  []*blackholeConn
		origDial = currentSSHDialer()
	)
	SetSSHDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
		raw, err := origDial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		bc := &blackholeConn{Conn: raw, unblock: make(chan struct{})}
		mu.Lock()
		wrapped = append(wrapped, bc)
		mu.Unlock()
		return bc, nil
	})
	t.Cleanup(func() {
		SetSSHDialer(origDial)
		mu.Lock()
		for _, bc := range wrapped {
			bc.release()
		}
		mu.Unlock()
		CloseSSHConnections()
	})

	cfg := &protocol.SSHTargetConfig{
		Host:    host,
		Port:    port,
		User:    "dev",
		HostKey: MarshalHostKey(srv.hostKey.PublicKey()),
	}
	st, err := NewSSHTarget(cfg, key, srv.tmpDir, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Once the server receives exec, blackhole the connection and cancel ctx shortly after.
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if len(srv.recordedCmds()) > 0 {
				mu.Lock()
				for _, bc := range wrapped {
					bc.blackholed.Store(true)
				}
				mu.Unlock()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = st.ExecOnce(ctx, ExecRequest{Command: "sleep 60", Shell: true})
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ExecOnce err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("ExecOnce hung for %v after ctx.Done() (expected bounded cancel wait <= 4s)", elapsed)
	}
}
