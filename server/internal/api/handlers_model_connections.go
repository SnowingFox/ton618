package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
)

// connectionsCaller returns the signed-in user for connection endpoints (people only: API keys
// and agents can't add or read subscriptions).
func (s *Server) connectionsCaller(w http.ResponseWriter, r *http.Request) (workspaceID, userID string, ok bool) {
	p, ok := s.requireHumanActor(w, r)
	if !ok {
		return "", "", false
	}
	if p.APIKeyID != "" {
		writeError(w, http.StatusForbidden, "forbidden", "subscriptions are connected from a signed-in session, not an API key")
		return "", "", false
	}
	userID = s.callerUserID(r)
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to connect a subscription")
		return "", "", false
	}
	return s.callerWorkspaceID(r), userID, true
}

func (s *Server) subscriptionsReady(w http.ResponseWriter) bool {
	if s.subscriptions == nil || !s.subscriptions.Available() {
		writeError(w, http.StatusServiceUnavailable, "subscriptions_unavailable", subscriptions.ErrUnavailable.Error())
		return false
	}
	return true
}

// afterConnectionChange drops cached discovery so the picker reflects the new connection.
func (s *Server) afterConnectionChange() {
	s.invalidateDiscoveryCache()
}

// GET /api/model-connections → ModelConnection[].
func (s *Server) handleListModelConnections(w http.ResponseWriter, r *http.Request) {
	_, userID, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	if s.subscriptions == nil {
		writeJSON(w, http.StatusOK, []protocol.ModelConnection{})
		return
	}
	list, err := s.subscriptions.List(r.Context(), userID)
	if err != nil {
		handleDBError(w, err, "failed to list connections")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// POST /api/model-connections/codex/device → CodexDeviceSession (pending, with the user code).
func (s *Server) handleStartCodexDevice(w http.ResponseWriter, r *http.Request) {
	workspaceID, userID, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	var in struct {
		Scope string `json:"scope"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if !personalConnectionOnly(w, r, in.Scope) {
		return
	}
	// Existing device-code connections continue to renew. Old clients must
	// not create another hosted copy of a person's ChatGPT credentials.
	if !s.localPlan(workspaceID, userID, db.DefaultLocalNodeID) {
		writeError(w, http.StatusGone, "local_only", "Start Sign in with ChatGPT in the local version of TON 618 on your computer.")
		return
	}
	if !s.subscriptionsReady(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	sess, err := s.subscriptions.StartCodexDevice(ctx, workspaceID, userID)
	if err != nil {
		msg := "Couldn't start the ChatGPT sign-in. Try again."
		var apiErr *subscriptions.CodexAPIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
			msg = "OpenAI refused to start a device-code sign-in from this server."
		}
		writeError(w, http.StatusBadGateway, "openai_unreachable", msg)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

// GET /api/model-connections/codex/device/{sessionId} → CodexDeviceSession.
func (s *Server) handleGetCodexDevice(w http.ResponseWriter, r *http.Request) {
	_, userID, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	if s.subscriptions == nil {
		writeError(w, http.StatusNotFound, "not_found", "sign-in session not found")
		return
	}
	sess, found := s.subscriptions.GetCodexDevice(chi.URLParam(r, "sessionId"), userID)
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "sign-in session not found")
		return
	}
	if sess.Status == subscriptions.DeviceConnected {
		s.afterConnectionChange()
	}
	writeJSON(w, http.StatusOK, sess)
}

// DELETE /api/model-connections/codex/device/{sessionId} stops polling.
func (s *Server) handleCancelCodexDevice(w http.ResponseWriter, r *http.Request) {
	_, userID, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	if s.subscriptions == nil || !s.subscriptions.CancelCodexDevice(chi.URLParam(r, "sessionId"), userID) {
		writeError(w, http.StatusNotFound, "not_found", "sign-in session not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE /api/model-connections/{id} removes one of the caller's connections.
func (s *Server) handleDeleteModelConnection(w http.ResponseWriter, r *http.Request) {
	_, userID, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	err := s.subscriptions.Delete(r.Context(), id, userID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "connection not found")
		return
	}
	if err != nil {
		handleDBError(w, err, "failed to remove connection")
		return
	}
	s.afterConnectionChange()
	w.WriteHeader(http.StatusNoContent)
}
