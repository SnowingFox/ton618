package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type createPreviewJSONRequest struct {
	Kind       string `json:"kind"`
	Port       int    `json:"port"`
	FilePath   string `json:"filePath"`
	HTML       string `json:"html"`
	Title      string `json:"title"`
	Visibility string `json:"visibility"`
}

// POST /api/previews — AGENT-ONLY creation/exposure of a sandbox preview.
//
// Strictly accepts ONLY non-side-thread agent turn tokens (`auth.PrincipalTurn`). Rejects normal
// user sessions, local owner, API keys, node tokens (`403 agent_only`), and read-only side threads
// (`403 side_thread_read_only`, H-2). Always pins `thread_id` and `workspace_id` to the turn token
// and enforces per-thread/workspace preview count, byte, and rate quotas (M-6).
func (s *Server) handleCreatePreview(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn || strings.TrimSpace(p.ThreadID) == "" {
		s.auditDenied(r, p, "non-agent caller attempted POST /api/previews")
		writeError(w, http.StatusForbidden, "agent_only", "only active agent turns can expose previews via `ton preview expose`")
		return
	}
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database is unavailable")
		return
	}

	th, err := s.db.GetThread(r.Context(), p.ThreadID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	if p.WorkspaceID != "" && th.WorkspaceID != p.WorkspaceID {
		writeError(w, http.StatusForbidden, "forbidden", "turn token workspace mismatch")
		return
	}
	// H-2: Read-only side threads MUST NOT expose or publish previews for themselves or their parent.
	if strings.TrimSpace(th.ParentThreadID) != "" {
		s.auditDenied(r, p, "side-thread turn token attempted POST /api/previews")
		writeError(w, http.StatusForbidden, "side_thread_read_only", "read-only side threads cannot expose previews")
		return
	}

	// M-2: Enforce distributed creation rate limit before reading/parsing request bodies.
	limiter := s.previewLimit()
	if ok, retryAfter := s.allowPreviewCreate(r.Context(), th.WorkspaceID, time.Now()); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeError(w, http.StatusTooManyRequests, "preview_rate_limited", "too many previews created recently; try again shortly")
		return
	}

	ownerUserID := firstNonEmptyStr(
		strings.TrimSpace(th.CreatedByUserID),
		strings.TrimSpace(p.UserID),
		db.DefaultUserID,
	)

	var (
		kind      protocol.SandboxPreviewKind
		port      int
		filePath  string
		titleRaw  string
		visRaw    string
		htmlBytes []byte
	)

	if isMultipartContentType(r.Header.Get("Content-Type")) {
		r.Body = http.MaxBytesReader(w, r.Body, PreviewMaxHTMLBytes+(1<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_multipart", "invalid multipart upload")
			return
		}
		var (
			partErr error
			rawKind string
		)
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				partErr = err
				break
			}
			switch part.FormName() {
			case "kind":
				b, _ := io.ReadAll(io.LimitReader(part, 64))
				rawKind = strings.TrimSpace(string(b))
			case "title":
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				titleRaw = string(b)
			case "visibility":
				b, _ := io.ReadAll(io.LimitReader(part, 64))
				visRaw = string(b)
			case "filePath":
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				filePath = string(b)
			case "file":
				if filePath == "" {
					filePath = strings.TrimSpace(part.FileName())
				}
				data, rerr := io.ReadAll(io.LimitReader(part, PreviewMaxHTMLBytes+1))
				if rerr != nil {
					partErr = rerr
					_ = part.Close()
					break
				}
				if int64(len(data)) > PreviewMaxHTMLBytes {
					_ = part.Close()
					writeError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "HTML preview exceeds 20 MiB limit")
					return
				}
				htmlBytes = data
			}
			_ = part.Close()
			if partErr != nil {
				break
			}
		}
		if partErr != nil {
			var maxErr *http.MaxBytesError
			if errors.As(partErr, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "HTML preview exceeds 20 MiB limit")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_multipart", "failed to read HTML upload")
			return
		}
		if rawKind != "" && rawKind != string(protocol.SandboxPreviewKindHTML) {
			writeError(w, http.StatusBadRequest, "invalid_kind", "multipart upload is only supported for HTML previews")
			return
		}
		kind = protocol.SandboxPreviewKindHTML
		if len(htmlBytes) == 0 {
			writeError(w, http.StatusBadRequest, "empty_html", "HTML file content is required")
			return
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, PreviewMaxHTMLBytes+(1<<20))
		var in createPreviewJSONRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "request payload exceeds 20 MiB limit")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON request body")
			return
		}
		switch strings.ToLower(strings.TrimSpace(in.Kind)) {
		case string(protocol.SandboxPreviewKindPort):
			kind = protocol.SandboxPreviewKindPort
			port = in.Port
		case string(protocol.SandboxPreviewKindHTML):
			kind = protocol.SandboxPreviewKindHTML
			filePath = in.FilePath
			if len(in.HTML) == 0 {
				writeError(w, http.StatusBadRequest, "empty_html", "HTML content is required")
				return
			}
			if int64(len(in.HTML)) > PreviewMaxHTMLBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "HTML preview exceeds 20 MiB limit")
				return
			}
			htmlBytes = []byte(in.HTML)
		default:
			writeError(w, http.StatusBadRequest, "invalid_kind", "kind must be 'port' or 'html'")
			return
		}
		titleRaw = in.Title
		visRaw = in.Visibility
	}

	vis, note, err := agentPreviewVisibility(kind, visRaw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_visibility", err.Error())
		return
	}

	var (
		sandboxID   string
		blobKey     string
		sizeBytes   int64
		fallback    string
		ensureBlob  func(ctx context.Context) error
		cleanupBlob func(ctx context.Context)
	)
	switch kind {
	case protocol.SandboxPreviewKindPort:
		if err := ValidatePreviewPort(port); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_port", err.Error())
			return
		}
		if !isCloudTargetID(th.TargetID) && th.RunOn != "cloud" {
			writeError(w, http.StatusBadRequest, "not_cloud_sandbox", "port previews require a Cloud sandbox; use --file <path> to expose a static HTML preview")
			return
		}
		if row, err := s.db.GetLiveThreadSandbox(r.Context(), th.ID); err == nil {
			if s.cloud != nil && !s.cloud.CanPorts(row.ServiceID) {
				writeError(w, http.StatusNotImplemented, "ports_unsupported", "this cloud can't show what runs on a port; use --file <path> to share a static HTML preview")
				return
			}
			sandboxID = row.ID
		} else if !errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusInternalServerError, "db_error", "failed to inspect thread sandbox")
			return
		}
		fallback = fmt.Sprintf("Port %d", port)
	case protocol.SandboxPreviewKindHTML:
		cleanPath, err := ValidatePreviewFilePath(filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_file_path", err.Error())
			return
		}
		if s.blobs == nil {
			writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "blob storage is not configured")
			return
		}
		sum := sha256.Sum256(htmlBytes)
		shaHex := hex.EncodeToString(sum[:])
		blobKey = blobstore.ContentKey("previews/"+th.WorkspaceID, shaHex)
		sizeBytes = int64(len(htmlBytes))
		filePath = cleanPath
		fallback = path.Base(cleanPath)
		// M-3: Write HTML blob strictly INSIDE CreateSandboxPreviewAtomic's workspace+blob advisory
		// lock transaction so quota enforcement and orphan GC can never race with uploads.
		ensureBlob = func(txCtx context.Context) error {
			exists, err := s.blobs.Exists(txCtx, blobKey)
			if err == nil && exists {
				return nil
			}
			_, err = s.blobs.Put(txCtx, blobKey, bytes.NewReader(htmlBytes),
				blobstore.WithContentType("text/html; charset=utf-8"),
				blobstore.WithContentLength(sizeBytes),
				blobstore.WithSHA256(shaHex),
			)
			return err
		}
		cleanupBlob = func(cleanCtx context.Context) {
			_ = s.blobs.Delete(cleanCtx, blobKey)
		}
	}

	token, err := GeneratePreviewToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_error", "failed to generate preview token")
		return
	}
	title := SanitizePreviewTitle(hiddentoken.Hide(titleRaw), hiddentoken.Hide(fallback))

	// M-2 + M-3: Atomic quota check + blob ensure + DB insert under workspace & blob advisory locks.
	created, err := s.db.CreateSandboxPreviewAtomic(r.Context(), db.SandboxPreviewRow{
		ID:          token,
		WorkspaceID: th.WorkspaceID,
		ThreadID:    th.ID,
		SandboxID:   sandboxID,
		OwnerUserID: ownerUserID,
		Kind:        kind,
		Port:        port,
		FilePath:    filePath,
		BlobKey:     blobKey,
		SizeBytes:   sizeBytes,
		Title:       title,
		Visibility:  vis,
	}, db.SandboxPreviewQuota{
		MaxActivePerThread:    limiter.quotas.MaxActivePerThread,
		MaxActivePerWorkspace: limiter.quotas.MaxActivePerWorkspace,
		MaxWorkspaceHTMLBytes: limiter.quotas.MaxWorkspaceHTMLBytes,
	}, ensureBlob, cleanupBlob)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrPreviewThreadQuota):
			writeError(w, http.StatusTooManyRequests, "preview_quota_exceeded",
				fmt.Sprintf("thread reached the maximum of %d active previews; revoke an older preview with `ton preview rm <id>`", limiter.quotas.MaxActivePerThread))
		case errors.Is(err, db.ErrPreviewWorkspaceQuota):
			writeError(w, http.StatusTooManyRequests, "preview_quota_exceeded",
				fmt.Sprintf("workspace reached the maximum of %d active previews; revoke older previews first", limiter.quotas.MaxActivePerWorkspace))
		case errors.Is(err, db.ErrPreviewStorageQuota):
			writeError(w, http.StatusRequestEntityTooLarge, "preview_storage_quota_exceeded",
				"workspace HTML preview storage quota exceeded; revoke older previews first")
		default:
			writeError(w, http.StatusInternalServerError, "db_error", "failed to create preview")
		}
		return
	}

	view := s.sandboxPreviewView(r.Context(), p, created)
	view.Note = note
	s.emitPreviewActionCard(r.Context(), th.ID, view)
	s.broadcastPreviewUpdated(r.Context(), th)
	s.purgeExpiredSandboxPreviews(r.Context())
	writeJSON(w, http.StatusCreated, view)
}

// GET /api/previews — lists previews for the turn token's own thread, or ?threadId=<id> for humans.
func (s *Server) handleListPreviews(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	threadID := strings.TrimSpace(r.URL.Query().Get("threadId"))
	if p.Kind == auth.PrincipalTurn {
		threadID = p.ThreadID
	}
	if threadID == "" {
		writeError(w, http.StatusBadRequest, "missing_thread_id", "threadId is required")
		return
	}
	s.listThreadPreviews(w, r, p, threadID)
}

// GET /api/threads/{id}/previews — lists active previews for thread {id}.
func (s *Server) handleListThreadPreviews(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	s.listThreadPreviews(w, r, p, threadID)
}

func (s *Server) listThreadPreviews(w http.ResponseWriter, r *http.Request, p auth.Principal, threadID string) {
	if p.Kind == auth.PrincipalTurn {
		if threadID != p.ThreadID && !s.turnScope(r.Context(), p).controls(threadID) {
			writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only list previews of their own thread")
			return
		}
	} else {
		if _, ok := s.loadAccessibleThread(w, r, threadID); !ok {
			return
		}
	}
	if s.db == nil {
		writeJSON(w, http.StatusOK, map[string]any{"previews": []protocol.SandboxPreview{}})
		return
	}
	includeRevoked := r.URL.Query().Get("includeRevoked") == "1" || r.URL.Query().Get("includeRevoked") == "true"
	rows, err := s.db.ListSandboxPreviewsByThread(r.Context(), threadID, includeRevoked)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", "failed to list previews")
		return
	}
	out := make([]protocol.SandboxPreview, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.sandboxPreviewView(r.Context(), p, row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"previews": out})
}

// GET /api/previews/{id} — authenticated metadata fetch for in-app transcript card & right pane.
func (s *Server) handleGetPreview(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !ValidatePreviewToken(id) || s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	row, err := s.db.GetSandboxPreview(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	if p.Kind == auth.PrincipalTurn {
		if row.ThreadID != p.ThreadID && !s.turnScope(r.Context(), p).controls(row.ThreadID) {
			writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only inspect previews of their own thread")
			return
		}
	} else if !s.canViewRestrictedPreview(r.Context(), p, row) {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	writeJSON(w, http.StatusOK, s.sandboxPreviewView(r.Context(), p, row))
}

// GET /api/previews/{id}/status — lightweight status endpoint polled by `/previews/:id`.
func (s *Server) handlePreviewStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !ValidatePreviewToken(id) || s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	row, err := s.db.GetSandboxPreview(r.Context(), id)
	if err != nil || row.RevokedAt != nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	p, resolveErr := s.resolveOptionalPrincipal(r)
	if resolveErr != nil {
		p = auth.Principal{Kind: auth.PrincipalAnonymous}
	}
	if row.Visibility != protocol.SandboxPreviewVisibilityLink && !s.canViewRestrictedPreview(r.Context(), p, row) {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	state, _ := s.computePreviewState(r.Context(), row)
	isOwner := s.isPreviewOwner(r.Context(), p, row)
	signedIn := p.Kind == auth.PrincipalLocalOwner || p.Kind == auth.PrincipalUser
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, protocol.SandboxPreviewStatus{
		ID:         row.ID,
		Kind:       row.Kind,
		Port:       row.Port,
		FilePath:   row.FilePath,
		Title:      row.Title,
		State:      state,
		IsOwner:    isOwner,
		SignedIn:   signedIn,
		PreviewURL: "/sandbox-preview/" + row.ID + "/",
	})
}

// POST /api/previews/{id}/wake — OWNER-ONLY wake of a sleeping sandbox behind a preview.
func (s *Server) handleWakePreview(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalLocalOwner && !(p.Kind == auth.PrincipalUser && p.APIKeyID == "") {
		s.auditDenied(r, p, "non-human or API-key caller attempted POST /api/previews/{id}/wake")
		writeError(w, http.StatusForbidden, "owner_only", "only the preview owner can wake this machine")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !ValidatePreviewToken(id) || s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	preview, err := s.db.GetSandboxPreview(r.Context(), id)
	if err != nil || preview.RevokedAt != nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	if !s.isPreviewOwner(r.Context(), p, preview) {
		s.auditDenied(r, p, "non-owner attempted POST /api/previews/{id}/wake")
		writeError(w, http.StatusForbidden, "owner_only", "only the preview owner can wake this machine")
		return
	}
	if preview.Kind == protocol.SandboxPreviewKindHTML {
		writeJSON(w, http.StatusOK, s.sandboxPreviewView(r.Context(), p, preview))
		return
	}

	th, err := s.db.GetThread(r.Context(), preview.ThreadID)
	if err != nil || th.WorkspaceID != preview.WorkspaceID {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	owner := th
	if ot, ok := s.cloudSandboxOwnerThread(r.Context(), p, th); ok {
		owner = ot
	}
	if !isCloudTargetID(owner.TargetID) && owner.RunOn != "cloud" {
		writeError(w, http.StatusBadRequest, "not_cloud_thread", "this thread does not run in the cloud")
		return
	}
	if !s.cloudOn(r.Context()) {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return
	}

	if s.refuseSandboxOf(r.Context(), w, owner) {
		return
	}
	actorUserID := firstNonEmptyStr(p.UserID, preview.OwnerUserID, db.DefaultUserID)
	req := s.buildCloudWakeRequest(r.Context(), owner, actorUserID)
	row, err := s.cloud.WakeForThread(r.Context(), req, sandbox.Actor{Kind: protocol.CloudActorUser, ID: actorUserID})
	if s.refuseNoneKept(r.Context(), w, owner, err) {
		return
	}
	if err != nil {
		status := http.StatusBadGateway
		code := "cloud_wake_failed"
		var ge *sandbox.GateError
		if errors.As(err, &ge) {
			code = ge.Code
			switch ge.Code {
			case protocol.CloudErrOutOfCredits:
				status = http.StatusPaymentRequired
			case protocol.CloudErrLimitReached, protocol.CloudErrKeptLimitReached:
				status = http.StatusTooManyRequests
			case protocol.CloudErrUnavailable, protocol.CloudErrFull:
				status = http.StatusServiceUnavailable
			}
		} else if errors.Is(err, db.ErrConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, code, s.wakeProblem(r, err))
		return
	}
	_ = s.db.UpdateSandboxPreviewSandboxID(r.Context(), preview.ThreadID, row.ID)
	preview.SandboxID = row.ID
	s.broadcastPreviewUpdated(r.Context(), th)
	writeJSON(w, http.StatusOK, s.sandboxPreviewView(r.Context(), p, preview))
}

// DELETE /api/previews/{id} — revokes a preview immediately so `/sandbox-preview/{id}` returns 404,
// and GCs orphaned HTML snapshot blobs under the DB blob lock (M-6). Rejects read-only side-thread
// turn tokens with 403 side_thread_read_only (H-2).
func (s *Server) handleRevokePreview(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !ValidatePreviewToken(id) || s.db == nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}
	// H-2: Read-only side-thread turn tokens cannot revoke previews.
	if p.Kind == auth.PrincipalTurn {
		self, err := s.db.GetThread(r.Context(), p.ThreadID)
		if err != nil || strings.TrimSpace(self.ParentThreadID) != "" {
			s.auditDenied(r, p, "side-thread turn token attempted DELETE /api/previews/{id}")
			writeError(w, http.StatusForbidden, "side_thread_read_only", "read-only side threads cannot modify previews")
			return
		}
	}
	preview, err := s.db.GetSandboxPreview(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "preview not found")
		return
	}

	// Revoke authorization policy (M-6):
	//   - Agent turn tokens may revoke ONLY previews belonging to their own exact thread
	//     (`preview.ThreadID == p.ThreadID`); a captain turn token cannot revoke a crew thread's preview.
	//   - Human callers may revoke if they are the preview owner OR an editor with write access on the
	//     thread (`canWriteThread`), allowing collaborative thread editors to take down exposed links
	//     while Wake remains strictly owner-only because Wake consumes Machine minutes.
	allowed := false
	if p.Kind == auth.PrincipalTurn {
		allowed = preview.ThreadID == p.ThreadID
	} else if s.isPreviewOwner(r.Context(), p, preview) {
		allowed = true
	} else if th, err := s.db.GetThread(r.Context(), preview.ThreadID); err == nil && th.WorkspaceID == preview.WorkspaceID {
		allowed = s.canWriteThread(r.Context(), p, th)
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "forbidden", "you don't have permission to revoke this preview")
		return
	}

	if th, err := s.db.GetThread(r.Context(), preview.ThreadID); err == nil && s.readsOnly(r.Context(), th) {
		writePersonThread(w)
		return
	}

	revoked, err := s.db.RevokeSandboxPreview(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", "failed to revoke preview")
		return
	}
	if revoked.BlobKey != "" {
		s.gcOrphanPreviewBlob(r.Context(), revoked.BlobKey)
	}
	if th, err := s.db.GetThread(r.Context(), preview.ThreadID); err == nil {
		s.broadcastPreviewUpdated(r.Context(), th)
	}
	writeJSON(w, http.StatusOK, s.sandboxPreviewView(r.Context(), p, revoked))
}
