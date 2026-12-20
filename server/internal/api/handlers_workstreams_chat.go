package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Workstreams Lark integration (TON-242):
//
// Each workspace owns at most ONE user-created Lark bot for Workstreams (connectors.scope =
// 'workstreams', bot_id IS NULL). Each Workstream binds at most ONE existing Lark group 1:1 in
// chat_bindings (UNIQUE(thread_id) and UNIQUE(connector_id, external_chat_id)).

var (
	errWorkstreamUsesWorkspaceLarkBot = errors.New("Workstreams share one workspace-level Lark bot. Connect it on the Workstreams page, then bind a group to this workstream.")
	errWorkspaceWorkstreamsLarkExists = errors.New("This workspace already has a Lark bot for Workstreams. Edit or disconnect it before connecting another.")
)

func effectiveConnectorStatus(c protocol.Connector) string {
	if !c.Enabled {
		return protocol.ConnectorStatusDisabled
	}
	return c.Status
}

func connectorBotDisplayName(c protocol.Connector) string {
	if c.Lark != nil {
		return firstNonBlank(c.Lark.BotName, c.Name)
	}
	return c.Name
}

func (s *Server) workspaceWorkstreamsLarkBot(ctx context.Context, workspaceID string) (protocol.Connector, bool, error) {
	if s.db == nil {
		return protocol.Connector{}, false, nil
	}
	c, err := s.db.GetWorkstreamsLarkConnector(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return protocol.Connector{}, false, nil
		}
		return protocol.Connector{}, false, err
	}
	return c, true, nil
}

// checkWorkspaceWorkstreamsLarkSlot enforces at most ONE workspace-level Workstreams Lark bot per workspace.
func (s *Server) checkWorkspaceWorkstreamsLarkSlot(ctx context.Context, workspaceID, excludeConnectorID string) error {
	c, found, err := s.workspaceWorkstreamsLarkBot(ctx, workspaceID)
	if err != nil {
		return err
	}
	if found && c.ID != excludeConnectorID {
		return errWorkspaceWorkstreamsLarkExists
	}
	return nil
}

// checkBotConnectorNotWorkstreamLark rejects attaching a per-bot Lark connector directly to a Workstream.
func (s *Server) checkBotConnectorNotWorkstreamLark(ctx context.Context, botID string) error {
	th, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	if protocol.IsWorkstream(th) {
		return errWorkstreamUsesWorkspaceLarkBot
	}
	return nil
}

// workstreamChatBinding implements WorkstreamChatFunc for GET /api/workstreams/{id}.
func (s *Server) workstreamChatBinding(ctx context.Context, th protocol.Thread) *protocol.WorkstreamChatBinding {
	if s.connectors == nil || s.db == nil {
		return nil
	}
	out := &protocol.WorkstreamChatBinding{Available: true}
	if wsBot, found, err := s.workspaceWorkstreamsLarkBot(ctx, th.WorkspaceID); err == nil && found {
		out.Provider = string(wsBot.Kind)
		out.ConnectorID = wsBot.ID
		out.Status = effectiveConnectorStatus(wsBot)
		out.BotName = connectorBotDisplayName(wsBot)
	}
	if b, err := s.db.GetChatBindingByThread(ctx, th.ID); err == nil {
		out.Provider = string(b.Provider)
		out.ConnectorID = b.ConnectorID
		out.ExternalChatID = b.ExternalChatID
		out.Name = firstNonBlank(b.ExternalChatName, b.ExternalChatID)
		if c, cerr := s.db.GetConnector(ctx, b.ConnectorID); cerr == nil {
			out.Status = effectiveConnectorStatus(c)
			out.BotName = connectorBotDisplayName(c)
		}
	}
	return out
}

// attachWorkstreamCardsChat populates Chat on GET /api/workstreams cards in two fixed queries (no N+1).
func (s *Server) attachWorkstreamCardsChat(ctx context.Context, workspaceID string, cards []protocol.WorkstreamCard) {
	if s.connectors == nil || s.db == nil || len(cards) == 0 {
		return
	}
	wsBot, hasBot, _ := s.workspaceWorkstreamsLarkBot(ctx, workspaceID)
	bindings, err := s.db.ListChatBindings(ctx, workspaceID)
	byThread := make(map[string]protocol.ChatBinding, len(bindings))
	if err == nil {
		for _, b := range bindings {
			byThread[b.ThreadID] = b
		}
	}
	for i := range cards {
		out := &protocol.WorkstreamChatBinding{Available: true}
		if hasBot {
			out.Provider = string(wsBot.Kind)
			out.ConnectorID = wsBot.ID
			out.Status = effectiveConnectorStatus(wsBot)
			out.BotName = connectorBotDisplayName(wsBot)
		}
		if b, ok := byThread[cards[i].ID]; ok {
			out.Provider = string(b.Provider)
			out.ConnectorID = b.ConnectorID
			out.ExternalChatID = b.ExternalChatID
			out.Name = firstNonBlank(b.ExternalChatName, b.ExternalChatID)
		}
		cards[i].Chat = out
	}
}

// annotateConnectorGroups marks groups already bound to a workstream, redacting names of private
// workstreams the caller cannot access.
func (s *Server) annotateConnectorGroups(ctx context.Context, p auth.Principal, connectorID string, groups []protocol.ChatGroup) []protocol.ChatGroup {
	if s.db == nil || len(groups) == 0 {
		return groups
	}
	bindings, err := s.db.ListChatBindingsByConnector(ctx, connectorID)
	if err != nil || len(bindings) == 0 {
		return groups
	}
	byChat := make(map[string]protocol.ChatBinding, len(bindings))
	for _, b := range bindings {
		byChat[b.ExternalChatID] = b
	}
	out := make([]protocol.ChatGroup, len(groups))
	copy(out, groups)
	for i := range out {
		b, ok := byChat[out[i].ChatID]
		if !ok {
			continue
		}
		out[i].Bound = true
		if th, terr := s.db.GetThread(ctx, b.ThreadID); terr == nil && s.canAccessThread(p, th) {
			out[i].BoundWorkstreamID = th.ID
			out[i].BoundWorkstreamName = th.Title
		}
	}
	return out
}

func (s *Server) chatGroupAlreadyBoundMessage(ctx context.Context, p auth.Principal, connectorID, chatID string) string {
	if b, err := s.db.GetChatBindingByConnectorAndChat(ctx, connectorID, chatID); err == nil {
		if th, terr := s.db.GetThread(ctx, b.ThreadID); terr == nil && s.canAccessThread(p, th) && strings.TrimSpace(th.Title) != "" {
			return "This Lark group is already bound to workstream \"" + strings.TrimSpace(th.Title) + "\". Unbind it there first, or choose another group."
		}
	}
	return "This Lark group is already bound to another workstream. Unbind it there first, or choose another group."
}

// GET /api/workstreams/{id}/chat-binding
func (s *Server) handleGetWorkstreamChatBinding(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, "connectors_unavailable", "connectors are not running on this server")
		return
	}
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.workstreamChatBinding(r.Context(), th))
}

// PUT /api/workstreams/{id}/chat-binding {connectorId?, externalChatId, externalChatName?}
func (s *Server) handlePutWorkstreamChatBinding(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, "connectors_unavailable", "connectors are not running on this server")
		return
	}
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	if !s.requireConnectorManager(w, r, th.ID) {
		return
	}
	var in struct {
		ConnectorID      string `json:"connectorId"`
		ExternalChatID   string `json:"externalChatId"`
		ExternalChatName string `json:"externalChatName"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	chatID := strings.TrimSpace(in.ExternalChatID)
	if chatID == "" || !strings.HasPrefix(chatID, "oc_") || strings.ContainsAny(chatID, " \t\r\n") {
		writeError(w, http.StatusBadRequest, "validation_error", "externalChatId must be a Lark group chat id (oc_…)")
		return
	}
	ctx := r.Context()
	wsBot, found, err := s.workspaceWorkstreamsLarkBot(ctx, th.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusConflict, "connector_required", "Connect a workspace Lark bot on the Workstreams page before binding a group.")
		return
	}
	if cid := strings.TrimSpace(in.ConnectorID); cid != "" && cid != wsBot.ID {
		writeError(w, http.StatusBadRequest, "validation_error", "connectorId must name the workspace Workstreams Lark bot")
		return
	}

	chatName := strings.TrimSpace(in.ExternalChatName)
	if chatName == "" && wsBot.Enabled {
		// Best-effort lookup of the group's display name if the bot has im:chat:readonly.
		lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if groups, gerr := s.connectors.ListGroups(lctx, wsBot.ID); gerr == nil {
			for _, g := range groups {
				if g.ChatID == chatID && strings.TrimSpace(g.Name) != "" {
					chatName = strings.TrimSpace(g.Name)
					break
				}
			}
		}
		cancel()
	}

	if _, err := s.db.UpsertChatBinding(ctx, protocol.ChatBinding{
		WorkspaceID:      th.WorkspaceID,
		ThreadID:         th.ID,
		ConnectorID:      wsBot.ID,
		Provider:         wsBot.Kind,
		ExternalChatID:   chatID,
		ExternalChatName: chatName,
	}); err != nil {
		if errors.Is(err, db.ErrChatGroupAlreadyBound) {
			writeError(w, http.StatusConflict, "chat_group_already_bound", s.chatGroupAlreadyBoundMessage(ctx, auth.FromContext(ctx), wsBot.ID, chatID))
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: th.WorkspaceID,
			Type:        protocol.ConnectorsUpdatedEvent,
		})
	}
	writeJSON(w, http.StatusOK, s.workstreamChatBinding(ctx, th))
}

// DELETE /api/workstreams/{id}/chat-binding
func (s *Server) handleDeleteWorkstreamChatBinding(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, "connectors_unavailable", "connectors are not running on this server")
		return
	}
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	if !s.requireConnectorManager(w, r, th.ID) {
		return
	}
	ctx := r.Context()
	if err := s.db.DeleteChatBindingByThread(ctx, th.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: th.WorkspaceID,
			Type:        protocol.ConnectorsUpdatedEvent,
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/connectors/{id}/groups: lists the external group chats / channels this connector's bot
// belongs to (used when binding a Workstream to one Lark group).
func (s *Server) handleListConnectorGroups(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, "connectors_unavailable", "connectors are not running on this server")
		return
	}
	id := chi.URLParam(r, "id")
	cur, err := s.db.GetConnector(r.Context(), id)
	if err != nil || cur.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return
	}
	p := auth.FromContext(r.Context())
	if cur.IsWorkstreamsScope() {
		if _, ok := s.requireHumanActor(w, r); !ok {
			return
		}
		if !s.canManageConnector(r.Context(), p, "") {
			owns, oerr := s.db.UserOwnsWorkstream(r.Context(), cur.WorkspaceID, p.UserID)
			if oerr != nil || !owns {
				writeError(w, http.StatusForbidden, "forbidden", "Only workspace owners, admins, or a workstream owner can list workspace Lark groups")
				return
			}
		}
	} else if !s.requireConnectorManager(w, r, cur.BotID) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	groups, err := s.connectors.ListGroups(ctx, cur.ID)
	if err != nil {
		if errors.Is(err, connectors.ErrLarkChatScope) {
			detail := "Grant im:chat:readonly to list the bot's Lark groups, or paste a group chat ID (oc_…) directly."
			payload := map[string]any{
				"code":    "missing_scope",
				"error":   detail,
				"message": detail,
			}
			if cur.Lark != nil && cur.Lark.AppID != "" {
				payload["scopesUrl"] = connectors.LarkScopeGrantURL(cur.Lark.Domain, cur.Lark.AppID, connectors.LarkProfileScopes)
			}
			writeJSON(w, http.StatusConflict, payload)
			return
		}
		writeError(w, http.StatusBadGateway, "list_groups_failed", err.Error())
		return
	}
	if groups == nil {
		groups = []protocol.ChatGroup{}
	}
	if cur.IsWorkstreamsScope() {
		groups = s.annotateConnectorGroups(r.Context(), p, cur.ID, groups)
	}
	writeJSON(w, http.StatusOK, groups)
}
