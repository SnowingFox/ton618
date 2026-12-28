package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
)

func readLimitedBody(r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r.Body, limit))
}

// requestWorkspaceID is the workspace a billing/grants request acts on: the principal's, or
// the server's default workspace when the caller carries none (local mode).
func (s *Server) requestWorkspaceID(r *http.Request) string {
	return s.callerWorkspaceID(r)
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

// requireBillingOperator allows only the server operator: the one who pays for Official model
// supply and cloud machines. It gates everything that adds credits, changes a plan or lifts the
// out-of-credits stop without a payment (manual grants, allow_overdraft). Never a workspace
// owner or admin as such: every sign-up owns a personal workspace.
//   - local auth mode: the local owner (loopback, local secret), or the local owner's own
//     admin API key;
//   - both modes: the operator's user (TON618_OFFICIAL_OWNER_USER_ID) with an admin principal
//     (owner/admin of the request's workspace, admin scope).
func (s *Server) requireBillingOperator(w http.ResponseWriter, r *http.Request) bool {
	if s.isBillingOperator(r) {
		return true
	}
	writeError(w, http.StatusForbidden, "operator_only", "Only the server operator can do this")
	return false
}

func (s *Server) isBillingOperator(r *http.Request) bool {
	return s.isBillingOperatorPrincipal(auth.FromContext(r.Context()))
}

func (s *Server) isBillingOperatorPrincipal(p auth.Principal) bool {
	if op := s.cfg.BillingOperatorUserID(); op != "" && p.Kind == auth.PrincipalUser && p.UserID == op && p.IsAdmin() {
		return true
	}
	if s.cfg.AuthMode == "jwt" {
		return false
	}
	switch p.Kind {
	case auth.PrincipalLocalOwner, auth.PrincipalAnonymous: // anonymous: no authenticator wired (local mode)
		return true
	case auth.PrincipalUser:
		return s.userID != "" && p.UserID == s.userID && p.IsAdmin()
	}
	return false
}

// Self-serve checkout modes (BillingAccount.checkout, AuthProviders.billingCheckout).
const (
	checkoutStripe      = "stripe"      // Stripe Checkout; credits and plans land via the signed webhook
	checkoutInstant     = "instant"     // TON618_BILLING_INSTANT_TOPUP on a loopback dev server: granted without payment
	checkoutUnavailable = "unavailable" // no payment provider: checkout is 503 billing_unavailable
)

// checkoutMode is how self-serve checkout works on this server. Without Stripe nothing is
// granted, unless the dev-only instant flag is set on a server nobody else can reach.
func (s *Server) checkoutMode() string {
	switch {
	case s.stripe != nil && s.stripe.Enabled():
		return checkoutStripe
	case s.cfg.BillingInstantTopUpEnabled():
		return checkoutInstant
	default:
		return checkoutUnavailable
	}
}

// checkoutAvailable writes 503 billing_unavailable when self-serve checkout cannot take a
// payment on this server.
func (s *Server) checkoutAvailable(w http.ResponseWriter) bool {
	if s.checkoutMode() != checkoutUnavailable {
		return true
	}
	writeError(w, http.StatusServiceUnavailable, "billing_unavailable",
		"Payments are not set up on this server yet, so credits and plans can't be bought right now")
	return false
}

// accountJSON is the BillingAccount the API returns: the ledger view plus how this caller may
// fund it (checkout mode, operator grants).
type accountJSON struct {
	billing.AccountView
	Checkout string `json:"checkout"`
	Operator bool   `json:"operator,omitempty"`
	// CloudFree is the caller's own free Cloud time this month, over all their workspaces.
	CloudFree *billing.CloudFree `json:"cloudFree,omitempty"`
	// ModelFree is the same for Official models, and ModelFreeService what all calls cost, against the cap (operator only).
	ModelFree        *billing.ModelFree        `json:"modelFree,omitempty"`
	ModelFreeService *billing.ModelFreeService `json:"modelFreeService,omitempty"`
	// OfficialPausedUntil: the cap is reached. Everybody reads it, without the amounts, also where nothing is free.
	OfficialPausedUntil *time.Time `json:"officialPausedUntil,omitempty"`
}

func (s *Server) accountResponse(r *http.Request, acct billing.AccountView) accountJSON {
	out := accountJSON{AccountView: acct, Checkout: s.checkoutMode(), Operator: s.isBillingOperator(r)}
	if s.cloudOn(r.Context()) {
		out.CloudFree, _ = s.ledger.CloudFree(r.Context(), s.callerUserID(r))
	}
	if s.modelGateway != nil && !s.officialOff() {
		mine, all, _ := s.ledger.ModelFree(r.Context(), s.callerUserID(r))
		// Nobody reads about free models where there are none for them yet.
		if models, known := s.modelGateway.RemoteModelsFor(r.Context(), acct.WorkspaceID, s.callerUserID(r)); !known || len(models) > 0 {
			out.ModelFree = mine
			if all.UsedUp() {
				out.OfficialPausedUntil = &all.ResetsAt
			}
		}
		if out.Operator {
			out.ModelFreeService = all
		}
	}
	return out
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
		errors.Is(err, billing.ErrInvalidRange), errors.Is(err, billing.ErrInvalidGroup),
		errors.Is(err, billing.ErrInvalidPolicy), errors.Is(err, billing.ErrInvalidInterval),
		errors.Is(err, billing.ErrPlanNotPurchasable):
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
	writeJSON(w, http.StatusOK, s.accountResponse(r, acct))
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
	entries, err := s.ledger.ListLedger(r.Context(), s.requestWorkspaceID(r), s.threadsForReader(r), limit, before)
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
	report, err := s.ledger.UsageReport(r.Context(), s.requestWorkspaceID(r), s.threadsForReader(r), from, to, strings.TrimSpace(q.Get("groupBy")))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// operatorTargetWorkspace is the workspace an operator grant applies to: body workspaceId
// (support grants to any workspace), else the caller's. It writes 404 for an unknown id.
func (s *Server) operatorTargetWorkspace(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	wsID := strings.TrimSpace(raw)
	if wsID == "" {
		return s.requestWorkspaceID(r), true
	}
	if s.db != nil {
		if _, err := s.db.GetWorkspace(r.Context(), wsID); err != nil {
			writeError(w, http.StatusNotFound, "not_found", "workspace not found")
			return "", false
		}
	}
	return wsID, true
}

// POST /api/admin/billing/topup { amountMicros, note?, workspaceId? } (operator only): adds
// balance by hand, without a payment (support credit). An Idempotency-Key header makes retries
// safe.
func (s *Server) handleBillingTopUp(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingOperator(w, r) {
		return
	}
	var in struct {
		AmountMicros int64  `json:"amountMicros"`
		Note         string `json:"note"`
		WorkspaceID  string `json:"workspaceId"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	wsID, ok := s.operatorTargetWorkspace(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	note := strings.TrimSpace(in.Note)
	if note == "" {
		note = "Operator credit"
	}
	kind, id := s.requestActor(r)
	acct, err := s.ledger.TopUp(r.Context(), wsID, in.AmountMicros, note,
		billing.Actor{Kind: kind, ID: id}, strings.TrimSpace(r.Header.Get("Idempotency-Key")))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.accountResponse(r, acct))
}

// POST /api/admin/billing/plan { planId, workspaceId? } (operator only): switches plan by hand,
// without a payment; a new period starts with full allowances.
func (s *Server) handleChangeBillingPlan(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingOperator(w, r) {
		return
	}
	var in struct {
		PlanID      string `json:"planId"`
		WorkspaceID string `json:"workspaceId"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(in.PlanID) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "planId is required")
		return
	}
	wsID, ok := s.operatorTargetWorkspace(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	kind, id := s.requestActor(r)
	acct, err := s.ledger.ChangePlan(r.Context(), wsID, in.PlanID, billing.Actor{Kind: kind, ID: id})
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.accountResponse(r, acct))
}

// PATCH /api/billing/policy { outOfCreditsPolicy?, creditsFallback? } (workspace admin)
func (s *Server) handleUpdateBillingPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) || !s.requirePerson(w, r, changeCreditsPolicy) {
		return
	}
	var in struct {
		OutOfCreditsPolicy string `json:"outOfCreditsPolicy"`
		CreditsFallback    string `json:"creditsFallback"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	wsID := s.requestWorkspaceID(r)
	kind, id := s.requestActor(r)
	// Overdraft lets Official calls and cloud machines run past $0 on credit nobody collects
	// (there is no invoicing), so only the operator may turn it on. Anyone may turn it off.
	if strings.TrimSpace(in.OutOfCreditsPolicy) == billing.PolicyAllowOverdraft && !s.requireBillingOperator(w, r) {
		return
	}
	if p := strings.TrimSpace(in.OutOfCreditsPolicy); p != "" {
		if _, err := s.ledger.SetOutOfCreditsPolicy(r.Context(), wsID, p, billing.Actor{Kind: kind, ID: id}); err != nil {
			writeBillingError(w, err)
			return
		}
	}
	if fb := strings.TrimSpace(in.CreditsFallback); fb != "" && s.db != nil {
		if fb != "ask_before_credits" && fb != "auto_credits" && fb != "block" {
			writeError(w, http.StatusBadRequest, "validation_error", "creditsFallback must be ask_before_credits, auto_credits, or block")
			return
		}
		_, _ = s.db.UpdateWorkspace(r.Context(), wsID, db.WorkspacePatch{CreditsFallback: &fb})
	}
	acct, err := s.ledger.GetAccount(r.Context(), wsID)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.accountResponse(r, acct))
}

// POST /api/billing/checkout/credits { amountMicros, returnUrl? } (workspace admin)
// Starts a Stripe Checkout; the credits land only when Stripe's signed webhook confirms the
// payment. Without Stripe it is 503 billing_unavailable and grants nothing, except on a
// loopback dev server with TON618_BILLING_INSTANT_TOPUP=1 (mode "instant").
func (s *Server) handleBillingCheckoutCredits(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) || !s.checkoutAvailable(w) {
		return
	}
	var in struct {
		AmountMicros int64  `json:"amountMicros"`
		ReturnURL    string `json:"returnUrl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	if in.AmountMicros < billing.MinCreditsCheckoutMicros {
		writeError(w, http.StatusBadRequest, "validation_error", "minimum credit purchase is $5")
		return
	}
	if in.AmountMicros > billing.MaxTopUpMicros {
		writeError(w, http.StatusBadRequest, "validation_error", "maximum credit purchase is $1,000,000")
		return
	}
	wsID := s.requestWorkspaceID(r)
	if s.checkoutMode() == checkoutStripe {
		origin := s.requestOrigin(r)
		ret := safeReturn(in.ReturnURL)
		if ret == "/" {
			ret = "/settings/billing"
		}
		var custID, custEmail string
		if s.db != nil {
			if rawAcct, err := s.db.GetBillingAccount(r.Context(), wsID); err == nil {
				custID = rawAcct.StripeCustomerID
			}
			if uid := s.callerUserID(r); uid != "" {
				if u, err := s.db.GetUser(r.Context(), uid); err == nil {
					custEmail = u.Email
				}
			}
		}
		checkoutURL, err := s.stripe.CreateCreditsCheckout(
			r.Context(), wsID, custID, custEmail, in.AmountMicros,
			origin+ret+"?billing=success", origin+ret+"?billing=cancelled",
		)
		if err != nil {
			writeStripeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mode": checkoutStripe, "checkoutUrl": checkoutURL})
		return
	}
	// checkoutInstant: a developer's own loopback server (BillingInstantTopUpEnabled).
	kind, id := s.requestActor(r)
	acct, err := s.ledger.TopUp(r.Context(), wsID, in.AmountMicros, "Credits top-up (dev, unpaid)", billing.Actor{Kind: kind, ID: id}, strings.TrimSpace(r.Header.Get("Idempotency-Key")))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": checkoutInstant, "account": s.accountResponse(r, acct)})
}

// writeStripeError maps a checkout error: bad input is 400, Stripe failures are 502.
func writeStripeError(w http.ResponseWriter, err error) {
	if errors.Is(err, billing.ErrInvalidAmount) || errors.Is(err, billing.ErrUnknownPlan) ||
		errors.Is(err, billing.ErrInvalidInterval) || errors.Is(err, billing.ErrPlanNotPurchasable) {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	writeError(w, http.StatusBadGateway, "stripe_error", err.Error())
}

// POST /api/billing/checkout/plan { planId, interval?, returnUrl? } (workspace admin)
// Starts a Stripe subscription Checkout for a paid plan; the plan changes only when Stripe's
// signed webhook confirms it. Moving to Free needs no payment and applies now. Without Stripe
// a paid plan is 503 billing_unavailable, except with the dev-only instant flag (see
// checkout/credits).
func (s *Server) handleBillingCheckoutPlan(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	var in struct {
		PlanID    string `json:"planId"`
		Interval  string `json:"interval"`
		ReturnURL string `json:"returnUrl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid JSON body: "+err.Error())
		return
	}
	planID := strings.ToLower(strings.TrimSpace(in.PlanID))
	if planID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "planId is required")
		return
	}
	if planID != billing.PlanFree && !s.checkoutAvailable(w) {
		return
	}
	interval := "monthly"
	if strings.EqualFold(strings.TrimSpace(in.Interval), "annual") {
		interval = "annual"
	}
	wsID := s.requestWorkspaceID(r)
	if s.checkoutMode() == checkoutStripe && planID != billing.PlanFree {
		origin := s.requestOrigin(r)
		ret := safeReturn(in.ReturnURL)
		if ret == "/" {
			ret = "/settings/billing"
		}
		var custID, custEmail string
		if s.db != nil {
			if rawAcct, err := s.db.GetBillingAccount(r.Context(), wsID); err == nil {
				custID = rawAcct.StripeCustomerID
			}
			if uid := s.callerUserID(r); uid != "" {
				if u, err := s.db.GetUser(r.Context(), uid); err == nil {
					custEmail = u.Email
				}
			}
		}
		checkoutURL, err := s.stripe.CreatePlanCheckout(
			r.Context(), wsID, custID, custEmail, planID, interval,
			origin+ret+"?billing=success", origin+ret+"?billing=cancelled",
		)
		if err != nil {
			writeStripeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mode": checkoutStripe, "checkoutUrl": checkoutURL})
		return
	}
	// Free (any mode) or checkoutInstant (a developer's own loopback server).
	kind, id := s.requestActor(r)
	acct, err := s.ledger.ChangePlan(r.Context(), wsID, planID, billing.Actor{Kind: kind, ID: id})
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": checkoutInstant, "account": s.accountResponse(r, acct)})
}

// POST /api/billing/portal { returnUrl? }
func (s *Server) handleBillingPortal(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) || !s.requireBillingAdmin(w, r) {
		return
	}
	if s.stripe == nil || !s.stripe.Enabled() || s.db == nil {
		writeError(w, http.StatusConflict, "stripe_not_configured", "Stripe billing portal is not configured on this server")
		return
	}
	var in struct {
		ReturnURL string `json:"returnUrl"`
	}
	_ = decodeJSON(r, &in)
	wsID := s.requestWorkspaceID(r)
	rawAcct, err := s.db.GetBillingAccount(r.Context(), wsID)
	if err != nil || rawAcct.StripeCustomerID == "" {
		writeError(w, http.StatusConflict, "no_stripe_customer", "no Stripe billing profile exists for this workspace yet")
		return
	}
	ret := safeReturn(in.ReturnURL)
	if ret == "/" {
		ret = "/settings/billing"
	}
	portalURL, err := s.stripe.CreatePortalSession(r.Context(), rawAcct.StripeCustomerID, s.requestOrigin(r)+ret)
	if err != nil {
		writeError(w, http.StatusBadGateway, "stripe_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"portalUrl": portalURL})
}

// POST /api/webhooks/stripe (public; verified with Stripe-Signature HMAC-SHA256)
func (s *Server) handleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	if s.stripe == nil || !s.stripe.Enabled() || s.ledger == nil {
		writeError(w, http.StatusServiceUnavailable, "stripe_unavailable", "Stripe webhooks are not configured")
		return
	}
	payload, err := readLimitedBody(r, 1<<20)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if err := s.stripe.HandleWebhook(r.Context(), s.ledger, payload, r.Header.Get("Stripe-Signature")); err != nil {
		writeError(w, http.StatusBadRequest, "webhook_rejected", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"received": true})
}
