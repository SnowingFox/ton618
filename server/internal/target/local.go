package target

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// LocalTarget executes commands directly on the local host OS.
type LocalTarget struct {
	GitOps
	WorkDir      string
	WorktreeRoot string
	BaseEnv      map[string]string
}

// NewLocalTarget constructs a LocalTarget with the given default workdir and worktree root.
func NewLocalTarget(workDir, worktreeRoot string, baseEnv map[string]string) *LocalTarget {
	l := &LocalTarget{
		WorkDir:      workDir,
		WorktreeRoot: WorktreeRootForKind(protocol.TargetKindLocal, worktreeRoot),
		BaseEnv:      baseEnv,
	}
	l.GitOps = NewGitOps(l.ExecOnce, l.WorktreeRoot)
	return l
}

func (l *LocalTarget) Kind() string {
	return string(protocol.TargetKindLocal)
}

func (l *LocalTarget) CheckHealth(ctx context.Context) HealthStatus {
	start := time.Now()
	if l.WorkDir != "" {
		if st, err := os.Stat(l.WorkDir); err != nil || !st.IsDir() {
			return HealthStatus{
				Healthy:   false,
				LatencyMS: time.Since(start).Milliseconds(),
				Message:   fmt.Sprintf("workDir unavailable: %s", l.WorkDir),
				CheckedAt: time.Now().UTC(),
			}
		}
	}
	return HealthStatus{
		Healthy:   true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   "local host ready",
		CheckedAt: time.Now().UTC(),
	}
}

// AugmentedPath prepends standard CLI install locations ($HOME/.local/bin, $HOME/.bun/bin,
// $HOME/.claude/local, $HOME/.npm-global/bin, /opt/homebrew/bin, /usr/local/bin) without duplicating entries.
func AugmentedPath(basePath string) string {
	// A fake cloud sandbox pins PATH to stub CLIs (TON618_FAKE_SANDBOX_PATH, docs/cloud/LOCAL.md):
	// never add the host's install locations back (TON-209).
	if os.Getenv("TON618_SANDBOX_ROOT") != "" && os.Getenv("TON618_FAKE_SANDBOX_PATH_PINNED") == "1" {
		return basePath
	}
	home, _ := os.UserHomeDir()
	var extras []string
	if home != "" {
		extras = append(extras,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".claude", "local"),
			filepath.Join(home, ".npm-global", "bin"),
		)
	}
	extras = append(extras, "/opt/homebrew/bin", "/usr/local/bin")

	existing := filepath.SplitList(basePath)
	seen := make(map[string]bool, len(extras)+len(existing))
	out := make([]string, 0, len(extras)+len(existing))

	for _, dir := range append(extras, existing...) {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// serverPrivateEnvVars are ton618-server's own runtime secrets and database/listener
// settings that must not be inherited from os.Environ() by spawned agents or target commands
// (otherwise e.g. an agent running `go test` connects to the live server's DATABASE_URL and
// reconciles active threads/subagents as stale). Explicit BaseEnv / overrides still win.
var serverPrivateEnvVars = map[string]bool{
	"DATABASE_URL":                  true,
	"TON618_TELEMETRY_DATABASE_URL": true,
	"TON618_ADDR":                   true,
	"TON618_MACHINE_ADDR":           true,
	"TON618_INHERITED_LISTENER_FD":  true,
	"TON618_READY_FD":               true,
	"TON618_LOCAL_SECRET_FILE":      true,
	"TON618_LOCAL_TRUST":            true,
	"TON618_LOGIN_BASE_URL":         true,
	"TON618_NODE_TOKEN":             true,
	"TON618_CF_TOKEN":               true,
	"TON618_SETUP_KEY":              true,
	"STRIPE_SECRET_KEY":             true,
	"STRIPE_WEBHOOK_SECRET":         true,
}

// isServerPrivateEnv reports a variable a target command must never inherit from the server or
// daemon process: the fixed list above and every TON618_* secret (keys, tokens, passwords,
// private keys), e.g. TON618_SECRET_KEY, TON618_GITHUB_APP_PRIVATE_KEY, TON618_SMTP_PASS. A turn
// still gets its own TON618_TOKEN through the request's explicit Env.
func isServerPrivateEnv(k string) bool {
	if serverPrivateEnvVars[k] {
		return true
	}
	u := strings.ToUpper(k)
	if !strings.HasPrefix(u, "TON618_") {
		return false
	}
	for _, marker := range []string{"SECRET", "TOKEN", "PASS", "PRIVATE", "_KEY", "DATABASE_URL"} {
		if strings.Contains(u, marker) {
			return true
		}
	}
	return false
}

// SanitizedHostEnv returns os.Environ() with server/daemon secrets stripped (isServerPrivateEnv),
// PATH augmented for standard CLI locations, and optional overrides applied.
func SanitizedHostEnv(overrides map[string]string) []string {
	envMap := make(map[string]string)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			if isServerPrivateEnv(k) {
				continue
			}
			envMap[k] = v
		}
	}
	envMap["PATH"] = AugmentedPath(envMap["PATH"])
	for k, v := range overrides {
		envMap[k] = v
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

func (l *LocalTarget) buildEnv(overrides map[string]string) []string {
	merged := make(map[string]string, len(l.BaseEnv)+len(overrides))
	for k, v := range l.BaseEnv {
		merged[k] = v
	}
	for k, v := range overrides {
		merged[k] = v
	}
	return SanitizedHostEnv(merged)
}

func (l *LocalTarget) resolveCwd(reqCwd string) string {
	if strings.TrimSpace(reqCwd) != "" {
		return ExpandLocalHome(reqCwd)
	}
	return ExpandLocalHome(l.WorkDir)
}

// ExpandLocalHome expands a leading "~" / "~/" / "$HOME/" in a working directory the way SSH and
// device targets do in their shell (ShellPathExpr), so a folder picked as "~/dev/web" runs there
// on the local machine too (TON-194: the folder browser keeps paths in their ~ form).
func ExpandLocalHome(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	return ExpandLocalHomeFor(home, p)
}

// ExpandLocalHomeFor expands a leading "~" / "~/" / "$HOME/" using homeDir.
func ExpandLocalHomeFor(homeDir, p string) string {
	t := strings.TrimSpace(p)
	if homeDir == "" {
		return p
	}
	switch {
	case t == "~" || t == "~/" || t == "$HOME" || t == "$HOME/":
		return homeDir
	case strings.HasPrefix(t, "~/"):
		return filepath.Join(homeDir, t[2:])
	case strings.HasPrefix(t, "$HOME/"):
		return filepath.Join(homeDir, t[len("$HOME/"):])
	}
	return p
}

func (l *LocalTarget) buildCmdWithEnv(req ExecRequest, env []string, resolvedPath string) *exec.Cmd {
	var cmd *exec.Cmd
	if req.Shell {
		cmd = exec.Command("sh", "-c", req.Command)
	} else if resolvedPath != "" {
		argv := make([]string, 0, 1+len(req.Args))
		argv = append(argv, req.Command)
		argv = append(argv, req.Args...)
		cmd = &exec.Cmd{
			Path: resolvedPath,
			Args: argv,
		}
	} else {
		cmd = exec.Command(req.Command, req.Args...)
	}
	if cwd := l.resolveCwd(req.Cwd); cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = env
	ConfigureProcessGroup(cmd)
	return cmd
}

func (l *LocalTarget) commandCandidates(req ExecRequest, env []string) []string {
	if req.Shell {
		return []string{""}
	}
	cands := resolveCommandCandidates(req.Command, extractEnvVar(env, "PATH"))
	if len(cands) == 0 {
		return []string{""}
	}
	return cands
}

func (l *LocalTarget) ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	start := time.Now()
	cwd := l.resolveCwd(req.Cwd)
	if err := checkWorkDir(cwd); err != nil {
		return nil, err
	}
	env := l.buildEnv(req.Env)
	candidates := l.commandCandidates(req, env)

	var (
		cmd    *exec.Cmd
		stdout bytes.Buffer
		stderr bytes.Buffer
		err    error
	)
	for i, cand := range candidates {
		stdout.Reset()
		stderr.Reset()
		cmd = l.buildCmdWithEnv(req, env, cand)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if len(req.Stdin) > 0 {
			cmd.Stdin = bytes.NewReader(req.Stdin)
		}
		err = cmd.Start()
		if err == nil {
			break
		}
		if i+1 < len(candidates) && errors.Is(err, os.ErrNotExist) {
			continue
		}
		return nil, fmt.Errorf("start local command %q: %w", req.Command, formatMissingCommandError(req.Command, err))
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

func (l *LocalTarget) ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error) {
	// A missing cmd.Dir makes exec report "fork/exec <binary>: no such file or directory", which
	// reads as a missing program (TON-209): say which directory is missing instead.
	if err := checkWorkDir(l.resolveCwd(req.Cwd)); err != nil {
		return nil, err
	}
	env := l.buildEnv(req.Env)
	candidates := l.commandCandidates(req, env)

	var lastErr error
	for i, cand := range candidates {
		cmd := l.buildCmdWithEnv(req, env, cand)
		proc, err := startStreamingCmd(ctx, cmd)
		if err == nil {
			return proc, nil
		}
		lastErr = err
		if i+1 < len(candidates) && errors.Is(err, os.ErrNotExist) {
			continue
		}
		break
	}
	return nil, formatMissingCommandError(req.Command, lastErr)
}

// ErrWorkDirMissing marks a command whose working directory doesn't exist on the target.
var ErrWorkDirMissing = errors.New("working directory does not exist")

// checkWorkDir reports a missing or non-directory working directory clearly ("" = inherit).
func checkWorkDir(dir string) error {
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("working directory %s does not exist: %w", dir, ErrWorkDirMissing)
	}
	if !info.IsDir() {
		return fmt.Errorf("working directory %s is not a directory: %w", dir, ErrWorkDirMissing)
	}
	return nil
}

func (l *LocalTarget) ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return ProbeHarnessesViaExec(ctx, l.ExecOnce)
}

func (l *LocalTarget) ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	dir := l.resolveCwd(cwd)
	if dir == "" {
		dir = "."
	}
	if limit <= 0 {
		limit = 200
	}

	// Prefer rg --files or git ls-files via ExecOnce, fall back to native WalkDir.
	files, err := ListFilesViaExec(ctx, l.ExecOnce, dir, query, limit)
	if err == nil && len(files) > 0 {
		return files, nil
	}

	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]string, 0, min(limit, 128))
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			rel = p
		}
		rel = filepath.ToSlash(rel)
		if q != "" && !strings.Contains(strings.ToLower(rel), q) {
			return nil
		}
		out = append(out, rel)
		if len(out) >= limit {
			return fs.SkipAll
		}
		return nil
	})
	return out, nil
}

func (l *LocalTarget) ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error) {
	return ListDirsViaExec(ctx, l.ExecOnce, query, limit)
}

func (l *LocalTarget) ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error) {
	return ListBranchesViaExec(ctx, l.ExecOnce, l.resolveCwd(cwd))
}

func (l *LocalTarget) GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error) {
	return GitStatusAndDiffViaExec(ctx, l.ExecOnce, l.resolveCwd(cwd))
}

func extractExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}
