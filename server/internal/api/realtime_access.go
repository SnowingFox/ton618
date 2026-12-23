package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// Realtime access (TON-124). A WebSocket used to be authorized only when it opened, so a member
// removed from a workspace, a revoked API key or a signed-out session kept receiving the
// workspace's live events and transcripts for as long as the client kept the socket open, and
// events about someone's personal device went to every member. Here:
//   - wsAccess gives every /ws/events and /ws/threads socket a credential re-check (the same
//     auth.Resolve + resolveCallerWorkspace path as the upgrade), which the hub runs on every
//     subscribe and thread command and every realtime.DefaultRecheckInterval;
//   - sockets are tagged with their API key or session chain, so revoking that credential
//     (key revoke, sign-out, Settings > Sessions) closes them at once; member removal closes
//     them through afterMemberRemoved (TON-105);
//   - scopeWorkspaceEvent sends events about a personal device only to its owner.

// wsAccess attaches the credential re-check and the credential tag of a WebSocket upgrade
// (wsAuthMiddleware). opened is the principal the upgrade was authorized as; resolved reports
// whether wsAuthMiddleware resolved it from the request's token or cookie (else an outer
// middleware put it in the context, and only its workspace membership can be re-checked).
func (s *Server) wsAccess(ctx context.Context, r *http.Request, opened auth.Principal, resolved bool) context.Context {
	if opened.APIKeyID != "" {
		ctx = realtime.WithCredential(ctx, realtime.APIKeyCredential(opened.APIKeyID))
	} else if chain := sessionChain(opened.SessionSID, opened.SessionID); chain != "" {
		// The session chain (sid), which a rotation keeps (TON-118): ending a session ends the
		// sockets opened with any token of it.
		ctx = realtime.WithCredential(ctx, realtime.SessionCredential(chain))
	}
	if opened.Kind != auth.PrincipalUser && opened.Kind != auth.PrincipalTurn {
		// The local owner (local mode only) has nothing to revoke; other kinds never get here.
		return ctx
	}
	// Our own copy of the upgrade request: the same token, cookies, ?workspaceId= and peer
	// (CapturePeer, machine listener marks), detached from the request's lifetime.
	base := r.Clone(context.WithoutCancel(r.Context()))
	if tok := wsToken(r); tok != "" && auth.BearerToken(r) == "" {
		base.Header.Set("Authorization", "Bearer "+tok)
	}
	if ws := strings.TrimSpace(opened.WorkspaceID); ws != "" && resolved {
		// Re-check membership of the workspace this socket streams, not the one the session
		// happens to be switched to now (a CLI watching one workspace while the user works in
		// another stays connected).
		base.Header.Set(WorkspaceHeader, ws)
	}
	return realtime.WithRevalidator(ctx, func(rctx context.Context) error {
		return s.revalidateWS(rctx, base, opened, resolved)
	})
}

// revalidateWS re-runs the upgrade's authentication for an open socket. It returns
// realtime.ErrAccessRevoked when the credential no longer resolves to the same caller (revoked
// or expired key, signed-out session, ended turn, removed key owner) or the caller is no
// longer a member of the socket's workspace; any other error is transient.
func (s *Server) revalidateWS(ctx context.Context, base *http.Request, opened auth.Principal, resolved bool) error {
	// The copy of the upgrade request carries its values (peer, listener marks); the hub's ctx
	// carries the deadline.
	rctx := base.Context()
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		rctx, cancel = context.WithDeadline(rctx, deadline)
		defer cancel()
	}
	req := base.WithContext(rctx)
	p := opened
	if resolved {
		var err error
		p, err = s.auth.Resolve(req)
		if err != nil {
			if errors.Is(err, auth.ErrUnauthorized) {
				return realtime.ErrAccessRevoked
			}
			return err
		}
		p = untrustedListenerPrincipal(req, p)
		if p.Kind != opened.Kind || p.UserID != opened.UserID || p.APIKeyID != opened.APIKeyID ||
			sessionChain(p.SessionSID, p.SessionID) != sessionChain(opened.SessionSID, opened.SessionID) ||
			p.ThreadID != opened.ThreadID {
			return realtime.ErrAccessRevoked
		}
	}
	rec := &statusOnlyWriter{header: http.Header{}}
	p, ok := s.resolveCallerWorkspace(rec, req, p)
	if !ok {
		if rec.status >= http.StatusInternalServerError {
			return errors.New("realtime: could not verify workspace membership")
		}
		return realtime.ErrAccessRevoked
	}
	if p.WorkspaceID != opened.WorkspaceID || p.Role != opened.Role {
		// Not the workspace or role this socket was authorized with: close it, and the client
		// reconnects with what the caller may do now.
		return realtime.ErrAccessRevoked
	}
	return nil
}

// statusOnlyWriter records the status resolveCallerWorkspace would have answered with.
type statusOnlyWriter struct {
	header http.Header
	status int
}

func (w *statusOnlyWriter) Header() http.Header { return w.header }
func (w *statusOnlyWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return len(b), nil
}
func (w *statusOnlyWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

// closeCredentialSockets closes the sockets opened with a credential that was just revoked.
func (s *Server) closeCredentialSockets(credential string) {
	if s.realtimeHub != nil {
		s.realtimeHub.DisconnectCredential(credential)
	}
	s.disconnectCloudWSCredential(credential)
}

// sessionChain names a sign-in session across rotations: its sid, else its id.
func sessionChain(sid, id string) string {
	if sid = strings.TrimSpace(sid); sid != "" {
		return sid
	}
	return strings.TrimSpace(id)
}

// closeSessionSockets closes the sockets opened with the session chains (sids) just revoked.
func (s *Server) closeSessionSockets(chains ...string) {
	for _, chain := range chains {
		s.closeCredentialSockets(realtime.SessionCredential(chain))
	}
}

// closeRevokedSessionSockets closes the sockets of each sign-in session token that is now
// revoked (after sign-out). Tokens that are not sessions, unknown or still live are ignored.
func (s *Server) closeRevokedSessionSockets(ctx context.Context, tokens ...string) {
	if s.realtimeHub == nil || s.db == nil {
		return
	}
	for _, tok := range tokens {
		if !strings.HasPrefix(tok, auth.SessionPrefix) {
			continue
		}
		row, err := s.db.GetSessionByTokenHash(ctx, auth.HashSecret(tok))
		if err != nil || row.RevokedAt == nil {
			continue
		}
		s.closeSessionSockets(sessionChain(row.SID, row.ID))
	}
}

// scopeWorkspaceEvent is the hub's realtime.EventScoper. Personal devices are visible only to
// their owner, so an event about one (its target, a target running on it, its harness install
// jobs, quotas and git state found there) goes only to the device's owner: these events carry
// its name, status, harnesses, env and paths. An event about a target that names no workspace
// is routed to the target's workspace (it used to fall into the "default" bucket). When the
// device cannot be checked, the event is dropped.
//
// Pairing events stay workspace-wide (every member was shown the pending request, and their
// list must drop it once it is decided), but once a pairing became someone's personal device
// they carry only its id and status: not the device's node id, name, hostname or OS.
func (s *Server) scopeWorkspaceEvent(ev *protocol.WorkspaceEvent) bool {
	if s.db == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if p, ok := ev.Pairing.(*db.DevicePairing); ok && p != nil {
		if p.NodeID == "" {
			return true
		}
		dev, err := s.db.GetPairedDevice(ctx, p.NodeID)
		if err == nil && dev.Access == deviceAccessShared {
			return true
		}
		ev.Pairing = &db.DevicePairing{ID: p.ID, Kind: p.Kind, Status: p.Status, ExpiresAt: p.ExpiresAt, CreatedAt: p.CreatedAt}
		return true
	}

	if ev.EnvironmentID != "" {
		if env, err := s.db.GetEnvironment(ctx, ev.EnvironmentID); err == nil && !s.scopeToProject(ctx, ev, env.ProjectID) {
			return false
		}
	}
	if len(ev.ThreadIDs) > 0 && !s.scopeGitChange(ctx, ev) {
		return false
	}

	nodeID := strings.TrimSpace(ev.NodeID)
	if nodeID == "" && ev.Node != nil {
		nodeID = strings.TrimSpace(ev.Node.ID)
	}
	if nodeID == "" && ev.Quota != nil {
		nodeID = strings.TrimSpace(ev.Quota.NodeID)
	}
	if targetID := eventTargetID(ev); targetID != "" {
		var tgt protocol.ExecutionTarget
		var err error
		if ev.Target != nil && ev.Target.ID == targetID && ev.Target.NodeID != "" {
			tgt = *ev.Target
		} else {
			tgt, err = s.db.GetTarget(ctx, targetID)
		}
		switch {
		case err == nil:
			if eventWorkspaceHint(ev) == "" {
				ev.WorkspaceID = tgt.WorkspaceID
			}
			if nodeID != "" && tgt.NodeID != "" && nodeID != tgt.NodeID {
				return false
			}
			if nodeID == "" {
				nodeID = strings.TrimSpace(tgt.NodeID)
			}
		case errors.Is(err, db.ErrNotFound):
			// A deleted target: a device target's id still names its device.
			if n, ok := strings.CutPrefix(targetID, "tgt-"); ok && nodeID == "" {
				nodeID = n
			}
			if nodeID == "" && (ev.Type == "target.status" || ev.Type == "target.updated") {
				return false
			}
		default:
			return false
		}
	}
	if nodeID == "" {
		return true
	}
	dev, err := s.db.GetPairedDevice(ctx, nodeID)
	if errors.Is(err, db.ErrNotFound) {
		// A late probe after deletion has no safe audience. A persisted
		// non-device (embedded, machine, daemon) can still broadcast.
		_, err = s.db.GetNode(ctx, nodeID)
		return err == nil
	}
	if err != nil {
		return false
	}
	if hint := eventWorkspaceHint(ev); hint != "" && hint != dev.WorkspaceID {
		return false
	}
	ev.WorkspaceID = dev.WorkspaceID
	if s.cfg.AuthMode != "jwt" && dev.Access != db.DeviceSelected {
		if !personalDevice(dev) {
			return true
		}
		return intersectDeviceAudience(ev, []string{dev.OwnerUserID})
	}
	audience, err := s.db.DeviceAudience(ctx, nodeID, dev.WorkspaceID)
	return err == nil && intersectDeviceAudience(ev, audience)
}

// The hub unions explicit recipients. Intersect them here so an event which
// already has a narrower audience (e.g. a private job) never gains recipients.
func intersectDeviceAudience(ev *protocol.WorkspaceEvent, allowed []string) bool {
	only := map[string]bool{}
	for _, id := range ev.OnlyUserIDs {
		only[id] = true
	}
	if ev.OnlyUserID != "" {
		only[ev.OnlyUserID] = true
	}
	if len(only) == 0 && ev.Thread != nil && ev.Thread.Visibility == "private" {
		for _, id := range protocol.ThreadAudience(*ev.Thread) {
			only[id] = true
		}
		if len(only) == 0 {
			return false
		}
	}
	ev.OnlyUserID = ""
	ev.OnlyUserIDs = nil
	for _, id := range allowed {
		if id != "" && (len(only) == 0 || only[id]) {
			ev.OnlyUserIDs = append(ev.OnlyUserIDs, id)
		}
	}
	return len(ev.OnlyUserIDs) > 0
}

// eventWorkspaceHint is the workspace the hub would route ev to without help (the same
// fallbacks as realtime.Hub.BroadcastWorkspaceEvent); "" when it names none.
func eventWorkspaceHint(ev *protocol.WorkspaceEvent) string {
	for _, ws := range []string{ev.WorkspaceID, threadWorkspace(ev.Thread), targetWorkspace(ev.Target), nodeWorkspace(ev.Node), quotaWorkspace(ev.Quota)} {
		if ws = strings.TrimSpace(ws); ws != "" {
			return ws
		}
	}
	return ""
}

func threadWorkspace(t *protocol.Thread) string {
	if t == nil {
		return ""
	}
	return t.WorkspaceID
}

func targetWorkspace(t *protocol.ExecutionTarget) string {
	if t == nil {
		return ""
	}
	return t.WorkspaceID
}

func nodeWorkspace(n *protocol.NodeInfo) string {
	if n == nil {
		return ""
	}
	return n.WorkspaceID
}

func quotaWorkspace(q *protocol.QuotaStatus) string {
	if q == nil {
		return ""
	}
	return q.WorkspaceID
}

// eventTargetID is the execution target a workspace event is about, if any.
func eventTargetID(ev *protocol.WorkspaceEvent) string {
	switch {
	case strings.TrimSpace(ev.TargetID) != "":
		return strings.TrimSpace(ev.TargetID)
	case ev.Target != nil && ev.Target.ID != "":
		return ev.Target.ID
	case ev.Job != nil && ev.Job.TargetID != "":
		return ev.Job.TargetID
	case ev.Quota != nil && ev.Quota.TargetID != "":
		return ev.Quota.TargetID
	}
	return ""
}
