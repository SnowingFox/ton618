package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// maxThreadImageBytes caps images an agent can show inline in chat.
const maxThreadImageBytes = 20 * 1024 * 1024

// threadImageTypes maps the image extensions the chat renders to their MIME types.
var threadImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
}

// threadImageContentType returns the MIME type for an image path, or false when the
// extension is not a renderable image.
func threadImageContentType(p string) (string, bool) {
	ct, ok := threadImageTypes[strings.ToLower(path.Ext(p))]
	return ct, ok
}

// sanitizeThreadImagePath accepts an absolute, home-relative (~/) or cwd-relative image path.
// Unlike project file paths it may leave the cwd: agents write images to /tmp and the like.
func sanitizeThreadImagePath(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if strings.HasPrefix(p, "file://") {
		p = strings.TrimPrefix(p, "file://")
	}
	if p == "" || strings.ContainsRune(p, '\x00') || strings.ContainsAny(p, "\r\n") {
		return "", false
	}
	if _, ok := threadImageContentType(p); !ok {
		return "", false
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		return "~/" + strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(p, "~")), "/"), true
	}
	return path.Clean(p), true
}

// threadImagePathExpr builds the shell expression for the image file on the target.
func threadImagePathExpr(cwd, p string) string {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~/") {
		return shellExpandHomeExpr(p)
	}
	return shellExpandHomeExpr(cwd) + "/" + target.ShellQuote(p)
}

// handleGetThreadImage streams an image file from the thread's execution target so the chat can
// render `![alt](/path/to/image.png)` written by an agent, including on remote Devbox/Docker targets.
func (s *Server) handleGetThreadImage(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	imgPath, ok := sanitizeThreadImagePath(r.URL.Query().Get("path"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_path", "path must point to a png, jpg, gif, webp, avif, bmp, ico or svg image")
		return
	}

	thread, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	tgtCfg, err := s.db.GetTarget(r.Context(), thread.TargetID)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}
	rt, ok := s.resolveNodeRuntime(tgtCfg.NodeID)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "node_offline", "Your device is offline")
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
		return
	}

	cwd := strings.TrimSpace(thread.WorktreePath)
	if cwd == "" {
		cwd = strings.TrimSpace(thread.Cwd)
	}
	if cwd == "" && thread.ProjectID != "" {
		if proj, pErr := s.db.GetProject(r.Context(), thread.ProjectID); pErr == nil {
			cwd = strings.TrimSpace(proj.Cwd)
		}
	}
	if cwd == "" {
		cwd = strings.TrimSpace(tgtCfg.DefaultCwd)
	}
	if cwd == "" && !strings.HasPrefix(imgPath, "/") && !strings.HasPrefix(imgPath, "~/") {
		writeError(w, http.StatusBadRequest, "validation_error", "relative image path needs a thread working directory")
		return
	}

	data, status, code, msg := readTargetImage(r.Context(), execTarget, threadImagePathExpr(cwd, imgPath))
	if status != http.StatusOK {
		writeError(w, status, code, msg)
		return
	}

	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`

	ct, _ := threadImageContentType(imgPath)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=30, stale-while-revalidate=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// SVGs can carry script; never let one run when opened directly.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if matchesIfNoneMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// matchesIfNoneMatch implements RFC 9110 weak ETag comparison for comma-separated lists and "*".
func matchesIfNoneMatch(header, etag string) bool {
	if strings.TrimSpace(header) == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, raw := range strings.Split(header, ",") {
		tok := strings.TrimSpace(raw)
		if tok == "*" {
			return true
		}
		if strings.TrimPrefix(tok, "W/") == target {
			return true
		}
	}
	return false
}

// readTargetImage reads a whole image file through the target shell, base64-encoded.
func readTargetImage(ctx context.Context, execTarget target.ExecutionTarget, fullExpr string) ([]byte, int, string, string) {
	script := fmt.Sprintf(`
full=%s
if [ ! -f "$full" ]; then
  echo "__TON_NOT_FOUND__"
  exit 0
fi
size=$(wc -c < "$full" | tr -d ' ')
if [ "$size" -gt %d ]; then
  printf '__TON_TOO_LARGE__=%%s\n' "$size"
  exit 0
fi
echo "__TON_B64_BEGIN__"
base64 < "$full" | tr -d '\n'
echo ""
echo "__TON_B64_END__"
`, fullExpr, maxThreadImageBytes)

	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(runCtx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 20 * time.Second,
	})
	if err != nil {
		return nil, http.StatusInternalServerError, "read_image_failed", err.Error()
	}
	if res == nil || strings.Contains(res.Stdout, "__TON_NOT_FOUND__") {
		return nil, http.StatusNotFound, "not_found", "image not found"
	}
	if strings.Contains(res.Stdout, "__TON_TOO_LARGE__") {
		return nil, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("image is larger than %d MB", maxThreadImageBytes/(1024*1024))
	}

	_, rest, ok := strings.Cut(res.Stdout, "__TON_B64_BEGIN__")
	if !ok {
		return nil, http.StatusInternalServerError, "read_image_failed", strings.TrimSpace(res.Stderr)
	}
	b64, _, _ := strings.Cut(rest, "__TON_B64_END__")
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(b64), ""))
	if err != nil {
		return nil, http.StatusInternalServerError, "decode_failed", err.Error()
	}
	return data, http.StatusOK, "", ""
}
