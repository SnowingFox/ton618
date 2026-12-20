package bothome

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/target"
)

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
	cmd := `if [ -L ` + q + ` ]; then printf 'symlink\n' >&2; exit 42; fi
[ -d ` + q + ` ] || exit 0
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
	if res == nil {
		return nil, errors.New("list workspace files: no result")
	}
	if res.ExitCode == 42 {
		return nil, ErrSymlinkRejected
	}
	if res.ExitCode != 0 {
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
// along the path, and performing an atomic random/PID tmp + mv write.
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
	return writeFileAtomicGuarded(ctx, tgt, cleanDir, cleanRel, content, "write workspace file")
}

func writeFileAtomicGuarded(ctx context.Context, tgt target.ExecutionTarget, cleanDir, cleanRel, content, opLabel string) error {
	prefixes := quotedRelPrefixes(cleanDir, cleanRel)
	fullPath := cleanDir + "/" + cleanRel
	parentDir := path.Dir(fullPath)
	baseName := path.Base(fullPath)
	qPath := target.ShellQuote(fullPath)
	qParent := target.ShellQuote(parentDir)
	tmpExpr := target.ShellQuote(path.Join(parentDir, "."+baseName+".ton618-tmp.")) + "$$." + tempNonce()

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
if [ -L "$tmp" ] || [ -e "$tmp" ]; then printf 'symlink\n' >&2; exit 42; fi
` + writeBody + `
if [ -L ` + qPath + ` ]; then printf 'symlink\n' >&2; exit 42; fi
mv -f "$tmp" ` + qPath + `
trap - EXIT INT TERM`

	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: cmd,
		Shell:   true,
		Timeout: execTimeout,
		Stdin:   stdin,
	})
	if err != nil {
		return fmt.Errorf("%s %s: %w", opLabel, cleanRel, err)
	}
	if res == nil {
		return fmt.Errorf("%s %s: no result", opLabel, cleanRel)
	}
	if res.ExitCode == 42 {
		return ErrSymlinkRejected
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("%s %s: %s", opLabel, cleanRel, execFailure(res))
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
	quoted := make([]string, 0, len(parts)+1)
	quoted = append(quoted, target.ShellQuote(cleanDir))
	cur := cleanDir
	for _, seg := range parts {
		cur += "/" + seg
		quoted = append(quoted, target.ShellQuote(cur))
	}
	return strings.Join(quoted, " ")
}

func tempNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}
