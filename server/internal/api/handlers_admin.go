package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// mountAdminRoutes registers /api/admin/* (observability; packages/core/protocol/admin.ts).
func (s *Server) mountAdminRoutes(api chi.Router) {
	api.Route("/admin", func(r chi.Router) {
		r.Use(s.requireAdmin)
		// Reports on the caller's own workspace, also for its owners and admins: they have no other place for them yet
		// (TON-622). The /admin page itself is the operator's only.
		r.Get("/overview", s.handleAdminOverview)
		r.Get("/usage-overview", s.handleAdminUsageOverview) // scope=all: the operator
		r.Get("/events", s.handleAdminEvents)
		r.Get("/runs", s.handleAdminRuns)
		r.Get("/runs/{turnId}/trace", s.handleAdminTrace)
		r.Get("/stability", s.handleAdminStability)
		r.Get("/gateway", s.handleAdminGateway)
		r.Get("/audit", s.handleAdminAudit)
		// The platform: its operator only.
		r.Group(func(r chi.Router) {
			r.Use(s.requireOperator)
			r.Get("/machines", s.handleAdminMachines)
			r.Get("/machines/{id}/metrics", s.handleAdminMachineMetrics)
			r.Get("/storage", s.handleAdminStorage)
			r.Post("/billing/topup", s.handleBillingTopUp)
			r.Post("/billing/plan", s.handleChangeBillingPlan)
			r.Get("/enterprise-requests", s.handleListEnterpriseRequests)
			// TON-203: cloud services and every workspace's sandboxes.
			s.mountCloudAdminRoutes(r)
			s.mountTurnHoldRoutes(r)
			// Workspace owners and admins manage people with /workspaces/{id}/members.
			r.Get("/users", s.handleAdminUsers)
			r.Patch("/users/{id}", s.handleAdminSetUserRole)
		})
	})
}

// requireOperator admits only the server's operator (isBillingOperator), whatever somebody is in a workspace.
func (s *Server) requireOperator(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.requireBillingOperator(w, r) {
			next.ServeHTTP(w, r)
		}
	})
}

// requireAdmin admits workspace admins, the local owner and — until an authenticator installs
// principals — anonymous loopback callers (local mode).
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p.IsAdmin() || p.Kind == auth.PrincipalLocalOwner || p.Kind == auth.PrincipalAnonymous {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusForbidden, "forbidden", "admin access required")
	})
}

// adminWorkspace is the workspace the admin views are scoped to.
func (s *Server) adminWorkspace(r *http.Request) string {
	if ws := auth.FromContext(r.Context()).WorkspaceID; ws != "" {
		return ws
	}
	return s.workspaceID
}

// adminQuery returns the telemetry query (an empty one when telemetry is not wired).
func (s *Server) adminQuery() *telemetry.Query {
	if s.telemetryQuery != nil {
		return s.telemetryQuery
	}
	q := telemetry.NewQuery(nil)
	s.wireAdminQuery(q)
	return q
}

// wireAdminQuery fills the query's main-database hooks that were not injected with the plain
// SQL readers in db/repo_admin.go.
func (s *Server) wireAdminQuery(q *telemetry.Query) {
	if q == nil || s.db == nil {
		return
	}
	store := s.db
	if q.MachineCounts == nil {
		q.MachineCounts = func(ctx context.Context, ws string) (map[string]int, int, int, int) {
			by, total, awake, capGB, err := store.AdminMachineCounts(ctx, ws)
			if err != nil {
				return map[string]int{}, 0, 0, 0
			}
			return by, total, awake, capGB
		}
	}
	if q.BillingTotals == nil {
		q.BillingTotals = func(ctx context.Context, ws string, from, to time.Time) (int64, int64, int64) {
			mm, mmic, model, err := store.AdminBillingTotals(ctx, ws, from, to)
			if err != nil {
				return 0, 0, 0
			}
			return mm, mmic, model
		}
	}
	if q.MachineNames == nil {
		q.MachineNames = func(ctx context.Context, ws string, ids []string) map[string]string {
			names, _ := store.AdminMachineNames(ctx, ws, ids)
			return names
		}
	}
}

func writeAdminError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, telemetry.ErrInvalidRange):
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
	case errors.Is(err, telemetry.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, "invalid_cursor", err.Error())
	case errors.Is(err, telemetry.ErrNoTrace):
		writeError(w, http.StatusNotFound, "not_found", "no trace recorded for this run")
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

// adminLimit parses ?limit= (default and cap from telemetry).
func adminLimit(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return telemetry.DefaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, errors.New("limit must be a positive integer")
	}
	return telemetry.ClampLimit(n), nil
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	label, d, err := telemetry.ParseRange(r.URL.Query().Get("range"), "24h")
	if err != nil {
		writeAdminError(w, err)
		return
	}
	ov, err := s.adminQuery().Overview(r.Context(), s.adminWorkspace(r), label, d)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleAdminMachines(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusOK, []db.AdminMachine{})
		return
	}
	list, err := s.db.ListAdminMachines(r.Context(), s.adminWorkspace(r), machines.DefaultPolicy())
	if err != nil {
		writeAdminError(w, err)
		return
	}
	ids := make([]string, 0, len(list))
	for _, m := range list {
		ids = append(ids, m.ID)
	}
	if latest, err := s.adminQuery().LatestMetrics(r.Context(), ids); err == nil {
		for i := range list {
			if m, ok := latest[list[i].ID]; ok {
				list[i].LatestMetrics = m
			}
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleAdminMachineMetrics(w http.ResponseWriter, r *http.Request) {
	machineID := chi.URLParam(r, "id")
	_, d, err := telemetry.ParseRange(r.URL.Query().Get("range"), "1h")
	if err != nil {
		writeAdminError(w, err)
		return
	}
	if s.db != nil {
		names, err := s.db.AdminMachineNames(r.Context(), s.adminWorkspace(r), []string{machineID})
		if err != nil {
			writeAdminError(w, err)
			return
		}
		if _, ok := names[machineID]; !ok {
			writeError(w, http.StatusNotFound, "not_found", "machine not found")
			return
		}
	}
	series, err := s.adminQuery().MachineMetricsSeries(r.Context(), machineID, d)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	series.Samples = mergeMetricSamples(series.Samples, s.RecentMetrics(machineID, time.Now().Add(-d)))
	writeJSON(w, http.StatusOK, series)
}

func (s *Server) handleAdminEvents(w http.ResponseWriter, r *http.Request) {
	limit, err := adminLimit(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	qp := r.URL.Query()
	evs, err := s.adminQuery().Events(r.Context(), s.adminWorkspace(r), telemetry.EventFilter{
		Type:      qp.Get("type"),
		MachineID: qp.Get("machineId"),
		ThreadID:  qp.Get("threadId"),
		TurnID:    qp.Get("turnId"),
		TraceID:   qp.Get("traceId"),
		Severity:  qp.Get("severity"),
		Limit:     limit,
		Before:    qp.Get("before"),
	})
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, evs)
}

func (s *Server) handleAdminRuns(w http.ResponseWriter, r *http.Request) {
	limit, err := adminLimit(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	qp := r.URL.Query()
	runs, err := s.adminQuery().Runs(r.Context(), s.adminWorkspace(r), telemetry.RunFilter{
		Status:    qp.Get("status"),
		MachineID: qp.Get("machineId"),
		ThreadID:  qp.Get("threadId"),
		Limit:     limit,
		Before:    qp.Get("before"),
	})
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleAdminTrace(w http.ResponseWriter, r *http.Request) {
	tr, err := s.adminQuery().Trace(r.Context(), s.adminWorkspace(r), chi.URLParam(r, "turnId"))
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tr)
}

func (s *Server) handleAdminStability(w http.ResponseWriter, r *http.Request) {
	label, d, err := telemetry.ParseRange(r.URL.Query().Get("range"), "7d")
	if err != nil {
		writeAdminError(w, err)
		return
	}
	st, err := s.adminQuery().Stability(r.Context(), s.adminWorkspace(r), label, d)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminGateway(w http.ResponseWriter, r *http.Request) {
	limit, err := adminLimit(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	qp := r.URL.Query()
	reqs, err := s.adminQuery().GatewayRequests(r.Context(), s.adminWorkspace(r), telemetry.GatewayFilter{
		APIKeyID: qp.Get("apiKeyId"),
		ThreadID: qp.Get("threadId"),
		TurnID:   qp.Get("turnId"),
		Model:    qp.Get("model"),
		Limit:    limit,
		Before:   qp.Get("before"),
	})
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reqs)
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	limit, err := adminLimit(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_limit", err.Error())
		return
	}
	qp := r.URL.Query()
	entries, err := s.adminQuery().Audit(r.Context(), s.adminWorkspace(r), telemetry.AuditFilter{
		Action:  qp.Get("action"),
		ActorID: qp.Get("actorId"),
		Outcome: qp.Get("outcome"),
		Limit:   limit,
		Before:  qp.Get("before"),
	})
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}
