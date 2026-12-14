package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Lark account binding, linked senders, media and chat issues.
//
// A Lark user who messages a bot before their ton618 account is linked gets a one-time link to
// /lark/bind?token=…. That page (behind sign-in) reads GET /api/connectors/lark/bind/{token} and
// confirms with POST; the server links the sender to the signed-in user (who must be a member of
// the connector's workspace) and delivers the held message.

// --- identity store (connectors.LarkIdentityStore over *db.DB) ---

type larkIdentityStore struct{ db *db.DB }

func (s larkIdentityStore) LinkedUser(ctx context.Context, connectorID, externalID string) (string, error) {
	ci, err := s.db.GetConnectorIdentity(ctx, connectorID, externalID)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return ci.UserID, nil
}

func (s larkIdentityStore) IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	return s.db.IsWorkspaceMember(ctx, workspaceID, userID)
}

func (s larkIdentityStore) IssueBindToken(ctx context.Context, connectorID, externalID, externalName, tokenHash string, pending json.RawMessage, expires, since time.Time) (bool, error) {
	recent, err := s.db.RecentConnectorBindToken(ctx, connectorID, externalID, since)
	if err != nil {
		return false, err
	}
	if recent {
		return false, s.db.UpdateConnectorBindPending(ctx, connectorID, externalID, pending)
	}
	return true, s.db.CreateConnectorBindToken(ctx, tokenHash, db.ConnectorBindToken{
		ConnectorID: connectorID, ExternalID: externalID, ExternalName: externalName,
		Pending: pending, ExpiresAt: expires,
	})
}

func (s larkIdentityStore) RevokeBindToken(ctx context.Context, connectorID, tokenHash string) error {
	return s.db.DeleteUnusedConnectorBindToken(ctx, connectorID, tokenHash)
}

func (s larkIdentityStore) PruneBindTokens(ctx context.Context, maxAge time.Duration) error {
	return s.db.PruneConnectorBindTokens(ctx, maxAge)
}

func (s larkIdentityStore) MarkFirstMessage(ctx context.Context, connectorID string) (bool, error) {
	return s.db.MarkConnectorFirstMessage(ctx, connectorID)
}

// NewLarkIdentityStore adapts the database to the connectors manager's identity store.
func NewLarkIdentityStore(store *db.DB) connectors.LarkIdentityStore {
	return larkIdentityStore{db: store}
}

// --- /issue from chat (connectors.IssueCreator) ---

type chatIssueCreator struct {
	db     *db.DB
	notify func(evType, issueID string, iss *protocol.Issue)
	base   string
}

// NewChatIssueCreator files issues for the Lark /issue command: in the bot's project, assigned to
// the bot (as its captain), attributed to the linked user.
func NewChatIssueCreator(store *db.DB, publicURL string, notify func(evType, issueID string, iss *protocol.Issue)) connectors.IssueCreator {
	return chatIssueCreator{db: store, notify: notify, base: strings.TrimRight(strings.TrimSpace(publicURL), "/")}
}

func (c chatIssueCreator) CreateIssueFromChat(ctx context.Context, conn protocol.Connector, userID, title, description string) (protocol.Issue, string, error) {
	bot, err := c.db.GetThread(ctx, conn.BotID)
	if err != nil {
		return protocol.Issue{}, "", fmt.Errorf("bot not found")
	}
	actor := db.IssueActor{Kind: protocol.IssueActorUser, ID: userID}
	if userID == "" {
		actor = db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title}
	} else if u, err := c.db.GetUser(ctx, userID); err == nil {
		actor.Name = strings.TrimSpace(u.Name)
	}
	desc := strings.TrimSpace(description)
	if desc != "" {
		desc += "\n\n"
	}
	desc += "_Created from " + connectorCloud(conn) + " with /issue._"
	iss, err := c.db.CreateIssue(db.WithIssueActor(ctx, actor), protocol.Issue{
		WorkspaceID: conn.WorkspaceID,
		ProjectID:   bot.ProjectID,
		CaptainID:   bot.ID,
		Title:       title,
		Description: desc,
		Status:      protocol.IssueStatusTodo,
	})
	if err != nil {
		return protocol.Issue{}, "", err
	}
	if c.notify != nil {
		c.notify("issue.created", iss.ID, &iss)
	}
	link := ""
	if c.base != "" {
		link = c.base + "/bots/" + url.PathEscape(bot.ID) + "?issue=" + url.QueryEscape(iss.Code)
	}
	return iss, link, nil
}

func connectorCloud(c protocol.Connector) string {
	if c.Lark != nil && c.Lark.Domain == "lark" {
		return "Lark"
	}
	return "Feishu"
}

// --- binding page API ---

// LarkBindInfo is GET /api/connectors/lark/bind/{token}.
type LarkBindInfo struct {
	Status        string `json:"status"` // "pending" | "used" | "expired" | "linked"
	ConnectorName string `json:"connectorName"`
	BotID         string `json:"botId"`
	BotName       string `json:"botName"`
	Cloud         string `json:"cloud"` // "Feishu" | "Lark"
	WorkspaceName string `json:"workspaceName"`
	// Member is whether the signed-in user can link (is a member of the bot's workspace).
	Member    bool   `json:"member"`
	UserName  string `json:"userName"`
	UserEmail string `json:"userEmail,omitempty"`
	ExpiresAt string `json:"expiresAt"`
	// Message is the held message, shown so the user knows what will be delivered.
	Message string `json:"message,omitempty"`
	// SenderID is the Lark open_id of the person who asked for the link and SenderWhere where they
	// wrote ("direct message" | "group chat"), so a member can tell a link forwarded by someone
	// else from their own.
	SenderID    string `json:"senderId,omitempty"`
	SenderWhere string `json:"senderWhere,omitempty"`
}

func (s *Server) loadBindToken(w http.ResponseWriter, r *http.Request) (db.ConnectorBindToken, protocol.Connector, bool) {
	token := strings.TrimSpace(chi.URLParam(r, "token"))
	if token == "" {
		writeError(w, http.StatusNotFound, "not_found", "link not found")
		return db.ConnectorBindToken{}, protocol.Connector{}, false
	}
	t, err := s.db.GetConnectorBindToken(r.Context(), connectors.HashBindToken(token))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "This link is not valid. Send the bot a new message to get a fresh one.")
		return db.ConnectorBindToken{}, protocol.Connector{}, false
	}
	c, err := s.db.GetConnector(r.Context(), t.ConnectorID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "The bot this link belongs to was removed.")
		return db.ConnectorBindToken{}, protocol.Connector{}, false
	}
	return t, c, true
}

// GET /api/connectors/lark/bind/{token}: what the binding page shows. Any signed-in user may read
// it (the token is the secret); it is not scoped to the caller's current workspace.
func (s *Server) handleGetLarkBind(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return
	}
	t, c, ok := s.loadBindToken(w, r)
	if !ok {
		return
	}
	userID := s.callerUserID(r)
	if userID == "" {
		userID = p.UserID
	}
	info := LarkBindInfo{
		Status:        "pending",
		ConnectorName: c.Name,
		BotID:         c.BotID,
		BotName:       c.BotName,
		Cloud:         connectorCloud(c),
		ExpiresAt:     t.ExpiresAt.UTC().Format(time.RFC3339),
	}
	var pending connectors.LarkPending
	if json.Unmarshal(t.Pending, &pending) == nil {
		info.Message = truncateForBind(pending.Text)
		if pending.ChatType == "p2p" {
			info.SenderWhere = "direct message"
		} else if pending.ChatType != "" {
			info.SenderWhere = "group chat"
		}
	}
	info.SenderID = t.ExternalID
	if ws, err := s.db.GetWorkspace(r.Context(), c.WorkspaceID); err == nil {
		info.WorkspaceName = ws.Name
	}
	if u, err := s.db.GetUser(r.Context(), userID); err == nil {
		info.UserName, info.UserEmail = u.Name, u.Email
	}
	info.Member, _ = s.db.IsWorkspaceMember(r.Context(), c.WorkspaceID, userID)
	switch {
	case t.ConsumedAt != nil && t.ConsumedBy == userID:
		info.Status = "linked"
	case t.ConsumedAt != nil:
		info.Status = "used"
	case time.Now().After(t.ExpiresAt):
		info.Status = "expired"
	}
	writeJSON(w, http.StatusOK, info)
}

// POST /api/connectors/lark/bind/{token}: link the Lark sender to the signed-in user and deliver
// the message that triggered the link.
func (s *Server) handleConfirmLarkBind(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return
	}
	if p.APIKeyID != "" {
		writeError(w, http.StatusForbidden, "forbidden", "linking a chat account needs a signed-in session, not an API key")
		return
	}
	_, c, ok := s.loadBindToken(w, r)
	if !ok {
		return
	}
	userID := s.callerUserID(r)
	if userID == "" {
		userID = p.UserID
	}
	member, err := s.db.IsWorkspaceMember(r.Context(), c.WorkspaceID, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !member {
		writeError(w, http.StatusForbidden, "not_a_member", "Your account is not a member of the workspace this bot belongs to. Ask a workspace admin to invite you, then open the link again.")
		return
	}
	t, err := s.db.ConsumeConnectorBindToken(r.Context(), connectors.HashBindToken(chi.URLParam(r, "token")), userID)
	if err != nil {
		if errors.Is(err, db.ErrBindTokenUsed) {
			writeError(w, http.StatusGone, "link_used", "This link was already used or has expired. Send the bot a new message to get a fresh one.")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	delivered := false
	// A paused connector (or one whose bot is no longer a captain) delivers nothing: don't tell the
	// person their message is being worked on. The link itself still counts.
	if s.connectors != nil && c.Enabled && s.validateBot(r.Context(), c.WorkspaceID, c.BotID) == nil {
		var pending connectors.LarkPending
		if json.Unmarshal(t.Pending, &pending) == nil && pending.MessageID != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			go func() {
				defer cancel()
				_ = s.connectors.DeliverLinkedLark(ctx, c.ID, pending, userID)
			}()
			delivered = true
		}
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: protocol.ConnectorsUpdatedEvent, WorkspaceID: c.WorkspaceID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "delivered": delivered, "botId": c.BotID, "cloud": connectorCloud(c)})
}

func truncateForBind(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 280 {
		return string(r[:280]) + "…"
	}
	return s
}

// --- linked senders (connector management) ---

// ConnectorIdentityView is one linked sender of a connector.
type ConnectorIdentityView struct {
	ID         string `json:"id"`
	ExternalID string `json:"externalId"`
	UserID     string `json:"userId"`
	UserName   string `json:"userName"`
	UserEmail  string `json:"userEmail,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// GET /api/connectors/{id}/identities
func (s *Server) handleListConnectorIdentities(w http.ResponseWriter, r *http.Request) {
	c, err := s.db.GetConnector(r.Context(), chi.URLParam(r, "id"))
	if err != nil || c.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return
	}
	list, err := s.db.ListConnectorIdentities(r.Context(), c.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]ConnectorIdentityView, 0, len(list))
	for _, ci := range list {
		out = append(out, ConnectorIdentityView{ID: ci.ID, ExternalID: ci.ExternalID, UserID: ci.UserID, UserName: ci.UserName, UserEmail: ci.UserEmail, CreatedAt: ci.CreatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

// DELETE /api/connectors/{id}/identities/{identityId}
func (s *Server) handleDeleteConnectorIdentity(w http.ResponseWriter, r *http.Request) {
	c, err := s.db.GetConnector(r.Context(), chi.URLParam(r, "id"))
	if err != nil || c.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "connector not found")
		return
	}
	if !s.requireConnectorManager(w, r, c.BotID) {
		return
	}
	if err := s.db.UnlinkConnectorIdentity(r.Context(), c.ID, chi.URLParam(r, "identityId")); err != nil {
		handleDBError(w, err, "linked account not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- media for agents ---

// replyFileInput is one file of POST /api/connectors/conversations/{id}/reply.
type replyFileInput struct {
	Name string `json:"name"`
	// Data is base64 (standard or data: URL).
	Data string `json:"data"`
}

func decodeReplyFiles(in []replyFileInput) ([]connectors.ReplyFile, error) {
	if len(in) > 10 {
		return nil, errors.New("at most 10 files per reply")
	}
	out := make([]connectors.ReplyFile, 0, len(in))
	for i, f := range in {
		raw := strings.TrimSpace(f.Data)
		if strings.HasPrefix(raw, "data:") {
			if comma := strings.IndexByte(raw, ','); comma >= 0 {
				raw = raw[comma+1:]
			}
		}
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("file %d: data is not base64", i+1)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("file %d is empty", i+1)
		}
		name := filepath.Base(strings.TrimSpace(f.Name))
		if name == "." || name == "/" || name == "" {
			name = fmt.Sprintf("file-%d", i+1)
		}
		out = append(out, connectors.ReplyFile{Name: name, Data: data})
	}
	return out, nil
}

// GET /api/connectors/conversations/{id}/files/{key}?messageId=…: download an image or file a
// Lark user sent (raw bytes, Content-Disposition with the file name).
func (s *Server) handleGetConversationFile(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, "connectors_unavailable", "connectors are not running on this server")
		return
	}
	// The caller must see the captain (a turn token: answer this conversation), and the message
	// must be one logged for this conversation: a file key plus another chat's message id never
	// downloads through it (TON-133 L8).
	conv, _, ok := s.loadConversationForCaller(w, r)
	if !ok {
		return
	}
	convID := conv.ID
	messageID := strings.TrimSpace(r.URL.Query().Get("messageId"))
	if messageID == "" {
		messageID = strings.TrimSpace(conv.Meta.ReplyToMessageID)
	}
	if messageID == "" {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}
	if logged, err := s.db.ConversationHasMessage(r.Context(), convID, "lark:"+messageID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to check the message")
		return
	} else if !logged {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}
	key := chi.URLParam(r, "key")
	// A Lark image_key / file_key names one uploaded file and never changes (TON-93), so the
	// browser keeps the download for a year, and a revalidation gets a 304 before we ask Lark.
	sum := sha256.Sum256([]byte("lark-file\x00" + key))
	etag := strongETag(hex.EncodeToString(sum[:]))
	setCacheHeaders(w, cacheImmutablePrivate, etag, time.Time{})
	if requestNotModified(r, etag, time.Time{}) {
		writeNotModified(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	res, err := s.connectors.LarkFile(ctx, convID, key, messageID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "download_failed", err.Error())
		return
	}
	name := filepath.Base(strings.TrimSpace(res.FileName))
	if name == "." || name == "/" || name == "" {
		name = key
	}
	w.Header().Set("Content-Type", res.MimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if mt, _, err := mime.ParseMediaType(res.MimeType); err != nil || !allowedAttachmentImageMIME[strings.ToLower(mt)] {
		// Whatever a Lark user sent (HTML, SVG, ...) never runs on our origin (TON-85).
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	w.Header().Set("X-File-Name", url.PathEscape(name))
	w.Header().Set("Content-Length", strconv.Itoa(len(res.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.Data)
}

// UserDisplayName names a linked sender when the Lark app may not read their profile.
func (s larkIdentityStore) UserDisplayName(ctx context.Context, userID string) (string, error) {
	p, err := s.UserProfile(ctx, userID)
	return p.Name, err
}

// UserProfile returns a linked ton618 user's display name and avatar URL.
func (s larkIdentityStore) UserProfile(ctx context.Context, userID string) (connectors.LarkProfile, error) {
	u, err := s.db.GetUser(ctx, userID)
	if err != nil {
		return connectors.LarkProfile{}, err
	}
	name := strings.TrimSpace(u.Name)
	if name == "" && strings.Contains(u.Email, "@") {
		name, _, _ = strings.Cut(strings.TrimSpace(u.Email), "@")
	}
	return connectors.LarkProfile{
		Name:      name,
		AvatarURL: strings.TrimSpace(u.AvatarURL),
	}, nil
}
