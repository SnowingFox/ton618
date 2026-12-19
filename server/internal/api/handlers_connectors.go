package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// connectorInput is the body of POST /api/connectors and PATCH /api/connectors/{id}.
// On PATCH every field is optional; an empty lark.appSecret keeps the stored secret.
type connectorInput struct {
	Kind    protocol.ConnectorKind `json:"kind"`
	Name    *string                `json:"name"`
	BotID   *string                `json:"botId"`
	Enabled *bool                  `json:"enabled"`
	Lark    *larkConnectorInput    `json:"lark"`
	GitHub  *struct {
		Repos           *[]string `json:"repos"`
		TriggerWord     *string   `json:"triggerWord"`
		AllowedLogins   *[]string `json:"allowedLogins"`
		PollIntervalSec *int      `json:"pollIntervalSec"`
	} `json:"github"`
}

// larkConnectorInput is the lark part of connectorInput.
type larkConnectorInput struct {
	AppID          *string                    `json:"appId"`
	AppSecret      *string                    `json:"appSecret"`
	Domain         *string                    `json:"domain"`
	AllowedUsers   *[]string                  `json:"allowedUsers"`
	Access         *protocol.LarkAccessPolicy `json:"access"`
	BoundGroupID   *string                    `json:"boundGroupId"`
	BoundGroupName *string                    `json:"boundGroupName"`
}

func trimList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[strings.ToLower(v)] {
			continue
		}
		seen[strings.ToLower(v)] = true
		out = append(out, v)
	}
	return out
}

// applyConnectorInput merges in onto c and validates the result.
func applyConnectorInput(c *protocol.Connector, in connectorInput) error {
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.BotID != nil {
		c.BotID = strings.TrimSpace(*in.BotID)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	switch c.Kind {
	case protocol.ConnectorKindLark:
		if c.Lark == nil {
			c.Lark = &protocol.LarkConnectorConfig{Domain: "feishu", AllowedUsers: []string{}}
		}
		if l := in.Lark; l != nil {
			if l.AppID != nil {
				c.Lark.AppID = strings.TrimSpace(*l.AppID)
			}
			if l.AppSecret != nil && strings.TrimSpace(*l.AppSecret) != "" {
				c.Lark.AppSecret = strings.TrimSpace(*l.AppSecret)
			}
			if l.Domain != nil {
				c.Lark.Domain = strings.ToLower(strings.TrimSpace(*l.Domain))
			}
			// allowedUsers ("allowed without linking") is gone (TON-133 L6): everyone links
			// their account and faces the access policy. The field is accepted and ignored.
			c.Lark.AllowedUsers = []string{}
			if l.Access != nil {
				access, err := normalizeLarkAccess(*l.Access)
				if err != nil {
					return err
				}
				c.Lark.Access = &access
			}
			if l.BoundGroupID != nil {
				gid := strings.TrimSpace(*l.BoundGroupID)
				if gid != "" && (!strings.HasPrefix(gid, "oc_") || strings.ContainsAny(gid, " \t\r\n")) {
					return errors.New("lark.boundGroupId must be a Lark group chat id (oc_…)")
				}
				prevGroupID := c.Lark.BoundGroupID
				c.Lark.BoundGroupID = gid
				if gid == "" || (gid != prevGroupID && l.BoundGroupName == nil) {
					c.Lark.BoundGroupName = ""
				}
			}
			if l.BoundGroupName != nil {
				if c.Lark.BoundGroupID == "" {
					c.Lark.BoundGroupName = ""
				} else {
					c.Lark.BoundGroupName = strings.TrimSpace(*l.BoundGroupName)
				}
			}
		}
		if c.Lark.Domain == "" {
			c.Lark.Domain = "feishu"
		}
		if c.Lark.Domain != "feishu" && c.Lark.Domain != "lark" {
			return errors.New(`lark.domain must be "feishu" or "lark"`)
		}
		if c.Lark.AppID == "" {
			return errors.New("lark.appId is required")
		}
		if c.Lark.AppSecret == "" {
			return errors.New("lark.appSecret is required")
		}
		c.GitHub = nil
	case protocol.ConnectorKindGitHub:
		if c.GitHub == nil {
			c.GitHub = &protocol.GitHubConnectorConfig{Repos: []string{}, AllowedLogins: []string{}}
		}
		if g := in.GitHub; g != nil {
			if g.Repos != nil {
				repos := make([]string, 0, len(*g.Repos))
				for _, raw := range trimList(*g.Repos) {
					repo, ok := connectors.NormalizeGitHubRepo(raw)
					if !ok {
						return errors.New("invalid repository " + strconv.Quote(raw) + " (use owner/repo)")
					}
					repos = append(repos, repo)
				}
				c.GitHub.Repos = trimList(repos)
			}
			if g.TriggerWord != nil {
				c.GitHub.TriggerWord = strings.TrimSpace(*g.TriggerWord)
			}
			if g.AllowedLogins != nil {
				logins := make([]string, 0, len(*g.AllowedLogins))
				for _, l := range *g.AllowedLogins {
					logins = append(logins, strings.TrimPrefix(strings.TrimSpace(l), "@"))
				}
				c.GitHub.AllowedLogins = trimList(logins)
			}
			if g.PollIntervalSec != nil {
				c.GitHub.PollIntervalSec = *g.PollIntervalSec
			}
		}
		if c.GitHub.TriggerWord == "" {
			c.GitHub.TriggerWord = connectors.DefaultGitHubTrigger
		}
		if c.GitHub.PollIntervalSec < 0 || c.GitHub.PollIntervalSec > 3600 {
			return errors.New("github.pollIntervalSec must be between 0 and 3600")
		}
		if len(c.GitHub.Repos) == 0 {
			return errors.New("github.repos needs at least one owner/repo")
		}
		c.Lark = nil
	default:
		return errors.New(`kind must be "lark" or "github"`)
	}
	if c.BotID == "" {
		return errors.New("botId is required")
	}
	if c.Name == "" {
		c.Name = defaultConnectorName(*c)
	}
	return nil
}

// normalizeLarkAccess validates an access policy: a known mode, trimmed unique lists, and group
// entries that are Lark chat ids.
func normalizeLarkAccess(in protocol.LarkAccessPolicy) (protocol.LarkAccessPolicy, error) {
	out := protocol.LarkAccessPolicy{Mode: strings.TrimSpace(in.Mode), People: trimList(in.People), Groups: trimList(in.Groups), GroupChats: in.GroupChats}
	if out.Mode == "" {
		out.Mode = protocol.LarkAccessMembers
	}
	if out.Mode != protocol.LarkAccessMembers && out.Mode != protocol.LarkAccessAllowlist {
		return out, errors.New(`lark.access.mode must be "members" or "allowlist"`)
	}
	for _, g := range out.Groups {
		if !strings.HasPrefix(g, "oc_") {
			return out, errors.New("lark.access.groups takes Lark chat ids (oc_…): " + strconv.Quote(g))
		}
	}
	return out, nil
}

func defaultConnectorName(c protocol.Connector) string {
	switch c.Kind {
	case protocol.ConnectorKindLark:
		if c.Lark != nil && c.Lark.Domain == "lark" {
			return "Lark"
		}
		return "Feishu"
	case protocol.ConnectorKindGitHub:
		if c.GitHub != nil && len(c.GitHub.Repos) > 0 {
			return "GitHub " + strings.Join(c.GitHub.Repos, ", ")
		}
		return "GitHub"
	}
	return string(c.Kind)
}

// errNotCaptain is returned when a connector would be attached to a thread that is not a
// captain (bot). Only captains can be connected to Lark or GitHub: plain threads, crew threads
// and subagents never receive chat-app messages directly.
type errNotCaptain struct{ threadID string }

func (e errNotCaptain) Error() string {
	return "only captains can be connected to a chat app: thread " + e.threadID + " is not a captain (bot)"
}

// validateBot checks that botID is an existing captain (bot) thread in workspaceID.
func (s *Server) validateBot(ctx context.Context, workspaceID, botID string) error {
	t, err := s.db.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return errors.New("bot " + botID + " not found")
		}
		return err
	}
	if workspaceID != "" && t.WorkspaceID != workspaceID {
		return errors.New("bot " + botID + " not found")
	}
	if !t.IsCaptain {
		return errNotCaptain{threadID: botID}
	}
	return nil
}

// writeBotValidationError maps validateBot errors to 4xx responses.
func writeBotValidationError(w http.ResponseWriter, err error) {
	var nc errNotCaptain
	if errors.As(err, &nc) {
		writeError(w, http.StatusUnprocessableEntity, "not_a_captain", err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "validation_error", err.Error())
}

// canManageConnector reports whether the caller may connect, change, pause or disconnect a
// captain's chat-app bot (TON-90, after multica's "Manage connections"): workspace owners and
// admins, and the captain's owner (the user who created it). Everyone else in the workspace can
// see the connection and use the bot. Turn tokens (captains acting through ton) never manage.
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
	if p.Role.AtLeast(auth.RoleAdmin) {
		return true
	}
	uid := strings.TrimSpace(p.UserID)
	if uid == "" || strings.TrimSpace(botID) == "" {
		return false
	}
	bot, err := s.db.GetThread(ctx, botID)
	return err == nil && bot.CreatedByUserID != "" && bot.CreatedByUserID == uid
}

// requireConnectorManager writes 403 unless the caller may manage connectors of botID.
func (s *Server) requireConnectorManager(w http.ResponseWriter, r *http.Request, botID string) bool {
	if s.canManageConnector(r.Context(), auth.FromContext(r.Context()), botID) {
		return true
	}
	writeError(w, http.StatusForbidden, "forbidden", "Only workspace owners and admins, or the captain's owner, can manage its chat connections")
	return false
}

// connectorView masks a connector for the caller and says whether they may manage it.
func (s *Server) connectorView(r *http.Request, c protocol.Connector) protocol.Connector {
	out := c.Masked()
	out.CanManage = s.canManageConnector(r.Context(), auth.FromContext(r.Context()), c.BotID)
	return out
}

// disableBotConnectors pauses every connector bound to botID, used when a captain is demoted to
// a plain thread: chat apps only ever talk to captains.
func (s *Server) disableBotConnectors(ctx context.Context, workspaceID, botID string) {
	list, err := s.db.ListConnectors(ctx, workspaceID)
	if err != nil {
		log.Printf("disable connectors of %s: %v", botID, err)
		return
	}
	for _, c := range list {
		if c.BotID != botID || !c.Enabled {
			continue
		}
		c.Enabled = false
		if _, err := s.db.UpdateConnector(ctx, c); err != nil {
			log.Printf("disable connector %s: %v", c.ID, err)
			continue
		}
		log.Printf("connector %s paused: thread %s is no longer a captain", c.ID, botID)
		s.reloadConnector(c.ID)
	}
}

func (s *Server) reloadConnector(id string) {
	if s.connectors == nil {
		return
	}
	// Restarting a runner can wait on its long connection; never hold the request for it.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s.connectors.Reload(ctx, id)
	}()
}

func (s *Server) handleListConnectors(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListConnectors(r.Context(), s.callerWorkspaceID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]protocol.Connector, 0, len(list))
	for _, c := range list {
		out = append(out, s.connectorView(r, c))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetConnector(w http.ResponseWriter, r *http.Request) {
	c, err := s.db.GetConnector(r.Context(), chi.URLParam(r, "id"))
	if err != nil || c.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return
	}
	writeJSON(w, http.StatusOK, s.connectorView(r, c))
}

func (s *Server) handleCreateConnector(w http.ResponseWriter, r *http.Request) {
	var in connectorInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	c := protocol.Connector{Kind: in.Kind, WorkspaceID: s.callerWorkspaceID(r), Enabled: true}
	// GitHub: default allowed logins to the server's own `gh` account.
	if c.Kind == protocol.ConnectorKindGitHub && s.connectors != nil &&
		(in.GitHub == nil || in.GitHub.AllowedLogins == nil || len(trimList(*in.GitHub.AllowedLogins)) == 0) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		login, err := s.connectors.GitHubLogin(ctx)
		cancel()
		if err == nil && login != "" {
			c.GitHub = &protocol.GitHubConnectorConfig{Repos: []string{}, AllowedLogins: []string{login}}
		}
	}
	if err := applyConnectorInput(&c, in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if c.Lark != nil && c.Lark.CreatedVia == "" {
		c.Lark.CreatedVia = "manual" // QR setup creates its connectors in handlers_lark_registration.go
	}
	if err := s.validateBot(r.Context(), c.WorkspaceID, c.BotID); err != nil {
		writeBotValidationError(w, err)
		return
	}
	if !s.requireConnectorManager(w, r, c.BotID) {
		return
	}
	if c.Kind == protocol.ConnectorKindLark {
		if err := s.checkWorkstreamSingleLarkConnector(r.Context(), c.WorkspaceID, c.BotID, ""); err != nil {
			if errors.Is(err, errWorkstreamSingleLark) {
				writeError(w, http.StatusConflict, "workstream_single_lark_group", err.Error())
				return
			}
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
	}
	created, err := s.db.CreateConnector(r.Context(), c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if err := s.syncWorkstreamChatBinding(r.Context(), created); err != nil {
		_ = s.db.DeleteConnector(r.Context(), created.ID)
		if errors.Is(err, db.ErrChatGroupAlreadyBound) {
			writeError(w, http.StatusConflict, "chat_group_already_bound", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	s.reloadConnector(created.ID)
	writeJSON(w, http.StatusCreated, s.connectorView(r, created))
}

func (s *Server) handleUpdateConnector(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	cur, err := s.db.GetConnector(r.Context(), id)
	if err != nil || cur.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return
	}
	prevBotID := cur.BotID
	if !s.requireConnectorManager(w, r, cur.BotID) {
		return
	}
	var in connectorInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Kind != "" && in.Kind != cur.Kind {
		writeError(w, http.StatusBadRequest, "validation_error", "a connector's kind cannot change")
		return
	}
	in.Kind = cur.Kind
	if err := applyConnectorInput(&cur, in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if in.BotID != nil {
		if err := s.validateBot(r.Context(), cur.WorkspaceID, cur.BotID); err != nil {
			writeBotValidationError(w, err)
			return
		}
		// Moving the bot to another captain needs the right to manage that captain too.
		if !s.requireConnectorManager(w, r, cur.BotID) {
			return
		}
		if cur.Kind == protocol.ConnectorKindLark {
			if err := s.checkWorkstreamSingleLarkConnector(r.Context(), cur.WorkspaceID, cur.BotID, cur.ID); err != nil {
				if errors.Is(err, errWorkstreamSingleLark) {
					writeError(w, http.StatusConflict, "workstream_single_lark_group", err.Error())
					return
				}
				writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
				return
			}
			// Reassigning a Lark connector to a different captain/workstream drops any previous
			// workstream's single-group binding unless explicitly re-bound for a destination workstream.
			if prevBotID != cur.BotID && cur.Lark != nil {
				destThread, derr := s.db.GetThread(r.Context(), cur.BotID)
				if derr != nil || !protocol.IsWorkstream(destThread) || in.Lark == nil || in.Lark.BoundGroupID == nil {
					cur.Lark.BoundGroupID = ""
					cur.Lark.BoundGroupName = ""
				}
			}
		}
	}
	deleteOld, bind, err := s.desiredWorkstreamChatBinding(r.Context(), prevBotID, cur)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	updated, err := s.db.UpdateConnectorWithChatBinding(r.Context(), cur, deleteOld, bind)
	if err != nil {
		if errors.Is(err, db.ErrChatGroupAlreadyBound) {
			writeError(w, http.StatusConflict, "chat_group_already_bound", err.Error())
			return
		}
		handleDBError(w, err, "connector not found")
		return
	}
	s.reloadConnector(updated.ID)
	writeJSON(w, http.StatusOK, s.connectorView(r, updated))
}

func (s *Server) handleDeleteConnector(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	cur, err := s.db.GetConnector(r.Context(), id)
	if err != nil || cur.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return
	}
	if !s.requireConnectorManager(w, r, cur.BotID) {
		return
	}
	if err := s.db.DeleteConnector(r.Context(), id); err != nil {
		handleDBError(w, err, "connector not found")
		return
	}
	s.reloadConnector(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestConnector(w http.ResponseWriter, r *http.Request) {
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
	if !s.requireConnectorManager(w, r, cur.BotID) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	res, err := s.connectors.Test(ctx, id)
	if err != nil {
		handleDBError(w, err, "connector not found")
		return
	}
	writeJSON(w, http.StatusOK, res)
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
	if !s.requireConnectorManager(w, r, cur.BotID) {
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
	writeJSON(w, http.StatusOK, groups)
}

// GET /api/connectors/conversations: the chat conversations the caller may see (TON-133). A
// person sees those of the captains they can see (canAccessThread on the captain, so never a
// private captain of someone else). A turn token sees only the conversations its own thread
// answers: its integration thread's, or, for a captain's main thread or its crew, that
// captain's.
func (s *Server) handleListExternalConversations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	list, err := s.db.ListExternalConversations(r.Context(), db.ExternalConversationFilter{
		WorkspaceID: s.callerWorkspaceID(r),
		ConnectorID: strings.TrimSpace(q.Get("connectorId")),
		BotID:       strings.TrimSpace(q.Get("botId")),
		Limit:       limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	p := auth.FromContext(r.Context())
	bots := map[string]bool{}
	out := make([]protocol.ExternalConversation, 0, len(list))
	for _, conv := range list {
		if p.Kind == auth.PrincipalTurn {
			if s.turnMaySpeakIn(r.Context(), p, conv) {
				out = append(out, conv)
			}
			continue
		}
		allowed, seen := bots[conv.BotID]
		if !seen {
			allowed = false
			if bot, err := s.db.GetThread(r.Context(), conv.BotID); err == nil {
				allowed = s.canAccessThread(p, bot)
			}
			bots[conv.BotID] = allowed
		}
		if allowed {
			out = append(out, conv)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// turnMaySpeakIn reports whether turn token p may read or reply to conv: only when conv is
// answered by the token's own thread, by an integration thread it was started from (its
// crew), or, for the captain's main thread and the crew it started, when conv belongs to that
// captain. Any other thread's token, even in the same workspace, never speaks for a captain.
func (s *Server) turnMaySpeakIn(ctx context.Context, p auth.Principal, conv protocol.ExternalConversation) bool {
	own := strings.TrimSpace(p.ThreadID)
	if own == "" || s.db == nil {
		return false
	}
	if conv.ThreadID != "" && conv.ThreadID == own {
		return true
	}
	th, err := s.db.GetThread(ctx, own)
	if err != nil || (p.WorkspaceID != "" && th.WorkspaceID != p.WorkspaceID) {
		return false
	}
	switch {
	case th.IntegrationBotID != "" && !th.IsCaptain:
		return false // an integration thread answers only its own conversation
	case th.IsCaptain:
		return conv.BotID == th.ID
	case th.OriginThreadID != "" && conv.ThreadID != "" && th.OriginThreadID == conv.ThreadID:
		return true // crew started from the conversation's integration thread
	case th.CaptainID != "" && th.OriginThreadID == "":
		return conv.BotID == th.CaptainID // crew of the captain's main thread
	}
	return false
}

func (s *Server) handleReplyExternalConversation(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, "connectors_unavailable", "connectors are not running on this server")
		return
	}
	var in struct {
		Text  string           `json:"text"`
		Files []replyFileInput `json:"files"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// TON-133: the caller must see the captain (404 otherwise). A turn token speaks only in
	// conversations of its own thread or captain; a person must also manage the captain's chat
	// connections (owners/admins and the captain's owner), since a human reply goes out as the bot.
	conv, bot, ok := s.loadConversationForCaller(w, r)
	if !ok {
		return
	}
	if auth.FromContext(r.Context()).Kind != auth.PrincipalTurn && !s.requireConnectorManager(w, r, bot.ID) {
		return
	}
	files, err := decodeReplyFiles(in.Files)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if strings.TrimSpace(in.Text) == "" && len(files) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "text is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	reply := connectors.ReplyInput{Text: in.Text, Files: files}
	p := auth.FromContext(r.Context())
	actingThreadID := strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	if p.Kind != auth.PrincipalTurn && actingThreadID == "" {
		// A person replying from ton618 (the Integrations view), not a captain's turn.
		reply.FromOwner = true
		reply.SenderID = s.callerUserID(r)
		if u, err := s.db.GetUser(r.Context(), reply.SenderID); err == nil {
			reply.SenderName = strings.TrimSpace(u.Name)
		}
	} else if s.db != nil {
		// Pin an explicit turn reply to that turn's triggering external message id so concurrent
		// queued messages in a bound Workstream group never hijack the running turn's reply target.
		turnID := strings.TrimSpace(p.TurnID)
		if turnID == "" {
			tid := firstNonBlank(p.ThreadID, actingThreadID)
			if tid != "" {
				if th, terr := s.db.GetThread(r.Context(), tid); terr == nil {
					turnID = strings.TrimSpace(th.LastTurnID)
				}
			}
		}
		if turnID != "" {
			if tr, terr := s.db.GetTurn(r.Context(), turnID); terr == nil &&
				tr.Source != nil && tr.Source.ConversationID == conv.ID &&
				strings.TrimSpace(tr.Source.ExternalMessageID) != "" {
				reply.ReplyToMessageID = strings.TrimSpace(tr.Source.ExternalMessageID)
			}
		}
	}
	res, err := s.connectors.ReplyWith(ctx, chi.URLParam(r, "id"), reply)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "conversation not found")
		case errors.Is(err, connectors.ErrConnectorDisabled):
			writeError(w, http.StatusConflict, "connector_disabled", err.Error())
		default:
			writeError(w, http.StatusBadGateway, "reply_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
