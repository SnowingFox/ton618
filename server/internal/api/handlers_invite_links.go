package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Invite links (TON-197). An admin makes a link for a workspace (role, expiry, optional max
// uses) and shares it; whoever opens it signs in and accepts or declines.
//
//	GET    /api/workspaces/{id}/invite-links           → []inviteLinkDTO (live links, admins)
//	POST   /api/workspaces/{id}/invite-links           → inviteLinkDTO with url (admins)
//	DELETE /api/workspaces/{id}/invite-links/{linkId}  → 204 (admins; revokes at once)
//	POST   /api/invite-links/lookup  {token}           → inviteLinkInfoDTO (signed in)
//	POST   /api/invite-links/accept  {token}           → inviteLinkInfoDTO (signed in, rate-limited)
//
// The token is a random 192-bit value. It travels only in the link's URL fragment
// (/invite#<token>, which browsers never send to a server) and in POST bodies, never in a path
// or query, so no access log sees it; this code never logs it. Lookups go by its sha256.
// Declining is the page's own business: a link is for many people, so nothing is stored.

const (
	inviteLinkTokenPrefix   = "inv_"
	inviteLinkTokenBytes    = 24
	inviteLinkDefaultDays   = 7
	inviteLinkMaxDays       = 30
	inviteLinkMaxUsesLimit  = 1000
	// Rate limits per 10 minutes. The per-person ones are the real guard (a 192-bit token can't
	// be guessed anyway). The per-address ones are loose: behind a reverse proxy that isn't
	// Cloudflare every visitor shares one address, and a whole team may open a link at once.
	inviteLinkLimitWindow   = 10 * time.Minute
	inviteLinkAcceptPerUser = 10
	inviteLinkAcceptPerIP   = 300
	inviteLinkLookupPerUser = 60
	inviteLinkLookupPerIP   = 1000
)

// newInviteLinkToken returns a fresh unguessable link token.
func newInviteLinkToken() (string, error) {
	b := make([]byte, inviteLinkTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return inviteLinkTokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// validInviteLinkToken reports whether s has the shape of a link token.
func validInviteLinkToken(s string) bool {
	rest, ok := strings.CutPrefix(s, inviteLinkTokenPrefix)
	if !ok || len(rest) != base64.RawURLEncoding.EncodedLen(inviteLinkTokenBytes) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(rest)
	return err == nil
}

// inviteLinkURL is the link people open: the token rides in the fragment.
func (s *Server) inviteLinkURL(r *http.Request, token string) string {
	if token == "" {
		return ""
	}
	return s.requestOrigin(r) + "/invite#" + token
}

type inviteLinkDTO struct {
	ID            string `json:"id"`
	WorkspaceID   string `json:"workspaceId"`
	Role          string `json:"role"`
	URL           string `json:"url,omitempty"`
	ExpiresAt     string `json:"expiresAt"`
	MaxUses       *int   `json:"maxUses,omitempty"`
	UseCount      int    `json:"useCount"`
	CreatedByName string `json:"createdByName,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

func (s *Server) toInviteLinkDTO(r *http.Request, l db.WorkspaceInviteLinkRow) inviteLinkDTO {
	return inviteLinkDTO{
		ID: l.ID, WorkspaceID: l.WorkspaceID, Role: l.Role, URL: s.inviteLinkURL(r, l.Token),
		ExpiresAt: l.ExpiresAt.Format(time.RFC3339), MaxUses: l.MaxUses, UseCount: l.UseCount,
		CreatedByName: l.CreatedByName, CreatedAt: l.CreatedAt.Format(time.RFC3339),
	}
}

// inviteLinkInfoDTO is what the person who opened a link sees.
type inviteLinkInfoDTO struct {
	WorkspaceID        string `json:"workspaceId"`
	WorkspaceName      string `json:"workspaceName"`
	WorkspaceSlug      string `json:"workspaceSlug"`
	Role               string `json:"role"`
	InvitedByName      string `json:"invitedByName,omitempty"`
	InvitedByAvatarURL string `json:"invitedByAvatarUrl,omitempty"`
	ExpiresAt          string `json:"expiresAt"`
	MemberCount        int    `json:"memberCount"`
	AlreadyMember      bool   `json:"alreadyMember"`
	Joined             bool   `json:"joined,omitempty"`
}

func toInviteLinkInfo(c db.InviteLinkCheck) inviteLinkInfoDTO {
	return inviteLinkInfoDTO{
		WorkspaceID: c.Link.WorkspaceID, WorkspaceName: c.Link.WorkspaceName, WorkspaceSlug: c.Link.WorkspaceSlug,
		Role: c.Link.Role, InvitedByName: c.Link.CreatedByName, InvitedByAvatarURL: c.Link.CreatedByAvatarURL,
		ExpiresAt: c.Link.ExpiresAt.Format(time.RFC3339), MemberCount: c.MemberCount, AlreadyMember: c.AlreadyMember,
	}
}

// requireWorkspaceAdmin answers 404/403 unless the caller is an admin or owner of wsID.
func (s *Server) requireWorkspaceAdmin(w http.ResponseWriter, r *http.Request, p auth.Principal, wsID, what string) bool {
	role, err := s.db.GetWorkspaceMemberRole(r.Context(), wsID, p.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return false
	}
	if err != nil {
		handleDBError(w, err, "workspace not found")
		return false
	}
	if p.Kind != auth.PrincipalLocalOwner && !auth.Role(role).AtLeast(auth.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can "+what)
		return false
	}
	return true
}

func (s *Server) handleListWorkspaceInviteLinks(w http.ResponseWriter, r *http.Request) {
	// A link is a credential: only a signed-in session sees or mints one, never an API key or
	// an agent's turn token.
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	if !s.requireWorkspaceAdmin(w, r, p, wsID, "see invite links") {
		return
	}
	rows, err := s.db.ListWorkspaceInviteLinks(r.Context(), wsID)
	if err != nil {
		handleDBError(w, err, "list invite links failed")
		return
	}
	out := make([]inviteLinkDTO, 0, len(rows))
	for _, l := range rows {
		out = append(out, s.toInviteLinkDTO(r, l))
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateWorkspaceInviteLink(w http.ResponseWriter, r *http.Request) {
	// A link is a credential: only a signed-in session sees or mints one, never an API key or
	// an agent's turn token.
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	if !s.requireWorkspaceAdmin(w, r, p, wsID, "create invite links") {
		return
	}
	var in struct {
		Role          string `json:"role"`
		ExpiresInDays *int   `json:"expiresInDays"`
		MaxUses       *int   `json:"maxUses"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = "member"
	}
	if role != "member" && role != "admin" {
		writeError(w, http.StatusBadRequest, "validation_error", "role must be member or admin")
		return
	}
	days := inviteLinkDefaultDays
	if in.ExpiresInDays != nil {
		days = *in.ExpiresInDays
	}
	if days < 1 || days > inviteLinkMaxDays {
		writeError(w, http.StatusBadRequest, "validation_error", "expiresInDays must be between 1 and "+strconv.Itoa(inviteLinkMaxDays))
		return
	}
	var maxUses *int
	if in.MaxUses != nil && *in.MaxUses != 0 {
		if *in.MaxUses < 1 || *in.MaxUses > inviteLinkMaxUsesLimit {
			writeError(w, http.StatusBadRequest, "validation_error", "maxUses must be between 1 and "+strconv.Itoa(inviteLinkMaxUsesLimit))
			return
		}
		n := *in.MaxUses
		maxUses = &n
	}
	token, err := newInviteLinkToken()
	if err != nil {
		handleDBError(w, err, "")
		return
	}
	link, err := s.db.CreateWorkspaceInviteLink(r.Context(), db.WorkspaceInviteLinkRow{
		WorkspaceID: wsID, Role: role, TokenHash: auth.HashSecret(token), CreatedByUserID: p.UserID,
		ExpiresAt: time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour), MaxUses: maxUses,
	}, token)
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "too_many_invite_links",
			"this workspace has "+strconv.Itoa(db.MaxActiveInviteLinks)+" active invite links; revoke one first")
		return
	}
	if err != nil {
		handleDBError(w, err, "create invite link failed")
		return
	}
	s.membersChanged(wsID)
	// Inviting people makes a personal workspace a team, as an email invitation does.
	teamKind := "team"
	_, _ = s.db.UpdateWorkspace(r.Context(), wsID, db.WorkspacePatch{Kind: &teamKind})
	s.auditInviteLink(r, p, wsID, "invite_link.create", link.ID, map[string]any{"role": role, "days": days, "maxUses": maxUses})
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusCreated, s.toInviteLinkDTO(r, link))
}

func (s *Server) handleRevokeWorkspaceInviteLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	wsID := strings.TrimSpace(chi.URLParam(r, "id"))
	linkID := strings.TrimSpace(chi.URLParam(r, "linkId"))
	if !s.requireWorkspaceAdmin(w, r, p, wsID, "revoke invite links") {
		return
	}
	if err := s.db.RevokeWorkspaceInviteLink(r.Context(), wsID, linkID); err != nil {
		handleDBError(w, err, "invite link not found")
		return
	}
	s.auditInviteLink(r, p, wsID, "invite_link.revoke", linkID, nil)
	w.WriteHeader(http.StatusNoContent)
}

// readInviteLinkToken decodes {token} from the body; false (after a 404) when it isn't one.
func readInviteLinkToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return "", false
	}
	tok := strings.TrimSpace(in.Token)
	if !validInviteLinkToken(tok) {
		writeInviteLinkError(w, db.ErrNotFound)
		return "", false
	}
	return tok, true
}

// writeInviteLinkError answers the link errors people can act on; anything else is a 500.
func writeInviteLinkError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "invite_link_invalid", "This invite link is invalid or was revoked.")
	case errors.Is(err, db.ErrInviteLinkExpired):
		writeError(w, http.StatusGone, "invite_link_expired", "This invite link has expired.")
	case errors.Is(err, db.ErrInviteLinkUsedUp):
		writeError(w, http.StatusGone, "invite_link_used_up", "This invite link has been used as many times as it allows.")
	case errors.Is(err, db.ErrInviteLinkRemovedMember):
		writeError(w, http.StatusForbidden, "invite_link_removed",
			"You were removed from this workspace, so this link no longer works for you. Ask an admin for a new one.")
	default:
		handleDBError(w, err, "")
	}
}

// allowInviteLinkAttempt counts one lookup or accept for the caller and their address in fixed
// windows; false after a 429. A counter failure lets the request through.
func (s *Server) allowInviteLinkAttempt(w http.ResponseWriter, r *http.Request, p auth.Principal, kind string, perUser, perIP int64) bool {
	counters := s.kvCounters()
	if counters == nil {
		return true
	}
	now := time.Now().Unix()
	win := int64(inviteLinkLimitWindow / time.Second)
	window := strconv.FormatInt(now/win, 10)
	retry := int((now/win+1)*win - now)
	if retry < 1 {
		retry = 1
	}
	check := func(key string, limit int64) bool {
		n, err := counters.Incr(r.Context(), "ratelimit:invitelink:"+kind+":"+key+":"+window, inviteLinkLimitWindow)
		return err != nil || n <= limit
	}
	if !check("user:"+p.UserID, perUser) || !check("ip:"+s.clientIP(r), perIP) {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many tries with invite links. Wait a few minutes and try again.")
		return false
	}
	return true
}

func (s *Server) handleLookupInviteLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	if !s.allowInviteLinkAttempt(w, r, p, "lookup", inviteLinkLookupPerUser, inviteLinkLookupPerIP) {
		return
	}
	tok, ok := readInviteLinkToken(w, r)
	if !ok {
		return
	}
	check, err := s.db.CheckWorkspaceInviteLink(r.Context(), auth.HashSecret(tok), p.UserID)
	if err != nil {
		writeInviteLinkError(w, err)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, toInviteLinkInfo(check))
}

func (s *Server) handleAcceptInviteLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireInteractiveHuman(w, r)
	if !ok || s.db == nil {
		return
	}
	if !s.allowInviteLinkAttempt(w, r, p, "accept", inviteLinkAcceptPerUser, inviteLinkAcceptPerIP) {
		return
	}
	tok, ok := readInviteLinkToken(w, r)
	if !ok {
		return
	}
	check, err := s.db.AcceptWorkspaceInviteLink(r.Context(), auth.HashSecret(tok), p.UserID)
	if err != nil {
		if errors.Is(err, db.ErrInviteLinkRemovedMember) {
			s.auditInviteLinkDenied(r, p, check.Link.WorkspaceID, "removed member")
		}
		writeInviteLinkError(w, err)
		return
	}
	// Joining (or opening a team you're already in) moves the session there, like accepting an
	// email invitation (TON-118: a browser session gets a new token).
	s.rotateSessionForWorkspace(w, r, p, check.Link.WorkspaceID)
	_ = s.db.SetUserDefaultWorkspace(r.Context(), p.UserID, check.Link.WorkspaceID)
	out := toInviteLinkInfo(check)
	out.Joined = !check.AlreadyMember
	if out.Joined {
		s.membersChanged(check.Link.WorkspaceID)
		s.auditInviteLink(r, p, check.Link.WorkspaceID, "invite_link.accept", check.Link.ID, map[string]any{"role": check.Link.Role})
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) auditInviteLink(_ *http.Request, p auth.Principal, wsID, action, linkID string, detail map[string]any) {
	if s.telemetry == nil {
		return
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: wsID, ActorKind: string(p.Kind), ActorID: p.UserID,
		Action: action, Resource: "invite_link:" + linkID, Outcome: "allowed", Detail: detail,
	})
}

func (s *Server) auditInviteLinkDenied(_ *http.Request, p auth.Principal, wsID, reason string) {
	if s.telemetry == nil {
		return
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: wsID, ActorKind: string(p.Kind), ActorID: p.UserID,
		Action: "invite_link.accept", Resource: "user:" + p.UserID, Outcome: "denied", Detail: map[string]any{"reason": reason},
	})
}
