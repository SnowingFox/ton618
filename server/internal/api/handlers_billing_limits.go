package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Plan limits, spending caps and the Enterprise contact (TON-621). JSON: @ton618/core/protocol billing-limits.

func (s *Server) mountBillingLimitRoutes(api chi.Router) {
	api.Get("/billing/limits", s.handleGetPlanLimits)
	api.Get("/billing/caps", s.handleGetBillingCaps)
	api.Patch("/billing/caps", s.handleUpdateBillingCaps)
	api.Put("/billing/caps/members/{userId}", s.handleSetMemberCap)
	api.Delete("/billing/caps/members/{userId}", s.handleSetMemberCap)
	api.Post("/billing/contact", s.handleEnterpriseContact)
}

type limitUse struct {
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"`
}

type planLimitsJSON struct {
	Enforced    bool     `json:"enforced"`
	PlanID      string   `json:"planId"`
	MemoryMB    limitUse `json:"memoryMb"`
	LargestSize struct {
		VCPU     int `json:"vcpu"`
		MemoryGB int `json:"memoryGb"`
	} `json:"largestSize"`
	DriveBytes        limitUse            `json:"driveBytes"`
	SnapshotBytes     limitUse            `json:"snapshotBytes"`
	Waiting           int                 `json:"waiting"`
	AutomationMinutes int                 `json:"automationMinutes"`
	Pause             *protocol.WorkPause `json:"pause,omitempty"`
	// SnapshotSizeUnknown: a provider doesn't say how large a snapshot is, so SnapshotBytes is too low.
	SnapshotSizeUnknown bool `json:"snapshotSizeUnknown,omitempty"`
	// Nothing: this server has no limits, and the workspace has used nothing, so Billing has nothing to show.
	Nothing bool `json:"nothing,omitempty"`
}

// GET /api/billing/limits
func (s *Server) handleGetPlanLimits(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	ctx, ws := r.Context(), s.requestWorkspaceID(r)
	plan, enforced, err := s.ledger.PlanOf(ctx, ws)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	use, err := s.db.WorkspacePlanUse(ctx, ws)
	if err != nil {
		handleDBError(w, err, "read plan use failed")
		return
	}
	out := planLimitsJSON{Enforced: enforced, PlanID: plan.ID, MemoryMB: limitUse{Used: use.MemoryMB}, DriveBytes: limitUse{Used: use.DriveBytes},
		SnapshotBytes: limitUse{Used: use.SnapshotBytes}, Waiting: use.Waiting, AutomationMinutes: int(automations.MinInterval / time.Minute),
		SnapshotSizeUnknown: use.SnapshotUnsized}
	if !enforced {
		if out.PlanID, err = s.ledger.PlanID(ctx, ws); err != nil {
			writeBillingError(w, err)
			return
		}
		if out.Nothing, err = s.nothingUsed(ctx, ws); err != nil {
			writeBillingError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.MemoryMB.Limit = int64(plan.MemoryCapGB) << 10
	out.LargestSize.VCPU, out.LargestSize.MemoryGB = plan.MaxVCPU, plan.MaxMemoryGB
	out.DriveBytes.Limit, out.SnapshotBytes.Limit = int64(plan.DriveGB)<<30, int64(plan.SnapshotGB)<<30
	pause, _, err := s.ledger.WorkPause(ctx, ws, s.callerUserID(r), billing.Billed{Cloud: s.cloudOn(ctx), Official: !s.officialOff()})
	if err != nil {
		writeBillingError(w, err)
		return
	}
	out.Pause = s.workPauseView(ctx, ws, pause)
	writeJSON(w, http.StatusOK, out)
}

// nothingUsed says that Billing has nothing to show for a workspace on a server without limits.
func (s *Server) nothingUsed(ctx context.Context, workspaceID string) (bool, error) {
	if recorded, err := s.ledger.AnythingRecorded(ctx, workspaceID); err != nil || recorded {
		return false, err
	}
	use, err := s.db.WorkspacePlanUse(ctx, workspaceID)
	return use.MemoryMB+use.DriveBytes+use.SnapshotBytes == 0, err
}

// billingMode is what Billing is on this server, for the list of Settings before anything else has loaded: "" when it isn't known.
func (s *Server) billingMode(ctx context.Context, workspaceID string) string {
	if s.ledger == nil {
		return ""
	}
	if s.ledger.Enforced() {
		return protocol.BillingLimits
	}
	nothing, err := s.nothingUsed(ctx, workspaceID)
	switch {
	case err != nil:
		return ""
	case nothing:
		return protocol.BillingNone
	}
	return protocol.BillingUse
}

// mostRaisers is how many people a pause names.
const mostRaisers = 5

// workPauseView is p for a person, with who can add credits or raise the cap.
func (s *Server) workPauseView(ctx context.Context, workspaceID string, p *billing.Pause) *protocol.WorkPause {
	if p == nil {
		return nil
	}
	out := &protocol.WorkPause{Code: p.Code, Message: p.Message}
	if !p.ResetsAt.IsZero() {
		out.ResetsAt = p.ResetsAt.UTC().Format(time.RFC3339)
	}
	if s.db == nil {
		return out
	}
	members, err := s.db.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return out // the reason stands without the names
	}
	for _, m := range members {
		if auth.Role(m.Role).AtLeast(auth.RoleAdmin) && len(out.RaisedBy) < mostRaisers {
			out.RaisedBy = append(out.RaisedBy, protocol.PauseRaiser{UserID: m.UserID, Name: firstNonEmpty(strings.TrimSpace(m.Name), m.GitHubLogin)})
		}
	}
	return out
}

type spendCapJSON struct {
	CapMicros   *int64 `json:"capMicros"`
	SpentMicros int64  `json:"spentMicros"`
}

type memberCapJSON struct {
	spendCapJSON
	UserID    string `json:"userId"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	Own       bool   `json:"own"`
}

type billingCapsJSON struct {
	Enforced            bool            `json:"enforced"`
	Month               string          `json:"month"`
	ResetsAt            string          `json:"resetsAt"`
	Organization        spendCapJSON    `json:"organization"`
	MemberDefaultMicros *int64          `json:"memberDefaultMicros"`
	Members             []memberCapJSON `json:"members"`
	CanEdit             bool            `json:"canEdit"`
}

func (s *Server) isBillingAdmin(r *http.Request) bool {
	p := auth.FromContext(r.Context())
	return p.IsAdmin() || p.Kind == auth.PrincipalAnonymous && s.cfg.AuthMode != "jwt"
}

// GET /api/billing/caps: a member reads the workspace's cap and their own, an owner or admin everybody's.
func (s *Server) handleGetBillingCaps(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	s.writeBillingCaps(w, r)
}

func (s *Server) writeBillingCaps(w http.ResponseWriter, r *http.Request) {
	ctx, ws, me, admin := r.Context(), s.requestWorkspaceID(r), s.callerUserID(r), s.isBillingAdmin(r)
	caps, err := s.ledger.Caps(ctx, ws)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	members, err := s.db.ListWorkspaceMembers(ctx, ws)
	if err != nil {
		handleDBError(w, err, "list members failed")
		return
	}
	out := billingCapsJSON{Enforced: s.ledger.Enforced(), Month: caps.Month.Format("2006-01-02"), ResetsAt: caps.ResetsAt.Format(time.RFC3339),
		Organization: spendCapJSON{caps.OrganizationMicros, caps.OrganizationSpent}, MemberDefaultMicros: caps.MemberDefaultMicros,
		Members: []memberCapJSON{}, CanEdit: admin && s.ledger.Enforced()}
	for _, m := range members {
		if !admin && m.UserID != me {
			continue
		}
		row := memberCapJSON{UserID: m.UserID, Name: firstNonEmpty(strings.TrimSpace(m.Name), m.Email), AvatarURL: m.AvatarURL,
			spendCapJSON: spendCapJSON{CapMicros: caps.MemberDefaultMicros, SpentMicros: caps.Spent[m.UserID]}}
		if own, ok := caps.Own[m.UserID]; ok {
			row.CapMicros, row.Own = own, true
		}
		out.Members = append(out.Members, row)
	}
	writeJSON(w, http.StatusOK, out)
}

// mayChangeCaps: owners and admins, themselves in the app, on a server that bills.
func (s *Server) mayChangeCaps(w http.ResponseWriter, r *http.Request) bool {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) || !s.requirePerson(w, r, changeSpendingCaps) {
		return false
	}
	if !s.ledger.Enforced() {
		writeError(w, http.StatusConflict, "billing_not_enforced", "This server doesn't bill, so there is nothing to cap")
		return false
	}
	return true
}

// capChange reads a cap that is missing (nil), null (none) or an amount.
func capChange(raw json.RawMessage) (*billing.CapChange, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	c := &billing.CapChange{}
	return c, json.Unmarshal(raw, &c.Micros)
}

// PATCH /api/billing/caps {organizationMicros?, memberDefaultMicros?}
func (s *Server) handleUpdateBillingCaps(w http.ResponseWriter, r *http.Request) {
	if !s.mayChangeCaps(w, r) {
		return
	}
	var in struct {
		Organization json.RawMessage `json:"organizationMicros"`
		Member       json.RawMessage `json:"memberDefaultMicros"`
	}
	err := decodeJSON(r, &in)
	var org, member *billing.CapChange
	if err == nil {
		org, err = capChange(in.Organization)
	}
	if err == nil {
		member, err = capChange(in.Member)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "a cap is a whole number of micro-USD, or null for none")
		return
	}
	kind, id := s.requestActor(r)
	if err := s.ledger.SetCaps(r.Context(), s.requestWorkspaceID(r), org, member, billing.Actor{Kind: kind, ID: id}); err != nil {
		writeBillingError(w, err)
		return
	}
	s.writeBillingCaps(w, r)
}

// PUT /api/billing/caps/members/{userId} {capMicros}, or DELETE for everybody's cap again.
func (s *Server) handleSetMemberCap(w http.ResponseWriter, r *http.Request) {
	if !s.mayChangeCaps(w, r) {
		return
	}
	ws, user := s.requestWorkspaceID(r), strings.TrimSpace(chi.URLParam(r, "userId"))
	if _, err := s.db.GetWorkspaceMemberRole(r.Context(), ws, user); err != nil {
		handleDBError(w, err, "this person is not in the workspace")
		return
	}
	var change *billing.CapChange
	if r.Method == http.MethodPut {
		var in struct {
			Cap json.RawMessage `json:"capMicros"`
		}
		err := decodeJSON(r, &in)
		if err == nil {
			change, err = capChange(in.Cap)
		}
		if err != nil || change == nil {
			writeError(w, http.StatusBadRequest, "validation_error", "capMicros is a whole number of micro-USD, or null for none")
			return
		}
	}
	kind, id := s.requestActor(r)
	if err := s.ledger.SetMemberCap(r.Context(), ws, user, change, billing.Actor{Kind: kind, ID: id}); err != nil {
		writeBillingError(w, err)
		return
	}
	s.writeBillingCaps(w, r)
}

const (
	contactsPerDay = 3
	mostContacts   = 200
)

var companySizes = map[string]bool{"1-10": true, "11-50": true, "51-200": true, "201-1000": true, "1000+": true}

// POST /api/billing/contact: a signed-in person asks about Enterprise.
func (s *Server) handleEnterpriseContact(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireHumanActor(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		Company string `json:"company"`
		Size    string `json:"size"`
		Message string `json:"message"`
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	in.Company, in.Size, in.Message = strings.TrimSpace(in.Company), strings.TrimSpace(in.Size), strings.TrimSpace(in.Message)
	switch {
	case in.Company == "" || len(in.Company) > 200:
		writeError(w, http.StatusBadRequest, "validation_error", "company is required, with at most 200 characters")
		return
	case !companySizes[in.Size]:
		writeError(w, http.StatusBadRequest, "validation_error", "size must be 1-10, 11-50, 51-200, 201-1000 or 1000+")
		return
	case in.Message == "" || len(in.Message) > 4000:
		writeError(w, http.StatusBadRequest, "validation_error", "message is required, with at most 4,000 characters")
		return
	}
	out, err := s.db.AddEnterpriseRequest(r.Context(), db.EnterpriseRequest{ID: "ent_" + uuid.NewString(), WorkspaceID: s.requestWorkspaceID(r),
		UserID: firstNonEmpty(p.UserID, s.callerUserID(r)), Company: in.Company, Size: in.Size, Message: in.Message}, contactsPerDay)
	if errors.Is(err, db.ErrTooManyRequests) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "We have your messages. You can send another one tomorrow")
		return
	}
	if err != nil {
		handleDBError(w, err, "store the message failed")
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// GET /api/admin/enterprise-requests (server operator)
func (s *Server) handleListEnterpriseRequests(w http.ResponseWriter, r *http.Request) {
	if !s.requireBillingOperator(w, r) {
		return
	}
	out, err := s.db.ListEnterpriseRequests(r.Context(), mostContacts)
	if err != nil {
		handleDBError(w, err, "list enterprise requests failed")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// planDriveQuota is the Drive storage of a workspace's plan (0 = no limit). A server that doesn't bill has its own setting.
func (s *Server) planDriveQuota(ctx context.Context, workspaceID string) (int64, bool) {
	if s.ledger == nil {
		return 0, false
	}
	plan, enforced, err := s.ledger.PlanOf(ctx, workspaceID)
	return int64(plan.DriveGB) << 30, enforced && err == nil
}

// workPause is billing's answer for a turn that is about to start. Its model calls count for the person it acts for, its
// sandbox for whoever made the thread.
func (s *Server) workPause(ctx context.Context, w turn.PausedWork) (*protocol.WorkPause, bool, error) {
	official := isOfficialRoute(w.RouteID, w.ModelKey)
	pause, onCredits, err := s.ledger.WorkPause(ctx, w.WorkspaceID, w.UserID, billing.Billed{Official: official})
	if pause != nil && s.modelGateway.MayServeUnbilled(ctx, w.WorkspaceID, w.UserID) {
		pause = nil // each call decides
	}
	if err == nil && pause == nil && w.Cloud && (s.cloud == nil || !s.cloud.OwnService(w.WorkspaceID)) {
		pause, _, err = s.ledger.WorkPause(ctx, w.WorkspaceID, w.SandboxOwner, billing.Billed{Cloud: true})
	}
	return s.workPauseView(ctx, w.WorkspaceID, pause), onCredits, err
}
