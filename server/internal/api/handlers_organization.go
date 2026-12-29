package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

var deleteOrganization = appAction{"delete an organization", "Delete it", "/settings/organization"}

// organizationAs loads the organization of the address for somebody with at least this role in it. It has answered the
// request when it returns false.
func (s *Server) organizationAs(w http.ResponseWriter, r *http.Request, atLeast auth.Role, refusal string) (auth.Principal, protocol.Workspace, bool) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return p, protocol.Workspace{}, false
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	role, err := s.db.GetWorkspaceMemberRole(r.Context(), id, p.UserID)
	if err != nil {
		handleDBError(w, err, "organization not found")
		return p, protocol.Workspace{}, false
	}
	if p.Kind != auth.PrincipalLocalOwner && !auth.Role(role).AtLeast(atLeast) {
		writeError(w, http.StatusForbidden, "forbidden", refusal)
		return p, protocol.Workspace{}, false
	}
	ws, err := s.db.GetWorkspace(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "organization not found")
		return p, protocol.Workspace{}, false
	}
	ws.Role = role
	return p, ws, true
}

func (s *Server) handleSetOrganizationLogo(w http.ResponseWriter, r *http.Request) {
	s.changeOrganizationLogo(w, r, s.storePicture)
}

func (s *Server) handleRemoveOrganizationLogo(w http.ResponseWriter, r *http.Request) {
	s.changeOrganizationLogo(w, r, nil)
}

// changeOrganizationLogo: without store the logo is taken away.
func (s *Server) changeOrganizationLogo(w http.ResponseWriter, r *http.Request, store func(http.ResponseWriter, *http.Request) string) {
	_, ws, ok := s.organizationAs(w, r, auth.RoleAdmin, "only admins can change the organization")
	if !ok {
		return
	}
	address := ""
	if store != nil {
		if address = store(w, r); address == "" {
			return
		}
	}
	out, err := s.db.UpdateWorkspace(r.Context(), ws.ID, db.WorkspacePatch{LogoURL: &address})
	if err != nil {
		s.dropPicture(r.Context(), address)
		handleDBError(w, err, "organization not found")
		return
	}
	s.dropPicture(r.Context(), ws.LogoURL)
	out.Role = ws.Role
	writeJSON(w, http.StatusOK, out)
}

// What an owner has to do first, by the reason of the refusal.
var organizationInUse = map[string]string{
	db.WorkspaceBuiltIn:      "this server can't run without this organization",
	db.WorkspaceOnlyOne:      "this is your only organization. Create another one first",
	db.WorkspaceWorks:        "agents are still working in it. Stop them first",
	db.WorkspaceSandboxes:    "it still has sandboxes. End them first",
	db.WorkspaceSubscription: "it still has a paid plan. End the plan first",
}

// DELETE /api/workspaces/{id} {name}: its owner deletes the organization with everything in it, for everybody (TON-622).
func (s *Server) handleDeleteOrganization(w http.ResponseWriter, r *http.Request) {
	p, ws, ok := s.organizationAs(w, r, auth.RoleOwner, "only an owner can delete the organization")
	if !ok || !s.requirePerson(w, r, deleteOrganization) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Name) != strings.TrimSpace(ws.Name) {
		writeError(w, http.StatusBadRequest, "name_mismatch", "type the name of the organization to delete it")
		return
	}
	// A large one takes a while, and it is all or nothing: it goes on when nobody waits for the answer any more.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	left, err := s.db.DeleteWorkspace(ctx, ws.ID, p.UserID)
	if reason := db.AsWorkspaceInUse(err); reason != "" {
		writeError(w, http.StatusConflict, "organization_in_use", organizationInUse[reason])
		return
	}
	if err != nil {
		handleDBError(w, err, "organization not found")
		return
	}
	s.afterOrganizationDeleted(ctx, p, ws, left)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) afterOrganizationDeleted(ctx context.Context, p auth.Principal, ws protocol.Workspace, left db.WorkspaceDeletion) {
	for _, member := range left.Members {
		if s.realtimeHub != nil {
			s.realtimeHub.DisconnectUser(ws.ID, member)
		}
		s.disconnectCloudWSUser(ws.ID, member)
		if s.authSvc != nil {
			s.authSvc.RevokeUserTurnTokens(ctx, ws.ID, member)
		}
	}
	s.shellSessions.device.revokeWhere(func(workspace, _, _ string) bool { return workspace == ws.ID })
	for _, node := range left.Nodes {
		if s.nodeHub != nil {
			s.nodeHub.Disconnect(node)
		}
	}
	for _, id := range left.Connectors {
		s.reloadConnector(id)
	}
	s.dropPicture(ctx, left.LogoURL)
	if s.telemetry != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: ws.ID, ActorKind: string(p.Kind), ActorID: p.UserID,
			Action: "workspace.deleted", Resource: "workspace:" + ws.ID, Outcome: "allowed",
			Detail: map[string]any{"members": len(left.Members)},
		})
	}
	// The files go afterwards, in portions with a time limit of their own.
	go func() {
		ctx := context.WithoutCancel(ctx)
		for keys := range slices.Chunk(left.BlobKeys, 50) {
			s.cleanupOrphanDriveBlobs(ctx, keys)
		}
		for _, key := range left.PreviewBlobs {
			s.gcOrphanPreviewBlob(ctx, key)
		}
		s.cloud.CopiesDeleted(ctx)
	}()
}

// Threads, flows and outcomes: an issue with such a code would look like one of them.
var codesOfOtherThings = map[string]bool{"TH": true, "FL": true, "OC": true}

// setIssuePrefix puts the prefix of issues without a project into patch; "" is the default one.
func setIssuePrefix(patch *db.WorkspacePatch, prefix string) error {
	prefix = strings.TrimSpace(prefix)
	if prefix != "" {
		valid, err := db.ValidateIssuePrefix(prefix)
		if err != nil {
			return errors.New("a prefix has 2 to 8 letters or digits and starts with a letter")
		}
		prefix = valid
		if codesOfOtherThings[prefix] {
			return errors.New(prefix + " stands before the numbers of something else. Choose another one")
		}
	}
	patch.IssuePrefix = &prefix
	return nil
}
