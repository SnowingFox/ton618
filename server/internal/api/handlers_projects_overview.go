package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	maxProjectReadmeBytes = 128 * 1024
	maxProjectFileBytes   = 256 * 1024
)

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, proj))
}

func (s *Server) resolveProjectTarget(ctx context.Context, projectID string) (protocol.Project, target.ExecutionTarget, error) {
	proj, err := s.db.GetProject(ctx, projectID)
	if err != nil {
		return protocol.Project{}, nil, err
	}
	if isCloudProject(proj) {
		return proj, nil, errCloudProject
	}
	tgtCfg, err := s.db.GetTarget(ctx, proj.TargetID)
	if err != nil {
		return proj, nil, fmt.Errorf("target not found: %w", err)
	}
	// TON-126: a project bound to a teammate's personal device (or another tenant's node) never
	// reads files from it for anyone but that device's owner; the GitHub App fallback still works.
	if !s.canAccessTarget(ctx, auth.FromContext(ctx), tgtCfg) {
		return proj, nil, errTeammateDevice
	}
	rt, ok := s.resolveTargetNode(tgtCfg)
	if !ok {
		return proj, nil, errDeviceOffline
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
	if _, ok := s.loadAccessibleProject(w, r, id); !ok {
		return
	}

	proj, execTarget, err := s.resolveProjectTarget(r.Context(), id)
	if errors.Is(err, errCloudProject) || errors.Is(err, errDeviceOffline) || errors.Is(err, errTeammateDevice) {
		// No device to read from: the repository's default branch through the GitHub App.
		if ov, ok := s.gitHubProjectOverview(r.Context(), s.requestGitPerson(r), proj, commitLimit, summaryOnly); ok {
			writeJSON(w, http.StatusOK, ov)
			return
		}
		if errors.Is(err, errCloudProject) {
			writeJSON(w, http.StatusOK, protocol.ProjectOverview{ProjectID: proj.ID, Commits: []protocol.ProjectCommit{},
				RemoteURL: proj.RepoURL, Error: cloudProjectOverviewError(proj)})
			return
		}
		writeNoProjectDevice(w, err)
		return
	}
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
	if _, ok := s.loadAccessibleProject(w, r, id); !ok {
		return
	}

	proj, execTarget, err := s.resolveProjectTarget(r.Context(), id)
	if errors.Is(err, errCloudProject) || errors.Is(err, errDeviceOffline) || errors.Is(err, errTeammateDevice) {
		if s.serveAppProjectFile(w, r, proj, relPath) {
			return
		}
		if errors.Is(err, errCloudProject) {
			writeCloudProjectFilesUnavailable(w, proj, "read")
			return
		}
		writeNoProjectDevice(w, err)
		return
	}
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
	rt, tgtCfg, ok := s.targetRuntimeFor(r, tgtCfg)
	if !ok {
		if tgtCfg.Kind == protocol.TargetKindCloud {
			writeSandboxNotRunning(w)
			return
		}
		if tgtCfg.MachineID != "" && s.machineAsleep(r.Context(), tgtCfg.ID) {
			writeMachineAsleep(w)
			return
		}
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", errDeviceOffline.Error())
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
	// rel is already clean and relative (sanitizeProjectRelPath); the resolved file must also stay
	// inside the resolved directory, so a symlink in the tree (link -> /etc/passwd, ../..) never
	// reads outside it (TON-127).
	script := fmt.Sprintf(`
set -e
dir=%s
rel=%s
full="$dir/$rel"
if [ ! -f "$full" ]; then
  echo "__TON_NOT_FOUND__"
  exit 0
fi
root=$(cd -- "$dir" 2>/dev/null && pwd -P) || { echo "__TON_NOT_FOUND__"; exit 0; }
parent=$(cd -- "$(dirname -- "$full")" 2>/dev/null && pwd -P) || { echo "__TON_NOT_FOUND__"; exit 0; }
case "$parent/" in "$root"/*) ;; *) echo "__TON_NOT_FOUND__"; exit 0 ;; esac
if [ -L "$full" ]; then
  target=$(readlink -- "$full")
  case "$target" in /*) ;; *) target="$parent/$target" ;; esac
  tdir=$(cd -- "$(dirname -- "$target")" 2>/dev/null && pwd -P) || { echo "__TON_NOT_FOUND__"; exit 0; }
  case "$tdir/" in "$root"/*) ;; *) echo "__TON_NOT_FOUND__"; exit 0 ;; esac
  [ -L "$tdir/$(basename -- "$target")" ] && { echo "__TON_NOT_FOUND__"; exit 0; }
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

var (
	// errCloudProject: the project has no device; its repository is read from GitHub.
	errCloudProject = errors.New("cloud project")
	// errDeviceOffline is the actionable copy for a device target whose node is not connected.
	errDeviceOffline = errors.New("Your device is offline. Use a cloud machine instead, or reconnect the device.")
	// errTeammateDevice: the project runs on a personal device that isn't the caller's.
	errTeammateDevice = errors.New("This project runs on a teammate's personal device. Its files are only readable by them.")
)

// writeNoProjectDevice reports why a project's device couldn't be read (after
// reading it from GitHub failed): someone else's personal device (403) or an offline device (503).
func writeNoProjectDevice(w http.ResponseWriter, err error) {
	if errors.Is(err, errTeammateDevice) {
		writeError(w, http.StatusForbidden, "teammate_device", errTeammateDevice.Error())
		return
	}
	writeError(w, http.StatusServiceUnavailable, "node_unavailable", errDeviceOffline.Error())
}

// gitHubProjectOverview builds the overview of a project's GitHub repository (default branch)
// as personID: README, latest commits. ok=false when they have no access.
func (s *Server) gitHubProjectOverview(ctx context.Context, personID string, proj protocol.Project, commitLimit int, summaryOnly bool) (protocol.ProjectOverview, bool) {
	slug := projectRepoSlug(proj)
	ws := proj.WorkspaceID
	if slug == "" {
		return protocol.ProjectOverview{}, false
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	token, err := s.repoReadToken(cctx, ws, personID, slug)
	if err != nil {
		return protocol.ProjectOverview{}, false
	}
	out := protocol.ProjectOverview{ProjectID: proj.ID, IsGitRepo: true, Branch: proj.DefaultBranch,
		RemoteURL: "https://github.com/" + slug, Commits: []protocol.ProjectCommit{}}
	if out.Branch == "" {
		if info, err := s.github.RepoInfo(cctx, token, slug); err == nil {
			out.Branch = info.DefaultBranch
		}
	}
	readmeMax := maxProjectReadmeBytes
	if summaryOnly {
		readmeMax = 4096
	}
	if path, raw, ok, err := s.github.RepoReadme(cctx, token, slug, out.Branch, readmeMax); err == nil && ok {
		out.ReadmePath = path
		text := string(raw)
		out.ReadmeExcerpt = extractReadmeExcerpt(text)
		if !summaryOnly {
			out.ReadmeContent = text
		}
	}
	if !summaryOnly {
		if commits, err := s.github.RepoCommits(cctx, token, slug, out.Branch, commitLimit); err == nil {
			for _, c := range commits {
				short := c.SHA
				if len(short) > 7 {
					short = short[:7]
				}
				out.Commits = append(out.Commits, protocol.ProjectCommit{Hash: c.SHA, ShortHash: short, Subject: c.Subject,
					AuthorName: c.AuthorName, AuthorEmail: c.AuthorEmail, AuthoredAt: c.AuthoredAt})
			}
		}
	}
	return out, true
}

// serveAppProjectFile answers a project file read from GitHub (default branch) as the caller.
// false when they have no access (nothing written).
func (s *Server) serveAppProjectFile(w http.ResponseWriter, r *http.Request, proj protocol.Project, relPath string) bool {
	slug := projectRepoSlug(proj)
	if slug == "" {
		return false
	}
	token, err := s.repoReadToken(r.Context(), proj.WorkspaceID, s.requestGitPerson(r), slug)
	if err != nil {
		return false
	}
	raw, size, truncated, ok, err := s.github.RepoFile(r.Context(), token, slug, relPath, proj.DefaultBranch, maxProjectFileBytes)
	switch {
	case err != nil:
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
	case !ok:
		writeError(w, http.StatusNotFound, "not_found", "file not found")
	default:
		isBinary := looksBinary(raw)
		content := ""
		if !isBinary {
			content = string(raw)
		}
		writeJSON(w, http.StatusOK, protocol.ProjectFileContent{Path: relPath, Content: content, Size: size, Truncated: truncated, Binary: isBinary})
	}
	return true
}

// GET /api/projects/{id}/files?q=&limit=: the project's files. A cloud project (or a device
// project whose device is offline) lists its GitHub repository's default branch as the
// caller; otherwise the files on its target.
func (s *Server) handleListProjectFiles(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = min(n, 2000)
		}
	}
	if _, ok := s.loadAccessibleProject(w, r, id); !ok {
		return
	}
	proj, execTarget, err := s.resolveProjectTarget(r.Context(), id)
	if errors.Is(err, errCloudProject) || errors.Is(err, errDeviceOffline) || errors.Is(err, errTeammateDevice) {
		slug := projectRepoSlug(proj)
		if token, aerr := s.repoReadToken(r.Context(), proj.WorkspaceID, s.requestGitPerson(r), slug); aerr == nil {
			entries, terr := s.github.RepoTree(r.Context(), token, slug, proj.DefaultBranch, query, limit)
			if terr != nil {
				writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(terr))
				return
			}
			out := make([]protocol.TargetFileEntry, 0, len(entries))
			for _, e := range entries {
				size := e.Size
				out = append(out, protocol.TargetFileEntry{Path: e.Path, Name: path.Base(e.Path), Size: &size})
			}
			writeJSON(w, http.StatusOK, out)
			return
		}
		if errors.Is(err, errCloudProject) {
			writeCloudProjectFilesUnavailable(w, proj, "browse")
			return
		}
		writeNoProjectDevice(w, err)
		return
	}
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	paths, err := execTarget.ListFiles(r.Context(), proj.Cwd, query, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, "list_files_failed", err.Error())
		return
	}
	out := make([]protocol.TargetFileEntry, 0, len(paths))
	for _, p := range paths {
		out = append(out, protocol.TargetFileEntry{Path: p, Name: path.Base(strings.ReplaceAll(p, "\\", "/"))})
	}
	writeJSON(w, http.StatusOK, out)
}
