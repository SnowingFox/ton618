// Package bothome manages a bot's home folder on its execution target: who it is (SOUL.md),
// what it remembers (MEMORY.md, memory/<topic>.md) and the generated files that point its
// agent at both (AGENTS.md, CLAUDE.md). Everything goes through ExecutionTarget.ExecOnce, so
// the same code works on local, SSH and Docker targets and on daemon nodes.
package bothome

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// File names inside a bot's home.
const (
	SoulFile   = "SOUL.md"
	MemoryFile = "MEMORY.md"
	MemoryDir  = "memory"
	AgentsFile = "AGENTS.md"
	ClaudeFile = "CLAUDE.md"
)

// MemoryLineCap is how many lines of MEMORY.md a session loads; the rest stays on disk.
const MemoryLineCap = 200

// MemorySeedIntro is the how-to line a new MEMORY.md starts with; it is not a fact.
const MemorySeedIntro = "One line per fact, newest first. Longer notes go in memory/<topic>.md."

// MemorySeed is the text of a new bot's MEMORY.md.
const MemorySeed = "# Memory\n\n" + MemorySeedIntro + "\n"

// ClaudeMD points Claude Code at AGENTS.md.
const ClaudeMD = "@AGENTS.md\n"

// RootRelDir is where bot homes live, relative to $HOME on the target.
const RootRelDir = ".ton618/bots"

const execTimeout = 20 * time.Second

// starterLine is the placeholder SOUL.md paragraph the owner (or the bot on first run) replaces.
func starterLine(name string) string {
	return "Describe " + name + " here: what it is for, how it talks, and what it must never do."
}

// StarterSoul is a new bot's SOUL.md: its name, then the description it was created with,
// or Orca's starter line when there is none.
func StarterSoul(name, description string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Bot"
	}
	body := strings.TrimSpace(description)
	if body == "" {
		body = starterLine(name)
	}
	return "# " + name + "\n\n" + body + "\n"
}

// IsStarterSoul reports whether soul still holds only a heading and the starter line.
func IsStarterSoul(soul string) bool {
	for _, para := range strings.Split(strings.ReplaceAll(soul, "\r\n", "\n"), "\n\n") {
		p := strings.Join(strings.Fields(para), " ")
		if p == "" || strings.HasPrefix(p, "#") {
			continue
		}
		return strings.HasPrefix(p, "Describe ") && strings.HasSuffix(p, " here: what it is for, how it talks, and what it must never do.")
	}
	return true
}

// AgentsMD is the generated AGENTS.md for a bot; ton618 rewrites it whenever it differs.
func AgentsMD(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Bot"
	}
	return strings.Join([]string{
		"# " + name,
		"",
		"You are " + name + ", a bot that runs in ton618. This folder is your home.",
		"",
		"- SOUL.md says who you are and how you work. Change it only when your owner asks (or on your first run).",
		"- MEMORY.md is your memory: one line per fact, newest first, dated; details in memory/<topic>.md.",
		"- Keep it current and never store secrets. `ton bot memory add '<fact>'` adds a dated line.",
		"- This folder is for notes, not code: never clone a repository, add a worktree or install dependencies here.",
		"  Hand code work to crew threads: `ton threads create --crew --project <id> --branch <name> --worktree --message '...'`.",
		"",
		"ton618 writes this file and CLAUDE.md; edits to them are replaced.",
		"",
	}, "\n")
}

// Slug turns a bot name into a folder-safe lowercase slug (ASCII letters, digits, dashes).
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "bot"
	}
	return s
}

// FolderName is `<slug>-<first 8 chars of id>`, unique per bot and stable across renames.
func FolderName(name, id string) string {
	short := strings.ReplaceAll(strings.TrimSpace(id), "-", "")
	if len(short) > 8 {
		short = short[:8]
	}
	if short == "" {
		return Slug(name)
	}
	return Slug(name) + "-" + strings.ToLower(short)
}

// Spec identifies a bot whose home should exist.
type Spec struct {
	// ID is the bot's (captain thread's) id.
	ID string
	// Name is the bot's current display name (AGENTS.md is regenerated from it).
	Name string
	// Dir is the stored absolute home path; empty means "create the default one".
	Dir string
	// Soul seeds SOUL.md when it is missing; empty means StarterSoul(Name, Description).
	Soul string
	// Description seeds the starter SOUL.md when Soul is empty.
	Description string
}

// Files is what a bot's home holds after Ensure.
type Files struct {
	Dir string
	// Created is true when this call created the home folder.
	Created bool
	Soul    string
	Memory  string
}

// ErrInvalidDir is returned for a home path that is not absolute.
var ErrInvalidDir = errors.New("bot home must be an absolute path")

// Ensure makes the bot's home exist on tgt (resolving $HOME there when spec.Dir is empty),
// seeds SOUL.md and MEMORY.md once (never overwriting them), regenerates AGENTS.md and CLAUDE.md
// when they differ, and returns the absolute folder with the current SOUL.md and MEMORY.md.
// It is safe to repeat and costs one ExecOnce.
func Ensure(ctx context.Context, tgt target.ExecutionTarget, spec Spec) (Files, error) {
	if tgt == nil {
		return Files{}, errors.New("execution target is required")
	}
	dir := strings.TrimRight(strings.TrimSpace(spec.Dir), "/")
	if dir != "" && !strings.HasPrefix(dir, "/") {
		return Files{}, ErrInvalidDir
	}
	soul := spec.Soul
	if strings.TrimSpace(soul) == "" {
		soul = StarterSoul(spec.Name, spec.Description)
	}

	var sb strings.Builder
	sb.WriteString("set -e\n")
	if dir != "" {
		sb.WriteString("d=" + target.ShellQuote(dir) + "\n")
	} else {
		sb.WriteString(`h="${HOME:-}"` + "\n")
		sb.WriteString(`[ -n "$h" ] || h="$(cd ~ && pwd)"` + "\n")
		sb.WriteString(`d="$h"/` + target.ShellQuote(path.Join(RootRelDir, FolderName(spec.Name, spec.ID))) + "\n")
	}
	sb.WriteString(`created=0; [ -d "$d" ] || created=1` + "\n")
	sb.WriteString(`mkdir -p "$d/` + MemoryDir + `"` + "\n")
	// Seeded once: noclobber makes the create exclusive, so a concurrent writer is never overwritten.
	writeSeed(&sb, SoulFile, soul)
	writeSeed(&sb, MemoryFile, MemorySeed)
	// Generated: rewritten only when the content differs.
	writeGenerated(&sb, AgentsFile, AgentsMD(spec.Name))
	writeGenerated(&sb, ClaudeFile, ClaudeMD)
	sb.WriteString(`printf '%s\n%s\n' "$created" "$d"` + "\n")
	emitFile(&sb, SoulFile)
	emitFile(&sb, MemoryFile)

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: sb.String(), Shell: true, Timeout: execTimeout})
	if err != nil {
		return Files{}, fmt.Errorf("prepare bot home: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return Files{}, fmt.Errorf("prepare bot home: %s", execFailure(res))
	}
	return parseEnsureOutput(res.Stdout)
}

func writeSeed(sb *strings.Builder, name, text string) {
	sb.WriteString(`( set -C; printf '%s' ` + target.ShellQuote(text) + ` > "$d/` + name + `" ) 2>/dev/null || true` + "\n")
}

func writeGenerated(sb *strings.Builder, name, text string) {
	sb.WriteString(`t="$d/.` + name + `.ton618-tmp"; printf '%s' ` + target.ShellQuote(text) + ` > "$t"` + "\n")
	sb.WriteString(`if cmp -s "$t" "$d/` + name + `"; then rm -f "$t"; else mv -f "$t" "$d/` + name + `"; fi` + "\n")
}

// emitFile prints `<byte length>\n<bytes>` for a file, or `-1\n` when it is missing.
func emitFile(sb *strings.Builder, name string) {
	sb.WriteString(`if [ -f "$d/` + name + `" ]; then n=$(wc -c < "$d/` + name + `" | tr -d ' '); printf '%s\n' "$n"; cat "$d/` + name + `"; else printf '%s\n' -1; fi` + "\n")
}

func parseEnsureOutput(out string) (Files, error) {
	var f Files
	created, rest, ok := strings.Cut(out, "\n")
	if !ok {
		return f, fmt.Errorf("prepare bot home: unexpected output %q", truncate(out, 200))
	}
	f.Created = strings.TrimSpace(created) == "1"
	dir, rest, ok := strings.Cut(rest, "\n")
	if !ok || !strings.HasPrefix(dir, "/") {
		return f, fmt.Errorf("prepare bot home: unexpected folder %q", truncate(dir, 200))
	}
	f.Dir = dir
	var err error
	if f.Soul, rest, err = takeSized(rest); err != nil {
		return f, err
	}
	if f.Memory, _, err = takeSized(rest); err != nil {
		return f, err
	}
	return f, nil
}

func takeSized(s string) (string, string, error) {
	head, rest, ok := strings.Cut(s, "\n")
	if !ok {
		return "", "", errors.New("prepare bot home: truncated output")
	}
	n, err := strconv.Atoi(strings.TrimSpace(head))
	if err != nil {
		return "", "", fmt.Errorf("prepare bot home: bad size %q", truncate(head, 40))
	}
	if n < 0 {
		return "", rest, nil
	}
	if n > len(rest) {
		return "", "", errors.New("prepare bot home: truncated file")
	}
	return rest[:n], rest[n:], nil
}

// ReadFile reads a file in the home (rel is relative to dir). Missing files return ("", false, nil).
func ReadFile(ctx context.Context, tgt target.ExecutionTarget, dir, rel string) (string, bool, error) {
	p, err := join(dir, rel)
	if err != nil {
		return "", false, err
	}
	q := target.ShellQuote(p)
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: `if [ -f ` + q + ` ]; then printf 'ok\n'; cat ` + q + `; else printf 'missing\n'; fi`,
		Shell:   true,
		Timeout: execTimeout,
	})
	if err != nil {
		return "", false, fmt.Errorf("read %s: %w", rel, err)
	}
	if res == nil || res.ExitCode != 0 {
		return "", false, fmt.Errorf("read %s: %s", rel, execFailure(res))
	}
	status, body, _ := strings.Cut(res.Stdout, "\n")
	if strings.TrimSpace(status) != "ok" {
		return "", false, nil
	}
	return body, true, nil
}

// WriteFile replaces a file in the home whole (temp file + rename), sending the text on stdin.
func WriteFile(ctx context.Context, tgt target.ExecutionTarget, dir, rel, text string) error {
	p, err := join(dir, rel)
	if err != nil {
		return err
	}
	q := target.ShellQuote(p)
	tmp := target.ShellQuote(p + ".ton618-tmp")
	cmd := `mkdir -p ` + target.ShellQuote(path.Dir(p)) + ` && cat > ` + tmp + ` && mv -f ` + tmp + ` ` + q
	req := target.ExecRequest{Command: cmd, Shell: true, Timeout: execTimeout, Stdin: []byte(text)}
	if text == "" {
		// Empty stdin is indistinguishable from no stdin on some transports; truncate explicitly.
		req = target.ExecRequest{Command: `mkdir -p ` + target.ShellQuote(path.Dir(p)) + ` && : > ` + q, Shell: true, Timeout: execTimeout}
	}
	res, err := tgt.ExecOnce(ctx, req)
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	if res == nil || res.ExitCode != 0 {
		return fmt.Errorf("write %s: %s", rel, execFailure(res))
	}
	return nil
}

// Note is one Markdown file under memory/.
type Note struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int    `json:"size"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated,omitempty"`
}

const (
	maxNotes     = 100
	maxNoteBytes = 64 * 1024
)

// ListNotes returns memory/*.md and memory/*/*.md (two levels, like Orca's memory search),
// sorted by path, each capped at 64 KB.
func ListNotes(ctx context.Context, tgt target.ExecutionTarget, dir string) ([]Note, error) {
	p, err := join(dir, MemoryDir)
	if err != nil {
		return nil, err
	}
	q := target.ShellQuote(p)
	cmd := `[ -d ` + q + ` ] || exit 0; cd ` + q + ` && find . -maxdepth 2 -type f -name '*.md' | LC_ALL=C sort | head -n ` + strconv.Itoa(maxNotes) +
		` | while IFS= read -r f; do n=$(wc -c < "$f" | tr -d ' '); printf '%s\n%s\n' "${f#./}" "$n"; head -c ` + strconv.Itoa(maxNoteBytes) + ` "$f"; printf '\n'; done`
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: cmd, Shell: true, Timeout: execTimeout})
	if err != nil {
		return nil, fmt.Errorf("list memory notes: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return nil, fmt.Errorf("list memory notes: %s", execFailure(res))
	}
	return parseNotes(res.Stdout)
}

func parseNotes(out string) ([]Note, error) {
	notes := []Note{}
	rest := out
	for rest != "" {
		name, after, ok := strings.Cut(rest, "\n")
		if !ok {
			break
		}
		sizeLine, after, ok := strings.Cut(after, "\n")
		if !ok {
			return notes, errors.New("list memory notes: truncated output")
		}
		size, err := strconv.Atoi(strings.TrimSpace(sizeLine))
		if err != nil {
			return notes, fmt.Errorf("list memory notes: bad size %q", truncate(sizeLine, 40))
		}
		shown := size
		if shown > maxNoteBytes {
			shown = maxNoteBytes
		}
		if shown+1 > len(after) {
			return notes, errors.New("list memory notes: truncated file")
		}
		notes = append(notes, Note{
			Name:      path.Base(name),
			Path:      path.Join(MemoryDir, name),
			Size:      size,
			Content:   after[:shown],
			Truncated: size > shown,
		})
		rest = after[shown+1:]
	}
	return notes, nil
}

// join resolves rel inside dir, refusing absolute paths and anything that escapes the home.
func join(dir, rel string) (string, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if !strings.HasPrefix(dir, "/") {
		return "", ErrInvalidDir
	}
	clean := path.Clean("/" + strings.TrimSpace(rel))
	if clean == "/" || strings.Contains(rel, "\x00") {
		return "", fmt.Errorf("invalid path %q", rel)
	}
	return dir + clean, nil
}

// Hash is a short content hash used to notice SOUL.md / MEMORY.md edits between turns.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

func execFailure(res *target.ExecResult) string {
	if res == nil {
		return "no result"
	}
	msg := strings.TrimSpace(res.Stderr)
	if msg == "" {
		msg = strings.TrimSpace(res.Stdout)
	}
	if msg == "" {
		msg = "exit status " + strconv.Itoa(res.ExitCode)
	}
	return truncate(msg, 300)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
