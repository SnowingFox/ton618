package harness

// One-shot helpers for conversation carry-over (TON-141): a tool-less completion on the thread's
// own harness and model (to write a compaction summary), and moving a native session file
// between machines so the next turn can resume it natively.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// CompleteOnce runs prompt as a single tool-less, read-only, non-persisted completion on the
// harness and returns the text. The prompt travels on stdin, so its size is not bounded by the
// OS argument limit.
func CompleteOnce(ctx context.Context, harnessID protocol.HarnessID, execTarget target.ExecutionTarget, req TurnRequest, prompt string, timeout time.Duration) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if err := req.checkComputer(harnessID); err != nil {
		return "", err
	}
	if req.computerProvider() == "chatgpt" {
		planCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return askCodexAppServerSideQuestion(planCtx, execTarget, req, "", prompt, nil)
	}
	switch harnessID {
	case protocol.HarnessCodex:
		return completeOnceCodex(ctx, execTarget, req, prompt, timeout)
	case protocol.HarnessOpenCode:
		return completeOnceOpenCode(ctx, execTarget, req, prompt, timeout)
	default:
		return completeOnceClaude(ctx, execTarget, req, prompt, timeout)
	}
}

func completeOnceClaude(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, prompt string, timeout time.Duration) (string, error) {
	args := []string{"-p", "--output-format", "json", "--no-session-persistence", "--permission-mode", "plan", "--tools", ""}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "claude",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     BuildRouteEnv(protocol.HarnessClaudeCode, req),
		Stdin:   []byte(prompt),
		Timeout: timeout,
	})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("claude returned no result")
	}
	return extractClaudeJSONResult(res.Stdout, res.Stderr, res.ExitCode)
}

func completeOnceCodex(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, prompt string, timeout time.Duration) (string, error) {
	args := []string{"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral"}
	args = append(args, codexConfigArgs(req)...)
	if model := codexEffectiveModelID(req); model != "" {
		args = append(args, "-m", model)
	}
	args = append(args, "-")
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: codexCommand(req),
		Args:    args,
		Cwd:     req.Cwd,
		Env:     codexEnv(req),
		Stdin:   []byte(prompt),
		Timeout: timeout,
	})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("codex returned no result")
	}
	var out strings.Builder
	for _, line := range strings.Split(res.Stdout, "\n") {
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &ev) == nil && ev.Type == "item.completed" && ev.Item != nil && ev.Item.Type == "agent_message" {
			out.WriteString(ev.Item.Text)
		}
	}
	if s := strings.TrimSpace(out.String()); s != "" {
		return s, nil
	}
	if s := strings.TrimSpace(res.Stderr); s != "" {
		return "", errors.New(truncateString(s, 400))
	}
	return "", errors.New("empty response from codex")
}

// openCodeRunRequest builds `opencode run <args> <message>`. OpenCode takes the message only as
// an argument, and Linux caps one argument at 128 KiB, so a long message (a carried-over
// conversation, TON-141) is written to a temp file on the target from stdin and attached with
// -f, with a short instruction to follow it.
func openCodeRunRequest(args []string, message string) target.ExecRequest {
	if len(message) <= maxPromptArgBytes {
		return target.ExecRequest{Command: "opencode", Args: append(append([]string{}, args...), message)}
	}
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, "opencode")
	for _, a := range args {
		quoted = append(quoted, target.ShellQuote(a))
	}
	script := `f=$(mktemp "${TMPDIR:-/tmp}/ton618-prompt-XXXXXX") || exit 1; cat > "$f"; ` +
		strings.Join(quoted, " ") + ` -f "$f" ` + target.ShellQuote(openCodeAttachedPrompt) + `; s=$?; rm -f "$f"; exit $s`
	return target.ExecRequest{Command: script, Shell: true, Stdin: []byte(message)}
}

const openCodeAttachedPrompt = "The attached file is this message (too long to send inline). Read it in full and follow it exactly."

func completeOnceOpenCode(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, prompt string, timeout time.Duration) (string, error) {
	args := []string{"run", "--format", "json", "--agent", "plan", "--archived"}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	er := openCodeRunRequest(args, prompt)
	er.Cwd = req.Cwd
	er.Env = BuildRouteEnv(protocol.HarnessOpenCode, req)
	er.Timeout = timeout
	res, err := execTarget.ExecOnce(ctx, er)
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("opencode returned no result")
	}
	var out strings.Builder
	for _, line := range strings.Split(res.Stdout, "\n") {
		var ev struct {
			Type string `json:"type"`
			Part *struct {
				Text string `json:"text"`
			} `json:"part"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &ev) == nil && ev.Type == "text" && ev.Part != nil {
			out.WriteString(ev.Part.Text)
		}
	}
	if s := strings.TrimSpace(out.String()); s != "" {
		return s, nil
	}
	if s := strings.TrimSpace(res.Stderr); s != "" {
		return "", errors.New(truncateString(s, 400))
	}
	return "", errors.New("empty response from opencode")
}

// maxPromptArgBytes: prompts longer than this are passed on stdin instead of as one argument
// (Linux caps a single argument at 128 KiB; leave room for the rest of the command line).
const maxPromptArgBytes = 96 << 10

// --- Native session files ---

// sessionIDPattern: harness session ids are UUID-like; anything else is refused before it
// reaches a shell command or a path.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{7,127}$`)

// MaxSessionFileBytes bounds a native session file moved between machines.
const MaxSessionFileBytes = 64 << 20

// ErrSessionFileNotFound: the source machine doesn't have the session file (any more).
var ErrSessionFileNotFound = errors.New("session file not found")

// SessionMoveSupported reports whether a native session of this harness can be moved between
// machines as a file. Claude Code and Codex keep one JSONL per session; OpenCode keeps its
// sessions in a local database, which is not moved (its threads carry the transcript instead).
func SessionMoveSupported(h protocol.HarnessID) bool {
	return h == protocol.HarnessClaudeCode || h == protocol.HarnessCodex
}

// SessionFile is a native session file read from one machine, ready to be written on another.
type SessionFile struct {
	Harness protocol.HarnessID
	ID      string
	// Rel is the file's path under the harness's config dir on the source machine
	// (codex: sessions/YYYY/MM/DD/rollout-…-<id>.jsonl). Empty for Claude Code, whose path
	// is derived from the destination cwd.
	Rel  string
	Data []byte
}

// claudeProjectDirName is Claude Code's directory name for a cwd under ~/.claude/projects:
// every character that is not a letter, digit or '-' becomes '-'.
func claudeProjectDirName(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// configDirExpr is the shell expression of the harness's config dir on a machine.
func configDirExpr(h protocol.HarnessID, configDir string) string {
	if d := strings.TrimSpace(configDir); d != "" {
		return target.ShellQuote(d)
	}
	if h == protocol.HarnessCodex {
		return `"${CODEX_HOME:-$HOME/.codex}"`
	}
	return `"${CLAUDE_CONFIG_DIR:-$HOME/.claude}"`
}

// ReadSessionFile reads the native session file of sessionID from execTarget. configDir is the
// CLAUDE_CONFIG_DIR / CODEX_HOME the session ran with ("" = the harness default).
func ReadSessionFile(ctx context.Context, execTarget target.ExecutionTarget, h protocol.HarnessID, sessionID, configDir string) (*SessionFile, error) {
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}
	if !SessionMoveSupported(h) {
		return nil, fmt.Errorf("moving %s sessions is not supported", h)
	}
	if !sessionIDPattern.MatchString(sessionID) {
		return nil, errors.New("invalid session id")
	}
	dir := configDirExpr(h, configDir)
	var findDir, name string
	if h == protocol.HarnessCodex {
		findDir, name = dir+`/sessions`, `rollout-*`+sessionID+`.jsonl`
	} else {
		findDir, name = dir+`/projects`, sessionID+`.jsonl`
	}
	// Print "<path relative to the config dir>\n<base64 of the file>" for the newest match.
	script := `d=` + dir + `; f=$(find ` + findDir + ` -maxdepth 4 -type f -name ` + target.ShellQuote(name) + ` 2>/dev/null | head -n 1); ` +
		`[ -n "$f" ] || exit 3; s=$(wc -c < "$f"); [ "$s" -le ` + fmt.Sprint(MaxSessionFileBytes) + ` ] || exit 4; ` +
		`printf '%s\n' "${f#"$d"/}"; base64 < "$f" | tr -d '\n'`
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Timeout: 60 * time.Second})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("read session file: no result")
	}
	switch res.ExitCode {
	case 0:
	case 3:
		return nil, ErrSessionFileNotFound
	case 4:
		return nil, errors.New("session file is too large to move")
	default:
		return nil, fmt.Errorf("read session file: exit %d: %s", res.ExitCode, truncateString(strings.TrimSpace(res.Stderr), 300))
	}
	rel, b64, ok := strings.Cut(res.Stdout, "\n")
	if !ok {
		return nil, errors.New("read session file: unexpected output")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("decode session file: %w", err)
	}
	if len(data) == 0 {
		return nil, ErrSessionFileNotFound
	}
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return nil, errors.New("read session file: unexpected path")
	}
	return &SessionFile{Harness: h, ID: sessionID, Rel: rel, Data: data}, nil
}

// WriteSessionFile writes a session file read on another machine where the harness on
// execTarget finds it when resuming in cwd. It never overwrites an existing file of that id.
func WriteSessionFile(ctx context.Context, execTarget target.ExecutionTarget, f *SessionFile, cwd, configDir string) error {
	if execTarget == nil || f == nil {
		return errors.New("execution target and session file are required")
	}
	if !sessionIDPattern.MatchString(f.ID) || len(f.Data) == 0 {
		return errors.New("invalid session file")
	}
	dir := configDirExpr(f.Harness, configDir)
	var dest string
	switch f.Harness {
	case protocol.HarnessCodex:
		rel := f.Rel
		if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") || !strings.HasSuffix(rel, f.ID+".jsonl") {
			return errors.New("invalid codex session path")
		}
		dest = dir + `/` + target.ShellQuote(rel)
	case protocol.HarnessClaudeCode:
		if strings.TrimSpace(cwd) == "" {
			return errors.New("claude session needs the destination cwd")
		}
		dest = dir + `/projects/` + target.ShellQuote(claudeProjectDirName(cwd)) + `/` + target.ShellQuote(f.ID+".jsonl")
	default:
		return fmt.Errorf("moving %s sessions is not supported", f.Harness)
	}
	// base64 -d decodes on GNU coreutils, busybox and macOS alike.
	script := `p=` + dest + `; [ -e "$p" ] && exit 0; mkdir -p "$(dirname "$p")" && base64 -d > "$p.ton618-tmp" && ` +
		`[ -s "$p.ton618-tmp" ] && mv -f "$p.ton618-tmp" "$p"`
	var stdin bytes.Buffer
	enc := base64.NewEncoder(base64.StdEncoding, &stdin)
	if _, err := io.Copy(enc, bytes.NewReader(f.Data)); err != nil {
		return err
	}
	_ = enc.Close()
	stdin.WriteByte('\n')
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Stdin: stdin.Bytes(), Timeout: 60 * time.Second})
	if err != nil {
		return err
	}
	if res == nil || res.ExitCode != 0 {
		msg := ""
		if res != nil {
			msg = truncateString(strings.TrimSpace(res.Stderr), 300)
		}
		return fmt.Errorf("write session file: %s", msg)
	}
	return nil
}
