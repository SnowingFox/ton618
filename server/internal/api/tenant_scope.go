package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// WorkspaceHeader lets multi-workspace clients select the active workspace per request.
const WorkspaceHeader = "X-Workspace-ID"

// callerWorkspaceID returns the authenticated principal's workspace ID.
// In jwt mode, an empty workspace falls back only to "" (never the default local workspace);
// in local mode, it falls back to s.workspaceID for local-owner convenience.
func (s *Server) callerWorkspaceID(r *http.Request) string {
	if ws := strings.TrimSpace(auth.FromContext(r.Context()).WorkspaceID); ws != "" {
		return ws
	}
	if s.cfg.AuthMode == "jwt" {
		return ""
	}
	return s.workspaceID
}

// callerUserID returns the authenticated principal's user ID.
// Workspace service API keys (PrincipalUser with APIKeyID != "" and empty UserID) never inherit
// the local owner's user ID so draft/personal ownership checks always fail closed (TON-275).
func (s *Server) callerUserID(r *http.Request) string {
	return s.principalUserID(auth.FromContext(r.Context()))
}

// isPinnedWorkspacePrincipal reports whether p is permanently bound to a single workspace
// (turn tokens and workspace-scoped API keys must fail closed on conflicting X-Workspace-ID).
func isPinnedWorkspacePrincipal(p auth.Principal) bool {
	return p.Kind == auth.PrincipalTurn || (p.Kind == auth.PrincipalUser && p.APIKeyID != "")
}

// resolveCallerWorkspace resolves and verifies the caller's active workspace & role.
//   - Pinned principals (turn tokens, API keys): reject any conflicting X-Workspace-ID with 403.
//   - Human session principals (ton_ss_ cookie or Desktop/CLI bearer): allow switching via
//     X-Workspace-ID (or ?workspaceId= on WS) after verifying membership in workspace_members,
//     returning 404 on non-membership to avoid leaking workspace existence.
//   - Local owner in local mode: may also select any workspace they belong to (defaulting to s.workspaceID).
func (s *Server) resolveCallerWorkspace(w http.ResponseWriter, r *http.Request, p auth.Principal) (auth.Principal, bool) {
	reqWS := strings.TrimSpace(r.Header.Get(WorkspaceHeader))
	if reqWS == "" && strings.HasPrefix(r.URL.Path, "/ws/") {
		reqWS = strings.TrimSpace(r.URL.Query().Get("workspaceId"))
	}

	if isPinnedWorkspacePrincipal(p) {
		if reqWS != "" && p.WorkspaceID != "" && reqWS != p.WorkspaceID {
			s.auditDenied(r, p, "workspace header conflicts with pinned token workspace")
			writeError(w, http.StatusForbidden, "forbidden", "token is pinned to another workspace")
			return p, false
		}
		return p, true
	}

	if p.Kind == auth.PrincipalLocalOwner {
		if reqWS != "" && s.db != nil {
			if role, err := s.db.GetWorkspaceMemberRole(r.Context(), reqWS, p.UserID); err == nil {
				p.WorkspaceID = reqWS
				p.Role = auth.Role(role)
			} else if _, wsErr := s.db.GetWorkspace(r.Context(), reqWS); wsErr == nil {
				p.WorkspaceID = reqWS
			} else {
				if !s.databaseAway(w, r) {
					writeError(w, http.StatusNotFound, "not_found", "workspace not found")
				}
				return p, false
			}
		}
		return p, true
	}

	if p.Kind == auth.PrincipalUser && p.APIKeyID == "" {
		targetWS := reqWS
		if targetWS == "" {
			targetWS = p.WorkspaceID
		}
		// Only enforce DB membership lookup when the session was issued by auth.Service (SessionID != "")
		// or when an explicit X-Workspace-ID header was sent; synthetic unit-test principals with
		// pre-populated WorkspaceID and no SessionID pass straight through unless switching workspaces.
		if s.db == nil || targetWS == "" || p.UserID == "" || (p.SessionID == "" && reqWS == "") {
			return p, true
		}
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/auth/") || path == "/api/workspaces" || strings.HasPrefix(path, "/api/invitations/") ||
			strings.HasPrefix(path, "/api/invite-links/") {
			// Account routes work for a person outside any team (sign-in, invitations), so a
			// workspace they are not a member of is dropped, never kept: the principal falls back
			// to their own default workspace with its role (TON-118, review A3).
			if role, err := s.memberRole(r.Context(), targetWS, p.UserID); err == nil {
				p.WorkspaceID = targetWS
				p.Role = auth.Role(role)
			} else if _, mErr := s.memberRole(r.Context(), p.WorkspaceID, p.UserID); mErr != nil {
				if fb, fbRole, fbErr := s.db.FallbackWorkspaceForUser(r.Context(), p.UserID); fbErr == nil {
					p.WorkspaceID, p.Role = fb, auth.Role(fbRole)
				} else {
					p.WorkspaceID, p.Role = "", auth.RoleMember
				}
			}
			return p, true
		}
		role, err := s.memberRole(r.Context(), targetWS, p.UserID)
		if errors.Is(err, db.ErrNotFound) {
			s.auditDenied(r, p, "caller is not a member of workspace "+targetWS)
			writeError(w, http.StatusNotFound, "not_found", "workspace not found")
			return p, false
		}
		if err != nil {
			if !s.databaseAway(w, r) {
				writeError(w, http.StatusInternalServerError, "internal_error", "failed to verify workspace membership")
			}
			return p, false
		}
		p.WorkspaceID = targetWS
		p.Role = auth.Role(role)
		return p, true
	}
	return p, true
}

// memberRole is userID's workspace_members role in workspaceID. Legacy compatibility: the
// server's own local owner on an old database with no membership rows acts with users.role in
// its home workspace. Nobody else gets that fallback: a member created in local mode and then
// removed has no membership left either, and their users.workspace_id still names the team
// (TON-118).
func (s *Server) memberRole(ctx context.Context, workspaceID, userID string) (string, error) {
	role, err := s.db.GetWorkspaceMemberRole(ctx, workspaceID, userID)
	if !errors.Is(err, db.ErrNotFound) || workspaceID == "" || userID != s.userID {
		return role, err
	}
	u, uErr := s.db.GetUser(ctx, userID)
	if uErr != nil || u.WorkspaceID != workspaceID {
		return "", err
	}
	if list, lErr := s.db.ListUserWorkspaces(ctx, userID); lErr != nil || len(list) > 0 {
		return "", err
	}
	if u.Role == "" {
		return string(auth.RoleMember), nil
	}
	return u.Role, nil
}

// canAccessThread is the VIEW rule for a thread (TON-116):
//   - the thread must belong to the caller's active workspace;
//   - a "workspace" thread is visible to every member of that workspace (read-only unless
//     canWriteThread);
//   - a "private" thread is visible only to its creator and its editors — workspace
//     owners/admins cannot see other people's private threads.
func (s *Server) canAccessThread(p auth.Principal, t protocol.Thread) bool {
	if !s.inCallerWorkspace(p, t.WorkspaceID) {
		return false
	}
	if t.Visibility == "private" && t.CreatedByUserID == "" {
		// Preserve local legacy data only. A missing owner in a team is
		// not permission to read, even for stale editors or turn tokens.
		return !protocol.IsWorkstream(t) && t.WorkspaceID == db.DefaultWorkspaceID && p.Kind == auth.PrincipalLocalOwner
	}
	if p.Kind == auth.PrincipalTurn && p.ThreadID != "" && t.ID == p.ThreadID {
		// A turn always reads its own thread, also when it acts for someone other than the
		// thread's creator (a chat-started turn in a private captain's conversation, TON-134).
		return true
	}
	// A side thread (TON-163) is visible to whoever may see its parent.
	if parent, ok := s.sideThreadParent(context.Background(), t); ok {
		return s.canAccessThread(p, parent)
	} else if strings.TrimSpace(t.ParentThreadID) != "" && s.db != nil {
		return false // parent gone or unreadable: fail closed
	}
	if t.Visibility == "private" {
		uid := s.principalUserID(p)
		return uid == t.CreatedByUserID || isThreadEditor(t, uid)
	}
	return true
}

// canWriteThread is the EDIT rule for a thread (TON-116): sending, steering, cancelling,
// deciding plans/approvals/questions, editing or rewinding turns, side chat, compaction, task
// control, worktree moves and settings changes. Only the thread's creator and its editors may
// write; every other caller who can see it (canAccessThread) is read-only. Workspace
// owners/admins get no implicit write on content (see canManageThreadSharing and
// canDeleteThread for what they may do). Agents (turn tokens) write the threads their scope
// gives them — their own thread, its crew, and (messages only) their captain and fellow crew —
// which TurnTokenMayCall already enforces route by route; a thread recruited into a crew
// needed write access on it (handleRecruitCaptainCrew), so that scope never widens a human's
// rights. A thread without a creator (legacy rows, service keys) stays writable by everyone who
// can see it: there is no owner to grant access.
func (s *Server) canWriteThread(ctx context.Context, p auth.Principal, t protocol.Thread) bool {
	if !s.canAccessThread(p, t) || s.readsOnly(ctx, t) {
		return false
	}
	if p.Kind == auth.PrincipalTurn {
		return s.agentMayWrite(ctx, p, t.ID)
	}
	// A side thread (TON-163) is written by whoever may write its parent: the parent's creator
	// and editors. Viewers of the parent read it only.
	if parent, ok := s.sideThreadParent(ctx, t); ok {
		if s.canWriteThread(ctx, p, parent) {
			return true
		}
		return p.Kind == auth.PrincipalLocalOwner && p.ThreadID != "" && s.agentMayWrite(ctx, p, t.ID)
	} else if strings.TrimSpace(t.ParentThreadID) != "" && s.db != nil {
		return false
	}
	if t.CreatedByUserID == "" {
		return true
	}
	uid := s.principalUserID(p)
	if uid != "" && (uid == t.CreatedByUserID || isThreadEditor(t, uid)) {
		return true
	}
	// The local `ton` CLI of an agent on the server's own computer calls as the local owner
	// and names its thread in ActingThreadHeader (see writerPrincipal): it writes what that
	// thread's agent scope allows, like a turn token.
	return p.Kind == auth.PrincipalLocalOwner && p.ThreadID != "" && s.agentMayWrite(ctx, p, t.ID)
}

// sideThreadParent loads the parent of side thread t (TON-163). ok is false for an ordinary
// thread, and for a side thread whose parent can't be loaded (callers then fail closed). A side
// thread's parent is never itself a side thread (side threads open beside the main thread).
func (s *Server) sideThreadParent(ctx context.Context, t protocol.Thread) (protocol.Thread, bool) {
	pid := strings.TrimSpace(t.ParentThreadID)
	if pid == "" || s.db == nil || pid == t.ID {
		return protocol.Thread{}, false
	}
	parent, err := s.db.GetThread(ctx, pid)
	if err != nil || parent.WorkspaceID != t.WorkspaceID || strings.TrimSpace(parent.ParentThreadID) != "" {
		return protocol.Thread{}, false
	}
	return parent, true
}

// agentMayWrite: an agent thread (p.ThreadID) writes its own thread and its crew, and messages
// its captain and fellow crew (TurnScope; TurnTokenMayCall decides which routes).
func (s *Server) agentMayWrite(ctx context.Context, p auth.Principal, threadID string) bool {
	sc := s.turnScope(ctx, auth.Principal{Kind: auth.PrincipalTurn, ThreadID: p.ThreadID, WorkspaceID: p.WorkspaceID})
	return sc.controls(threadID) || sc.mayMessage(threadID)
}

// writerPrincipal is the request's principal for write checks: a local-owner caller's
// ActingThreadHeader names the agent thread it acts for (p.ThreadID).
func writerPrincipal(r *http.Request) auth.Principal {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalLocalOwner {
		p.ThreadID = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	return p
}

// canManageThreadSharing: who may change a thread's general access and its editors — its
// creator, and workspace owners/admins (moderation). Editors cannot re-share. Agents never.
func (s *Server) canManageThreadSharing(p auth.Principal, t protocol.Thread) bool {
	if !s.canAccessThread(p, t) || p.Kind == auth.PrincipalTurn {
		return false
	}
	if isWorkspaceAdmin(p) {
		return true
	}
	uid := s.principalUserID(p)
	return t.CreatedByUserID == "" || (uid != "" && uid == t.CreatedByUserID)
}

// canDeleteThread: deleting a thread is for its creator and workspace owners/admins; editors
// cannot delete (TON-116). Archiving is a write (canWriteThread) that owners/admins may also do.
func (s *Server) canDeleteThread(p auth.Principal, t protocol.Thread) bool {
	return s.canManageThreadSharing(p, t)
}

func isThreadEditor(t protocol.Thread, uid string) bool {
	if uid == "" {
		return false
	}
	for _, id := range t.EditorUserIDs {
		if id == uid {
			return true
		}
	}
	return false
}

// principalUserID is the user p acts as: its own, else (local mode only, never for service API keys)
// the server's owner.
func (s *Server) principalUserID(p auth.Principal) string {
	if uid := strings.TrimSpace(p.UserID); uid != "" {
		return uid
	}
	if s.cfg.AuthMode == "jwt" || (p.Kind == auth.PrincipalUser && p.APIKeyID != "") {
		return ""
	}
	return s.userID
}

// readOnlyMessage is the 403 body of a write by someone who can only view the thread.
const readOnlyMessage = "you can view this thread but not change it; ask its owner for edit access"

// writeReadOnly writes 403 read_only (the caller can see the thread but not change it).
func writeReadOnly(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "read_only", readOnlyMessage)
}

// loadDeletableThread is loadAccessibleThread for DELETE: 404 when the caller cannot see the
// thread, 403 when they can but are neither its creator nor a workspace owner/admin.
func (s *Server) loadDeletableThread(w http.ResponseWriter, r *http.Request, threadID string) (protocol.Thread, bool) {
	th, ok := s.loadAccessibleThread(w, r, threadID)
	if !ok {
		return protocol.Thread{}, false
	}
	p := writerPrincipal(r)
	if s.canDeleteThread(p, th) {
		return th, true
	}
	s.auditDenied(r, auth.FromContext(r.Context()), "delete of another user's thread "+th.ID)
	if s.canWriteThread(r.Context(), p, th) {
		writeError(w, http.StatusForbidden, "owner_only", "only the thread's owner can delete it")
	} else {
		writeReadOnly(w)
	}
	return protocol.Thread{}, false
}

// loadWritableThread is loadAccessibleThread for a mutating route: 404 when the caller cannot
// see the thread, 403 read_only when they can see but not change it (canWriteThread).
func (s *Server) loadWritableThread(w http.ResponseWriter, r *http.Request, threadID string) (protocol.Thread, bool) {
	th, ok := s.loadAccessibleThread(w, r, threadID)
	if !ok {
		return protocol.Thread{}, false
	}
	if s.readsOnly(r.Context(), th) {
		s.auditDenied(r, auth.FromContext(r.Context()), "a captain's agent changes a person's thread "+th.ID)
		writePersonThread(w)
		return protocol.Thread{}, false
	}
	if !s.canWriteThread(r.Context(), writerPrincipal(r), th) {
		s.auditDenied(r, auth.FromContext(r.Context()), "read-only thread "+th.ID)
		writeReadOnly(w)
		return protocol.Thread{}, false
	}
	return th, true
}

// loadWritableRunnableThread is for routes that change a thread AND run on its device (send,
// steer, decide, task control, worktree moves): write access first (TON-116, 403 read_only),
// then the thread's personal device must be the caller's (TON-120, 403 personal_device).
func (s *Server) loadWritableRunnableThread(w http.ResponseWriter, r *http.Request, threadID string) (protocol.Thread, bool) {
	th, ok := s.loadWritableThread(w, r, threadID)
	if !ok {
		return protocol.Thread{}, false
	}
	if !s.threadDeviceUsableBy(r.Context(), auth.FromContext(r.Context()), th) {
		s.auditDenied(r, auth.FromContext(r.Context()), "thread "+th.ID+" runs on another user's personal device")
		writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		return protocol.Thread{}, false
	}
	return th, true
}

// principalWorkspace is the workspace p acts in: its own, else (local mode only) the server's.
// In jwt mode a principal without a workspace has none, and every by-id lookup fails closed.
func (s *Server) principalWorkspace(p auth.Principal) string {
	if ws := strings.TrimSpace(p.WorkspaceID); ws != "" {
		return ws
	}
	if s.cfg.AuthMode == "jwt" {
		return ""
	}
	return s.workspaceID
}

// inCallerWorkspace reports whether a row stored in rowWorkspaceID belongs to p's workspace.
// A principal with no workspace matches nothing in jwt mode (and everything in local mode,
// where the only human is the server owner).
func (s *Server) inCallerWorkspace(p auth.Principal, rowWorkspaceID string) bool {
	ws := s.principalWorkspace(p)
	if ws == "" {
		return s.cfg.AuthMode != "jwt"
	}
	return strings.TrimSpace(rowWorkspaceID) == ws
}

// canAccessProject: a project is visible to members of its workspace only, and one that belongs to
// one person only to them (TON-369), admins included.
func (s *Server) canAccessProject(p auth.Principal, proj protocol.Project) bool {
	return s.inCallerWorkspace(p, proj.WorkspaceID) && s.maySeeOnly(p, proj.OnlyUserID)
}

// loadAccessibleProject loads project {id} for the caller, 404 on any other workspace's project
// so ids cannot be probed.
func (s *Server) loadAccessibleProject(w http.ResponseWriter, r *http.Request, projectID string) (protocol.Project, bool) {
	proj, err := s.db.GetProject(r.Context(), strings.TrimSpace(projectID))
	if err != nil {
		handleDBError(w, err, "project not found")
		return protocol.Project{}, false
	}
	if !s.canAccessProject(auth.FromContext(r.Context()), proj) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return protocol.Project{}, false
	}
	return proj, true
}

// projectAccessibleBy reports whether projectID names a project the caller may attach a bot or
// thread to (empty ids pass: they clear the project).
func (s *Server) projectAccessibleBy(r *http.Request, projectID string) bool {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return true
	}
	proj, err := s.db.GetProject(r.Context(), projectID)
	return err == nil && s.canAccessProject(auth.FromContext(r.Context()), proj)
}

// canAccessTarget: a target is usable by members of its workspace (and personal devices only by
// their owner, see targetUsableBy). In local mode the built-in Local Machine target is the
// server owner's own computer and stays usable from any of their workspaces.
func (s *Server) canAccessTarget(ctx context.Context, p auth.Principal, tgt protocol.ExecutionTarget) bool {
	if !s.inCallerWorkspace(p, tgt.WorkspaceID) &&
		!(s.cfg.AuthMode != "jwt" && (tgt.ID == db.DefaultLocalTargetID || strings.TrimSpace(tgt.WorkspaceID) == "")) {
		return false
	}
	return s.targetUsableBy(ctx, p, tgt)
}

// loadAccessibleBot is loadAccessibleThread for a captain (bot): 404 unless {id} is a captain
// the caller may see (its workspace, and its creator only when private).
func (s *Server) loadAccessibleBot(w http.ResponseWriter, r *http.Request, botID string) (protocol.Thread, bool) {
	bot, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(botID))
	if !ok {
		return protocol.Thread{}, false
	}
	if !bot.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "bot not found")
		return protocol.Thread{}, false
	}
	return bot, true
}

// resolveCaptainRef resolves a captain id or code from a request body to a captain the caller
// may see in their workspace (""/true for an empty ref). ok=false: unknown, foreign, private to
// someone else, or not a captain.
func (s *Server) resolveCaptainRef(r *http.Request, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", true
	}
	th, err := s.db.GetThreadByIDOrCode(r.Context(), s.callerWorkspaceID(r), ref)
	if err != nil || !th.IsCaptain || !s.canAccessThread(auth.FromContext(r.Context()), th) {
		return "", false
	}
	return th.ID, true
}

// threadRefAccessible reports whether a thread id from a request body (a captainId) names a
// thread the caller may see in their workspace; empty ids pass. TON-104: a foreign captainId
// would hand the bot's env vars and CREW.md to the caller's turns and wake the bot with
// caller-written crew events.
func (s *Server) threadRefAccessible(r *http.Request, threadID string) bool {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return true
	}
	th, err := s.db.GetThread(r.Context(), threadID)
	return err == nil && s.canAccessThread(auth.FromContext(r.Context()), th)
}

// loadAccessibleThread loads a thread by ID and verifies caller workspace + private visibility,
// returning 404 on any unauthorized access so callers cannot probe foreign thread IDs.
func (s *Server) loadAccessibleThread(w http.ResponseWriter, r *http.Request, threadID string) (protocol.Thread, bool) {
	th, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return protocol.Thread{}, false
	}
	if !s.canAccessThread(auth.FromContext(r.Context()), th) {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return protocol.Thread{}, false
	}
	return th, true
}

// authorizeThreadWS is wired into realtime.Hub.SetThreadAuthorizer to guard both WS upgrades
// and in-band `subscribe` commands against cross-workspace or private-thread access.
func (s *Server) authorizeThreadWS(ctx context.Context, workspaceID, userID, threadID string) bool {
	th, p, ok := s.wsThreadCaller(ctx, workspaceID, userID, threadID)
	return ok && s.canAccessThread(p, th)
}

// authorizeThreadWriteWS is wired into realtime.Hub.SetThreadWriteAuthorizer: the in-band
// thread commands (cancel, steer, approvals, answers, plan decisions) need canWriteThread
// (TON-116); viewers of a thread only watch it.
func (s *Server) authorizeThreadWriteWS(ctx context.Context, workspaceID, userID, threadID string) bool {
	th, p, ok := s.wsThreadCaller(ctx, workspaceID, userID, threadID)
	return ok && s.canWriteThread(ctx, p, th)
}

// wsThreadCaller loads threadID and the socket's caller (the context principal, completed with
// the socket's workspace and user). Without a database (DB-less unit tests) every thread passes.
func (s *Server) wsThreadCaller(ctx context.Context, workspaceID, userID, threadID string) (protocol.Thread, auth.Principal, bool) {
	p := auth.FromContext(ctx)
	if p.WorkspaceID == "" {
		p.WorkspaceID = workspaceID
	}
	if p.UserID == "" {
		p.UserID = userID
	}
	if strings.TrimSpace(threadID) == "" {
		return protocol.Thread{}, p, false
	}
	if s.db == nil {
		return protocol.Thread{ID: threadID, WorkspaceID: s.principalWorkspace(p)}, auth.Principal{Kind: auth.PrincipalLocalOwner}, true
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil {
		return protocol.Thread{}, p, false
	}
	return th, p, true
}

// canAccessProvider checks whether caller may read or use a provider_configs row.
func (s *Server) canAccessProvider(p auth.Principal, cfg protocol.ProviderConfig) bool {
	if !s.inCallerWorkspace(p, cfg.WorkspaceID) {
		return false
	}
	if cfg.Scope == "personal" {
		return !personalOfOther(cfg, s.principalUserID(p))
	}
	return true
}

// canModifyProvider checks whether caller may update or delete a provider_configs row.
// Personal providers: owner only. Workspace providers: workspace admin/owner (or local owner).
func (s *Server) canModifyProvider(p auth.Principal, cfg protocol.ProviderConfig) bool {
	if !s.canAccessProvider(p, cfg) {
		return false
	}
	if cfg.Scope == "personal" {
		return true
	}
	return s.canChangeWorkspaceConfig(p)
}

// adminOnlyMessage is the 403 copy (code "admin_only") for workspace-wide config a plain member
// may read but not change; the UI shows the same line next to the disabled control.
const adminOnlyMessage = "Only admins can change this"

// canChangeWorkspaceConfig reports whether p may change workspace-wide configuration that runs
// inside other members' agents (TON-126): workspace and project MCP servers, workspace skills,
// project environments, instructions, setup scripts, default model/route, the project's device,
// shared providers and shared targets. Owners and admins (role from the workspace membership,
// see resolveCallerWorkspace) and the local owner may; plain members, turn tokens and node
// tokens may not. Anonymous callers pass only in local mode, where the only human is the owner.
func (s *Server) canChangeWorkspaceConfig(p auth.Principal) bool {
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		return true
	case auth.PrincipalAnonymous:
		return s.cfg.AuthMode != "jwt"
	case auth.PrincipalUser:
		return p.Role.AtLeast(auth.RoleAdmin)
	}
	return false
}

// requireWorkspaceConfigAdmin writes 403 "Only admins can change this" unless the caller may
// change workspace-wide configuration (canChangeWorkspaceConfig).
func (s *Server) requireWorkspaceConfigAdmin(w http.ResponseWriter, r *http.Request) bool {
	p := auth.FromContext(r.Context())
	if s.canChangeWorkspaceConfig(p) {
		return true
	}
	s.auditDenied(r, p, "workspace config change needs owner/admin")
	writeError(w, http.StatusForbidden, "admin_only", adminOnlyMessage)
	return false
}

// canAccessNode checks whether caller may see or execute on a node row.
// Revoked nodes are unusable by everyone. Shared workspace nodes & machines: any workspace member.
// Personal devices: owner only.
func (s *Server) canAccessNode(ctx context.Context, p auth.Principal, n protocol.NodeInfo) bool {
	if strings.TrimSpace(n.RevokedAt) != "" {
		return false
	}
	// TON-114: in jwt mode a node with no workspace, or a caller with none, matches nothing.
	if strings.TrimSpace(n.WorkspaceID) == "" {
		if s.cfg.AuthMode == "jwt" {
			return false
		}
	} else if !s.inCallerWorkspace(p, n.WorkspaceID) {
		return false
	}
	if n.Kind == "device" || n.Kind == "ssh" || n.Kind == "pool" {
		return s.canSeeDevice(ctx, p, db.PairedDeviceRow{NodeID: n.ID, WorkspaceID: n.WorkspaceID, Kind: n.Kind, Access: n.Access, OwnerUserID: n.OwnerUserID})
	}
	return true
}

// requireInteractiveHuman admits the local owner or a person on an interactive session (browser
// cookie, desktop or CLI session token); API keys, turn and node tokens are refused (TON-18).
func (s *Server) requireInteractiveHuman(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalLocalOwner {
		return p, true
	}
	if p.Kind == auth.PrincipalUser && p.APIKeyID == "" && p.UserID != "" && (p.SessionID != "" || s.db == nil) {
		if p.SessionSuperseded {
			// A rotated token in its grace period mints nothing new (TON-118).
			writeError(w, http.StatusUnauthorized, "session_rotated", "this session was renewed; reload and try again")
			return auth.Principal{}, false
		}
		return p, true
	}
	writeError(w, http.StatusForbidden, "forbidden", "this needs a signed-in session, not an API key")
	return auth.Principal{}, false
}

// memberWorkspaceOrFallback is the workspace an account action of p applies to: p's active
// workspace when p is still a member of it, else p's own default workspace (TON-118: a removed
// member's session may still point at the old team). The local owner keeps its workspace. 403
// when the user belongs to no workspace at all.
func (s *Server) memberWorkspaceOrFallback(w http.ResponseWriter, r *http.Request, p auth.Principal) (string, bool) {
	ws := s.callerWorkspaceID(r)
	if p.Kind == auth.PrincipalLocalOwner || s.db == nil {
		return ws, true
	}
	if ws != "" {
		if _, err := s.memberRole(r.Context(), ws, p.UserID); err == nil {
			return ws, true
		} else if !errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to verify workspace membership")
			return "", false
		}
	}
	fb, _, err := s.db.FallbackWorkspaceForUser(r.Context(), p.UserID)
	if err != nil || fb == "" {
		writeError(w, http.StatusForbidden, "forbidden", "you are not a member of any workspace")
		return "", false
	}
	return fb, true
}

// requireHumanActor refuses machine tokens (turn tokens, node tokens) on sensitive human routes.
func (s *Server) requireHumanActor(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalLocalOwner || p.Kind == auth.PrincipalUser {
		return p, true
	}
	writeError(w, http.StatusForbidden, "forbidden", "this action requires a signed-in human user")
	return auth.Principal{}, false
}
