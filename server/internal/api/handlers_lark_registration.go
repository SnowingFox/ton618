package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// QR setup of a Feishu/Lark bot (RFC 8628 device flow against accounts.feishu.cn /
// accounts.larksuite.com). The caller scans the QR in Feishu, Feishu creates a bot app they own,
// and the server turns its credentials into a lark connector routed to the chosen ton618 bot.
// Sessions live in this process and are visible only to the user and workspace that opened them.

// larkRegistrarFor returns the server's registrar, building it on first use.
func (s *Server) larkRegistrarFor() *connectors.LarkRegistrar {
	s.larkRegOnce.Do(func() {
		if s.larkRegistrar != nil {
			return
		}
		cfg := connectors.LarkRegistrarConfig{}
		if s.connectors != nil {
			cfg.NewLarkAPI = s.connectors.NewLarkAPI
		}
		s.larkRegistrar = connectors.NewLarkRegistrar(cfg)
	})
	return s.larkRegistrar
}

// POST /api/connectors/lark/register {region, botId, name?} → LarkRegistrationSession (pending, with qrUrl).
func (s *Server) handleBeginLarkRegistration(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return
	}
	if p.APIKeyID != "" {
		// The QR is scanned by a person in front of this UI; keys and agents set up bots manually.
		writeError(w, http.StatusForbidden, "forbidden", "Feishu bot setup by QR needs a signed-in session, not an API key")
		return
	}
	var in protocol.LarkRegistrationInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	region := strings.ToLower(strings.TrimSpace(in.Region))
	if region == "" {
		region = connectors.LarkRegionFeishu
	}
	if region != connectors.LarkRegionFeishu && region != connectors.LarkRegionLark {
		writeError(w, http.StatusBadRequest, "validation_error", `region must be "feishu" or "lark"`)
		return
	}
	workspaceID, userID := s.callerWorkspaceID(r), s.callerUserID(r)
	scope := protocol.ConnectorScope(strings.ToLower(strings.TrimSpace(string(in.Scope))))
	if scope == "" {
		scope = protocol.ConnectorScopeBot
	}
	if scope != protocol.ConnectorScopeBot && scope != protocol.ConnectorScopeWorkstreams {
		writeError(w, http.StatusBadRequest, "validation_error", `scope must be "bot" or "workstreams"`)
		return
	}
	botID := strings.TrimSpace(in.BotID)
	name := strings.TrimSpace(in.Name)
	var namePreset string
	if scope == protocol.ConnectorScopeWorkstreams {
		if botID != "" {
			writeError(w, http.StatusBadRequest, "validation_error", "botId must be empty when scope is workstreams")
			return
		}
		if !s.requireConnectorManager(w, r, "") {
			return
		}
		if err := s.checkWorkspaceWorkstreamsLarkSlot(r.Context(), workspaceID, ""); err != nil {
			if errors.Is(err, errWorkspaceWorkstreamsLarkExists) {
				writeError(w, http.StatusConflict, "workspace_workstreams_lark_exists", err.Error())
				return
			}
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		namePreset = connectors.LarkBotNamePreset(firstNonBlank(name, "Workstreams"))
	} else {
		if botID == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "botId is required")
			return
		}
		bot, err := s.db.GetThread(r.Context(), botID)
		if err != nil || bot.WorkspaceID != workspaceID || !s.canAccessThread(p, bot) {
			writeError(w, http.StatusBadRequest, "validation_error", "bot "+botID+" not found")
			return
		}
		if !bot.IsCaptain {
			writeBotValidationError(w, errNotCaptain{threadID: botID})
			return
		}
		if !s.requireConnectorManager(w, r, botID) {
			return
		}
		if protocol.IsWorkstream(bot) {
			writeError(w, http.StatusConflict, "workstream_uses_workspace_lark_bot", errWorkstreamUsesWorkspaceLarkBot.Error())
			return
		}
		if !protocol.IsConnectorAgent(bot) {
			writeBotValidationError(w, errNotConnectorAgent{threadID: botID})
			return
		}
		namePreset = connectors.LarkBotNamePreset(firstNonBlank(name, bot.Title))
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	view, err := s.larkRegistrarFor().Begin(ctx, connectors.LarkRegistrationRequest{
		WorkspaceID: workspaceID,
		UserID:      userID,
		BotID:       botID,
		Scope:       scope,
		Region:      region,
		NamePreset:  namePreset,
		Finish: func(ctx context.Context, res connectors.LarkRegistrationResult) (string, error) {
			return s.saveRegisteredLarkConnector(ctx, workspaceID, userID, scope, botID, name, res)
		},
		// Clients refetch open setup sessions on connectors.updated, so the QR dialog flips to
		// Connected (or the failure) at once instead of on its next poll.
		OnDone: func(connectors.LarkRegistrationView) {
			if s.realtimeHub != nil {
				s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: protocol.ConnectorsUpdatedEvent, WorkspaceID: workspaceID})
			}
		},
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "lark_unreachable", "Could not start Feishu bot setup: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.larkRegistrationJSON(r.Context(), view))
}

// GET /api/connectors/lark/register/{sessionId} → LarkRegistrationSession.
func (s *Server) handleGetLarkRegistration(w http.ResponseWriter, r *http.Request) {
	view, ok := s.larkRegistrarFor().Get(chi.URLParam(r, "sessionId"), s.callerWorkspaceID(r), s.callerUserID(r))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "setup session not found")
		return
	}
	writeJSON(w, http.StatusOK, s.larkRegistrationJSON(r.Context(), view))
}

// DELETE /api/connectors/lark/register/{sessionId} stops polling and forgets the session.
func (s *Server) handleCancelLarkRegistration(w http.ResponseWriter, r *http.Request) {
	if !s.larkRegistrarFor().Cancel(chi.URLParam(r, "sessionId"), s.callerWorkspaceID(r), s.callerUserID(r)) {
		writeError(w, http.StatusNotFound, "not_found", "setup session not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) larkRegistrationJSON(ctx context.Context, v connectors.LarkRegistrationView) protocol.LarkRegistrationSession {
	out := protocol.LarkRegistrationSession{
		SessionID:       v.ID,
		Status:          v.Status,
		Reason:          v.Reason,
		Message:         v.Message,
		Region:          v.Region,
		BotID:           v.BotID,
		Scope:           v.Scope,
		QRURL:           v.QRURL,
		ExpiresAt:       v.ExpiresAt.UTC().Format(time.RFC3339),
		Interval:        int((v.Interval + time.Second - 1) / time.Second),
		AppID:           v.AppID,
		BotName:         v.BotName,
		InstallerOpenID: v.InstallerOpenID,
	}
	if v.AppID != "" {
		out.ConsoleURL = connectors.LarkConsoleURL(v.Region, v.AppID)
	}
	if v.ConnectorID != "" {
		if c, err := s.db.GetConnector(ctx, v.ConnectorID); err == nil && c.WorkspaceID == v.WorkspaceID {
			masked := c.Masked()
			out.Connector = &masked
		}
	}
	return out
}

// saveRegisteredLarkConnector stores the bot Feishu just created as a lark connector, the same way
// POST /api/connectors does. The person who scanned is linked to the signed-in ton618 user, so
// they can talk to the bot at once; everyone else links their own account on first message.
// Scanning again for an app that already has a connector in this workspace refreshes that
// connector (Feishu rotates the secret) instead of adding a second one, and starts waiting for a
// first message again.
func (s *Server) saveRegisteredLarkConnector(ctx context.Context, workspaceID, userID string, scope protocol.ConnectorScope, botID, name string, res connectors.LarkRegistrationResult) (string, error) {
	if scope == "" {
		scope = protocol.ConnectorScopeBot
	}
	if scope == protocol.ConnectorScopeWorkstreams && s.cfg.AuthMode == "jwt" {
		if role, err := s.db.GetWorkspaceMemberRole(ctx, workspaceID, strings.TrimSpace(userID)); err != nil || !auth.Role(role).AtLeast(auth.RoleAdmin) {
			return "", errors.New("only workspace owners and admins can manage the workspace Workstreams Lark bot")
		}
	}
	if scope == protocol.ConnectorScopeBot {
		if err := s.validateBot(ctx, workspaceID, botID); err != nil {
			return "", err
		}
		if !s.userCanManageBot(ctx, workspaceID, userID, botID) {
			return "", errors.New("you don't have permission to manage connectors for this captain")
		}
		if err := s.validateConnectorAgent(ctx, workspaceID, botID); err != nil {
			return "", err
		}
	}
	existing, err := s.db.ListConnectors(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	linkInstaller := func(connectorID string) {
		if res.InstallerOpenID == "" || userID == "" {
			return
		}
		if err := s.db.LinkConnectorIdentity(ctx, connectorID, res.InstallerOpenID, "", userID); err != nil {
			log.Printf("lark registration: link installer: %s", errkind.Of(err))
		}
	}
	for _, c := range existing {
		if c.Kind != protocol.ConnectorKindLark || c.Lark == nil || c.Lark.AppID != res.AppID {
			continue
		}
		if c.Scope != scope {
			return "", errors.New("this Lark app is already connected with a different scope; disconnect it first")
		}
		prevBotID := c.BotID
		if scope == protocol.ConnectorScopeBot && prevBotID != botID {
			if !s.userCanManageBot(ctx, workspaceID, userID, prevBotID) {
				return "", errors.New("this Lark app is already connected to another captain you don't manage")
			}
			if err := s.checkConnectorRebindAudience(ctx, workspaceID, c.ID, prevBotID, botID); err != nil {
				return "", err
			}
		}
		c.BotID = botID
		c.Enabled = true
		c.Lark.AppSecret = res.AppSecret
		c.Lark.Domain = res.Region
		c.Lark.InstallerOpenID = firstNonBlank(res.InstallerOpenID, c.Lark.InstallerOpenID)
		c.Lark.BotName = firstNonBlank(res.BotName, c.Lark.BotName)
		c.Lark.CreatedVia = "qr"
		updated, err := s.db.UpdateConnector(ctx, c)
		if err != nil {
			return "", err
		}
		linkInstaller(updated.ID)
		_ = s.db.ResetConnectorFirstMessage(ctx, updated.ID)
		s.reloadConnector(updated.ID)
		return updated.ID, nil
	}

	if scope == protocol.ConnectorScopeWorkstreams {
		if err := s.checkWorkspaceWorkstreamsLarkSlot(ctx, workspaceID, ""); err != nil {
			return "", err
		}
	}
	allowed := []string{}
	enabled := true
	connName := firstNonBlank(name, res.BotName)
	in := connectorInput{Kind: protocol.ConnectorKindLark, Scope: &scope, Name: &connName, BotID: &botID, Enabled: &enabled}
	in.Lark = &larkConnectorInput{AppID: &res.AppID, AppSecret: &res.AppSecret, Domain: &res.Region, AllowedUsers: &allowed}
	c := protocol.Connector{Kind: protocol.ConnectorKindLark, Scope: scope, WorkspaceID: workspaceID, Enabled: true}
	if err := applyConnectorInput(&c, in); err != nil {
		return "", err
	}
	c.Lark.InstallerOpenID = res.InstallerOpenID
	c.Lark.BotName = res.BotName
	c.Lark.CreatedVia = "qr"
	created, err := s.db.CreateConnector(ctx, c)
	if err != nil {
		return "", err
	}
	linkInstaller(created.ID)
	s.reloadConnector(created.ID)
	return created.ID, nil
}

func (s *Server) userCanManageBot(ctx context.Context, workspaceID, userID, botID string) bool {
	if s.cfg.AuthMode != "jwt" {
		return true
	}
	uid := strings.TrimSpace(userID)
	if uid == "" || strings.TrimSpace(botID) == "" {
		return false
	}
	bot, err := s.db.GetThread(ctx, botID)
	if err != nil || (workspaceID != "" && bot.WorkspaceID != workspaceID) {
		return false
	}
	role, err := s.db.GetWorkspaceMemberRole(ctx, workspaceID, uid)
	if err != nil {
		return false
	}
	p := auth.Principal{Kind: auth.PrincipalUser, UserID: uid, WorkspaceID: workspaceID, Role: auth.Role(role)}
	return s.canManageConnectorThread(p, bot)
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
