// Package bothome manages a bot's home folder on its execution target: who it is (SOUL.md),
// crew rules (CREW.md), what it remembers (MEMORY.md, memory/<topic>.md), scratchpad notes
// (NOTES.md), reports/ and renders/ artifacts, and the generated files that point its agent
// at all of them (AGENTS.md, CLAUDE.md). Everything goes through ExecutionTarget.ExecOnce, so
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
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/target"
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

// MaxWorkspaceFileBytes is the maximum file size read or written via workspace file APIs (256 KB).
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
	// Memory seeds MEMORY.md when it is missing; empty means MemorySeed. A cloud captain's
	// fresh sandbox gets its saved memory back this way (TON-228).
	Memory string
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
// seeded files. It is safe to repeat and costs one ExecOnce.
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
	crewRules := spec.CrewRules
	if strings.TrimSpace(crewRules) == "" {
		crewRules = CrewRulesSeed
	}
	notes := spec.Notes
	if strings.TrimSpace(notes) == "" {
		notes = NotesSeed
	}
	memory := spec.Memory
	if strings.TrimSpace(memory) == "" {
		memory = MemorySeed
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
	sb.WriteString(`mkdir -p "$d/` + MemoryDir + `" "$d/` + ReportsDir + `" "$d/` + RendersDir + `"` + "\n")
	// Seeded once: noclobber makes the create exclusive, so a concurrent writer is never overwritten.
	writeSeed(&sb, SoulFile, soul)
	writeSeed(&sb, MemoryFile, memory)
	writeSeed(&sb, CrewRulesFile, crewRules)
	writeSeed(&sb, NotesFile, notes)
	// Generated: rewritten only when the content differs.
	writeGenerated(&sb, AgentsFile, AgentsMD(spec.Name))
	writeGenerated(&sb, ClaudeFile, ClaudeMD)
	sb.WriteString(`printf '%s\n%s\n' "$created" "$d"` + "\n")
	emitFile(&sb, SoulFile)
	emitFile(&sb, MemoryFile)
	emitFile(&sb, CrewRulesFile)
	emitFile(&sb, NotesFile)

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
	if f.Memory, rest, err = takeSized(rest); err != nil {
		return f, err
	}
	if f.CrewRules, rest, err = takeSized(rest); err != nil {
		return f, err
	}
	if f.Notes, _, err = takeSized(rest); err != nil {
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

// ListNotes returns memory/*.md and memory/*/*.md (up to two directory levels),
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

var allowedWorkspaceExts = map[string]bool{
	".md":       true,
	".markdown": true,
	".txt":      true,
	".svg":      true,
	".html":     true,
	".htm":      true,
	".json":     true,
	".yaml":     true,
	".yml":      true,
}

func isGeneratedFile(rel string) bool {
	return strings.EqualFold(rel, AgentsFile) || strings.EqualFold(rel, ClaudeFile)
}

func categorizeWorkspaceFile(rel string) string {
	switch {
	case rel == SoulFile || rel == CrewRulesFile:
		return "rule"
	case rel == MemoryFile || strings.HasPrefix(rel, MemoryDir+"/"):
		return "memory"
	case rel == NotesFile:
		return "note"
	case strings.HasPrefix(rel, ReportsDir+"/"):
		return "report"
	case strings.HasPrefix(rel, RendersDir+"/"):
		return "render"
	default:
		return "other"
	}
}

// ValidateRelPath validates a relative workspace file path inside a bot home folder.
// It rejects empty paths, absolute paths, traversal (".."), null/control characters,
// backslashes, hidden dot-files or dot-directories, and non-allowlisted extensions.
// When forWrite is true, generated files (AGENTS.md, CLAUDE.md) are also rejected.
func ValidateRelPath(rel string, forWrite bool) (string, error) {
	if strings.ContainsAny(rel, "\x00\r\n\\") {
		return "", fmt.Errorf("%w: forbidden character in %q", ErrInvalidPath, rel)
	}
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", fmt.Errorf("%w: path is empty", ErrInvalidPath)
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("%w: path must be relative", ErrInvalidPath)
	}
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("%w: invalid path segment %q", ErrInvalidPath, seg)
		}
	}
	clean := strings.Join(parts, "/")
	ext := strings.ToLower(path.Ext(clean))
	if !allowedWorkspaceExts[ext] {
		return "", fmt.Errorf("%w: extension %q is not allowed", ErrInvalidPath, ext)
	}
	if forWrite && isGeneratedFile(clean) {
		return "", fmt.Errorf("%w: %s is managed by ton618", ErrReadOnlyFile, clean)
	}
	return clean, nil
}

// WorkspaceFile describes one browsable file inside a bot's home workspace.
type WorkspaceFile struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Category   string `json:"category"` // "rule" | "memory" | "note" | "report" | "render" | "other"
	Size       int    `json:"size"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
	Editable   bool   `json:"editable"`
}

// ListWorkspaceFiles scans a bot home folder (depth <= 3, skipping hidden dot-entries
// and symlinks, capped at 200 allowlisted files) in a single POSIX shell invocation.
func ListWorkspaceFiles(ctx context.Context, tgt target.ExecutionTarget, dir string) ([]WorkspaceFile, error) {
	if tgt == nil {
		return nil, errors.New("execution target is required")
	}
	cleanDir, err := cleanHomeDir(dir)
	if err != nil {
		return nil, err
	}
	q := target.ShellQuote(cleanDir)
	cmd := `[ -d ` + q + ` ] || exit 0
cd ` + q + ` || exit 0
count=0
find . -maxdepth 3 ! -path . \( -name '.*' -prune \) -o -type f -print | LC_ALL=C sort | while IFS= read -r f; do
	[ "$count" -lt ` + strconv.Itoa(maxWorkspaceFiles) + ` ] || break
	[ -f "$f" ] && [ ! -L "$f" ] || continue
	rel="${f#./}"
	case "$rel" in
		*.[mM][dD]|*.[mM][aA][rR][kK][dD][oO][wW][nN]|*.[tT][xX][tT]|*.[sS][vV][gG]|*.[hH][tT][mM][lL]|*.[hH][tT][mM]|*.[jJ][sS][oO][nN]|*.[yY][aA][mM][lL]|*.[yY][mM][lL]) ;;
		*) continue ;;
	esac
	n=$(wc -c < "$f" | tr -d ' ')
	m=$(stat -c %Y "$f" 2>/dev/null || stat -f %m "$f" 2>/dev/null || printf '0')
	shown=$n
	if [ "$shown" -gt ` + strconv.Itoa(maxWorkspaceExcerptBytes) + ` ]; then shown=` + strconv.Itoa(maxWorkspaceExcerptBytes) + `; fi
	printf '%s\n%s\n%s\n%s\n' "$rel" "$n" "$m" "$shown"
	if [ "$shown" -gt 0 ]; then head -c "$shown" "$f"; fi
	printf '\n'
	count=$((count + 1))
done`

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: cmd, Shell: true, Timeout: execTimeout})
	if err != nil {
		return nil, fmt.Errorf("list workspace files: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return nil, fmt.Errorf("list workspace files: %s", execFailure(res))
	}
	return parseWorkspaceFiles(res.Stdout)
}

func parseWorkspaceFiles(out string) ([]WorkspaceFile, error) {
	files := []WorkspaceFile{}
	rest := out
	for rest != "" {
		rel, after, ok := strings.Cut(rest, "\n")
		if !ok {
			break
		}
		sizeLine, after, ok := strings.Cut(after, "\n")
		if !ok {
			return files, errors.New("list workspace files: truncated output")
		}
		mtimeLine, after, ok := strings.Cut(after, "\n")
		if !ok {
			return files, errors.New("list workspace files: truncated mtime")
		}
		shownLine, after, ok := strings.Cut(after, "\n")
		if !ok {
			return files, errors.New("list workspace files: truncated excerpt length")
		}
		size, err := strconv.Atoi(strings.TrimSpace(sizeLine))
		if err != nil {
			return files, fmt.Errorf("list workspace files: bad size %q", truncate(sizeLine, 40))
		}
		shown, err := strconv.Atoi(strings.TrimSpace(shownLine))
		if err != nil || shown < 0 || shown > maxWorkspaceExcerptBytes {
			return files, fmt.Errorf("list workspace files: bad excerpt size %q", truncate(shownLine, 40))
		}
		if shown+1 > len(after) {
			return files, errors.New("list workspace files: truncated excerpt")
		}
		excerptRaw := after[:shown]
		rest = after[shown+1:]

		cleanRel, err := ValidateRelPath(rel, false)
		if err != nil {
			continue
		}
		var modAt string
		if sec, err := strconv.ParseInt(strings.TrimSpace(mtimeLine), 10, 64); err == nil && sec > 0 {
			modAt = time.Unix(sec, 0).UTC().Format(time.RFC3339)
		}
		files = append(files, WorkspaceFile{
			Path:       cleanRel,
			Name:       path.Base(cleanRel),
			Category:   categorizeWorkspaceFile(cleanRel),
			Size:       size,
			ModifiedAt: modAt,
			Excerpt:    cleanExcerpt(excerptRaw),
			Editable:   !isGeneratedFile(cleanRel),
		})
	}
	return files, nil
}

func cleanExcerpt(raw string) string {
	// Trim up to 3 trailing bytes if byte-based truncation cut inside a multi-byte UTF-8 rune.
	for i := 0; i < 3 && len(raw) > 0 && !utf8.ValidString(raw); i++ {
		raw = raw[:len(raw)-1]
	}
	raw = strings.ToValidUTF8(raw, "")
	return strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
}

// ReadWorkspaceFile safely reads a workspace file under dir, validating rel, rejecting symlinks
// along the path, and capping reads at MaxWorkspaceFileBytes (256 KB).
func ReadWorkspaceFile(ctx context.Context, tgt target.ExecutionTarget, dir, rel string) (string, int, bool, bool, error) {
	if tgt == nil {
		return "", 0, false, false, errors.New("execution target is required")
	}
	cleanDir, err := cleanHomeDir(dir)
	if err != nil {
		return "", 0, false, false, err
	}
	cleanRel, err := ValidateRelPath(rel, false)
	if err != nil {
		return "", 0, false, false, err
	}

	prefixes := quotedRelPrefixes(cleanDir, cleanRel)
	fullPath := cleanDir + "/" + cleanRel
	q := target.ShellQuote(fullPath)
	cmd := `for check in ` + prefixes + `; do
	if [ -L "$check" ]; then printf 'symlink\n'; exit 0; fi
done
if [ ! -f ` + q + ` ] || [ -L ` + q + ` ]; then printf 'missing\n'; exit 0; fi
n=$(wc -c < ` + q + ` | tr -d ' ')
printf 'ok\n%s\n' "$n"
head -c ` + strconv.Itoa(MaxWorkspaceFileBytes) + ` ` + q

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: cmd, Shell: true, Timeout: execTimeout})
	if err != nil {
		return "", 0, false, false, fmt.Errorf("read workspace file %s: %w", cleanRel, err)
	}
	if res == nil || res.ExitCode != 0 {
		return "", 0, false, false, fmt.Errorf("read workspace file %s: %s", cleanRel, execFailure(res))
	}

	status, rest, _ := strings.Cut(res.Stdout, "\n")
	switch strings.TrimSpace(status) {
	case "symlink":
		return "", 0, false, false, ErrSymlinkRejected
	case "missing":
		return "", 0, false, false, nil
	case "ok":
		sizeLine, body, ok := strings.Cut(rest, "\n")
		if !ok {
			return "", 0, false, false, fmt.Errorf("read workspace file %s: truncated output", cleanRel)
		}
		size, err := strconv.Atoi(strings.TrimSpace(sizeLine))
		if err != nil || size < 0 {
			return "", 0, false, false, fmt.Errorf("read workspace file %s: bad size %q", cleanRel, truncate(sizeLine, 40))
		}
		truncated := size > len(body)
		return body, size, truncated, true, nil
	default:
		return "", 0, false, false, fmt.Errorf("read workspace file %s: unexpected status %q", cleanRel, truncate(status, 40))
	}
}

// WriteWorkspaceFile safely writes a workspace file under dir, validating rel for writing
// (blocking AGENTS.md and CLAUDE.md), enforcing the 256 KB size cap, rejecting symlinks
// along the path, and performing an atomic tmp + mv write.
func WriteWorkspaceFile(ctx context.Context, tgt target.ExecutionTarget, dir, rel, content string) error {
	if tgt == nil {
		return errors.New("execution target is required")
	}
	cleanDir, err := cleanHomeDir(dir)
	if err != nil {
		return err
	}
	cleanRel, err := ValidateRelPath(rel, true)
	if err != nil {
		return err
	}
	if len(content) > MaxWorkspaceFileBytes {
		return ErrFileTooLarge
	}

	prefixes := quotedRelPrefixes(cleanDir, cleanRel)
	fullPath := cleanDir + "/" + cleanRel
	parentDir := path.Dir(fullPath)
	baseName := path.Base(fullPath)
	qPath := target.ShellQuote(fullPath)
	qParent := target.ShellQuote(parentDir)
	tmpExpr := target.ShellQuote(path.Join(parentDir, "."+baseName+".ton618-tmp.")) + "$$"

	writeBody := `cat > "$tmp"`
	var stdin []byte
	if content == "" {
		writeBody = `: > "$tmp"`
	} else {
		stdin = []byte(content)
	}

	cmd := `set -e
for check in ` + prefixes + `; do
	if [ -L "$check" ]; then printf 'symlink\n' >&2; exit 42; fi
done
mkdir -p ` + qParent + `
for check in ` + prefixes + `; do
	if [ -L "$check" ]; then printf 'symlink\n' >&2; exit 42; fi
done
tmp=` + tmpExpr + `
trap 'rm -f "$tmp"' EXIT INT TERM
if [ -L "$tmp" ]; then printf 'symlink\n' >&2; exit 42; fi
` + writeBody + `
mv -f "$tmp" ` + qPath + `
trap - EXIT INT TERM`

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: cmd,
		Shell:   true,
		Timeout: execTimeout,
		Stdin:   stdin,
	})
	if err != nil {
		return fmt.Errorf("write workspace file %s: %w", cleanRel, err)
	}
	if res == nil {
		return fmt.Errorf("write workspace file %s: no result", cleanRel)
	}
	if res.ExitCode == 42 {
		return ErrSymlinkRejected
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("write workspace file %s: %s", cleanRel, execFailure(res))
	}
	return nil
}

func cleanHomeDir(dir string) (string, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if !strings.HasPrefix(dir, "/") || strings.Contains(dir, "\x00") {
		return "", ErrInvalidDir
	}
	return dir, nil
}

func quotedRelPrefixes(cleanDir, cleanRel string) string {
	parts := strings.Split(cleanRel, "/")
	quoted := make([]string, 0, len(parts))
	cur := cleanDir
	for _, seg := range parts {
		cur += "/" + seg
		quoted = append(quoted, target.ShellQuote(cur))
	}
	return strings.Join(quoted, " ")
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
