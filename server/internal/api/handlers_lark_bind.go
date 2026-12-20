package api

import (
	"bytes"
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
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Lark account binding, linked senders, media and chat issues.
//
// A Lark user who messages a bot before their ton618 account is linked gets a one-time link to
// /lark/bind?token=…. The link only names that sender; on its own it proves nothing about who
// opens it (TON-131). The page (behind ton618 sign-in) reads GET /api/connectors/lark/bind/{token},
// then the signed-in member confirms with Feishu/Lark for the bot's own app
// (POST …/verify, then POST …/verify/{id} until done, see handlers_lark_bind_verify.go). Only
// when Lark's open_id equals the sender is the sender linked to the member, and the held message
// delivered.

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
	// A new link revokes the sender's older open links (TON-131).
	return true, s.db.ReplaceConnectorBindToken(ctx, tokenHash, db.ConnectorBindToken{
		ConnectorID: connectorID, ExternalID: externalID, ExternalName: externalName,
		Pending: pending, ExpiresAt: expires,
	})
}

// UnlinkSender removes a sender's link for /unlink (connectors.LarkSenderUnlinker).
func (s larkIdentityStore) UnlinkSender(ctx context.Context, connectorID, externalID string) (string, error) {
	userID, err := s.db.UnlinkConnectorSender(ctx, connectorID, externalID)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	return userID, err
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

// --- inbound chat media persistence (connectors.AttachmentSaver over *db.DB + blobstore.Store) ---

type connectorAttachmentSaver struct {
	db    *db.DB
	blobs blobstore.Store
}

// NewConnectorAttachmentSaver persists inbound chat images and files to blobstore and
// uploaded_attachments so they appear as downloadable attachments in chat and materialize onto targets.
func NewConnectorAttachmentSaver(store *db.DB, blobs blobstore.Store) connectors.AttachmentSaver {
	if store == nil || blobs == nil {
		return nil
	}
	return connectorAttachmentSaver{db: store, blobs: blobs}
}

func (s connectorAttachmentSaver) SaveAttachment(ctx context.Context, workspaceID, userID, filename, mimeType string, data []byte) (protocol.UploadedAttachment, error) {
	if len(data) == 0 {
		return protocol.UploadedAttachment{}, errors.New("attachment is empty")
	}
	if int64(len(data)) > MaxUploadedAttachmentBytes {
		return protocol.UploadedAttachment{}, errors.New("attachment exceeds 95 MB limit")
	}
	wsID := strings.TrimSpace(workspaceID)
	if wsID == "" {
		wsID = db.DefaultWorkspaceID
	}
	attID := "att-" + uuid.NewString()
	blobKey := fmt.Sprintf("attachments/%s/%s", wsID, attID)
	sniffed := http.DetectContentType(data)
	finalMIME := normalizeUploadMIME(mimeType, sniffed)
	finalName := sanitizeAttachmentFilename(filename)
	sum := sha256.Sum256(data)
	digestHex := hex.EncodeToString(sum[:])

	n, err := s.blobs.Put(ctx, blobKey, bytes.NewReader(data))
	if err != nil {
		_ = s.blobs.Delete(context.Background(), blobKey)
		return protocol.UploadedAttachment{}, fmt.Errorf("store chat attachment: %w", err)
	}
	rec, err := s.db.CreateUploadedAttachment(ctx, protocol.UploadedAttachment{
		ID:          attID,
		WorkspaceID: wsID,
		UserID:      strings.TrimSpace(userID),
		BlobKey:     blobKey,
		Filename:    finalName,
		MimeType:    finalMIME,
		SizeBytes:   n,
		SHA256:      digestHex,
	})
	if err != nil {
		_ = s.blobs.Delete(context.Background(), blobKey)
		return protocol.UploadedAttachment{}, err
	}
	return rec, nil
}

func (s connectorAttachmentSaver) BindAttachmentToThread(ctx context.Context, blobID, threadID string) error {
	return s.db.MarkUploadedAttachmentAttached(ctx, blobID, threadID)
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

// LarkBindInfo is GET /api/connectors/lark/bind/{token}. What it holds depends on who asks
// (TON-132):
//   - not a member of the bot's workspace: only status and member=false;
//   - a member: also the cloud, the expiry and their own open Feishu/Lark check;
//   - the member the link was used by: also the bot and workspace.
//
// The held message and the sender's id never leave the server.
type LarkBindInfo struct {
	Status string `json:"status"` // "pending" | "used" | "expired" | "linked"
	// Member is whether the signed-in user can link (is a member of the bot's workspace).
	Member    bool   `json:"member"`
	Cloud     string `json:"cloud,omitempty"` // "Feishu" | "Lark"
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Verify is the Feishu/Lark check this user started for the link and that is still open.
	Verify *LarkBindVerifyView `json:"verify,omitempty"`
	// Only once the caller linked through this link:
	BotID         string `json:"botId,omitempty"`
	BotName       string `json:"botName,omitempty"`
	WorkspaceName string `json:"workspaceName,omitempty"`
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
	if err != nil || c.Kind != protocol.ConnectorKindLark {
		writeError(w, http.StatusNotFound, "not_found", "This link is not valid. Send the bot a new message to get a fresh one.")
		return db.ConnectorBindToken{}, protocol.Connector{}, false
	}
	return t, c, true
}

// bindCaller is the signed-in person on the binding page: a human with a session (never an API
// key or a turn token).
func (s *Server) bindCaller(w http.ResponseWriter, r *http.Request) (string, bool) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return "", false
	}
	if p.APIKeyID != "" {
		writeError(w, http.StatusForbidden, "forbidden", "linking a chat account needs a signed-in session, not an API key")
		return "", false
	}
	userID := s.callerUserID(r)
	if userID == "" {
		userID = p.UserID
	}
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in first")
		return "", false
	}
	return userID, true
}

func bindStatus(t db.ConnectorBindToken, userID string) string {
	switch {
	case t.ConsumedAt != nil && t.ConsumedBy == userID:
		return "linked"
	case t.ConsumedAt != nil:
		return "used"
	case t.Expired:
		return "expired"
	}
	return "pending"
}

// GET /api/connectors/lark/bind/{token}: what the binding page shows (see LarkBindInfo). The
// token is not scoped to the caller's current workspace; membership of the bot's workspace is.
func (s *Server) handleGetLarkBind(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.bindCaller(w, r)
	if !ok {
		return
	}
	t, c, ok := s.loadBindToken(w, r)
	if !ok {
		return
	}
	member, err := s.db.IsWorkspaceMember(r.Context(), c.WorkspaceID, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to check membership")
		return
	}
	info := LarkBindInfo{Status: bindStatus(t, userID), Member: member}
	if !member {
		writeJSON(w, http.StatusOK, info)
		return
	}
	info.Cloud = connectorCloud(c)
	info.ExpiresAt = t.ExpiresAt.UTC().Format(time.RFC3339)
	switch info.Status {
	case "pending":
		if v, ok := s.openBindVerify(r.Context(), connectors.HashBindToken(chi.URLParam(r, "token")), userID); ok {
			info.Verify = &v
		}
	case "linked":
		info.BotID, info.BotName = c.BotID, firstNonBlank(c.BotName, connectorBotDisplayName(c))
		if ws, err := s.db.GetWorkspace(r.Context(), c.WorkspaceID); err == nil {
			info.WorkspaceName = ws.Name
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// POST /api/connectors/lark/bind/{token}: the old one-click confirm. It linked whoever clicked
// (TON-131), so it now refuses: the page confirms with Feishu/Lark first (POST …/verify).
func (s *Server) handleConfirmLarkBind(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.bindCaller(w, r); !ok {
		return
	}
	if _, c, ok := s.loadBindToken(w, r); ok {
		writeError(w, http.StatusConflict, "lark_check_required",
			"Confirm with "+connectorCloud(c)+" that this chat account is yours. Reload the page to continue.")
	}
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
	// Managers see every link in full; everyone else sees names only, except for their own.
	manager := s.canManageConnector(r.Context(), auth.FromContext(r.Context()), c.BotID)
	me := s.callerUserID(r)
	out := make([]ConnectorIdentityView, 0, len(list))
	for _, ci := range list {
		v := ConnectorIdentityView{ID: ci.ID, ExternalID: ci.ExternalID, UserID: ci.UserID, UserName: ci.UserName, UserEmail: ci.UserEmail, CreatedAt: ci.CreatedAt}
		if !manager && ci.UserID != me {
			v.ExternalID, v.UserEmail = "", ""
		}
		out = append(out, v)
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
	identityID := chi.URLParam(r, "identityId")
	// Managers remove anyone's link; everyone else only their own (TON-131).
	if !s.canManageConnector(r.Context(), auth.FromContext(r.Context()), c.BotID) {
		uid := s.callerUserID(r)
		if _, err := s.db.UnlinkOwnConnectorIdentity(r.Context(), c.WorkspaceID, uid, identityID, c.ID); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusForbidden, "forbidden", "Only workspace owners and admins, or the captain's owner, can remove other people's links")
				return
			}
			handleDBError(w, err, "linked account not found")
			return
		}
		s.afterUnlink(c, uid, uid, "settings")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ci, err := s.db.GetConnectorIdentityByID(r.Context(), c.ID, identityID)
	if err != nil {
		handleDBError(w, err, "linked account not found")
		return
	}
	if err := s.db.UnlinkConnectorIdentity(r.Context(), c.ID, identityID); err != nil {
		handleDBError(w, err, "linked account not found")
		return
	}
	s.afterUnlink(c, ci.UserID, s.callerUserID(r), "settings")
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
