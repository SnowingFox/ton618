package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// limitsRig is a workspace with an owner, an admin and a member, on a server that bills or doesn't.
type limitsRig struct {
	t                                 *testing.T
	srv                               *Server
	router                            http.Handler
	ws                                string
	owner, admin, member, op, builder *auth.Principal
}

func newLimitsRig(t *testing.T, bills bool) *limitsRig {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	r := &limitsRig{t: t, ws: "api-t621-" + uuid.NewString()[:8]}
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: r.ws, Slug: r.ws, Name: r.ws}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, r.ws) })
	cfg := config.Load()
	cfg.AuthMode, cfg.OfficialGateway.OwnerUserID, cfg.DriveQuotaBytes = "local", "u-op-"+r.ws, 123
	ledger := billing.NewLedger(store, billing.Options{NotEnforced: !bills})
	r.srv = NewServer(Dependencies{Config: cfg, DB: store, Billing: ledger, Ledger: ledger})
	r.router = r.srv.Router()
	person := func(name string, role auth.Role) *auth.Principal {
		id := name + "-" + r.ws
		return signedInOnTheWeb(t, store, &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: r.ws, UserID: id, Role: role, Scopes: []auth.Scope{auth.ScopeAll}})
	}
	r.owner, r.admin, r.member = person("ada", auth.RoleOwner), person("bo", auth.RoleAdmin), person("cy", auth.RoleMember)
	r.op = signedInOnTheWeb(t, store, &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: r.ws, UserID: cfg.OfficialGateway.OwnerUserID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}})
	r.builder = &auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: r.ws, UserID: r.owner.UserID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	return r
}

func (r *limitsRig) do(p *auth.Principal, method, path string, body any, out any) int {
	r.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	rec := httptest.NewRecorder()
	withPrincipal(r.router, p).ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			r.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	return rec.Code
}

func TestSpendingCapsAPI(t *testing.T) {
	r := newLimitsRig(t, true)
	if _, err := r.srv.ledger.TopUp(context.Background(), r.ws, 5_000_000, "", billing.Actor{}, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	own := "/api/billing/caps/members/" + r.member.UserID
	for name, p := range map[string]*auth.Principal{"a member": r.member, "an agent of the owner": r.builder} {
		if code := r.do(p, http.MethodPatch, "/api/billing/caps", map[string]any{"organizationMicros": 1}, nil); code != http.StatusForbidden {
			t.Errorf("%s sets the cap: %d", name, code)
		}
		if code := r.do(p, http.MethodPut, own, map[string]any{"capMicros": nil}, nil); code != http.StatusForbidden {
			t.Errorf("%s sets a person's cap: %d", name, code)
		}
	}
	var got billingCapsJSON
	if code := r.do(r.admin, http.MethodPatch, "/api/billing/caps", map[string]any{"organizationMicros": 9_000_000, "memberDefaultMicros": 0}, &got); code != http.StatusOK || got.Organization.CapMicros == nil || *got.Organization.CapMicros != 9_000_000 || len(got.Members) != 4 || !got.CanEdit {
		t.Fatalf("an admin: %d %+v", code, got)
	}
	// What is missing stays, null removes.
	if r.do(r.owner, http.MethodPatch, "/api/billing/caps", map[string]any{"organizationMicros": nil}, &got); got.Organization.CapMicros != nil || got.MemberDefaultMicros == nil {
		t.Errorf("null and missing: %+v", got)
	}
	for _, bad := range []any{-1, 1.5, "10"} {
		if code := r.do(r.owner, http.MethodPatch, "/api/billing/caps", map[string]any{"organizationMicros": bad}, nil); code != http.StatusBadRequest {
			t.Errorf("a cap of %v: %d", bad, code)
		}
	}
	// The member reads only their own line, and their work waits, with who can raise it.
	if code := r.do(r.member, http.MethodGet, "/api/billing/caps", nil, &got); code != http.StatusOK || len(got.Members) != 1 || got.Members[0].UserID != r.member.UserID || got.CanEdit {
		t.Errorf("a member reads: %d %+v", code, got)
	}
	ctx, work := context.Background(), turn.PausedWork{WorkspaceID: r.ws, UserID: r.member.UserID, RouteID: "official"}
	pause, _, err := r.srv.workPause(ctx, work)
	if err != nil || pause == nil || pause.Code != billing.CodeMemberCap || len(pause.RaisedBy) != 3 || pause.ResetsAt == "" {
		t.Errorf("their work: %+v, %v", pause, err)
	}
	if r.do(r.owner, http.MethodPut, own, map[string]any{"capMicros": 1_000_000}, &got); len(got.Members) != 4 {
		t.Errorf("an exception: %+v", got)
	}
	if pause, onCredits, err := r.srv.workPause(ctx, work); err != nil || pause != nil || !onCredits {
		t.Errorf("with an exception: %+v, %v", pause, err)
	}
	r.do(r.owner, http.MethodDelete, own, nil, nil)
	if pause, _, _ := r.srv.workPause(ctx, work); pause == nil {
		t.Error("everybody's cap doesn't hold again")
	}
	if code := r.do(r.owner, http.MethodPut, "/api/billing/caps/members/u-nobody", map[string]any{"capMicros": 1}, nil); code != http.StatusNotFound {
		t.Errorf("somebody outside: %d", code)
	}
}

// The operator's own accounts serve the operator at no cost, so their Official turns don't wait for credits. Everybody else's do.
func TestOperatorsOfficialTurnsDontWait(t *testing.T) {
	r := newLimitsRig(t, true)
	r.srv.modelGateway = gateway.NewModelGateway(gateway.ModelGatewayConfig{})
	r.srv.modelGateway.SetRemoteOfficial(&gateway.RemoteOfficial{URL: "http://127.0.0.1:1", Token: strings.Repeat("t", 32), PrincipalKey: []byte(strings.Repeat("k", 32)),
		Tier: func(_ context.Context, _, userID string) gatewayapi.Tier {
			if userID == r.op.UserID {
				return gatewayapi.TierOwner
			}
			return gatewayapi.TierShared
		}})
	for user, waits := range map[string]bool{r.op.UserID: false, r.member.UserID: true} {
		for _, cloud := range []bool{false, true} { // a sandbox is billed to everybody
			pause, _, err := r.srv.workPause(context.Background(), turn.PausedWork{WorkspaceID: r.ws, UserID: user, SandboxOwner: user, RouteID: "official", Cloud: cloud})
			if err != nil || (pause != nil) != (waits || cloud) {
				t.Errorf("%s, cloud %v: %+v, %v", user, cloud, pause, err)
			}
		}
	}
}

func TestPlanLimitsAPI(t *testing.T) {
	r := newLimitsRig(t, true)
	var got planLimitsJSON
	if code := r.do(r.member, http.MethodGet, "/api/billing/limits", nil, &got); code != http.StatusOK || !got.Enforced || got.PlanID != "free" || got.MemoryMB.Limit != 8192 || got.LargestSize.VCPU != 2 || got.LargestSize.MemoryGB != 8 || got.DriveBytes.Limit != 2<<30 || got.AutomationMinutes != 5 {
		t.Errorf("on Free: %d %+v", code, got)
	}
	if got.Pause == nil || got.Pause.Code != billing.CodeOutOfCredits {
		t.Errorf("without a balance: %+v", got.Pause)
	}
	if q, ok := r.srv.planDriveQuota(context.Background(), r.ws); !ok || q != 2<<30 {
		t.Errorf("Drive: %d %v", q, ok)
	}

	// A server that doesn't bill has no limit, no cap and no pause, and its own Drive setting.
	free := newLimitsRig(t, false)
	got = planLimitsJSON{}
	if code := free.do(free.member, http.MethodGet, "/api/billing/limits", nil, &got); code != http.StatusOK || got.Enforced || got.MemoryMB.Limit != 0 || got.LargestSize.VCPU != 0 || got.DriveBytes.Limit != 0 || got.Pause != nil {
		t.Errorf("without billing: %d %+v", code, got)
	}
	if code := free.do(free.owner, http.MethodPatch, "/api/billing/caps", map[string]any{"organizationMicros": 0}, nil); code != http.StatusConflict {
		t.Errorf("a cap without billing: %d", code)
	}
	if pause, _, err := free.srv.workPause(context.Background(), turn.PausedWork{WorkspaceID: free.ws, UserID: free.member.UserID, RouteID: "official", Cloud: true}); pause != nil || err != nil {
		t.Errorf("work without billing: %+v, %v", pause, err)
	}
	if _, ok := free.srv.planDriveQuota(context.Background(), free.ws); ok {
		t.Error("Drive has the plan's quota without billing")
	}
}

func TestEnterpriseContactAPI(t *testing.T) {
	r := newLimitsRig(t, true)
	ask := map[string]any{"company": " Acme ", "size": "51-200", "message": "We are 80 people"}
	if code := r.do(r.builder, http.MethodPost, "/api/billing/contact", ask, nil); code != http.StatusForbidden {
		t.Errorf("an agent: %d", code)
	}
	for _, bad := range []map[string]any{{"company": "", "size": "1-10", "message": "x"}, {"company": "A", "size": "7", "message": "x"}, {"company": "A", "size": "1-10", "message": strings.Repeat("x", 4001)}} {
		if code := r.do(r.member, http.MethodPost, "/api/billing/contact", bad, nil); code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, code)
		}
	}
	for i := range 4 {
		want := http.StatusCreated
		if i == 3 {
			want = http.StatusTooManyRequests
		}
		if code := r.do(r.member, http.MethodPost, "/api/billing/contact", ask, nil); code != want {
			t.Errorf("message %d: %d, want %d", i+1, code, want)
		}
	}
	if code := r.do(r.owner, http.MethodGet, "/api/admin/enterprise-requests", nil, nil); code != http.StatusForbidden {
		t.Errorf("an owner of a workspace reads them: %d", code)
	}
	var list []map[string]any
	if code := r.do(r.op, http.MethodGet, "/api/admin/enterprise-requests", nil, &list); code != http.StatusOK || len(list) < 3 || list[0]["company"] != "Acme" {
		t.Errorf("the operator: %d %v", code, list)
	}
}

// A member's message waits because of their own cap. Another plain member who may open the thread reads why, and not how high
// the cap is.
func TestAThreadDoesntTellAPersonsCap(t *testing.T) {
	r := newLimitsRig(t, true)
	ctx := context.Background()
	store := r.srv.db
	if _, err := r.srv.ledger.TopUp(ctx, r.ws, 5_000_000, "", billing.Actor{}, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	colleague := signedInOnTheWeb(t, store, &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: r.ws, UserID: "di-" + r.ws, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}})
	cap := int64(1_230_000)
	if err := r.srv.ledger.SetMemberCap(ctx, r.ws, r.member.UserID, &billing.CapChange{Micros: &cap}, billing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, `INSERT INTO billing_member_spend (workspace_id, month, user_id, micros) VALUES ($1, date_trunc('month', NOW() AT TIME ZONE 'UTC')::date, $2, 1230000)`, r.ws, r.member.UserID); err != nil {
		t.Fatal(err)
	}
	target, err := store.EnsureCloudTarget(ctx, r.ws)
	if err != nil {
		t.Fatal(err)
	}
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: r.ws, TargetID: target.ID, Title: "shared", Harness: protocol.HarnessClaudeCode, RouteID: "official",
		CreatedByUserID: r.member.UserID, Visibility: "workspace"})
	if err != nil {
		t.Fatal(err)
	}
	c := turn.NewCoordinator(store, nil, nil, nil, nil)
	c.SetWorkPause(r.srv.workPause)
	r.srv.coordinator = c
	if _, err := store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: r.member.UserID, Message: "work", Held: true}, r.ws); err != nil {
		t.Fatal(err)
	}
	var got struct {
		QueuedMessages []protocol.QueuedMessage `json:"queuedMessages"`
	}
	if code := r.do(colleague, http.MethodGet, "/api/threads/"+th.ID, nil, &got); code != http.StatusOK || len(got.QueuedMessages) != 1 || got.QueuedMessages[0].Paused == nil {
		t.Fatalf("the thread: %d %+v", code, got)
	}
	msg := got.QueuedMessages[0].Paused.Message
	if got.QueuedMessages[0].Paused.Code != billing.CodeMemberCap || strings.ContainsAny(msg, "$") || strings.Contains(msg, "1.23") || strings.Contains(strings.ToLower(msg), "you") {
		t.Errorf("another member reads %q", msg)
	}
}
