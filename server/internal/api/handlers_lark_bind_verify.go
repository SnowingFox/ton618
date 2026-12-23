package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The Feishu/Lark check behind a binding link (TON-131).
//
// A link names the Lark sender it was sent to (its open_id for the bot's app). Before linking
// anyone, the signed-in member proves they are that sender: they approve a sign-in for the bot's
// own app on Feishu/Lark (an OAuth device flow, connectors.LarkUserAuth), and the open_id Lark
// returns must equal the link's sender. A forwarded or shared link therefore links nobody: the
// person who opened it signs in as themselves, and Lark names someone else.
//
//	POST /api/connectors/lark/bind/{token}/verify               → start (or resume) the check
//	POST /api/connectors/lark/bind/{token}/verify/{id}          → poll it until Lark answers
//	POST /api/connectors/lark/bind/{token}/verify/{id}/confirm  → link (after "approved")
//
// When Lark names the link's sender the check turns "approved" and the member confirms once
// more, seeing that Lark name next to their own ton618 account. Without that step a sender could
// talk a member into opening the sender's own link and passing them the Lark code; the sender
// would approve as themselves and run as that member.
//
// A check is bound to the member who started it, the link, and lives at most until the device
// code (or the link) expires. Only its id goes to the browser; the device code stays here.

const (
	kvLarkBindVerifyPrefix = "lark_bind_verify:"
	// larkBindVerifyMaxTTL caps a check whatever Lark says about its device code.
	larkBindVerifyMaxTTL = 10 * time.Minute
)

// larkBindVerifyMinInterval is the shortest gap between two token calls of one check (Lark says
// 5 s; a page polling faster gets the last answer). Tests lower it.
var larkBindVerifyMinInterval = time.Second

// LarkBindVerifyView is a check as the page sees it.
type LarkBindVerifyView struct {
	ID string `json:"id"`
	// Status: "pending" (waiting for the approval in Feishu/Lark) | "approved" (Lark named the
	// link's sender; the member confirms) | "linked" | "mismatch" (another account approved) |
	// "linked_elsewhere" (the sender is linked to another ton618 account) | "denied" | "expired" |
	// "used" (the link was used meanwhile) | "error".
	Status string `json:"status"`
	// When approved: the Lark name that approved, and the ton618 account it will run as.
	LarkName string `json:"larkName,omitempty"`
	Account  string `json:"account,omitempty"`
	// VerifyURL is Lark's approval page; UserCode is the code it shows, to compare.
	VerifyURL string `json:"verifyUrl,omitempty"`
	UserCode  string `json:"userCode,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	// IntervalMs is how often to poll.
	IntervalMs int `json:"intervalMs,omitempty"`
	// Only when linked: whether the held message went to the bot, and where to go next.
	Delivered     bool   `json:"delivered,omitempty"`
	BotID         string `json:"botId,omitempty"`
	BotName       string `json:"botName,omitempty"`
	WorkspaceName string `json:"workspaceName,omitempty"`
	Message       string `json:"message,omitempty"`
}

// larkBindVerifyState is what the server keeps for a check (never sent as is).
type larkBindVerifyState struct {
	TokenHash   string    `json:"tokenHash"`
	UserID      string    `json:"userId"`
	ConnectorID string    `json:"connectorId"`
	DeviceCode  string    `json:"deviceCode"`
	VerifyURL   string    `json:"verifyUrl"`
	UserCode    string    `json:"userCode"`
	IntervalMs  int       `json:"intervalMs"`
	ExpiresAt   time.Time `json:"expiresAt"`
	NextPollAt  time.Time `json:"nextPollAt"`
	// Set once Lark named the link's sender; the member still has to confirm.
	ApprovedOpenID string `json:"approvedOpenId,omitempty"`
	ApprovedName   string `json:"approvedName,omitempty"`
}

// larkBindVerifyLocks serializes polls of one check (one Lark token call at a time), striped
// by check id.
var larkBindVerifyLocks [64]sync.Mutex

func larkBindVerifyLock(id string) *sync.Mutex {
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h = (h ^ uint32(id[i])) * 16777619
	}
	return &larkBindVerifyLocks[h%uint32(len(larkBindVerifyLocks))]
}

func larkBindVerifyKey(id string) string { return kvLarkBindVerifyPrefix + id }

// larkBindOpenKey points (link, member) at their open check, so a reload resumes it.
func larkBindOpenKey(tokenHash, userID string) string {
	return kvLarkBindVerifyPrefix + "open:" + tokenHash + ":" + userID
}

func newBindVerifyID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) larkUserAuthClient() connectors.LarkUserAuth {
	if s.larkUserAuth != nil {
		return s.larkUserAuth
	}
	return connectors.NewLarkUserAuthClient(connectors.LarkUserAuthConfig{})
}

func (st larkBindVerifyState) view(id string) LarkBindVerifyView {
	if st.ApprovedOpenID != "" {
		return LarkBindVerifyView{ID: id, Status: "approved", LarkName: st.ApprovedName, ExpiresAt: st.ExpiresAt.UTC().Format(time.RFC3339)}
	}
	return LarkBindVerifyView{
		ID: id, Status: "pending", VerifyURL: st.VerifyURL, UserCode: st.UserCode,
		ExpiresAt: st.ExpiresAt.UTC().Format(time.RFC3339), IntervalMs: st.IntervalMs,
	}
}

// accountLabel is how the member's own ton618 account is named on the confirm step.
func (s *Server) accountLabel(ctx context.Context, userID string) string {
	if u, err := s.db.GetUser(ctx, userID); err == nil {
		if e := strings.TrimSpace(u.Email); e != "" {
			return e
		}
		return strings.TrimSpace(u.Name)
	}
	return ""
}

// withAccount fills the confirm step's account label.
func (s *Server) withAccount(ctx context.Context, v LarkBindVerifyView, userID string) LarkBindVerifyView {
	if v.Status == "approved" {
		v.Account = s.accountLabel(ctx, userID)
	}
	return v
}

func (s *Server) loadBindVerify(ctx context.Context, id string) (larkBindVerifyState, bool) {
	raw, ok, err := s.kvValues().GetValue(ctx, larkBindVerifyKey(id))
	if err != nil || !ok {
		return larkBindVerifyState{}, false
	}
	var st larkBindVerifyState
	if json.Unmarshal(raw, &st) != nil || st.DeviceCode == "" || !time.Now().Before(st.ExpiresAt) {
		return larkBindVerifyState{}, false
	}
	return st, true
}

func (s *Server) saveBindVerify(ctx context.Context, id string, st larkBindVerifyState) error {
	ttl := time.Until(st.ExpiresAt)
	if ttl <= 0 {
		return nil
	}
	raw, _ := json.Marshal(st)
	if err := s.kvValues().SetValue(ctx, larkBindVerifyKey(id), raw, ttl); err != nil {
		return err
	}
	return s.kvValues().SetValue(ctx, larkBindOpenKey(st.TokenHash, st.UserID), []byte(id), ttl)
}

func (s *Server) dropBindVerify(ctx context.Context, id string, st larkBindVerifyState) {
	_ = s.kvValues().DeleteValue(ctx, larkBindVerifyKey(id))
	_ = s.kvValues().DeleteValue(ctx, larkBindOpenKey(st.TokenHash, st.UserID))
}

// openBindVerify returns the member's open check for a link, if any.
func (s *Server) openBindVerify(ctx context.Context, tokenHash, userID string) (LarkBindVerifyView, bool) {
	raw, ok, err := s.kvValues().GetValue(ctx, larkBindOpenKey(tokenHash, userID))
	if err != nil || !ok {
		return LarkBindVerifyView{}, false
	}
	id := string(raw)
	st, ok := s.loadBindVerify(ctx, id)
	if !ok || st.TokenHash != tokenHash || st.UserID != userID {
		return LarkBindVerifyView{}, false
	}
	return s.withAccount(ctx, st.view(id), userID), true
}

// bindLinkForMember loads the link and checks the caller may act on it: a signed-in member of
// the bot's workspace, and the link still open.
func (s *Server) bindLinkForMember(w http.ResponseWriter, r *http.Request) (db.ConnectorBindToken, protocol.Connector, string, bool) {
	userID, ok := s.bindCaller(w, r)
	if !ok {
		return db.ConnectorBindToken{}, protocol.Connector{}, "", false
	}
	t, c, ok := s.loadBindToken(w, r)
	if !ok {
		return db.ConnectorBindToken{}, protocol.Connector{}, "", false
	}
	member, err := s.db.IsWorkspaceMember(r.Context(), c.WorkspaceID, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to check membership")
		return db.ConnectorBindToken{}, protocol.Connector{}, "", false
	}
	if !member {
		writeError(w, http.StatusForbidden, "not_a_member", "Your account is not a member of the workspace this bot belongs to. Ask a workspace admin to invite you, then open the link again.")
		return db.ConnectorBindToken{}, protocol.Connector{}, "", false
	}
	return t, c, userID, true
}

// POST /api/connectors/lark/bind/{token}/verify → LarkBindVerifyView (pending). Resumes the
// member's open check for this link instead of opening a second one.
func (s *Server) handleStartLarkBindVerify(w http.ResponseWriter, r *http.Request) {
	t, c, userID, ok := s.bindLinkForMember(w, r)
	if !ok {
		return
	}
	tokenHash := connectors.HashBindToken(chi.URLParam(r, "token"))
	if status := bindStatus(t, userID); status != "pending" {
		writeJSON(w, http.StatusOK, LarkBindVerifyView{Status: status})
		return
	}
	if v, ok := s.openBindVerify(r.Context(), tokenHash, userID); ok {
		writeJSON(w, http.StatusOK, v)
		return
	}
	if c.Lark == nil || strings.TrimSpace(c.Lark.AppID) == "" || strings.TrimSpace(c.Lark.AppSecret) == "" {
		writeError(w, http.StatusConflict, "not_configured", "This bot can't confirm accounts right now. Ask whoever manages it in ton618 to check its connection.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	begin, err := s.larkUserAuthClient().Begin(ctx, *c.Lark)
	if err != nil {
		log.Printf("lark bind verify: begin for connector %s: %s", c.ID, errkind.Of(err))
		var oe *connectors.LarkOAuthError
		if errors.As(err, &oe) && !oe.Transient() {
			// Feishu refused the app itself (wrong or rotated credentials): retrying won't help.
			writeError(w, http.StatusConflict, "not_configured", "This bot can't confirm accounts right now. Ask whoever manages it in ton618 to check its connection.")
			return
		}
		writeError(w, http.StatusBadGateway, "lark_unavailable", "Couldn't reach "+connectorCloud(c)+". Try again in a moment.")
		return
	}
	expires := time.Now().Add(min(begin.ExpiresIn, larkBindVerifyMaxTTL))
	if t.ExpiresAt.Before(expires) {
		expires = t.ExpiresAt
	}
	interval := max(begin.Interval, larkBindVerifyMinInterval)
	st := larkBindVerifyState{
		TokenHash: tokenHash, UserID: userID, ConnectorID: c.ID, DeviceCode: begin.DeviceCode,
		VerifyURL: begin.VerifyURL, UserCode: begin.UserCode, IntervalMs: int(interval / time.Millisecond),
		ExpiresAt: expires, NextPollAt: time.Now().Add(interval),
	}
	id := newBindVerifyID()
	if err := s.saveBindVerify(r.Context(), id, st); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to start the check")
		return
	}
	writeJSON(w, http.StatusOK, st.view(id))
}

// POST /api/connectors/lark/bind/{token}/verify/{id} → LarkBindVerifyView. Asks Lark (at most
// once per interval) whether the member approved; on approval it compares the open_id with the
// link's sender and links.
func (s *Server) handlePollLarkBindVerify(w http.ResponseWriter, r *http.Request) {
	t, c, userID, ok := s.bindLinkForMember(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tokenHash := connectors.HashBindToken(chi.URLParam(r, "token"))
	mu := larkBindVerifyLock(id)
	mu.Lock()
	defer mu.Unlock()
	st, ok := s.loadBindVerify(r.Context(), id)
	if !ok || st.TokenHash != tokenHash || st.UserID != userID || st.ConnectorID != c.ID {
		writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: "expired"})
		return
	}
	if st.ApprovedOpenID != "" || time.Now().Before(st.NextPollAt) {
		writeJSON(w, http.StatusOK, s.withAccount(r.Context(), st.view(id), userID))
		return
	}
	if c.Lark == nil || strings.TrimSpace(c.Lark.AppSecret) == "" {
		s.dropBindVerify(r.Context(), id, st)
		writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: "error", Message: "This bot can't confirm accounts right now."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := s.larkUserAuthClient().Poll(ctx, *c.Lark, st.DeviceCode)
	interval := time.Duration(st.IntervalMs) * time.Millisecond
	if err != nil {
		var oe *connectors.LarkOAuthError
		if errors.As(err, &oe) && !oe.Transient() {
			log.Printf("lark bind verify %s: %s", id, errkind.Of(err))
			s.dropBindVerify(r.Context(), id, st)
			writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: "error", Message: "Couldn't confirm with " + connectorCloud(c) + ". Try again."})
			return
		}
		st.NextPollAt = time.Now().Add(interval)
		_ = s.saveBindVerify(r.Context(), id, st)
		writeJSON(w, http.StatusOK, st.view(id))
		return
	}
	switch {
	case res.Pending, res.SlowDown:
		if res.SlowDown {
			interval += 5 * time.Second
			st.IntervalMs = int(interval / time.Millisecond)
		}
		st.NextPollAt = time.Now().Add(interval)
		_ = s.saveBindVerify(r.Context(), id, st)
		writeJSON(w, http.StatusOK, st.view(id))
		return
	case res.Err != nil:
		s.dropBindVerify(r.Context(), id, st)
		status := "error"
		switch res.Err.Code {
		case "access_denied":
			status = "denied"
		case "expired_token":
			status = "expired"
		}
		writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: status})
		return
	}
	// Lark named who approved. Someone other than the link's sender: refused, and nothing about
	// either account is shown. The sender: the member confirms once more (see the top).
	if res.OpenID == "" || res.OpenID != t.ExternalID {
		s.dropBindVerify(r.Context(), id, st)
		log.Printf("lark bind: connector %s: user %s approved as a different Lark account than the link's sender", c.ID, userID)
		writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: "mismatch"})
		return
	}
	st.ApprovedOpenID, st.ApprovedName = res.OpenID, res.Name
	st.DeviceCode = "spent" // never polled again
	if err := s.saveBindVerify(r.Context(), id, st); err != nil {
		writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: "error", Message: "Couldn't save the check. Try again."})
		return
	}
	writeJSON(w, http.StatusOK, s.withAccount(r.Context(), st.view(id), userID))
}

// POST /api/connectors/lark/bind/{token}/verify/{id}/confirm → LarkBindVerifyView: the member
// confirms linking the Lark account that approved (status "approved") to their ton618 account.
func (s *Server) handleConfirmLarkBindVerify(w http.ResponseWriter, r *http.Request) {
	_, c, userID, ok := s.bindLinkForMember(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tokenHash := connectors.HashBindToken(chi.URLParam(r, "token"))
	mu := larkBindVerifyLock(id)
	mu.Lock()
	defer mu.Unlock()
	st, ok := s.loadBindVerify(r.Context(), id)
	if !ok || st.TokenHash != tokenHash || st.UserID != userID || st.ConnectorID != c.ID {
		writeJSON(w, http.StatusOK, LarkBindVerifyView{ID: id, Status: "expired"})
		return
	}
	if st.ApprovedOpenID == "" {
		writeError(w, http.StatusConflict, "not_approved", "Approve in "+connectorCloud(c)+" first.")
		return
	}
	s.dropBindVerify(r.Context(), id, st)
	writeJSON(w, http.StatusOK, s.finishLarkBind(r.Context(), c, tokenHash, userID, st.ApprovedOpenID, st.ApprovedName, id))
}

// finishLarkBind links the link's sender to userID when Lark's open_id is that sender, then
// delivers the held message and tells the member.
func (s *Server) finishLarkBind(ctx context.Context, c protocol.Connector, tokenHash, userID, openID, larkName, id string) LarkBindVerifyView {
	t, linked, err := s.db.ConsumeConnectorBindToken(ctx, tokenHash, userID, openID, larkName)
	switch {
	case errors.Is(err, db.ErrBindSenderMismatch):
		log.Printf("lark bind: connector %s: user %s approved as a different Lark account than the link's sender", c.ID, userID)
		return LarkBindVerifyView{ID: id, Status: "mismatch"}
	case errors.Is(err, db.ErrIdentityLinkedElsewhere):
		return LarkBindVerifyView{ID: id, Status: "linked_elsewhere"}
	case errors.Is(err, db.ErrBindTokenUsed):
		return LarkBindVerifyView{ID: id, Status: "used"}
	case err != nil:
		log.Printf("lark bind: connector %s: consume: %s", c.ID, errkind.Of(err))
		return LarkBindVerifyView{ID: id, Status: "error", Message: "Couldn't link right now. Try again."}
	}
	out := LarkBindVerifyView{ID: id, Status: "linked", BotID: c.BotID, BotName: firstNonBlank(c.BotName, connectorBotDisplayName(c))}
	if ws, err := s.db.GetWorkspace(ctx, c.WorkspaceID); err == nil {
		out.WorkspaceName = ws.Name
	}
	// A paused connector (or one whose bot is no longer a captain) delivers nothing: don't tell
	// the person their message is being worked on. The link itself still counts.
	// Either way the sender hears about the link in Lark, so a link they didn't make is visible.
	if s.connectors != nil && c.Enabled {
		var pending connectors.LarkPending
		deliver := (c.IsWorkstreamsScope() || s.validateBot(ctx, c.WorkspaceID, c.BotID) == nil) &&
			json.Unmarshal(t.Pending, &pending) == nil && pending.MessageID != ""
		dctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		go func() {
			defer cancel()
			if deliver {
				_ = s.connectors.DeliverLinkedLark(dctx, c.ID, pending, userID)
			} else if linked {
				_ = s.connectors.NotifyLarkLinked(dctx, c.ID, openID, userID)
			}
		}()
		out.Delivered = deliver
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: protocol.ConnectorsUpdatedEvent, WorkspaceID: c.WorkspaceID})
		if linked {
			s.realtimeHub.BroadcastWorkspaceEvent(connectors.AccountLinkEvent(c, userID, protocol.ConnectorAccountLinkedEvent, larkName, ""))
		}
	}
	return out
}

// afterUnlink refreshes connector views and, when someone else removed it (actorID differs),
// tells the person whose link was removed. Their own removal needs no notice.
func (s *Server) afterUnlink(c protocol.Connector, userID, actorID, via string) {
	if s.realtimeHub == nil {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: protocol.ConnectorsUpdatedEvent, WorkspaceID: c.WorkspaceID})
	if userID != "" && userID != actorID {
		s.realtimeHub.BroadcastWorkspaceEvent(connectors.AccountLinkEvent(c, userID, protocol.ConnectorAccountUnlinkedEvent, "", via))
	}
}

// --- the caller's own links (Settings › Integrations › Lark / Feishu) ---

// GET /api/connectors/lark/linked-accounts → the chat accounts linked to the caller in the
// current workspace.
func (s *Server) handleListMyLinkedAccounts(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.bindCaller(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListLinkedAccounts(r.Context(), s.callerWorkspaceID(r), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to list linked accounts")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// DELETE /api/connectors/lark/linked-accounts/{id}: remove one of the caller's own links.
func (s *Server) handleUnlinkMyLinkedAccount(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.bindCaller(w, r)
	if !ok {
		return
	}
	connectorID, err := s.db.UnlinkOwnConnectorIdentity(r.Context(), s.callerWorkspaceID(r), userID, chi.URLParam(r, "id"), "")
	if err != nil {
		handleDBError(w, err, "linked account not found")
		return
	}
	if c, err := s.db.GetConnector(r.Context(), connectorID); err == nil {
		s.afterUnlink(c, userID, userID, "settings")
	}
	w.WriteHeader(http.StatusNoContent)
}
