package target

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// MaxControlPathLen guards macOS's 104-byte Unix domain socket sun_path limit.
// OpenSSH's %C token expands to a 40-char SHA1 hex digest (plus 1-byte separator).
const MaxControlPathLen = 90

const remoteExtraPath = "$HOME/.local/bin:$HOME/.bun/bin:$HOME/.claude/local:/opt/homebrew/bin:/usr/local/bin"

// SSHTarget executes commands on a remote host over system OpenSSH with ControlMaster multiplexing.
type SSHTarget struct {
	GitOps
	Host          string
	HostAlias     string
	User          string
	Port          int
	IdentityFile  string
	ProxyJump     string
	WorkDir       string
	BaseEnv       map[string]string
	ControlMaster bool
	ControlDir    string
	WorktreeRoot  string
	SSHBinaryPath string
}

// NewSSHTarget validates configuration and constructs an SSHTarget.
func NewSSHTarget(cfg *protocol.SSHTargetConfig, defaultCwd string, baseEnv map[string]string, controlDir, worktreeRoot string) (*SSHTarget, error) {
	if cfg == nil {
		return nil, errors.New("ssh target requires ssh configuration")
	}
	// Re-checked here (not only in the API): a row stored before TON-127 must not reach ssh's
	// argv with a host like "-oProxyCommand=..." or a ProxyJump with shell metacharacters.
	if err := ValidateSSHTargetConfig(cfg); err != nil {
		return nil, err
	}
	host := strings.TrimSpace(cfg.HostAlias)
	if host == "" {
		host = strings.TrimSpace(cfg.Host)
	}
	if host == "" {
		return nil, errors.New("ssh target requires host or hostAlias")
	}

	if strings.TrimSpace(controlDir) == "" {
		controlDir = config.DefaultSSHControlDir()
	}
	controlDir = filepath.Clean(config.ExpandHome(controlDir))
	if err := ValidateSSHControlDir(controlDir); err != nil {
		return nil, err
	}

	cwd := strings.TrimSpace(cfg.DefaultCwd)
	if cwd == "" {
		cwd = strings.TrimSpace(defaultCwd)
	}

	cm := true
	if cfg.ControlMaster != nil {
		cm = *cfg.ControlMaster
	}

	st := &SSHTarget{
		Host:          strings.TrimSpace(cfg.Host),
		HostAlias:     host,
		User:          strings.TrimSpace(cfg.User),
		Port:          cfg.Port,
		IdentityFile:  config.ExpandHome(cfg.IdentityFile),
		ProxyJump:     strings.TrimSpace(cfg.ProxyJump),
		WorkDir:       cwd,
		BaseEnv:       baseEnv,
		ControlMaster: cm,
		ControlDir:    controlDir,
		// The server's TON618_WORKTREE_ROOT is a path on the server, not on the devbox.
		WorktreeRoot:  WorktreeRootForKind(protocol.TargetKindSSH, ""),
		SSHBinaryPath: "ssh",
	}
	st.GitOps = NewGitOps(st.ExecOnce, st.WorktreeRoot)
	return st, nil
}

// ValidateSSHControlDir ensures `<controlDir>/<40-char %C>` stays within macOS's 104-byte sun_path budget.
func ValidateSSHControlDir(controlDir string) error {
	if strings.TrimSpace(controlDir) == "" {
		return errors.New("ssh control dir cannot be empty")
	}
	expandedLen := len(controlDir) + 1 + 40
	if expandedLen > MaxControlPathLen {
		return fmt.Errorf("ssh control path too long for macOS sun_path limit (%d > %d bytes): %s", expandedLen, MaxControlPathLen, controlDir)
	}
	return nil
}

func (s *SSHTarget) Kind() string {
	return string(protocol.TargetKindSSH)
}

func (s *SSHTarget) ensureControlDir() error {
	return os.MkdirAll(s.ControlDir, 0o700)
}

// controlPath is the ControlMaster socket. OpenSSH's %C hashes host, port, user and jump host
// but not the identity file, so two targets reaching the same user@host with different keys
// (two members, two workspaces) would ride one another's live connection. The suffix keeps
// them apart whenever the macOS sun_path budget allows it.
func (s *SSHTarget) controlPath() string {
	if len(s.ControlDir)+1+40+1+controlSuffixLen <= MaxControlPathLen {
		return filepath.Join(s.ControlDir, "%C-"+s.controlSuffix())
	}
	return filepath.Join(s.ControlDir, "%C")
}

const controlSuffixLen = 12

func (s *SSHTarget) controlSuffix() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{s.HostAlias, s.Host, s.User, strconv.Itoa(s.Port), s.IdentityFile, s.ProxyJump}, "\x00")))
	return hex.EncodeToString(sum[:])[:controlSuffixLen]
}

// BaseSSHArgs builds OpenSSH transport flags with persistent ControlMaster multiplexing.
func (s *SSHTarget) BaseSSHArgs() []string {
	args := make([]string, 0, 24)
	if s.ControlMaster {
		args = append(args,
			"-o", "ControlMaster=auto",
			"-o", "ControlPersist=300",
			"-o", "ControlPath="+s.controlPath(),
		)
	}
	args = append(args,
		"-o", "BatchMode=yes",
		"-o", "GSSAPIAuthentication=yes",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "StrictHostKeyChecking=accept-new",
	)
	if s.Port > 0 {
		args = append(args, "-p", strconv.Itoa(s.Port))
	}
	if s.IdentityFile != "" {
		args = append(args, "-i", s.IdentityFile)
	}
	if s.ProxyJump != "" {
		args = append(args, "-J", s.ProxyJump)
	}
	if s.User != "" {
		args = append(args, "-l", s.User)
	}
	return args
}

func (s *SSHTarget) targetHost() string {
	if s.HostAlias != "" {
		return s.HostAlias
	}
	return s.Host
}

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

func (s *SSHTarget) buildRemoteCmd(req ExecRequest) (*exec.Cmd, error) {
	if s.ControlMaster {
		if err := s.ensureControlDir(); err != nil {
			return nil, fmt.Errorf("prepare ssh control dir: %w", err)
		}
	}
	mreq := s.mergedReq(req)
	remoteScript := BuildShellCommand(mreq, remoteExtraPath)

	args := append(s.BaseSSHArgs(), "--", s.targetHost(), "sh", "-lc", ShellQuote(remoteScript))
	bin := s.SSHBinaryPath
	if bin == "" {
		bin = "ssh"
	}
	cmd := exec.Command(bin, args...)
	ConfigureProcessGroup(cmd)
	return cmd, nil
}

func (s *SSHTarget) CheckHealth(ctx context.Context) HealthStatus {
	start := time.Now()
	res, err := s.ExecOnce(ctx, ExecRequest{
		Command: "echo ok",
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return HealthStatus{
			Healthy:   false,
			LatencyMS: latency,
			Message:   err.Error(),
			CheckedAt: time.Now().UTC(),
		}
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("ssh exited with status %d", res.ExitCode)
		}
		return HealthStatus{
			Healthy:   false,
			LatencyMS: latency,
			Message:   msg,
			CheckedAt: time.Now().UTC(),
		}
	}
	return HealthStatus{
		Healthy:   true,
		LatencyMS: latency,
		Message:   "ssh connected",
		CheckedAt: time.Now().UTC(),
	}
}

func (s *SSHTarget) ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	start := time.Now()
	cmd, err := s.buildRemoteCmd(req)
	if err != nil {
		return nil, err
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh command: %w", err)
	}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		_ = GracefulKillCmd(cmd, done, DefaultGracePeriod)
		<-done
		return &ExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: extractExitCode(waitErr),
			Duration: time.Since(start),
		}, ctx.Err()
	}

	return &ExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: extractExitCode(waitErr),
		Duration: time.Since(start),
	}, nil
}

func (s *SSHTarget) ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error) {
	cmd, err := s.buildRemoteCmd(req)
	if err != nil {
		return nil, err
	}
	return startStreamingCmd(ctx, cmd)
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
