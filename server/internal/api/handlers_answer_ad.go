package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/adtopic"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// adsPerPersonPerDay and adsPerDay bound the ad requests of one UTC day. Gravity answers at most
	// 1,000 a day for an account like ours.
	adsPerPersonPerDay = 20
	adsPerDay          = 800
	// adTurnMaxAge: an older turn's claim may be gone from the table, so it gets no ad at all.
	adTurnMaxAge = 24 * time.Hour
)

// adClaim is the reply: one broad topic, or why there is none. It says nothing about the person.
type adClaim struct {
	Topic string `json:"topic,omitempty"`
	// Reason is "not_here" (also for a turn that is not the caller's or was asked for before),
	// "no_topic" or "limit".
	Reason string `json:"reason,omitempty"`
}

// handleClaimAnswerAd is POST /api/threads/{id}/turns/{turnId}/ad-claim. The web host calls it with
// the reader's own session before it asks for an ad under that turn's answer. It gives a topic once
// per turn. The message itself never leaves this server.
func (s *Server) handleClaimAnswerAd(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, http.StatusOK, s.claimAnswerAd(r))
}

func (s *Server) claimAnswerAd(r *http.Request) adClaim {
	no := adClaim{Reason: "not_here"}
	ctx, p, uid := r.Context(), auth.FromContext(r.Context()), s.callerUserID(r)
	person := (p.Kind == auth.PrincipalUser || p.Kind == auth.PrincipalLocalOwner) && p.APIKeyID == ""
	if s.db == nil || !person || uid == "" {
		return no
	}
	thread, err := s.db.GetThread(ctx, strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil || !s.canAccessThread(p, thread) || !ownPlainThread(thread) || !s.threadOnlyViewer(ctx, thread, uid) {
		return no
	}
	turn, err := s.db.GetTurn(ctx, strings.TrimSpace(chi.URLParam(r, "turnId")))
	if err != nil || turn.ThreadID != thread.ID || turn.ID != thread.LastTurnID || turn.UserID != uid || turn.Source != nil {
		return no
	}
	// The page asks when the answer ends; the row may be a moment behind.
	if turn.Status != protocol.TurnStatusCompleted && turn.Status != protocol.TurnStatusRunning {
		return no
	}
	if started, err := time.Parse(time.RFC3339Nano, turn.StartedAt); err != nil || time.Since(started) > adTurnMaxAge {
		return no
	}
	// Turned off in Settings (TON-409): their message is not looked at. Not knowing counts as off.
	if prefs, err := s.db.GetUserPreferences(ctx, uid); err != nil || !prefs.AnswerAds {
		return no
	}
	topic := adtopic.For(turn.UserMessage)
	if topic == "" {
		return adClaim{Reason: "no_topic"}
	}
	claimed, err := s.db.ClaimAnswerAd(ctx, turn.ID, uid, adsPerPersonPerDay, adsPerDay)
	if err != nil {
		return no
	}
	if claimed != db.AdClaimed {
		return adClaim{Reason: string(claimed)}
	}
	return adClaim{Topic: topic}
}

// ownPlainThread: not a captain or workstream, their crew, a chat integration or a side thread.
func ownPlainThread(t protocol.Thread) bool {
	return !t.IsCaptain && t.CaptainID == "" && t.IntegrationBotID == "" && t.OriginThreadID == "" && t.ParentThreadID == ""
}
