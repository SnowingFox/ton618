// Package bothome manages a bot's home folder on its execution target: who it is (SOUL.md),
// crew rules (CREW.md), what it remembers (MEMORY.md, memory/<topic>.md), scratchpad notes
// (NOTES.md), reports/ and renders/ artifacts, and the generated files that point its agent
// at all of them (AGENTS.md, CLAUDE.md). Everything goes through ExecutionTarget.ExecOnce, so
// the same code works on local, SSH and Docker targets and on daemon nodes.
package bothome

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// File and directory names inside a bot's home.
const (
	SoulFile      = "SOUL.md"
	MemoryFile    = "MEMORY.md"
	MemoryDir     = "memory"
	CrewRulesFile = "CREW.md"
	NotesFile     = "NOTES.md"
	ReportsDir    = "reports"
	RendersDir    = "renders"
	AgentsFile    = "AGENTS.md"
	ClaudeFile    = "CLAUDE.md"
)

// MemoryLineCap is how many lines of MEMORY.md a session loads; the rest stays on disk.
const MemoryLineCap = 200

// MemorySeedIntro is the how-to line a new MEMORY.md starts with; it is not a fact.
const MemorySeedIntro = "One line per fact, newest first. Longer notes go in memory/<topic>.md."

// MemorySeed is the text of a new bot's MEMORY.md.
const MemorySeed = "# Memory\n\n" + MemorySeedIntro + "\n"

// CrewRulesSeed is the starter CREW.md seeded when a bot's home is created.
const CrewRulesSeed = "# Crew Rules\n\nGuidelines for every crew thread this bot spawns (coding standards, branch naming, PR checks, test expectations).\n"

// NotesSeed is the starter NOTES.md seeded when a bot's home is created.
const NotesSeed = "# Notes\n\nScratchpad for active plans, drafts, and open questions.\n"

// ClaudeMD points Claude Code at AGENTS.md.
const ClaudeMD = "@AGENTS.md\n"

// RootRelDir is where bot homes live, relative to $HOME on the target.
const RootRelDir = ".ton618/bots"

// MaxWorkspaceFileBytes is the maximum file size read or written via workspace and home file APIs (256 KB).
const MaxWorkspaceFileBytes = 256 * 1024

const (
	execTimeout              = 20 * time.Second
	maxWorkspaceFiles        = 200
	maxWorkspaceExcerptBytes = 320
)

// starterLine is the placeholder SOUL.md paragraph the owner (or the bot on first run) replaces.
func starterLine(name string) string {
	return "Describe " + name + " here: what it is for, how it talks, and what it must never do."
}

// StarterSoul is a new bot's SOUL.md: its name, then the description it was created with,
// or the default starter line when there is none.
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
		"- CREW.md defines guidelines and conventions for crew threads you spawn.",
		"- MEMORY.md is your memory: one line per fact, newest first, dated; details in memory/<topic>.md.",
		"- NOTES.md is your scratchpad for active plans, drafts, and open questions.",
		"- reports/ holds written reports, audits, and summaries; renders/ holds visual artifacts (SVG, HTML).",
		"- Keep memory current and never store secrets. `ton bot memory add '<fact>'` adds a dated line.",
		"- This folder is for notes and artifacts, not code: never clone a repository, add a worktree or install dependencies here.",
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
	// CrewRules seeds CREW.md when it is missing; empty means CrewRulesSeed.
	CrewRules string
	// Notes seeds NOTES.md when it is missing; empty means NotesSeed.
	Notes string
}

// Files is what a bot's home holds after Ensure.
type Files struct {
	Dir string
	// Created is true when this call created the home folder.
	Created   bool
	Soul      string
	Memory    string
	CrewRules string
	Notes     string
}

// Sentinel errors returned by workspace path and file operations.
var (
	ErrInvalidDir      = errors.New("bot home must be an absolute path")
	ErrInvalidPath     = errors.New("invalid workspace file path")
	ErrReadOnlyFile    = errors.New("workspace file is read-only")
	ErrFileTooLarge    = errors.New("workspace file exceeds 256 KB limit")
	ErrSymlinkRejected = errors.New("symlinks are not allowed in bot workspace")
)

// Ensure makes the bot's home exist on tgt (resolving $HOME there when spec.Dir is empty),
// seeds SOUL.md, MEMORY.md, CREW.md and NOTES.md once (never overwriting them), regenerates
// AGENTS.md and CLAUDE.md when they differ, and returns the absolute folder with the current
// seeded files (bounded at MaxWorkspaceFileBytes each and rejecting symlinks). It is safe to
// repeat and costs one ExecOnce. A seeded file that can't be read is an error, never an empty text:
// callers import, save and overwrite these files by what they get here.
func Ensure(ctx context.Context, tgt target.ExecutionTarget, spec Spec) (Files, error) {
	if tgt == nil {
		return Files{}, errors.New("execution target is required")
	}
	dir := strings.TrimRight(strings.TrimSpace(spec.Dir), "/")
	if dir != "" && (!strings.HasPrefix(dir, "/") || strings.Contains(dir, "\x00")) {
		return Files{}, ErrInvalidDir
	}
	soul := spec.Soul
	if strings.TrimSpace(soul) == "" {
		soul = StarterSoul(spec.Name, spec.Description)
	}
	crewRules := spec.CrewRules
	if strings.TrimSpace(crewRules) == "" {
		crewRules = CrewRulesSeed
	}
	notes := spec.Notes
	if strings.TrimSpace(notes) == "" {
		notes = NotesSeed
	}

	var sb strings.Builder
	sb.WriteString("set -e\n" + printFileFn)
	if dir != "" {
		sb.WriteString("d=" + target.ShellQuote(dir) + "\n")
	} else {
		sb.WriteString(`h="${HOME:-}"` + "\n")
		sb.WriteString(`[ -n "$h" ] || h="$(cd ~ && pwd)"` + "\n")
		sb.WriteString(`if [ -L "$h/.ton618" ] || [ -L "$h/.ton618/bots" ]; then printf 'symlink\n' >&2; exit 42; fi` + "\n")
		sb.WriteString(`d="$h"/` + target.ShellQuote(path.Join(RootRelDir, FolderName(spec.Name, spec.ID))) + "\n")
	}
	sb.WriteString(`if [ -L "$d" ]; then printf 'symlink\n' >&2; exit 42; fi` + "\n")
	sb.WriteString(`created=0; [ -d "$d" ] || created=1` + "\n")
	sb.WriteString(`mkdir -p "$d/` + MemoryDir + `" "$d/` + ReportsDir + `" "$d/` + RendersDir + `"` + "\n")
	sb.WriteString(`for sub in "$d" "$d/` + MemoryDir + `" "$d/` + ReportsDir + `" "$d/` + RendersDir + `"; do if [ -L "$sub" ]; then printf 'symlink\n' >&2; exit 42; fi; done` + "\n")
	// Seeded once: reject symlinks first; noclobber makes the create exclusive so concurrent writers never overwrite.
	writeSeed(&sb, SoulFile, soul)
	writeSeed(&sb, MemoryFile, MemorySeed)
	writeSeed(&sb, CrewRulesFile, crewRules)
	writeSeed(&sb, NotesFile, notes)
	// Generated: rewritten atomically via unpredictable PID+random temp file only when content differs.
	writeGenerated(&sb, AgentsFile, AgentsMD(spec.Name))
	writeGenerated(&sb, ClaudeFile, ClaudeMD)
	sb.WriteString(`for f in "$d/` + SoulFile + `" "$d/` + MemoryFile + `" "$d/` + CrewRulesFile + `" "$d/` + NotesFile + `"; do if [ -L "$f" ]; then printf 'symlink\n' >&2; exit 42; fi; done` + "\n")
	sb.WriteString(`printf '%s\n%s\n' "$created" "$d"` + "\n")
	emitFile(&sb, SoulFile)
	emitFile(&sb, MemoryFile)
	emitFile(&sb, CrewRulesFile)
	emitFile(&sb, NotesFile)

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: sb.String(), Shell: true, Timeout: execTimeout})
	if err != nil {
		return Files{}, fmt.Errorf("prepare bot home: %w", err)
	}
	if res == nil {
		return Files{}, errors.New("prepare bot home: no result")
	}
	if res.ExitCode == 42 {
		return Files{}, ErrSymlinkRejected
	}
	if res.ExitCode != 0 {
		return Files{}, fmt.Errorf("prepare bot home: %s", execFailure(res))
	}
	return parseEnsureOutput(res.Stdout)
}

func writeSeed(sb *strings.Builder, name, text string) {
	sb.WriteString(`if [ -L "$d/` + name + `" ]; then printf 'symlink\n' >&2; exit 42; fi` + "\n")
	sb.WriteString(`if [ ! -e "$d/` + name + `" ]; then ( set -C; printf '%s' ` + target.ShellQuote(text) + ` > "$d/` + name + `" ) 2>/dev/null || true; if [ -L "$d/` + name + `" ]; then printf 'symlink\n' >&2; exit 42; fi; fi` + "\n")
}

func writeGenerated(sb *strings.Builder, name, text string) {
	nonce := tempNonce()
	sb.WriteString(`if [ -L "$d/` + name + `" ]; then printf 'symlink\n' >&2; exit 42; fi` + "\n")
	sb.WriteString(`t="$d/.` + name + `.ton618-tmp.$$.` + nonce + `"` + "\n")
	sb.WriteString(`trap 'rm -f "$t"' EXIT INT TERM` + "\n")
	sb.WriteString(`if [ -L "$t" ] || [ -e "$t" ]; then printf 'symlink\n' >&2; exit 42; fi` + "\n")
	sb.WriteString(`printf '%s' ` + target.ShellQuote(text) + ` > "$t"` + "\n")
	sb.WriteString(`if [ -L "$d/` + name + `" ]; then rm -f "$t"; printf 'symlink\n' >&2; exit 42; fi` + "\n")
	sb.WriteString(`if cmp -s "$t" "$d/` + name + `"; then rm -f "$t"; else mv -f "$t" "$d/` + name + `"; fi` + "\n")
	sb.WriteString(`trap - EXIT INT TERM` + "\n")
}

// printFileFn prints the first $2 bytes of the file $1 in base64, and a line with a dot behind it. A paired computer sends
// output as JSON, which puts "\ufffd" for each byte of half a character, so a number of bytes in front of a file that was cut
// is wrong when it arrives. When the file can't be read or encoded, a word stands behind the dot: it is not an empty file.
const printFileFn = `print_file() {
  { failed=$({ { head -c "$2" <&3 || printf 'read ' >&4; } | base64 >&5 || printf 'encode ' >&4; } 4>&1); } 5>&1 3< "$1" || failed=open
  printf '\n.%s\n' "$failed"
}
`

// takeFile reads what print_file printed with this cap from the start of out.
func takeFile(out string, limit int) (text, rest string, err error) {
	encoded, rest, ok := strings.Cut(out, "\n.")
	failed, rest, ended := strings.Cut(rest, "\n")
	if !ok || !ended {
		return "", "", errors.New("the output ends too early")
	}
	if failed != "" {
		return "", "", fmt.Errorf("the file can't be read (%s)", truncate(strings.TrimSpace(failed), 40))
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded)) // it skips the line breaks
	if err != nil {
		return "", "", fmt.Errorf("unreadable output: %w", err)
	}
	if len(raw) >= limit {
		raw = textcut.Whole(raw)
	}
	return string(raw), rest, nil
}

// emitFile prints a regular non-symlink file capped at MaxWorkspaceFileBytes, or an empty one when it is missing. Symlinks
// abort Ensure with exit code 42 (ErrSymlinkRejected).
func emitFile(sb *strings.Builder, name string) {
	sb.WriteString(`if [ -L "$d/` + name + `" ]; then printf 'symlink\n' >&2; exit 42; fi` + "\n")
	sb.WriteString(`if [ -f "$d/` + name + `" ]; then print_file "$d/` + name + `" ` + strconv.Itoa(MaxWorkspaceFileBytes) + `; else printf '\n.\n'; fi` + "\n")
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
	for _, file := range []struct {
		name string
		text *string
	}{{SoulFile, &f.Soul}, {MemoryFile, &f.Memory}, {CrewRulesFile, &f.CrewRules}, {NotesFile, &f.Notes}} {
		if *file.text, rest, err = takeFile(rest, MaxWorkspaceFileBytes); err != nil {
			return Files{}, fmt.Errorf("prepare bot home: %s: %w", file.name, err)
		}
	}
	return f, nil
}

// ReadFile reads a regular non-symlink file in the home (rel is relative to dir), rejecting
// symlinks along the path and capping reads at MaxWorkspaceFileBytes (256 KB). Missing files
// return ("", false, nil). A file or a home that can't be read is an error.
func ReadFile(ctx context.Context, tgt target.ExecutionTarget, dir, rel string) (string, bool, error) {
	if tgt == nil {
		return "", false, errors.New("execution target is required")
	}
	cleanDir, err := cleanHomeDir(dir)
	if err != nil {
		return "", false, err
	}
	p, err := join(cleanDir, rel)
	if err != nil {
		return "", false, err
	}
	cleanRel := strings.TrimPrefix(p, cleanDir+"/")
	prefixes := quotedRelPrefixes(cleanDir, cleanRel)
	q := target.ShellQuote(p)
	cmd := printFileFn + `for check in ` + prefixes + `; do
	if [ -L "$check" ]; then printf 'symlink\n'; exit 0; fi
done
if [ ! -d ` + target.ShellQuote(cleanDir) + ` ] || [ ! -x ` + target.ShellQuote(cleanDir) + ` ]; then printf 'no home\n'; exit 0; fi
if [ ! -f ` + q + ` ] || [ -L ` + q + ` ]; then printf 'missing\n'; exit 0; fi
printf 'ok\n'
print_file ` + q + ` ` + strconv.Itoa(MaxWorkspaceFileBytes)

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: cmd,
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
	switch strings.TrimSpace(status) {
	case "symlink":
		return "", false, ErrSymlinkRejected
	case "no home":
		return "", false, fmt.Errorf("read %s: the bot's home can't be opened", rel)
	case "missing":
		return "", false, nil
	case "ok":
		text, _, err := takeFile(body, MaxWorkspaceFileBytes)
		if err != nil {
			return "", false, fmt.Errorf("read %s: %w", rel, err)
		}
		return text, true, nil
	default:
		return "", false, fmt.Errorf("read %s: unexpected status %q", rel, truncate(status, 40))
	}
}

// WriteFile replaces a file in the home atomically via a random/PID temp file + rename, rejecting
// symlinks along the path and sending non-empty text on stdin.
func WriteFile(ctx context.Context, tgt target.ExecutionTarget, dir, rel, text string) error {
	if tgt == nil {
		return errors.New("execution target is required")
	}
	cleanDir, err := cleanHomeDir(dir)
	if err != nil {
		return err
	}
	p, err := join(cleanDir, rel)
	if err != nil {
		return err
	}
	cleanRel := strings.TrimPrefix(p, cleanDir+"/")
	return writeFileAtomicGuarded(ctx, tgt, cleanDir, cleanRel, text, "write")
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

// ListNotes returns memory/*.md and memory/*/*.md (up to two directory levels),
// sorted by path, each capped at 64 KB.
func ListNotes(ctx context.Context, tgt target.ExecutionTarget, dir string) ([]Note, error) {
	if tgt == nil {
		return nil, errors.New("execution target is required")
	}
	cleanDir, err := cleanHomeDir(dir)
	if err != nil {
		return nil, err
	}
	p, err := join(cleanDir, MemoryDir)
	if err != nil {
		return nil, err
	}
	qDir := target.ShellQuote(cleanDir)
	q := target.ShellQuote(p)
	cmd := printFileFn + `if [ -L ` + qDir + ` ] || [ -L ` + q + ` ]; then printf 'symlink\n' >&2; exit 42; fi
[ -d ` + q + ` ] || exit 0; cd ` + q + ` && find . -maxdepth 2 -type f -name '*.md' | LC_ALL=C sort | head -n ` + strconv.Itoa(maxNotes) +
		` | while IFS= read -r f; do [ -f "$f" ] && [ ! -L "$f" ] || continue; n=$(wc -c < "$f"); printf '%s\n%s\n' "${f#./}" "$n"; print_file "$f" ` + strconv.Itoa(maxNoteBytes) + `; done`
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: cmd, Shell: true, Timeout: execTimeout})
	if err != nil {
		return nil, fmt.Errorf("list memory notes: %w", err)
	}
	if res == nil {
		return nil, errors.New("list memory notes: no result")
	}
	if res.ExitCode == 42 {
		return nil, ErrSymlinkRejected
	}
	if res.ExitCode != 0 {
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
		text, after, err := takeFile(after, maxNoteBytes)
		if err != nil {
			return notes, fmt.Errorf("list memory notes: %s: %w", name, err)
		}
		notes = append(notes, Note{
			Name:      path.Base(name),
			Path:      path.Join(MemoryDir, name),
			Size:      size,
			Content:   text,
			Truncated: size > maxNoteBytes,
		})
		rest = after
	}
	return notes, nil
}

// join resolves rel inside dir, refusing absolute paths and anything that escapes the home.
func join(dir, rel string) (string, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if !strings.HasPrefix(dir, "/") || strings.Contains(dir, "\x00") {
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
	return textcut.Start(s, n) + "..."
}
