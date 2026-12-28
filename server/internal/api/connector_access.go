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

// errNotCaptain is returned when a connector would be attached to a thread that is not a
// captain (bot). Only captains can be connected to Lark or GitHub: plain threads, crew threads
// and subagents never receive chat-app messages directly.
type errNotCaptain struct{ threadID string }

func (e errNotCaptain) Error() string {
	return "only captains can be connected to a chat app: thread " + e.threadID + " is not a captain (bot)"
}

// errNotConnectorAgent is returned when a bot-scoped connector would be bound to a regular
// sidebar captain (captain_kind = ”) instead of a managed connector agent (captain_kind = 'connector').
type errNotConnectorAgent struct{ threadID string }

func (e errNotConnectorAgent) Error() string {
	return "connectors must be bound to a managed connector agent, not a regular captain"
}

// errBotNotFound is returned when botID does not exist, belongs to another workspace, or is a
// private thread the caller cannot access (TON-290).
type errBotNotFound struct{ botID string }

func (e errBotNotFound) Error() string {
	return "bot " + e.botID + " not found"
}

// validateBot checks that botID is an existing captain (bot) thread in workspaceID.
func (s *Server) validateBot(ctx context.Context, workspaceID, botID string) error {
	t, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return errBotNotFound{botID: botID}
		}
		return err
	}
	if workspaceID != "" && t.WorkspaceID != workspaceID {
		return errBotNotFound{botID: botID}
	}
	if !t.IsCaptain {
		return errNotCaptain{threadID: botID}
	}
	return nil
}

// validateBotForCaller checks that botID is an existing captain (bot) thread in workspaceID that
// caller p may access (TON-290). Missing, cross-workspace, and inaccessible private threads all
// return errBotNotFound so private bot IDs cannot be probed or hijacked.
func (s *Server) validateBotForCaller(ctx context.Context, p auth.Principal, workspaceID, botID string) error {
	t, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return errBotNotFound{botID: botID}
		}
		return err
	}
	if (workspaceID != "" && t.WorkspaceID != workspaceID) || !s.canAccessThread(p, t) {
		return errBotNotFound{botID: botID}
	}
	if !t.IsCaptain {
		return errNotCaptain{threadID: botID}
	}
	return nil
}

// validateConnectorAgent checks that botID is an existing managed connector agent
// (IsCaptain && CaptainKind == "connector") in workspaceID.
func (s *Server) validateConnectorAgent(ctx context.Context, workspaceID, botID string) error {
	t, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return errBotNotFound{botID: botID}
		}
		return err
	}
	if workspaceID != "" && t.WorkspaceID != workspaceID {
		return errBotNotFound{botID: botID}
	}
	if !t.IsCaptain {
		return errNotCaptain{threadID: botID}
	}
	if protocol.IsWorkstream(t) {
		return errWorkstreamUsesWorkspaceLarkBot
	}
	if !protocol.IsConnectorAgent(t) {
		return errNotConnectorAgent{threadID: botID}
	}
	return nil
}

// validateConnectorAgentForCaller checks that botID is an existing managed connector agent in
// workspaceID that caller p may access. Missing, cross-workspace, and inaccessible private threads
// return errBotNotFound so private IDs cannot be probed or hijacked.
func (s *Server) validateConnectorAgentForCaller(ctx context.Context, p auth.Principal, workspaceID, botID string) error {
	t, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return errBotNotFound{botID: botID}
		}
		return err
	}
	if (workspaceID != "" && t.WorkspaceID != workspaceID) || !s.canAccessThread(p, t) {
		return errBotNotFound{botID: botID}
	}
	if !t.IsCaptain {
		return errNotCaptain{threadID: botID}
	}
	if protocol.IsWorkstream(t) {
		return errWorkstreamUsesWorkspaceLarkBot
	}
	if !protocol.IsConnectorAgent(t) {
		return errNotConnectorAgent{threadID: botID}
	}
	return nil
}

// writeBotValidationError maps validateBot / validateBotForCaller / validateConnectorAgent errors to 4xx responses.
func writeBotValidationError(w http.ResponseWriter, err error) {
	var nf errBotNotFound
	if errors.As(err, &nf) {
		writeError(w, http.StatusNotFound, "not_found", nf.Error())
		return
	}
	var nc errNotCaptain
	if errors.As(err, &nc) {
		writeError(w, http.StatusUnprocessableEntity, "not_a_captain", err.Error())
		return
	}
	if errors.Is(err, errWorkstreamUsesWorkspaceLarkBot) {
		writeError(w, http.StatusConflict, "workstream_uses_workspace_lark_bot", err.Error())
		return
	}
	var nca errNotConnectorAgent
	if errors.As(err, &nca) {
		writeError(w, http.StatusUnprocessableEntity, "not_a_connector_agent", nca.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "validation_error", err.Error())
}

// canAccessConnector reports whether p may see connector c (TON-290):
//   - workspace-level Workstreams Lark bots are visible to workspace members (not turn tokens);
//   - bot-scoped connectors require canAccessThread on c.BotID (404 otherwise, including for
//     non-member workspace admins on private captains/workstreams).
func (s *Server) canAccessConnector(ctx context.Context, p auth.Principal, c protocol.Connector) bool {
	if !s.inCallerWorkspace(p, c.WorkspaceID) {
		return false
	}
	if c.IsWorkstreamsScope() {
		return p.Kind != auth.PrincipalTurn
	}
	botID := strings.TrimSpace(c.BotID)
	if botID == "" || s.db == nil {
		return false
	}
	bot, err := s.db.GetThread(ctx, botID)
	if err != nil || bot.WorkspaceID != c.WorkspaceID {
		return false
	}
	return s.canAccessThread(p, bot)
}

// loadAccessibleConnector loads connector {id} for the caller, writing 404 unless it belongs to
// the caller's workspace and the caller may access its owning bot (TON-290).
func (s *Server) loadAccessibleConnector(w http.ResponseWriter, r *http.Request, id string) (protocol.Connector, bool) {
	c, err := s.db.GetConnector(r.Context(), id)
	if err != nil || c.WorkspaceID != s.callerWorkspaceID(r) || !s.canAccessConnector(r.Context(), auth.FromContext(r.Context()), c) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return protocol.Connector{}, false
	}
	return c, true
}

// canManageConnectorThread reports whether p may manage connectors attached to bot (TON-90, TON-290):
// workspace owners/admins who have access to bot, and the captain's owner. Excluded workspace admins
// who cannot access a private captain/workstream return false. Turn tokens never manage.
func (s *Server) canManageConnectorThread(p auth.Principal, bot protocol.Thread) bool {
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		return true
	case auth.PrincipalAnonymous:
		return s.cfg.AuthMode != "jwt"
	case auth.PrincipalUser:
	default:
		return false
	}
	if !s.canAccessThread(p, bot) {
		return false
	}
	if p.Role.AtLeast(auth.RoleAdmin) {
		return true
	}
	uid := strings.TrimSpace(p.UserID)
	return uid != "" && bot.CreatedByUserID != "" && bot.CreatedByUserID == uid
}

// canManageConnector reports whether the caller may connect, change, pause or disconnect a
// captain's chat-app bot (TON-90, TON-290), or (when botID is empty) the workspace-level
// Workstreams Lark bot. Turn tokens never manage.
func (s *Server) canManageConnector(ctx context.Context, p auth.Principal, botID string) bool {
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		return true
	case auth.PrincipalAnonymous:
		return s.cfg.AuthMode != "jwt"
	case auth.PrincipalUser:
	default:
		return false
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return p.Role.AtLeast(auth.RoleAdmin)
	}
	if s.db == nil {
		return false
	}
	bot, err := s.db.GetThread(ctx, botID)
	if err != nil {
		return false
	}
	return s.canManageConnectorThread(p, bot)
}

// requireConnectorManager writes 403 unless the caller may manage connectors of botID.
func (s *Server) requireConnectorManager(w http.ResponseWriter, r *http.Request, botID string) bool {
	if s.canManageConnector(r.Context(), auth.FromContext(r.Context()), botID) {
		return true
	}
	msg := "Only workspace owners and admins, or the captain's owner, can manage its chat connections"
	if strings.TrimSpace(botID) == "" {
		msg = "Only workspace owners and admins can manage the workspace Workstreams Lark bot"
	}
	writeError(w, http.StatusForbidden, "forbidden", msg)
	return false
}
