package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func (s *Server) resolveOptionalPrincipal(r *http.Request) (auth.Principal, error) {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalAnonymous {
		return untrustedListenerPrincipal(r, p), nil
	}
	if s.auth == nil {
		return auth.Principal{Kind: auth.PrincipalAnonymous}, nil
	}
	resolved, err := s.auth.Resolve(r)
	if err != nil {
		return auth.Principal{Kind: auth.PrincipalAnonymous}, err
	}
	return untrustedListenerPrincipal(r, resolved), nil
}

// isPreviewOwner reports whether caller p is strictly the owner of preview (the only person
// permitted to click "Wake machine"). Workspace admins, thread editors, other workspace members,
// anonymous callers, API keys, and turn tokens all return false.
func (s *Server) isPreviewOwner(ctx context.Context, p auth.Principal, preview db.SandboxPreviewRow) bool {
	if preview.RevokedAt != nil {
		return false
	}
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		if preview.OwnerUserID != "" && p.UserID != "" && preview.OwnerUserID != p.UserID && preview.OwnerUserID != db.DefaultUserID {
			return false
		}
		if p.WorkspaceID != "" && preview.WorkspaceID != "" && p.WorkspaceID != preview.WorkspaceID {
			return false
		}
		return true
	case auth.PrincipalUser:
		if p.APIKeyID != "" || p.UserID == "" || preview.OwnerUserID == "" || p.UserID != preview.OwnerUserID {
			return false
		}
		if s.db != nil && preview.WorkspaceID != "" {
			if _, err := s.db.GetWorkspaceMemberRole(ctx, preview.WorkspaceID, p.UserID); err != nil {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// canViewRestrictedPreview verifies whether caller p can read preview metadata or view a
// workspace/private preview.
func (s *Server) canViewRestrictedPreview(ctx context.Context, p auth.Principal, preview db.SandboxPreviewRow) bool {
	if s.isPreviewOwner(ctx, p, preview) {
		return true
	}
	if p.Kind != auth.PrincipalLocalOwner && p.Kind != auth.PrincipalUser {
		return false
	}
	if s.db == nil {
		return p.Kind == auth.PrincipalLocalOwner
	}
	if p.Kind == auth.PrincipalUser {
		if p.APIKeyID != "" && p.WorkspaceID != "" && p.WorkspaceID != preview.WorkspaceID {
			return false
		}
		if _, err := s.db.GetWorkspaceMemberRole(ctx, preview.WorkspaceID, p.UserID); err != nil {
			return false
		}
		p.WorkspaceID = preview.WorkspaceID
	}
	th, err := s.db.GetThread(ctx, preview.ThreadID)
	if err != nil || th.WorkspaceID != preview.WorkspaceID {
		return false
	}
	if preview.Visibility == protocol.SandboxPreviewVisibilityPrivate {
		return p.Kind == auth.PrincipalLocalOwner || (p.UserID != "" && p.UserID == preview.OwnerUserID)
	}
	return s.canAccessThread(p, th)
}

func (s *Server) resolvePreviewSandbox(ctx context.Context, preview db.SandboxPreviewRow) *db.CloudSandboxRow {
	if s.db == nil || preview.Kind != protocol.SandboxPreviewKindPort {
		return nil
	}
	ownerThreadID := preview.ThreadID
	if th, err := s.db.GetThread(ctx, preview.ThreadID); err == nil && strings.TrimSpace(th.ParentThreadID) != "" {
		ownerThreadID = strings.TrimSpace(th.ParentThreadID)
	}
	if live, err := s.db.GetLiveThreadSandbox(ctx, ownerThreadID); err == nil {
		return &live
	}
	if preview.SandboxID != "" {
		if row, err := s.db.GetCloudSandbox(ctx, preview.SandboxID); err == nil {
			return &row
		}
	}
	return nil
}

func (s *Server) computePreviewState(ctx context.Context, preview db.SandboxPreviewRow) (protocol.SandboxPreviewState, protocol.CloudSandboxState) {
	if preview.RevokedAt != nil {
		return protocol.SandboxPreviewStateRevoked, ""
	}
	if preview.Kind == protocol.SandboxPreviewKindHTML {
		return protocol.SandboxPreviewStateAwake, ""
	}
	row := s.resolvePreviewSandbox(ctx, preview)
	if row == nil {
		return protocol.SandboxPreviewStateAsleep, ""
	}
	switch row.ShownState() {
	case protocol.CloudSandboxRunning:
		return protocol.SandboxPreviewStateAwake, row.State
	case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating, protocol.CloudSandboxResuming:
		return protocol.SandboxPreviewStateWaking, row.State
	default:
		return protocol.SandboxPreviewStateAsleep, row.State
	}
}

func (s *Server) previewPublicURL(id string) string {
	p := "/sandbox-preview/" + id
	if pub := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/"); pub != "" {
		return pub + p
	}
	return p
}

func (s *Server) sandboxPreviewView(ctx context.Context, p auth.Principal, row db.SandboxPreviewRow) protocol.SandboxPreview {
	state, sbxState := s.computePreviewState(ctx, row)
	out := protocol.SandboxPreview{
		ID:           row.ID,
		WorkspaceID:  row.WorkspaceID,
		ThreadID:     row.ThreadID,
		SandboxID:    row.SandboxID,
		OwnerUserID:  row.OwnerUserID,
		Kind:         row.Kind,
		Port:         row.Port,
		FilePath:     row.FilePath,
		SizeBytes:    row.SizeBytes,
		Title:        row.Title,
		Visibility:   row.Visibility,
		URL:          s.previewPublicURL(row.ID),
		Path:         "/sandbox-preview/" + row.ID,
		State:        state,
		SandboxState: sbxState,
		IsOwner:      s.isPreviewOwner(ctx, p, row),
		CreatedAt:    row.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:    row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if row.RevokedAt != nil {
		out.RevokedAt = row.RevokedAt.UTC().Format(time.RFC3339Nano)
	}
	return out
}

func (s *Server) buildCloudWakeRequest(ctx context.Context, owner protocol.Thread, ownerUserID string) sandbox.StartRequest {
	req := sandbox.StartRequest{
		WorkspaceID: owner.WorkspaceID,
		OwnerUserID: ownerUserID,
		ThreadID:    owner.ID,
		ProjectID:   owner.ProjectID,
		Kind:        protocol.CloudSandboxKindThread,
		Branch:      strings.TrimSpace(owner.Branch),
	}
	if owner.ProjectID != "" && s.db != nil {
		if proj, err := s.db.GetProject(ctx, owner.ProjectID); err == nil {
			repo := s.CloudRepoInfo(ctx, proj)
			req.Repo = repo.Repo
			req.DefaultBranch = repo.DefaultBranch
			// Nobody's access to the repository is checked here, so it never starts from the project's snapshot
			// (StartRequest.MayRead). The first turn gets the code.
			req.NoSnapshot = true
			req.OnlyKept = s.folderRules().OnlyKeptSandbox(ctx, owner.ID, proj)
		}
		if env, err := s.db.GetEnvironmentByProject(ctx, owner.ProjectID); err == nil && strings.TrimSpace(env.Spec.Size) != "" {
			req.Size = strings.TrimSpace(env.Spec.Size)
		}
	}
	if req.Size == "" && s.cloud != nil {
		req.Size = s.cloud.WorkspaceDefaultSize(ctx, owner.WorkspaceID)
	}
	return req
}

func (s *Server) emitPreviewActionCard(ctx context.Context, threadID string, view protocol.SandboxPreview) {
	em, ok := any(s.coordinator).(actionCardEmitter)
	if !ok || em == nil {
		return
	}
	em.EmitActionCard(ctx, threadID, map[string]any{
		"domain":    "preview",
		"entityId":  view.ID,
		"requestId": view.ID,
		"kind":      string(view.Kind),
		"title":     view.Title,
		"port":      view.Port,
		"filePath":  view.FilePath,
		"url":       view.URL,
		"path":      view.Path,
	})
}

func (s *Server) broadcastPreviewUpdated(ctx context.Context, th protocol.Thread) {
	if s.realtimeHub == nil {
		return
	}
	ev := protocol.WorkspaceEvent{
		Type:        protocol.EventSandboxPreviewUpdated,
		WorkspaceID: th.WorkspaceID,
		ThreadID:    th.ID,
	}
	if ev.ScopeToThread(th) {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}
