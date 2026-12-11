package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	maxProjectReadmeBytes = 128 * 1024
	maxProjectFileBytes   = 256 * 1024
)

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	proj, err := s.db.GetProject(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, proj)
}

func (s *Server) resolveProjectTarget(ctx context.Context, projectID string) (protocol.Project, target.ExecutionTarget, error) {
	proj, err := s.db.GetProject(ctx, projectID)
	if err != nil {
		return protocol.Project{}, nil, err
	}
	tgtCfg, err := s.db.GetTarget(ctx, proj.TargetID)
	if err != nil {
		return proj, nil, fmt.Errorf("target not found: %w", err)
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		return proj, nil, fmt.Errorf("host node is offline")
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return proj, nil, err
	}
	return proj, execTarget, nil
}

func (s *Server) handleGetProjectOverview(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	commitLimit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("commitLimit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n > 100 {
				n = 100
			}
			commitLimit = n
		}
	}
	summaryOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("summaryOnly")), "true")

	proj, execTarget, err := s.resolveProjectTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}

	overview := inspectProjectOverview(r.Context(), execTarget, proj, commitLimit, summaryOnly)
	writeJSON(w, http.StatusOK, overview)
}

func inspectProjectOverview(
	ctx context.Context,
	execTarget target.ExecutionTarget,
	proj protocol.Project,
	commitLimit int,
	summaryOnly bool,
) protocol.ProjectOverview {
	out := protocol.ProjectOverview{
		ProjectID: proj.ID,
		Commits:   []protocol.ProjectCommit{},
	}
	if execTarget == nil || strings.TrimSpace(proj.Cwd) == "" {
		out.Error = "project directory unavailable"
		return out
	}

	readmeBytes := maxProjectReadmeBytes
	if summaryOnly {
		// Only read enough of README to extract a short description excerpt for hover cards.
		readmeBytes = 4096
	}

	script := fmt.Sprintf(`
set -e
dir=%s
if [ ! -d "$dir" ]; then
  echo "__TON_MISSING_DIR__"
  exit 0
fi
cd "$dir"
if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "__TON_IS_GIT__=1"
  branch=$(git symbolic-ref --short HEAD 2>/dev/null || git rev-parse --short HEAD 2>/dev/null || true)
  printf '__TON_BRANCH__=%%s\n' "$branch"
  remote=$(git remote get-url origin 2>/dev/null || true)
  printf '__TON_REMOTE__=%%s\n' "$remote"
  if [ -n "$(git status --porcelain 2>/dev/null | head -n 1)" ]; then
    echo "__TON_DIRTY__=1"
  else
    echo "__TON_DIRTY__=0"
  fi
  total=$(git rev-list --count HEAD 2>/dev/null || echo 0)
  printf '__TON_TOTAL_COMMITS__=%%s\n' "$total"
  files=$(git ls-files 2>/dev/null | wc -l | tr -d ' ')
  printf '__TON_FILES_COUNT__=%%s\n' "$files"
  echo "__TON_COMMITS_BEGIN__"
  git log -n %d --format='%%H%%x1f%%h%%x1f%%an%%x1f%%ae%%x1f%%aI%%x1f%%s' 2>/dev/null || true
  echo "__TON_COMMITS_END__"
else
  echo "__TON_IS_GIT__=0"
  files=$(find . -maxdepth 4 -not -path '*/.*' -not -path '*/node_modules/*' -type f 2>/dev/null | head -n 2000 | wc -l | tr -d ' ')
  printf '__TON_FILES_COUNT__=%%s\n' "$files"
fi
readme=""
for f in README.md readme.md README.MD README.mdx README.txt README; do
  if [ -f "$f" ]; then
    readme="$f"
    break
  fi
done
if [ -n "$readme" ]; then
  printf '__TON_README_PATH__=%%s\n' "$readme"
  echo "__TON_README_B64_BEGIN__"
  head -c %d "$readme" | base64 | tr -d '\n'
  echo ""
  echo "__TON_README_B64_END__"
fi
`, shellExpandHomeExpr(proj.Cwd), commitLimit, readmeBytes)

	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(runCtx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if res == nil {
		out.Error = "no response from target"
		return out
	}

	return parseProjectOverviewOutput(proj.ID, res.Stdout, summaryOnly)
}

func parseProjectOverviewOutput(projectID, stdout string, summaryOnly bool) protocol.ProjectOverview {
	out := protocol.ProjectOverview{
		ProjectID: projectID,
		Commits:   []protocol.ProjectCommit{},
	}
	if strings.Contains(stdout, "__TON_MISSING_DIR__") {
		out.Error = "project directory not found on target"
		return out
	}

	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	inCommits := false
	inReadme := false
	var readmeB64 strings.Builder

	for _, line := range lines {
		switch line {
		case "__TON_COMMITS_BEGIN__":
			inCommits = true
			continue
		case "__TON_COMMITS_END__":
			inCommits = false
			continue
		case "__TON_README_B64_BEGIN__":
			inReadme = true
			continue
		case "__TON_README_B64_END__":
			inReadme = false
			continue
		}

		if inCommits {
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.SplitN(line, "\x1f", 6)
			if len(parts) == 6 {
				out.Commits = append(out.Commits, protocol.ProjectCommit{
					Hash:        parts[0],
					ShortHash:   parts[1],
					AuthorName:  parts[2],
					AuthorEmail: parts[3],
					AuthoredAt:  parts[4],
					Subject:     parts[5],
				})
			}
			continue
		}

		if inReadme {
			readmeB64.WriteString(strings.TrimSpace(line))
			continue
		}

		if k, v, ok := strings.Cut(line, "="); ok {
			switch k {
			case "__TON_IS_GIT__":
				out.IsGitRepo = v == "1"
			case "__TON_BRANCH__":
				out.Branch = strings.TrimSpace(v)
			case "__TON_REMOTE__":
				out.RemoteURL = strings.TrimSpace(v)
			case "__TON_DIRTY__":
				out.Dirty = v == "1"
			case "__TON_TOTAL_COMMITS__":
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					out.TotalCommits = n
				}
			case "__TON_FILES_COUNT__":
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					out.FilesCount = n
				}
			case "__TON_README_PATH__":
				out.ReadmePath = strings.TrimSpace(v)
			}
		}
	}

	if readmeB64.Len() > 0 {
		if decoded, err := base64.StdEncoding.DecodeString(readmeB64.String()); err == nil {
			text := string(decoded)
			out.ReadmeExcerpt = extractReadmeExcerpt(text)
			if !summaryOnly {
				out.ReadmeContent = text
			}
		}
	}

	return out
}

var (
	mdImageRe = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLinkRe  = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
)

// extractReadmeExcerpt returns the first readable prose paragraph from a Markdown README
// (skipping headings, badges, images, HTML tags, and code fences) for hover cards & summaries.
func extractReadmeExcerpt(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	inFence := false
	var para []string
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			if len(para) > 0 {
				break
			}
			continue
		}
		if inFence {
			continue
		}
		if trimmed == "" {
			if len(para) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "![") ||
			strings.HasPrefix(trimmed, "[![") ||
			strings.HasPrefix(trimmed, "<") ||
			strings.HasPrefix(trimmed, "---") ||
			strings.HasPrefix(trimmed, "===") {
			if len(para) > 0 {
				break
			}
			continue
		}
		para = append(para, trimmed)
		if len(strings.Join(para, " ")) >= 220 {
			break
		}
	}
	if len(para) == 0 {
		return ""
	}
	joined := strings.Join(para, " ")
	// Strip inline markdown links, images, emphasis, and backticks for clean plain text.
	joined = mdImageRe.ReplaceAllString(joined, "$1")
	joined = mdLinkRe.ReplaceAllString(joined, "$1")
	joined = strings.ReplaceAll(joined, "**", "")
	joined = strings.ReplaceAll(joined, "__", "")
	joined = strings.ReplaceAll(joined, "`", "")
	if len(joined) > 240 {
		return strings.TrimSpace(joined[:239]) + "…"
	}
	return joined
}

// sanitizeProjectRelPath validates a relative path inside a project directory.
func sanitizeProjectRelPath(raw string) (string, bool) {
	p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if p == "" || strings.ContainsRune(p, '\x00') || strings.HasPrefix(p, "/") {
		return "", false
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}

func (s *Server) handleGetProjectFile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	relPath, ok := sanitizeProjectRelPath(r.URL.Query().Get("path"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_path", "valid relative file path is required")
		return
	}

	proj, execTarget, err := s.resolveProjectTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}

	s.serveTargetFileContent(w, r, execTarget, proj.Cwd, relPath)
}

func (s *Server) handleGetTargetFile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	relPath, ok := sanitizeProjectRelPath(r.URL.Query().Get("path"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_path", "valid relative file path is required")
		return
	}

	tgtCfg, err := s.db.GetTarget(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "host node is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = tgtCfg.DefaultCwd
	}
	if cwd == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
		return
	}

	s.serveTargetFileContent(w, r, execTarget, cwd, relPath)
}

func (s *Server) serveTargetFileContent(
	w http.ResponseWriter,
	r *http.Request,
	execTarget target.ExecutionTarget,
	cwd string,
	relPath string,
) {
	script := fmt.Sprintf(`
set -e
dir=%s
rel=%s
full="$dir/$rel"
if [ ! -f "$full" ]; then
  echo "__TON_NOT_FOUND__"
  exit 0
fi
size=$(wc -c < "$full" | tr -d ' ')
printf '__TON_SIZE__=%%s\n' "$size"
echo "__TON_B64_BEGIN__"
head -c %d "$full" | base64 | tr -d '\n'
echo ""
echo "__TON_B64_END__"
`, shellExpandHomeExpr(cwd), target.ShellQuote(relPath), maxProjectFileBytes)

	runCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(runCtx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read_file_failed", err.Error())
		return
	}
	if res == nil || strings.Contains(res.Stdout, "__TON_NOT_FOUND__") {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}

	var size int64
	var b64 strings.Builder
	inB64 := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if line == "__TON_B64_BEGIN__" {
			inB64 = true
			continue
		}
		if line == "__TON_B64_END__" {
			inB64 = false
			continue
		}
		if inB64 {
			b64.WriteString(strings.TrimSpace(line))
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && k == "__TON_SIZE__" {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				size = n
			}
		}
	}

	rawBytes, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "decode_failed", err.Error())
		return
	}

	isBinary := looksBinary(rawBytes)
	content := ""
	if !isBinary {
		content = string(rawBytes)
	}

	writeJSON(w, http.StatusOK, protocol.ProjectFileContent{
		Path:      relPath,
		Content:   content,
		Size:      size,
		Truncated: size > int64(len(rawBytes)),
		Binary:    isBinary,
	})
}

func looksBinary(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	sample := b
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	for _, ch := range sample {
		if ch == 0 {
			return true
		}
	}
	return !utf8.Valid(sample)
}
