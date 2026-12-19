package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Workstream single Lark group binding (TON-229).
//
// A Workstream binds at most ONE external chat group (Lark now, Slack later), persisted in
// chat_bindings (UNIQUE(thread_id) and UNIQUE(connector_id, external_chat_id)) and kept in sync
// with connectors.config.boundGroupId so both the Workstream chat-binding endpoints and the
// connector settings UI stay consistent.

var errWorkstreamSingleLark = errors.New("a workstream can bind at most one Lark group; disconnect or update the existing Lark connection first")

// workstreamChatBinding implements WorkstreamChatFunc for GET /api/workstreams/{id}.
func (s *Server) workstreamChatBinding(ctx context.Context, th protocol.Thread) *protocol.WorkstreamChatBinding {
	if s.connectors == nil || s.db == nil {
		return nil
	}
	out := &protocol.WorkstreamChatBinding{Available: true}
	if b, err := s.db.GetChatBindingByThread(ctx, th.ID); err == nil {
		out.Provider = string(b.Provider)
		out.ConnectorID = b.ConnectorID
		out.ExternalChatID = b.ExternalChatID
		out.Name = firstNonBlank(b.ExternalChatName, b.ExternalChatID)
		if c, cerr := s.db.GetConnector(ctx, b.ConnectorID); cerr == nil {
			out.Status = c.Status
			if !c.Enabled {
				out.Status = protocol.ConnectorStatusDisabled
			}
			if c.Lark != nil {
				out.BotName = firstNonBlank(c.Lark.BotName, c.Name)
			} else {
				out.BotName = c.Name
			}
		}
		return out
	}
	// No group bound yet: check whether a Lark connector is already attached to this workstream.
	if list, err := s.db.ListConnectors(ctx, th.WorkspaceID); err == nil {
		for _, c := range list {
			if c.BotID != th.ID || c.Kind != protocol.ConnectorKindLark {
				continue
			}
			out.Provider = string(c.Kind)
			out.ConnectorID = c.ID
			out.Status = c.Status
			if !c.Enabled {
				out.Status = protocol.ConnectorStatusDisabled
			}
			if c.Lark != nil {
				out.BotName = firstNonBlank(c.Lark.BotName, c.Name)
				if gid := strings.TrimSpace(c.Lark.BoundGroupID); gid != "" {
					out.ExternalChatID = gid
					out.Name = firstNonBlank(c.Lark.BoundGroupName, gid)
				}
			} else {
				out.BotName = c.Name
			}
			break
		}
	}
	return out
}

// checkWorkstreamSingleLarkConnector enforces at most ONE Lark connector per Workstream.
// Transient DB errors fail closed rather than silently disabling the check.
func (s *Server) checkWorkstreamSingleLarkConnector(ctx context.Context, workspaceID, botID, excludeConnectorID string) error {
	th, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	if !protocol.IsWorkstream(th) {
		return nil
	}
	list, err := s.db.ListConnectors(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.Kind == protocol.ConnectorKindLark && c.BotID == botID && c.ID != excludeConnectorID {
			return errWorkstreamSingleLark
		}
	}
	return nil
}

// desiredWorkstreamChatBinding computes the chat_bindings mutation needed when saving connector c.
// Returns (deleteOld, newBinding, err); fails closed on transient GetThread errors.
func (s *Server) desiredWorkstreamChatBinding(ctx context.Context, prevBotID string, c protocol.Connector) (bool, *protocol.ChatBinding, error) {
	if c.Kind != protocol.ConnectorKindLark {
		return false, nil, nil
	}
	movedBot := prevBotID != "" && prevBotID != c.BotID
	th, err := s.db.GetThread(ctx, c.BotID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return movedBot, nil, nil
		}
		return false, nil, err
	}
	if !protocol.IsWorkstream(th) {
		return movedBot, nil, nil
	}
	gid := ""
	gname := ""
	if c.Lark != nil {
		gid = strings.TrimSpace(c.Lark.BoundGroupID)
		gname = strings.TrimSpace(c.Lark.BoundGroupName)
	}
	if gid == "" {
		return true, nil, nil
	}
	return movedBot, &protocol.ChatBinding{
		WorkspaceID:      c.WorkspaceID,
		ThreadID:         c.BotID,
		ConnectorID:      c.ID,
		Provider:         c.Kind,
		ExternalChatID:   gid,
		ExternalChatName: gname,
	}, nil
}

// syncWorkstreamChatBinding keeps chat_bindings in sync when a Workstream's Lark connector is
// created via POST /api/connectors. Fails closed on transient DB errors.
func (s *Server) syncWorkstreamChatBinding(ctx context.Context, c protocol.Connector) error {
	deleteOld, bind, err := s.desiredWorkstreamChatBinding(ctx, "", c)
	if err != nil {
		return err
	}
	if deleteOld && bind == nil {
		return s.db.DeleteChatBindingByConnector(ctx, c.ID)
	}
	if bind != nil {
		_, err = s.db.UpsertChatBinding(ctx, *bind)
		return err
	}
	return nil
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
	var conn protocol.Connector
	if cid := strings.TrimSpace(in.ConnectorID); cid != "" {
		c, err := s.db.GetConnector(ctx, cid)
		if err != nil || c.WorkspaceID != th.WorkspaceID || c.BotID != th.ID || c.Kind != protocol.ConnectorKindLark {
			writeError(w, http.StatusBadRequest, "validation_error", "connectorId must name a Lark connector belonging to this workstream")
			return
		}
		conn = c
	} else {
		list, err := s.db.ListConnectors(ctx, th.WorkspaceID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		for _, c := range list {
			if c.BotID == th.ID && c.Kind == protocol.ConnectorKindLark {
				conn = c
				break
			}
		}
		if conn.ID == "" {
			writeError(w, http.StatusConflict, "connector_required", "Connect a Lark bot to this workstream before binding a group")
			return
		}
	}

	chatName := strings.TrimSpace(in.ExternalChatName)
	if chatName == "" && conn.Enabled {
		// Best-effort lookup of the group's display name if the bot has im:chat:readonly.
		lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if groups, err := s.connectors.ListGroups(lctx, conn.ID); err == nil {
			for _, g := range groups {
				if g.ChatID == chatID && strings.TrimSpace(g.Name) != "" {
					chatName = strings.TrimSpace(g.Name)
					break
				}
			}
		}
		cancel()
	}

	if conn.Lark != nil {
		conn.Lark.BoundGroupID = chatID
		conn.Lark.BoundGroupName = chatName
	}
	if _, err := s.db.UpdateConnectorWithChatBinding(ctx, conn, false, &protocol.ChatBinding{
		WorkspaceID:      th.WorkspaceID,
		ThreadID:         th.ID,
		ConnectorID:      conn.ID,
		Provider:         conn.Kind,
		ExternalChatID:   chatID,
		ExternalChatName: chatName,
	}); err != nil {
		if errors.Is(err, db.ErrChatGroupAlreadyBound) {
			writeError(w, http.StatusConflict, "chat_group_already_bound", err.Error())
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
	if err := s.db.ClearWorkstreamChatBinding(ctx, th.WorkspaceID, th.ID); err != nil {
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
