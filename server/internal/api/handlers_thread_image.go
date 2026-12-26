package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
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
//
// Caching (TON-93): the file behind a path can change (an agent rewrites screenshot.png), and only
// its current bytes exist, so the URL cannot be versioned. The browser keeps its copy but asks
// every time (private, no-cache); the ETag is the file's sha256 and Last-Modified its mtime. The
// device hashes the file and compares it with If-None-Match itself, so a revalidation moves no
// image bytes from the device to the server or the browser.
func (s *Server) handleGetThreadImage(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	imgPath, ok := sanitizeThreadImagePath(r.URL.Query().Get("path"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_path", "path must point to a png, jpg, gif, webp, avif, bmp, ico or svg image")
		return
	}

	thread, ok := s.loadRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	tgtCfg, err := s.db.GetTarget(r.Context(), thread.TargetID)
	if err != nil {
		handleDBError(w, err, "target not found")
		return
	}

	isCloud := tgtCfg.Kind == protocol.TargetKindCloud || isCloudTargetID(thread.TargetID)
	cwd := strings.TrimSpace(thread.WorktreePath)
	if cwd == "" {
		cwd = strings.TrimSpace(thread.Cwd)
	}
	if isCloud {
		// Never resolve a cloud thread's relative image path against a local device's project cwd.
		if cwd == "" {
			cwd = protocol.MachineWorkspaceRoot
		}
	} else {
		folder, _ := s.folderRules().ThreadFolder(r.Context(), thread, tgtCfg, nil)
		cwd = folder.Cwd
	}

	// Enforce captain read access BEFORE reading live from the sandbox (not just in offline
	// fallback) whenever imgPath targets `.drive` on a thread belonging to a captain.
	mayReadDrive := func(p string) bool {
		captainID := s.driveCaptainIDForImageThread(r.Context(), thread)
		return !isSandboxDriveImagePath(cwd, p) || captainID == "" || s.canReadCaptainDriveForImage(r, thread.WorkspaceID, captainID)
	}
	if !mayReadDrive(imgPath) {
		writeError(w, http.StatusNotFound, "not_found", "image not found")
		return
	}

	var execTarget target.ExecutionTarget
	if isCloud {
		var cErr error
		tgtCfg, execTarget, cErr = s.cloudExecTarget(r.Context(), tgtCfg, thread.ID)
		if cErr != nil && strings.TrimSpace(thread.ParentThreadID) != "" {
			tgtCfg, execTarget, cErr = s.cloudExecTarget(r.Context(), tgtCfg, thread.ParentThreadID)
		}
		if cErr != nil {
			if s.tryServeDriveFallbackImage(w, r, thread, imgPath) {
				return
			}
			if errors.Is(cErr, errSandboxNotRunning) {
				writeSandboxNotRunning(w)
				return
			}
			writeError(w, http.StatusBadRequest, "target_error", cErr.Error())
			return
		}
	} else {
		rt, ok := s.resolveTargetNode(tgtCfg)
		if !ok {
			if s.tryServeDriveFallbackImage(w, r, thread, imgPath) {
				return
			}
			writeError(w, http.StatusServiceUnavailable, "node_offline", "Your device is offline")
			return
		}
		execTarget, err = rt.Target(tgtCfg)
		if err != nil {
			writeError(w, http.StatusBadRequest, "target_error", err.Error())
			return
		}
	}

	if cwd == "" && !strings.HasPrefix(imgPath, "/") && !strings.HasPrefix(imgPath, "~/") {
		writeError(w, http.StatusBadRequest, "validation_error", "relative image path needs a thread working directory")
		return
	}

	// The answer can name a picture anywhere, but what it leads to has to be a picture, in no private place (TON-504).
	file, err := target.FindAnyFile(r.Context(), execTarget.ExecOnce, threadImagePathExpr(cwd, imgPath))
	if _, isImage := threadImageContentType(file.Path); err == nil && (!isImage || !mayReadDrive(file.Path)) {
		err = target.ErrNoSuchPlace
	}
	if err == nil {
		err = s.mayShowPicture(r, thread, tgtCfg, execTarget, file, imgPath)
	}
	if err != nil {
		if !errors.Is(err, target.ErrNoSuchPlace) || !s.tryServeDriveFallbackImage(w, r, thread, imgPath) {
			writePlaceError(w, err, "not_found", "image not found")
		}
		return
	}
	img, status, code, msg := readTargetImage(r.Context(), execTarget, target.ShellQuote(file.Path), imageConditionsFrom(r))
	if status != http.StatusOK {
		if status == http.StatusNotFound && s.tryServeDriveFallbackImage(w, r, thread, imgPath) {
			return
		}
		writeError(w, status, code, msg)
		return
	}

	ct, _ := threadImageContentType(imgPath)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// SVGs can carry script; never let one run when opened directly.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	etag := strongETag(img.digest)
	setCacheHeaders(w, cacheRevalidatePrivate, etag, img.modtime)
	// The device answered "not modified", or (a device without a hash tool) the bytes it sent
	// hash to what the browser already has.
	if img.notModified || requestNotModified(r, etag, img.modtime) {
		writeNotModified(w)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(img.data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(img.data)
	}
}

// isSandboxDriveImagePath reports whether imgPath (either directly or resolved against cwd)
// points inside a `.drive` mirror folder.
func isSandboxDriveImagePath(cwd, imgPath string) bool {
	if _, ok := drive.ExtractSandboxDriveRelPath(imgPath); ok {
		return true
	}
	clean := strings.ReplaceAll(strings.TrimSpace(imgPath), "\\", "/")
	if !strings.HasPrefix(clean, "/") && !strings.HasPrefix(clean, "~/") && strings.TrimSpace(cwd) != "" {
		clean = path.Clean(path.Join(strings.ReplaceAll(strings.TrimSpace(cwd), "\\", "/"), clean))
	} else {
		clean = path.Clean(clean)
	}
	if _, ok := drive.ExtractSandboxDriveRelPath(clean); ok {
		return true
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == drive.SandboxDriveDirName || strings.HasPrefix(seg, drive.SandboxDriveDirName+"-") {
			return true
		}
	}
	return false
}

func (s *Server) driveCaptainIDForImageThread(ctx context.Context, thread protocol.Thread) string {
	resolve := func(t protocol.Thread) string {
		switch {
		case t.IsCaptain:
			return t.ID
		case strings.TrimSpace(t.IntegrationBotID) != "":
			return strings.TrimSpace(t.IntegrationBotID)
		case strings.TrimSpace(t.CaptainID) != "":
			return strings.TrimSpace(t.CaptainID)
		default:
			return ""
		}
	}
	if id := resolve(thread); id != "" {
		return id
	}
	if pid := strings.TrimSpace(thread.ParentThreadID); pid != "" && s.db != nil {
		if parent, err := s.db.GetThread(ctx, pid); err == nil && parent.WorkspaceID == thread.WorkspaceID {
			return resolve(parent)
		}
	}
	return ""
}

func (s *Server) canReadCaptainDriveForImage(r *http.Request, workspaceID, captainID string) bool {
	if s.db == nil || strings.TrimSpace(captainID) == "" {
		return false
	}
	bot, err := s.db.GetThread(r.Context(), captainID)
	if err != nil || !bot.IsCaptain || bot.WorkspaceID != workspaceID {
		return false
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		if s.turnThreadOwnsCaptainDrive(r, bot) {
			return true
		}
		own, ok := s.effectiveDriveCallerThread(r.Context(), p.ThreadID)
		return ok && drive.CanShareCaptainDrive(own, bot) && s.canAccessThread(p, bot)
	}
	return s.canAccessThread(p, bot)
}

// tryServeDriveFallbackImage serves an image from Captain Drive when imgPath points inside
// `/workspace/.drive/...` or `.drive/...` and the thread belongs to a captain (TON-222), so
// transcript images referencing the sandbox Drive folder survive idle sandbox reclaim.
func (s *Server) tryServeDriveFallbackImage(w http.ResponseWriter, r *http.Request, thread protocol.Thread, imgPath string) bool {
	if s.drive == nil || !s.drive.Ready() {
		return false
	}
	relPath, ok := drive.ExtractSandboxDriveRelPath(imgPath)
	if !ok {
		return false
	}
	captainID := s.driveCaptainIDForImageThread(r.Context(), thread)
	if captainID == "" || !s.canReadCaptainDriveForImage(r, thread.WorkspaceID, captainID) {
		return false
	}
	meta, err := s.drive.LookupFileMeta(r.Context(), captainID, relPath, 0)
	if err != nil {
		return false
	}
	s.streamDriveFileMeta(w, r, meta)
	return true
}

// imageConditions is what the browser already holds, evaluated on the device by readTargetImage.
type imageConditions struct {
	// digests are the sha256 hex digests named in If-None-Match.
	digests []string
	// any is If-None-Match: * (any current representation).
	any bool
	// since is If-Modified-Since, used only without If-None-Match (RFC 9110 13.1.3).
	since time.Time
}

// imageConditionsFrom reads If-None-Match and If-Modified-Since. Only well-formed sha256 tags
// pass, so the values are safe to hand to the device shell.
func imageConditionsFrom(r *http.Request) imageConditions {
	var c imageConditions
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" {
		for _, raw := range strings.Split(inm, ",") {
			tok := strings.TrimSpace(raw)
			if tok == "*" {
				c.any = true
				continue
			}
			tok = strings.Trim(strings.TrimPrefix(tok, "W/"), `"`)
			if isSHA256Hex(tok) {
				c.digests = append(c.digests, tok)
			}
		}
		return c
	}
	if t, err := http.ParseTime(r.Header.Get("If-Modified-Since")); err == nil {
		c.since = t
	}
	return c
}

// targetImage is an image read from a device, or the device's answer that the browser's copy is
// current (notModified, with no data).
type targetImage struct {
	data        []byte
	digest      string
	modtime     time.Time
	notModified bool
}

// readTargetImage reads an image file through the target shell. The device reports the file's
// sha256 and mtime first and checks them against cond, so when the browser's copy is current it
// answers "not modified" without sending the bytes; otherwise it sends them base64-encoded.
func readTargetImage(ctx context.Context, execTarget target.ExecutionTarget, realExpr string, cond imageConditions) (targetImage, int, string, string) {
	anyMatch := "0"
	if cond.any {
		anyMatch = "1"
	}
	since := ""
	if !cond.since.IsZero() && cond.since.Unix() > 0 {
		since = strconv.FormatInt(cond.since.Unix(), 10)
	}
	script := target.OpenFileShellFn + fmt.Sprintf(`
(open_file %s) || { echo "__TON_NOT_FOUND__"; exit 0; }
open_file %s && open_again || { echo "__TON_NOT_FOUND__"; exit 0; }
size=$(wc -c < "$name" | tr -d ' ')
if [ "$size" -gt %d ]; then
  printf '__TON_TOO_LARGE__=%%s\n' "$size"
  exit 0
fi
mtime=$(stat -c %%Y "$name" 2>/dev/null || stat -f %%m "$name" 2>/dev/null)
hash_tool() { command -v "$1" >/dev/null 2>&1; }
sum=$({ if hash_tool sha256sum; then sha256sum; elif hash_tool shasum; then shasum -a 256; else openssl dgst -sha256 -r; fi; } <&3 2>/dev/null | awk 'NR==1{print $1}')
printf '__TON_META__ %%s %%s\n' "$sum" "$mtime"
want=%s
any=%s
since=%s
if [ -n "$sum" ]; then
  if [ "$any" = 1 ]; then echo "__TON_NOT_MODIFIED__"; exit 0; fi
  case " $want " in *" $sum "*) echo "__TON_NOT_MODIFIED__"; exit 0;; esac
  if [ -z "$want" ] && [ -n "$since" ] && [ "$mtime" -le "$since" ] 2>/dev/null; then
    echo "__TON_NOT_MODIFIED__"
    exit 0
  fi
fi
echo "__TON_B64_BEGIN__"
base64 <&4 | tr -d '\n'
echo ""
echo "__TON_B64_END__"
`, realExpr, realExpr, maxThreadImageBytes, target.ShellQuote(strings.Join(cond.digests, " ")), anyMatch, target.ShellQuote(since))

	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(runCtx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 20 * time.Second,
	})
	if err != nil {
		return targetImage{}, http.StatusInternalServerError, "read_image_failed", err.Error()
	}
	if res == nil || strings.Contains(res.Stdout, "__TON_NOT_FOUND__") {
		return targetImage{}, http.StatusNotFound, "not_found", "image not found"
	}
	if strings.Contains(res.Stdout, "__TON_TOO_LARGE__") {
		return targetImage{}, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("image is larger than %d MB", maxThreadImageBytes/(1024*1024))
	}

	var img targetImage
	if _, meta, ok := strings.Cut(res.Stdout, "__TON_META__"); ok {
		line, _, _ := strings.Cut(meta, "\n")
		fields := strings.Fields(line)
		if len(fields) > 0 && isSHA256Hex(strings.ToLower(fields[0])) {
			img.digest = strings.ToLower(fields[0])
		}
		if len(fields) > 1 {
			if secs, err := strconv.ParseInt(fields[len(fields)-1], 10, 64); err == nil && secs > 0 {
				img.modtime = time.Unix(secs, 0).UTC()
			}
		}
	}
	if strings.Contains(res.Stdout, "__TON_NOT_MODIFIED__") {
		if img.digest == "" {
			return targetImage{}, http.StatusInternalServerError, "read_image_failed", "device answered not modified without a digest"
		}
		img.notModified = true
		return img, http.StatusOK, "", ""
	}

	_, rest, ok := strings.Cut(res.Stdout, "__TON_B64_BEGIN__")
	if !ok {
		return targetImage{}, http.StatusInternalServerError, "read_image_failed", strings.TrimSpace(res.Stderr)
	}
	b64, _, _ := strings.Cut(rest, "__TON_B64_END__")
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(b64), ""))
	if err != nil {
		return targetImage{}, http.StatusInternalServerError, "decode_failed", err.Error()
	}
	// The ETag always describes the bytes actually sent (the file may change between the
	// device's hash and its read, and a device may have no hash tool).
	sum := sha256.Sum256(data)
	img.data = data
	img.digest = hex.EncodeToString(sum[:])
	return img, http.StatusOK, "", ""
}
