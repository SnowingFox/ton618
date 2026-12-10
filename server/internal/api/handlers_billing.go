package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
)

// requestWorkspaceID is the workspace a billing/grants request acts on: the principal's, or
// the server's default workspace when the caller carries none (local mode).
func (s *Server) requestWorkspaceID(r *http.Request) string {
	if ws := auth.FromContext(r.Context()).WorkspaceID; ws != "" {
		return ws
	}
	return s.workspaceID
}

// requireBillingAdmin allows workspace admins (Principal.IsAdmin: the local owner, or an
// admin/owner API key with the admin scope). The auth middleware puts a resolved principal
// on every request; a request with no principal is anonymous, which local auth mode (one
// trusted user on loopback) treats as the local owner and jwt mode refuses.
func (s *Server) requireBillingAdmin(w http.ResponseWriter, r *http.Request) bool {
	p := auth.FromContext(r.Context())
	if p.IsAdmin() || (p.Kind == auth.PrincipalAnonymous && s.cfg.AuthMode != "jwt") {
		return true
	}
	writeError(w, http.StatusForbidden, "forbidden", "Only workspace admins can do this")
	return false
}

// requestActor names the caller for ledger rows and audit entries.
func (s *Server) requestActor(r *http.Request) (kind, id string) {
	p := auth.FromContext(r.Context())
	switch {
	case p.Kind == auth.PrincipalAnonymous || p.Kind == auth.PrincipalLocalOwner:
		id = p.UserID
		if id == "" {
			id = s.userID
		}
		return string(auth.PrincipalLocalOwner), id
	case p.UserID != "":
		return string(p.Kind), p.UserID
	case p.APIKeyID != "":
		return string(p.Kind), p.APIKeyID
	case p.NodeID != "":
		return string(p.Kind), p.NodeID
	}
	return string(p.Kind), ""
}

func (s *Server) billingReady(w http.ResponseWriter) bool {
	if s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "billing_unavailable", "Billing is not configured on this server")
		return false
	}
	return true
}

func writeBillingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, billing.ErrInvalidAmount), errors.Is(err, billing.ErrUnknownPlan),
		errors.Is(err, billing.ErrInvalidRange), errors.Is(err, billing.ErrInvalidGroup):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func (s *Server) handleListBillingPlans(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	plans, err := s.ledger.ListPlans(r.Context())
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plans)
}

func (s *Server) handleGetBillingAccount(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	acct, err := s.ledger.GetAccount(r.Context(), s.requestWorkspaceID(r))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, acct)
}

func (s *Server) handleListBillingLedger(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "validation_error", "limit must be a positive integer")
			return
		}
		limit = n
	}
	var before int64
	if raw := strings.TrimSpace(q.Get("before")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "validation_error", "before must be a ledger entry id")
			return
		}
		before = n
	}
	entries, err := s.ledger.ListLedger(r.Context(), s.requestWorkspaceID(r), limit, before)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

// parseUsageTime accepts RFC3339 or a UTC date (YYYY-MM-DD). endOfDay turns a date into the
// start of the next day so `to=2026-12-11` includes that whole day.
func parseUsageTime(raw string, endOfDay bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	d, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, err
	}
	if endOfDay {
		d = d.AddDate(0, 0, 1)
	}
	return d.UTC(), nil
}

func (s *Server) handleGetBillingUsage(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	q := r.URL.Query()
	from, err := parseUsageTime(q.Get("from"), false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "from must be RFC3339 or YYYY-MM-DD")
		return
	}
	to, err := parseUsageTime(q.Get("to"), true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "to must be RFC3339 or YYYY-MM-DD")
		return
	}
	report, err := s.ledger.UsageReport(r.Context(), s.requestWorkspaceID(r), from, to, strings.TrimSpace(q.Get("groupBy")))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// handleBillingTopUp adds balance (admin). An Idempotency-Key header makes retries safe.
func (s *Server) handleBillingTopUp(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	var in struct {
		AmountMicros int64  `json:"amountMicros"`
		Note         string `json:"note"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	kind, id := s.requestActor(r)
	acct, err := s.ledger.TopUp(r.Context(), s.requestWorkspaceID(r), in.AmountMicros, in.Note,
		billing.Actor{Kind: kind, ID: id}, strings.TrimSpace(r.Header.Get("Idempotency-Key")))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, acct)
}

// handleChangeBillingPlan switches plan (admin); a new period starts with full allowances.
func (s *Server) handleChangeBillingPlan(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	var in struct {
		PlanID string `json:"planId"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(in.PlanID) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "planId is required")
		return
	}
	kind, id := s.requestActor(r)
	acct, err := s.ledger.ChangePlan(r.Context(), s.requestWorkspaceID(r), in.PlanID, billing.Actor{Kind: kind, ID: id})
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, acct)
}
