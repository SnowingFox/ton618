package target

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SSH hosts (TON-160) connect from the server with the key stored for them and nothing else:
// no ~/.ssh/config, no ssh-agent, no identity files, no system OpenSSH. The host key is pinned
// when the host is added (the user confirms its fingerprint) and every later connection must
// present the same key.

const remoteExtraPath = "$HOME/.local/bin:$HOME/.bun/bin:$HOME/.claude/local:/opt/homebrew/bin:/usr/local/bin"

// MaxSSHPrivateKeyBytes bounds a pasted or uploaded private key.
const MaxSSHPrivateKeyBytes = 16 << 10

// Errors an SSH host reports, in the words the Devices page shows.
var (
	ErrSSHNeedsKey         = errors.New("Needs a key")
	ErrSSHHostKeyChanged   = errors.New("Host key changed")
	ErrSSHKeyRejected      = errors.New("Key not accepted")
	ErrSSHUnreachable      = errors.New("Can't reach host")
	ErrSSHKeyInvalid       = errors.New("Not a private key")
	ErrSSHKeyNeedsPassword = errors.New("Key has a passphrase")
)

// SSHDialer opens the TCP connection to an SSH host. Multi-tenant servers pass one that refuses
// private and loopback addresses (netguard), so a host field can't reach the server's own network.
type SSHDialer func(ctx context.Context, network, address string) (net.Conn, error)

var (
	sshDialerMu sync.RWMutex
	sshDialer   SSHDialer = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
)

// SetSSHDialer replaces the dialer used for SSH hosts (call once at startup).
func SetSSHDialer(d SSHDialer) {
	if d == nil {
		return
	}
	sshDialerMu.Lock()
	sshDialer = d
	sshDialerMu.Unlock()
}

func currentSSHDialer() SSHDialer {
	sshDialerMu.RLock()
	defer sshDialerMu.RUnlock()
	return sshDialer
}

// ParseSSHPrivateKey parses a private key (OpenSSH, PEM or PKCS#8). A key protected by a
// passphrase needs it; the result is the key without its passphrase, re-encoded in OpenSSH
// format, so what the server stores (sealed) opens without one.
func ParseSSHPrivateKey(pemBytes, passphrase []byte) (normalized []byte, signer ssh.Signer, err error) {
	pemBytes = bytes.TrimSpace(pemBytes)
	if len(pemBytes) == 0 {
		return nil, nil, ErrSSHNeedsKey
	}
	if len(pemBytes) > MaxSSHPrivateKeyBytes {
		return nil, nil, ErrSSHKeyInvalid
	}
	var raw any
	if len(passphrase) > 0 {
		raw, err = ssh.ParseRawPrivateKeyWithPassphrase(pemBytes, passphrase)
	} else {
		raw, err = ssh.ParseRawPrivateKey(pemBytes)
	}
	if err != nil {
		var missing *ssh.PassphraseMissingError
		switch {
		case errors.As(err, &missing):
			return nil, nil, ErrSSHKeyNeedsPassword
		case errors.Is(err, x509.IncorrectPasswordError) || strings.Contains(err.Error(), "decryption password incorrect"):
			return nil, nil, ErrSSHKeyNeedsPassword
		}
		return nil, nil, ErrSSHKeyInvalid
	}
	signer, err = ssh.NewSignerFromKey(raw)
	if err != nil {
		return nil, nil, ErrSSHKeyInvalid
	}
	block, err := ssh.MarshalPrivateKey(raw, "")
	if err != nil {
		return nil, nil, ErrSSHKeyInvalid
	}
	var out bytes.Buffer
	if err := pem.Encode(&out, block); err != nil {
		return nil, nil, ErrSSHKeyInvalid
	}
	return out.Bytes(), signer, nil
}

// SSHKeyFingerprint is how a key or host key is shown: "ED25519 SHA256:…".
func SSHKeyFingerprint(pub ssh.PublicKey) string {
	if pub == nil {
		return ""
	}
	return sshKeyTypeLabel(pub.Type()) + " " + ssh.FingerprintSHA256(pub)
}

func sshKeyTypeLabel(t string) string {
	switch {
	case strings.Contains(t, "ed25519"):
		return "ED25519"
	case strings.HasPrefix(t, "ecdsa"):
		return "ECDSA"
	case strings.Contains(t, "rsa"):
		return "RSA"
	}
	return strings.ToUpper(strings.TrimPrefix(t, "ssh-"))
}

// MarshalHostKey is a host key in authorized_keys form ("ssh-ed25519 AAAA…"), as stored.
func MarshalHostKey(pub ssh.PublicKey) string {
	if pub == nil {
		return ""
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
}

// ParseHostKey reads a host key stored by MarshalHostKey.
func ParseHostKey(s string) (ssh.PublicKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("no host key")
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s))
	return pub, err
}

// ValidateSSHHostInput checks what a user types for an SSH host (TON-127 rules): a plain host
// name or IP, a port, a login name.
func ValidateSSHHostInput(host string, port int, user string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return invalidf("host is required")
	}
	if hasUnsafeRune(host) || strings.HasPrefix(host, "-") || strings.Contains(host, "@") || !validHost(host) {
		return invalidf("invalid host %q", host)
	}
	if port < 0 || port > 65535 {
		return invalidf("invalid port %d", port)
	}
	user = strings.TrimSpace(user)
	if user == "" {
		return invalidf("user is required")
	}
	if !sshUserRe.MatchString(user) {
		return invalidf("invalid user %q", user)
	}
	return nil
}

// SSHProbeResult is what a connection test learns.
type SSHProbeResult struct {
	HostKey            string        `json:"hostKey"`
	HostKeyFingerprint string        `json:"hostKeyFingerprint"`
	KeyFingerprint     string        `json:"keyFingerprint"`
	Latency            time.Duration `json:"-"`
}

// TestSSHConnection connects to host:port as user with privateKey (already normalized) and
// runs `true`. With pinnedHostKey set the host must present that key; empty accepts the key it
// presents and reports it, for the user to confirm. On ErrSSHHostKeyChanged the result still
// carries the key the host presented, so the person can review it.
func TestSSHConnection(ctx context.Context, host string, port int, user string, privateKey []byte, pinnedHostKey string) (SSHProbeResult, error) {
	_, signer, err := ParseSSHPrivateKey(privateKey, nil)
	if err != nil {
		return SSHProbeResult{}, err
	}
	var presented ssh.PublicKey
	start := time.Now()
	client, err := dialSSH(ctx, host, port, user, signer, pinnedHostKey, func(key ssh.PublicKey) error {
		presented = key
		if strings.TrimSpace(pinnedHostKey) == "" {
			return nil
		}
		return checkPinnedHostKey(pinnedHostKey, key)
	})
	if err != nil {
		if errors.Is(err, ErrSSHHostKeyChanged) && presented != nil {
			return SSHProbeResult{HostKey: MarshalHostKey(presented), HostKeyFingerprint: SSHKeyFingerprint(presented)}, err
		}
		return SSHProbeResult{}, err
	}
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return SSHProbeResult{}, fmt.Errorf("%w: %v", ErrSSHUnreachable, err)
	}
	defer sess.Close()
	if err := sess.Run("true"); err != nil {
		var exitErr *ssh.ExitError
		if !errors.As(err, &exitErr) {
			return SSHProbeResult{}, fmt.Errorf("%w: %v", ErrSSHUnreachable, err)
		}
	}
	return SSHProbeResult{
		HostKey:            MarshalHostKey(presented),
		HostKeyFingerprint: SSHKeyFingerprint(presented),
		KeyFingerprint:     SSHKeyFingerprint(signer.PublicKey()),
		Latency:            time.Since(start),
	}, nil
}

func checkPinnedHostKey(pinned string, key ssh.PublicKey) error {
	want, err := ParseHostKey(pinned)
	if err != nil {
		return ErrSSHHostKeyChanged
	}
	if key == nil || !bytes.Equal(want.Marshal(), key.Marshal()) {
		return ErrSSHHostKeyChanged
	}
	return nil
}

// hostKeyAlgorithms asks the host for its ed25519 key first (what people check with
// `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`), and once a key is pinned, for exactly that
// key's type, so the same key is presented every time.
func hostKeyAlgorithms(pinned string) []string {
	if pub, err := ParseHostKey(pinned); err == nil {
		switch pub.Type() {
		case ssh.KeyAlgoRSA:
			return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
		default:
			return []string{pub.Type()}
		}
	}
	return []string{
		ssh.KeyAlgoED25519,
		ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256,
	}
}

func dialSSH(ctx context.Context, host string, port int, user string, signer ssh.Signer, pinned string, hostKey func(ssh.PublicKey) error) (*ssh.Client, error) {
	if port <= 0 {
		port = 22
	}
	addr := net.JoinHostPort(strings.Trim(strings.TrimSpace(host), "[]"), strconv.Itoa(port))
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := currentSSHDialer()(dialCtx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSSHUnreachable, err)
	}
	var hostKeyErr error
	cfg := &ssh.ClientConfig{
		User: strings.TrimSpace(user),
		// Only the stored key: no agent, no keyboard-interactive, no password.
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			hostKeyErr = hostKey(key)
			return hostKeyErr
		},
		HostKeyAlgorithms: hostKeyAlgorithms(pinned),
		Timeout:           10 * time.Second,
	}
	if dl, ok := dialCtx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		switch {
		case hostKeyErr != nil:
			return nil, hostKeyErr
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, ErrSSHKeyRejected
		}
		return nil, fmt.Errorf("%w: %v", ErrSSHUnreachable, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// SSHTarget runs commands on an SSH host over the server's own SSH connection, authenticated
// with the host's stored key and checked against its pinned host key.
type SSHTarget struct {
	GitOps
	Host         string
	Port         int
	User         string
	WorkDir      string
	BaseEnv      map[string]string
	WorktreeRoot string

	signer  ssh.Signer
	hostKey string
	poolKey string
}

// NewSSHTarget builds a target for a stored SSH host from its config and its private key
// (opened from sealed storage by the caller). A host without a key or a pinned host key is an
// SSH host that needs a key.
func NewSSHTarget(cfg *protocol.SSHTargetConfig, privateKey []byte, defaultCwd string, baseEnv map[string]string) (*SSHTarget, error) {
	if cfg == nil {
		return nil, errors.New("ssh target requires ssh configuration")
	}
	// Re-checked at the sink (TON-127): a stored row never reaches the dialer unchecked.
	if err := ValidateSSHTargetConfig(cfg); err != nil {
		return nil, err
	}
	host := strings.TrimSpace(cfg.Host)
	if len(bytes.TrimSpace(privateKey)) == 0 || strings.TrimSpace(cfg.HostKey) == "" {
		return nil, ErrSSHNeedsKey
	}
	if err := ValidateSSHHostInput(host, cfg.Port, cfg.User); err != nil {
		return nil, ErrSSHNeedsKey
	}
	_, signer, err := ParseSSHPrivateKey(privateKey, nil)
	if err != nil {
		return nil, ErrSSHNeedsKey
	}
	cwd := strings.TrimSpace(cfg.DefaultCwd)
	if cwd == "" {
		cwd = strings.TrimSpace(defaultCwd)
	}
	port := cfg.Port
	if port <= 0 {
		port = 22
	}
	// Connections are pooled per (address, login, key, host key): a key or address change
	// never rides an older connection.
	sum := sha256.Sum256(bytes.Join([][]byte{[]byte(host), []byte(strconv.Itoa(port)), []byte(cfg.User), signer.PublicKey().Marshal(), []byte(cfg.HostKey)}, []byte{0}))
	st := &SSHTarget{
		Host:         host,
		Port:         port,
		User:         strings.TrimSpace(cfg.User),
		WorkDir:      cwd,
		BaseEnv:      baseEnv,
		WorktreeRoot: WorktreeRootForKind(protocol.TargetKindSSH, ""),
		signer:       signer,
		hostKey:      cfg.HostKey,
		poolKey:      hex.EncodeToString(sum[:]),
	}
	st.GitOps = NewGitOps(st.ExecOnce, st.WorktreeRoot)
	return st, nil
}

func (s *SSHTarget) Kind() string { return string(protocol.TargetKindSSH) }

func (s *SSHTarget) mergedReq(req ExecRequest) ExecRequest {
	merged := req
	if strings.TrimSpace(merged.Cwd) == "" {
		merged.Cwd = s.WorkDir
	}
	if len(s.BaseEnv) > 0 || len(req.Env) > 0 {
		env := make(map[string]string, len(s.BaseEnv)+len(req.Env))
		for k, v := range s.BaseEnv {
			env[k] = v
		}
		for k, v := range req.Env {
			env[k] = v
		}
		merged.Env = env
	}
	return merged
}

// RemoteCommand is the command line the host's login shell runs for req.
func (s *SSHTarget) RemoteCommand(req ExecRequest) string {
	return "sh -lc " + ShellQuote(BuildShellCommand(s.mergedReq(req), remoteExtraPath))
}

func (s *SSHTarget) dial(ctx context.Context) (*ssh.Client, error) {
	return dialSSH(ctx, s.Host, s.Port, s.User, s.signer, s.hostKey, func(key ssh.PublicKey) error {
		return checkPinnedHostKey(s.hostKey, key)
	})
}

// session opens a session on a pooled connection (dialing one when none has room).
func (s *SSHTarget) session(ctx context.Context) (*ssh.Session, func(), error) {
	return defaultSSHPool.session(ctx, s.poolKey, s.dial)
}

func (s *SSHTarget) CheckHealth(ctx context.Context) HealthStatus {
	start := time.Now()
	res, err := s.ExecOnce(ctx, ExecRequest{Command: "echo ok", Shell: true, Timeout: 10 * time.Second})
	latency := time.Since(start).Milliseconds()
	switch {
	case err != nil:
		return HealthStatus{Healthy: false, LatencyMS: latency, Message: SSHErrorMessage(err), CheckedAt: time.Now().UTC()}
	case res.ExitCode != 0:
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exited with status %d", res.ExitCode)
		}
		return HealthStatus{Healthy: false, LatencyMS: latency, Message: msg, CheckedAt: time.Now().UTC()}
	}
	return HealthStatus{Healthy: true, LatencyMS: latency, Message: "ssh connected", CheckedAt: time.Now().UTC()}
}

// SSHErrorMessage is the short reason a row shows for err.
func SSHErrorMessage(err error) string {
	for _, known := range []error{ErrSSHNeedsKey, ErrSSHHostKeyChanged, ErrSSHKeyRejected, ErrSSHUnreachable} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	if err == nil {
		return ""
	}
	return ErrSSHUnreachable.Error()
}

func (s *SSHTarget) ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	start := time.Now()
	sess, release, err := s.session(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if len(req.Stdin) > 0 {
		sess.Stdin = bytes.NewReader(req.Stdin)
	}
	if err := sess.Start(s.RemoteCommand(req)); err != nil {
		return nil, fmt.Errorf("start ssh command: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case waitErr := <-done:
		return &ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: sshExitCode(waitErr), Duration: time.Since(start)}, nil
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGTERM)
		_ = sess.Close()
		<-done
		return &ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: -1, Duration: time.Since(start)}, ctx.Err()
	}
}

// sshExitError is what a streamed SSH command's Wait returns for a non-zero exit, worded like
// os/exec ("exit status N") so callers that parse exit codes read it the same way.
type sshExitError struct{ code int }

func (e *sshExitError) Error() string { return "exit status " + strconv.Itoa(e.code) }

// ExitCode reports the remote exit status.
func (e *sshExitError) ExitCode() int { return e.code }

func sshExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus()
	}
	return -1
}

func (s *SSHTarget) ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error) {
	sess, release, err := s.session(ctx)
	if err != nil {
		return nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		release()
		return nil, err
	}
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	sess.Stdout = stdoutW
	sess.Stderr = stderrW
	if err := sess.Start(s.RemoteCommand(req)); err != nil {
		release()
		return nil, fmt.Errorf("start ssh stream: %w", err)
	}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = sess.Wait()
		_ = stdoutW.Close()
		_ = stderrW.Close()
		release()
		close(done)
	}()
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			_ = stdin.Close()
			_ = sess.Signal(ssh.SIGTERM)
			select {
			case <-done:
			case <-time.After(DefaultGracePeriod):
				_ = sess.Signal(ssh.SIGKILL)
				_ = sess.Close()
			}
		})
	}
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		case <-stopWatch:
		}
	}()
	var closeWatch sync.Once
	waitFn := func() error {
		<-done
		closeWatch.Do(func() { close(stopWatch) })
		if waitErr == nil {
			return nil
		}
		var exitErr *ssh.ExitError
		if errors.As(waitErr, &exitErr) {
			return &sshExitError{code: exitErr.ExitStatus()}
		}
		return waitErr
	}
	cancelFn := func() error {
		stop()
		return nil
	}
	return NewStreamProcess(stdoutR, stderrR, stdin, waitFn, cancelFn), nil
}

func (s *SSHTarget) ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return ProbeHarnessesViaExec(ctx, s.ExecOnce)
}

func (s *SSHTarget) ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	return ListFilesViaExec(ctx, s.ExecOnce, cwd, query, limit)
}

func (s *SSHTarget) ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error) {
	return ListDirsViaExec(ctx, s.ExecOnce, query, limit)
}

func (s *SSHTarget) ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error) {
	return ListBranchesViaExec(ctx, s.ExecOnce, cwd)
}

func (s *SSHTarget) GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error) {
	return GitStatusAndDiffViaExec(ctx, s.ExecOnce, cwd)
}

// CloseSSHConnections drops pooled connections (after a host's key or address changes, or it
// is removed). Running sessions finish on their own connection.
func CloseSSHConnections() { defaultSSHPool.closeIdle(true) }

// --- connection pool ---

// sshMaxSessionsPerConn stays under OpenSSH's default MaxSessions (10).
const sshMaxSessionsPerConn = 8

const sshIdleTimeout = 5 * time.Minute

type sshConn struct {
	client   *ssh.Client
	active   int
	lastUsed time.Time
	dead     bool
}

type sshPool struct {
	mu    sync.Mutex
	conns map[string][]*sshConn
	once  sync.Once
}

var defaultSSHPool = &sshPool{conns: map[string][]*sshConn{}}

func (p *sshPool) session(ctx context.Context, key string, dial func(context.Context) (*ssh.Client, error)) (*ssh.Session, func(), error) {
	p.once.Do(func() { go p.reaper() })
	for attempt := 0; attempt < 2; attempt++ {
		c, err := p.acquire(ctx, key, dial)
		if err != nil {
			return nil, nil, err
		}
		sess, err := c.client.NewSession()
		if err == nil {
			var once sync.Once
			return sess, func() {
				once.Do(func() {
					_ = sess.Close()
					p.release(c)
				})
			}, nil
		}
		// A connection the host dropped: forget it and dial a fresh one once.
		p.markDead(key, c)
	}
	return nil, nil, fmt.Errorf("%w: could not open a session", ErrSSHUnreachable)
}

func (p *sshPool) acquire(ctx context.Context, key string, dial func(context.Context) (*ssh.Client, error)) (*sshConn, error) {
	p.mu.Lock()
	for _, c := range p.conns[key] {
		if !c.dead && c.active < sshMaxSessionsPerConn {
			c.active++
			c.lastUsed = time.Now()
			p.mu.Unlock()
			return c, nil
		}
	}
	p.mu.Unlock()
	client, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	c := &sshConn{client: client, active: 1, lastUsed: time.Now()}
	p.mu.Lock()
	p.conns[key] = append(p.conns[key], c)
	p.mu.Unlock()
	go func() {
		_ = client.Wait()
		p.markDead(key, c)
	}()
	return c, nil
}

func (p *sshPool) release(c *sshConn) {
	p.mu.Lock()
	if c.active > 0 {
		c.active--
	}
	c.lastUsed = time.Now()
	p.mu.Unlock()
}

func (p *sshPool) markDead(key string, c *sshConn) {
	p.mu.Lock()
	c.dead = true
	kept := p.conns[key][:0]
	for _, x := range p.conns[key] {
		if x != c {
			kept = append(kept, x)
		}
	}
	if len(kept) == 0 {
		delete(p.conns, key)
	} else {
		p.conns[key] = kept
	}
	p.mu.Unlock()
	_ = c.client.Close()
}

func (p *sshPool) closeIdle(all bool) {
	var closing []*sshConn
	p.mu.Lock()
	for key, list := range p.conns {
		kept := list[:0]
		for _, c := range list {
			if c.active == 0 && (all || time.Since(c.lastUsed) > sshIdleTimeout) {
				c.dead = true
				closing = append(closing, c)
				continue
			}
			kept = append(kept, c)
		}
		if len(kept) == 0 {
			delete(p.conns, key)
		} else {
			p.conns[key] = kept
		}
	}
	p.mu.Unlock()
	for _, c := range closing {
		_ = c.client.Close()
	}
}

func (p *sshPool) reaper() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for range t.C {
		p.closeIdle(false)
		p.keepalive()
	}
}

// keepalive pings busy connections so a dead peer is noticed and dropped.
func (p *sshPool) keepalive() {
	p.mu.Lock()
	var busy []*sshConn
	for _, list := range p.conns {
		for _, c := range list {
			if c.active > 0 {
				busy = append(busy, c)
			}
		}
	}
	p.mu.Unlock()
	for _, c := range busy {
		c := c
		go func() {
			done := make(chan error, 1)
			go func() {
				_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					_ = c.client.Close()
				}
			case <-time.After(15 * time.Second):
				_ = c.client.Close()
			}
		}()
	}
}
