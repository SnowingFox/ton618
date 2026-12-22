package target

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DefaultGracePeriod is the SIGTERM -> SIGKILL timeout when cancelling running commands.
const DefaultGracePeriod = 5 * time.Second

// HealthStatus describes the reachability and readiness of an ExecutionTarget.
type HealthStatus struct {
	Healthy   bool      `json:"healthy"`
	LatencyMS int64     `json:"latencyMs"`
	Message   string    `json:"message,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

// ExecRequest describes a command invocation on an ExecutionTarget.
type ExecRequest struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Stdin   []byte            `json:"stdin,omitempty"`
	Timeout time.Duration     `json:"timeout,omitempty"`
	Shell   bool              `json:"shell,omitempty"`
	// Durable: the process must outlive this server process, so that the next one can take it over
	// (an agent's turn). Only devices that keep a journal can; see StreamProcess.Durable.
	Durable bool `json:"durable,omitempty"`
}

// ExecResult captures buffered stdout, stderr, exit code, and duration for ExecOnce.
type ExecResult struct {
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	ExitCode int           `json:"exitCode"`
	Duration time.Duration `json:"duration"`
}

// StreamProcess represents a long-running streaming command on an ExecutionTarget.
type StreamProcess struct {
	Stdout io.ReadCloser
	Stderr io.ReadCloser
	Stdin  io.WriteCloser
	// Durable is set when another server process can take this process over.
	Durable *DurableStream

	waitFn   func() error
	cancelFn func() error

	waitOnce sync.Once
	waitErr  error

	cancelOnce sync.Once
	cancelErr  error
}

// DurableStream is what another server process needs to take a running process over (TON-374).
type DurableStream struct {
	NodeID       string
	WorkspaceID  string
	CredentialID string
	ServerID     string // the server process it belongs to
	StreamID     string
	// Position is the number of the last output message received so far.
	Position func() uint64
	// Release says that the result is saved: the device may forget the process.
	Release func()
}

// TaggedWriter is a StreamProcess.Stdin that names a piece of input. After a takeover the tags say
// which input the process already got.
type TaggedWriter interface {
	WriteTagged(p []byte, tag string) (int, error)
}

// NewStreamProcess constructs a StreamProcess with thread-safe Wait and Cancel methods.
func NewStreamProcess(
	stdout io.ReadCloser,
	stderr io.ReadCloser,
	stdin io.WriteCloser,
	waitFn func() error,
	cancelFn func() error,
) *StreamProcess {
	return &StreamProcess{
		Stdout:   stdout,
		Stderr:   stderr,
		Stdin:    stdin,
		waitFn:   waitFn,
		cancelFn: cancelFn,
	}
}

// Wait blocks until the process exits and returns its final error (nil on exit 0).
func (p *StreamProcess) Wait() error {
	p.waitOnce.Do(func() {
		if p.waitFn != nil {
			p.waitErr = p.waitFn()
		}
	})
	return p.waitErr
}

// Cancel gracefully terminates the process (SIGTERM -> grace -> SIGKILL).
func (p *StreamProcess) Cancel() error {
	p.cancelOnce.Do(func() {
		if p.cancelFn != nil {
			p.cancelErr = p.cancelFn()
		}
	})
	return p.cancelErr
}

// ExecutionTarget abstracts command execution, probing, file listing, git diffing,
// and worktree creation across local machines, SSH Devboxes, Docker containers,
// and remote daemon tunnels.
type ExecutionTarget interface {
	Kind() string
	CheckHealth(ctx context.Context) HealthStatus
	ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error)
	ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error)
	ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo
	ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error)
	ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error)
	ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error)
	GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error)
	// EnsureWorktree returns the linked worktree checked out on branch for the repository at
	// repoPath, creating the branch and/or worktree under the target's worktree root. It
	// returns "" when branch is already checked out in the main checkout.
	EnsureWorktree(ctx context.Context, repoPath, branch string) (string, error)
}

// ShellQuote safely single-quotes a string for POSIX sh execution.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// BuildShellCommand builds a POSIX shell command string with optional cwd, env vars, and args.
// Callers executing on multi-user hosts (such as SSHTarget) must leave req.Env empty here and
// pass sensitive environment variables out-of-band (e.g. mode-0600 temp file over stdin) so
// secrets never appear in ps / /proc/pid/cmdline.
func BuildShellCommand(req ExecRequest, extraPathPrefix string) string {
	var parts []string
	if extraPathPrefix != "" {
		parts = append(parts, `export PATH="`+extraPathPrefix+`:$PATH"`)
	}
	if req.Cwd != "" {
		parts = append(parts, "cd "+ShellPathExpr(req.Cwd))
	}

	var envPrefix strings.Builder
	for k, v := range req.Env {
		if !isValidEnvKey(k) {
			continue
		}
		envPrefix.WriteString(k)
		envPrefix.WriteByte('=')
		envPrefix.WriteString(ShellQuote(v))
		envPrefix.WriteByte(' ')
	}

	var cmdStr string
	if req.Shell {
		cmdStr = req.Command
	} else {
		quoted := make([]string, 0, 1+len(req.Args))
		quoted = append(quoted, ShellQuote(req.Command))
		for _, a := range req.Args {
			quoted = append(quoted, ShellQuote(a))
		}
		cmdStr = strings.Join(quoted, " ")
	}

	if envPrefix.Len() > 0 {
		cmdStr = envPrefix.String() + cmdStr
	}
	parts = append(parts, cmdStr)
	return strings.Join(parts, " && ")
}

func isValidEnvKey(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

// ProbeHarnessesViaExec probes claude, codex, and opencode concurrently through ExecOnce.
func ProbeHarnessesViaExec(ctx context.Context, execFn func(context.Context, ExecRequest) (*ExecResult, error)) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	harnesses := protocol.AllHarnesses()
	results := make(map[protocol.HarnessID]protocol.HarnessProbeInfo, len(harnesses))
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, h := range harnesses {
		wg.Add(1)
		go func(hid protocol.HarnessID) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			info := probeSingleHarness(probeCtx, hid, execFn)
			mu.Lock()
			results[hid] = info
			mu.Unlock()
		}(h)
	}
	wg.Wait()
	return results
}

func probeSingleHarness(ctx context.Context, h protocol.HarnessID, execFn func(context.Context, ExecRequest) (*ExecResult, error)) protocol.HarnessProbeInfo {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	info := protocol.HarnessProbeInfo{
		Harness:   h,
		AuthState: protocol.AuthStateMissing,
		ProbedAt:  now,
	}

	var bin string
	switch h {
	case protocol.HarnessClaudeCode:
		bin = "claude"
		info.Transport = "stream-json"
	case protocol.HarnessCodex:
		bin = "codex"
		info.Transport = "app-server"
	case protocol.HarnessOpenCode:
		bin = "opencode"
		info.Transport = "run"
	default:
		info.Error = "unknown harness"
		return info
	}

	whichRes, err := execFn(ctx, ExecRequest{
		Command: "command -v " + ShellQuote(bin),
		Shell:   true,
		Timeout: 4 * time.Second,
	})
	if err != nil || whichRes == nil || whichRes.ExitCode != 0 || strings.TrimSpace(whichRes.Stdout) == "" {
		return info
	}
	info.Installed = true
	info.Path = strings.TrimSpace(strings.Split(whichRes.Stdout, "\n")[0])

	if verRes, err := execFn(ctx, ExecRequest{
		Command: bin,
		Args:    []string{"--version"},
		Timeout: 5 * time.Second,
	}); err == nil && verRes != nil {
		info.Version = firstNonEmptyLine(verRes.Stdout, verRes.Stderr)
	}

	switch h {
	case protocol.HarnessClaudeCode:
		authRes, err := execFn(ctx, ExecRequest{
			Command: bin,
			Args:    []string{"auth", "status", "--json"},
			Timeout: 6 * time.Second,
		})
		if err != nil || authRes == nil {
			info.AuthState = protocol.AuthStateUnknown
			if err != nil {
				info.Error = err.Error()
			}
			return info
		}
		info.AuthState, info.PlanTier = ParseClaudeAuthStatus(authRes.Stdout, authRes.Stderr)

	case protocol.HarnessCodex:
		authRes, err := execFn(ctx, ExecRequest{
			Command: bin,
			Args:    []string{"login", "status"},
			Timeout: 6 * time.Second,
		})
		if err != nil || authRes == nil {
			info.AuthState = protocol.AuthStateUnknown
			if err != nil {
				info.Error = err.Error()
			}
			return info
		}
		info.AuthState, info.PlanTier = ParseCodexLoginStatus(authRes.Stdout, authRes.Stderr)

	case protocol.HarnessOpenCode:
		info.AuthState = protocol.AuthStateUnknown
		helpRes, err := execFn(ctx, ExecRequest{
			Command: bin,
			Args:    []string{"acp", "--help"},
			Timeout: 5 * time.Second,
		})
		if err == nil && helpRes != nil && helpRes.ExitCode == 0 {
			info.Transport = "acp"
		}
	}

	return info
}

// ParseClaudeAuthStatus interprets `claude auth status --json` output. The JSON is the source of
// truth (`loggedIn`, `authMethod`); only an older CLI without --json falls back to text, where
// signed-out phrases are checked first because "Not logged in" contains "logged in".
//
// Real outputs (Claude Code 2.x):
//
//	{"loggedIn":false,"authMethod":"none",...}                     (exit 1)
//	{"loggedIn":true,"authMethod":"oauth_token",...}
//	{"loggedIn":true,"authMethod":"api_key","apiKeySource":"ANTHROPIC_API_KEY",...}
//	Not logged in. Run claude auth login to authenticate.          (--text, exit 1)
func ParseClaudeAuthStatus(stdout, stderr string) (protocol.QuotaAuthState, string) {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" {
		trimmed = strings.TrimSpace(stderr)
	}
	var payload struct {
		LoggedIn         *bool  `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		APIProvider      string `json:"apiProvider"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil || payload.LoggedIn == nil {
		return parseLoginText(stdout+"\n"+stderr, "")
	}
	method := strings.ToLower(strings.TrimSpace(payload.AuthMethod))
	if !*payload.LoggedIn || method == "none" {
		return protocol.AuthStateSignedOut, ""
	}
	switch {
	case strings.Contains(method, "api"):
		return protocol.AuthStateAPIKey, "API Key"
	case strings.Contains(method, "oauth"), strings.Contains(method, "subscription"), strings.Contains(method, "claude.ai"), method == "":
		tier := strings.TrimSpace(payload.SubscriptionType)
		if tier == "" {
			tier = "Pro / Max"
		}
		return protocol.AuthStateSubscription, tier
	default:
		return protocol.AuthStateSubscription, payload.AuthMethod
	}
}

// ParseCodexLoginStatus interprets `codex login status`. Codex has no JSON status, so this reads
// its text, signed-out phrases first ("Not logged in" contains "logged in").
//
// Real outputs (codex-cli 0.175):
//
//	Not logged in                                                  (exit 1, on stderr)
//	Logged in using ChatGPT
//	API key configured - sk-proj-***e1234                          (plus a hint line)
//	Logged in using an API key - sk-proj-***                       (older CLIs)
//	Error checking login status: failed to deserialize CLI auth…   (exit 1)
func ParseCodexLoginStatus(stdout, stderr string) (protocol.QuotaAuthState, string) {
	return parseLoginText(stdout+"\n"+stderr, "ChatGPT")
}

// signedOutPhrases mark a CLI that is installed but not signed in. Checked before any positive
// phrase: "not logged in" contains "logged in".
var signedOutPhrases = []string{
	"not logged in", "not logged", "logged out", "not signed in", "signed out", "no credentials",
	"please log in", "please login", "run codex login", "run `codex login`", "run claude auth login",
	"run /login", "please run /login",
}

// parseLoginText classifies a CLI's plain-text login status. subscriptionTier names the plan when
// the text says "ChatGPT" (Codex); an unrecognised positive login keeps the CLI's first line.
func parseLoginText(text, subscriptionTier string) (protocol.QuotaAuthState, string) {
	combined := strings.TrimSpace(text)
	lower := strings.ToLower(combined)
	if lower == "" {
		return protocol.AuthStateUnknown, ""
	}
	for _, phrase := range signedOutPhrases {
		if strings.Contains(lower, phrase) {
			return protocol.AuthStateSignedOut, ""
		}
	}
	// A status the CLI couldn't read (corrupt auth file, keychain locked): not a sign-in.
	if strings.HasPrefix(lower, "error") || strings.Contains(lower, "error checking login status") {
		return protocol.AuthStateUnknown, ""
	}
	switch {
	case strings.Contains(lower, "api key"), strings.Contains(lower, "api_key"), strings.Contains(lower, "openai_api_key"):
		return protocol.AuthStateAPIKey, "API Key"
	case subscriptionTier != "" && strings.Contains(lower, "chatgpt"):
		return protocol.AuthStateSubscription, subscriptionTier
	case strings.Contains(lower, "logged in"), strings.Contains(lower, "signed in"):
		// Signed in some other way; the CLI's sentence is not a plan name.
		return protocol.AuthStateSubscription, ""
	default:
		return protocol.AuthStateUnknown, ""
	}
}

func firstNonEmptyLine(primary, fallback string) string {
	for _, src := range []string{primary, fallback} {
		for _, line := range strings.Split(src, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				return t
			}
		}
	}
	return ""
}

// ListFilesViaExec lists repository files via `rg --files` with fallback to `git ls-files` and `find`.
func ListFilesViaExec(ctx context.Context, execFn func(context.Context, ExecRequest) (*ExecResult, error), cwd, query string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 5000 {
		limit = 5000
	}

	script := `if command -v rg >/dev/null 2>&1; then rg --files --hidden --glob '!.git'; elif command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then git ls-files --cached --others --exclude-standard; else find . -maxdepth 6 -not -path '*/.git*' -not -path '*/node_modules*' -type f | sed 's|^\./||'; fi`
	res, err := execFn(ctx, ExecRequest{
		Command: script,
		Cwd:     cwd,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	if res == nil {
		return []string{}, nil
	}

	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]string, 0, min(limit, 128))
	for _, line := range strings.Split(res.Stdout, "\n") {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(p), q) {
			continue
		}
		out = append(out, p)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// GitStatusAndDiffViaExec inspects git branch, porcelain status, numstat, and per-file unified diffs.
func GitStatusAndDiffViaExec(ctx context.Context, execFn func(context.Context, ExecRequest) (*ExecResult, error), cwd string) (*protocol.GitStatusAndDiff, error) {
	rootRes, err := execFn(ctx, ExecRequest{
		Command: "git",
		Args:    []string{"rev-parse", "--show-toplevel"},
		Cwd:     cwd,
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("git rev-parse: %w", err)
	}
	if rootRes == nil || rootRes.ExitCode != 0 {
		return &protocol.GitStatusAndDiff{
			IsRepo: false,
			Files:  []protocol.GitFileChange{},
			Diffs:  []protocol.DiffFileSummary{},
		}, nil
	}

	statusRes, err := execFn(ctx, ExecRequest{
		Command: "git",
		Args:    []string{"status", "--porcelain=v1", "-b"},
		Cwd:     cwd,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}

	result := ParseGitPorcelain(strings.TrimSpace(rootRes.Stdout), statusRes.Stdout)

	// Gather numstat (unstaged + staged) to enrich per-file additions/deletions.
	stats := map[string][2]int{}
	for _, args := range [][]string{{"diff", "--numstat"}, {"diff", "--cached", "--numstat"}} {
		if nsRes, err := execFn(ctx, ExecRequest{
			Command: "git",
			Args:    args,
			Cwd:     cwd,
			Timeout: 8 * time.Second,
		}); err == nil && nsRes != nil && nsRes.ExitCode == 0 {
			for _, line := range strings.Split(nsRes.Stdout, "\n") {
				fields := strings.Split(line, "\t")
				if len(fields) < 3 {
					continue
				}
				add, _ := strconv.Atoi(fields[0])
				del, _ := strconv.Atoi(fields[1])
				filePath := fields[len(fields)-1]
				cur := stats[filePath]
				cur[0] += add
				cur[1] += del
				stats[filePath] = cur
			}
		}
	}

	for i := range result.Files {
		if st, ok := stats[result.Files[i].Path]; ok {
			add, del := st[0], st[1]
			result.Files[i].Additions = &add
			result.Files[i].Deletions = &del
			result.TotalAdditions += add
			result.TotalDeletions += del
		}
	}

	// Capture bounded unified diff split into per-file DiffFileSummary items.
	diffRes, err := execFn(ctx, ExecRequest{
		Command: "git diff HEAD --no-color 2>/dev/null || git diff --no-color",
		Cwd:     cwd,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	if err == nil && diffRes != nil && strings.TrimSpace(diffRes.Stdout) != "" {
		const maxDiffBytes = 256 * 1024
		diffText := diffRes.Stdout
		if len(diffText) > maxDiffBytes {
			diffText = diffText[:maxDiffBytes] + "\n... [diff truncated at 256 KiB]\n"
		}
		result.Diffs = SplitUnifiedDiff(diffText)
		if result.TotalAdditions == 0 && result.TotalDeletions == 0 {
			for _, d := range result.Diffs {
				result.TotalAdditions += d.Additions
				result.TotalDeletions += d.Deletions
			}
		}
	}

	return result, nil
}

// ParseGitPorcelain parses `git status --porcelain=v1 -b` output into GitStatusAndDiff.
func ParseGitPorcelain(repoRoot, porcelain string) *protocol.GitStatusAndDiff {
	res := &protocol.GitStatusAndDiff{
		IsRepo: true,
		Root:   repoRoot,
		Files:  make([]protocol.GitFileChange, 0),
		Diffs:  make([]protocol.DiffFileSummary, 0),
	}

	lines := strings.Split(strings.ReplaceAll(porcelain, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			parseBranchHeader(line[3:], res)
			continue
		}
		if len(line) < 4 {
			continue
		}
		x := line[0]
		y := line[1]
		pathPart := strings.TrimSpace(line[3:])
		oldPath := ""
		if strings.Contains(pathPart, " -> ") {
			parts := strings.SplitN(pathPart, " -> ", 2)
			oldPath = strings.Trim(parts[0], `"`)
			pathPart = strings.Trim(parts[1], `"`)
		} else {
			pathPart = strings.Trim(pathPart, `"`)
		}

		status := protocol.GitFileModified
		switch {
		case x == '?' && y == '?':
			status = protocol.GitFileUntracked
		case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
			status = protocol.GitFileConflicted
		case x == 'R' || y == 'R':
			status = protocol.GitFileRenamed
		case x == 'D' || y == 'D':
			status = protocol.GitFileDeleted
		case x == 'A':
			status = protocol.GitFileAdded
		}
		staged := x != ' ' && x != '?'
		res.Dirty = true
		res.Files = append(res.Files, protocol.GitFileChange{
			Path:    pathPart,
			OldPath: oldPath,
			Status:  status,
			Staged:  staged,
		})
	}
	return res
}

// SplitUnifiedDiff splits a multi-file `git diff` string into per-file DiffFileSummary slices.
func SplitUnifiedDiff(unified string) []protocol.DiffFileSummary {
	if strings.TrimSpace(unified) == "" {
		return []protocol.DiffFileSummary{}
	}
	rawLines := strings.Split(strings.ReplaceAll(unified, "\r\n", "\n"), "\n")
	var chunks [][]string
	var cur []string
	for _, line := range rawLines {
		if strings.HasPrefix(line, "diff --git ") {
			if len(cur) > 0 {
				chunks = append(chunks, cur)
			}
			cur = []string{line}
			continue
		}
		if len(cur) > 0 {
			cur = append(cur, line)
		}
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}

	out := make([]protocol.DiffFileSummary, 0, len(chunks))
	for _, lines := range chunks {
		d := protocol.DiffFileSummary{
			Status: protocol.DiffFileModified,
			Patch:  strings.Join(lines, "\n"),
		}
		if len(lines) > 0 && strings.HasPrefix(lines[0], "diff --git ") {
			parts := strings.Fields(lines[0])
			if len(parts) >= 4 {
				aPath := strings.TrimPrefix(parts[2], "a/")
				bPath := strings.TrimPrefix(parts[3], "b/")
				d.Path = bPath
				if aPath != bPath {
					d.OldPath = aPath
				}
			}
		}
		for _, line := range lines[1:] {
			switch {
			case strings.HasPrefix(line, "new file mode"):
				d.Status = protocol.DiffFileAdded
			case strings.HasPrefix(line, "deleted file mode"):
				d.Status = protocol.DiffFileDeleted
			case strings.HasPrefix(line, "rename from "):
				d.Status = protocol.DiffFileRenamed
				d.OldPath = strings.TrimPrefix(line, "rename from ")
			case strings.HasPrefix(line, "rename to "):
				d.Status = protocol.DiffFileRenamed
				d.Path = strings.TrimPrefix(line, "rename to ")
			case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
				d.Additions++
			case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
				d.Deletions++
			}
		}
		if d.Path != "" {
			out = append(out, d)
		}
	}
	return out
}

func parseBranchHeader(header string, res *protocol.GitStatusAndDiff) {
	header = strings.TrimSpace(header)
	if strings.HasPrefix(header, "No commits yet on ") {
		res.Branch = strings.TrimSpace(strings.TrimPrefix(header, "No commits yet on "))
		return
	}
	if strings.HasPrefix(header, "HEAD (no branch)") {
		res.Branch = "HEAD"
		return
	}

	branchPart := header
	if idx := strings.Index(header, " ["); idx >= 0 {
		bracket := strings.TrimSuffix(header[idx+2:], "]")
		branchPart = header[:idx]
		for _, tok := range strings.Split(bracket, ",") {
			tok = strings.TrimSpace(tok)
			if strings.HasPrefix(tok, "ahead ") {
				res.Ahead, _ = strconv.Atoi(strings.TrimPrefix(tok, "ahead "))
			} else if strings.HasPrefix(tok, "behind ") {
				res.Behind, _ = strconv.Atoi(strings.TrimPrefix(tok, "behind "))
			}
		}
	}
	if parts := strings.SplitN(branchPart, "...", 2); len(parts) == 2 {
		res.Branch = strings.TrimSpace(parts[0])
		res.Upstream = strings.TrimSpace(parts[1])
	} else {
		res.Branch = strings.TrimSpace(branchPart)
	}
}

// SanitizeBranchName converts a branch name into a filesystem-safe directory slug.
func SanitizeBranchName(branch string) string {
	b := strings.TrimSpace(branch)
	if b == "" {
		return "worktree"
	}
	var out strings.Builder
	for _, r := range b {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			out.WriteRune(r)
		} else {
			out.WriteByte('-')
		}
	}
	s := strings.Trim(out.String(), "-.")
	if s == "" {
		return "worktree"
	}
	return s
}
