package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What Settings > Billing shows (TON-630): everything where limits hold, only the use where none does, and nothing without use.
func TestBillingMode(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	ws, user := "api-mode-"+uuid.NewString()[:8], "u-mode-"+uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	t.Cleanup(func() { exec(`DELETE FROM workspaces WHERE id = $1`, ws) })
	exec(`INSERT INTO users (id, workspace_id, name, email) VALUES ($1, $2, 'Lee', $1 || '@example.com')`, user, ws)
	exec(`INSERT INTO user_preferences (user_id, workspace_id) VALUES ($1, $2)`, user, ws)

	type answers struct {
		mode   string
		limits planLimitsJSON
	}
	read := func(enforced bool) (got answers) {
		t.Helper()
		ledger := billing.NewLedger(store, billing.Options{NotEnforced: !enforced, DefaultPlan: billing.PlanLite})
		cfg := config.Load()
		cfg.AuthMode, cfg.BillingEnforced = "jwt", enforced
		router := NewServer(Dependencies{Config: cfg, DB: store, Billing: ledger, Ledger: ledger}).Router()
		who := &auth.Principal{Kind: auth.PrincipalUser, UserID: user, WorkspaceID: ws, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
		get := func(path string, to any) {
			rec := httptest.NewRecorder()
			withPrincipal(router, who).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if err := json.Unmarshal(rec.Body.Bytes(), to); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
			}
		}
		var boot protocol.BootstrapResponse
		get("/api/bootstrap", &boot)
		get("/api/billing/limits", &got.limits)
		got.mode = boot.Billing
		return got
	}
	want := func(why string, enforced bool, mode string, nothing, unsized bool) {
		t.Helper()
		if got := read(enforced); got.mode != mode || got.limits.Nothing != nothing || got.limits.Enforced != enforced || got.limits.SnapshotSizeUnknown != unsized {
			t.Errorf("%s: %q, %+v", why, got.mode, got.limits)
		}
	}
	// The default plan writes its entries with the first read, and they are no use.
	want("nothing used", false, protocol.BillingNone, true, false)
	want("nothing used", true, protocol.BillingLimits, false, false)

	exec(`INSERT INTO cloud_snapshots (id, workspace_id, project_id, repo, branch, service_id, snapshot_ref, snapshot_bytes)
		VALUES ('snp-' || $1, $1, 'p-' || $1, 'example.com/a/b', 'main', 'svc', 'ref-' || $1, 5000)`, ws)
	want("a snapshot", false, protocol.BillingUse, false, false)
	exec(`UPDATE cloud_snapshots SET snapshot_bytes = 0 WHERE workspace_id = $1`, ws)
	want("a snapshot of unknown size alone", false, protocol.BillingNone, true, true)
	want("a snapshot of unknown size", true, protocol.BillingLimits, false, true)

	ledger := billing.NewLedger(store, billing.Options{NotEnforced: true})
	if err := ledger.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: ws, ModelKey: "m", CostMicros: 100, IdempotencyKey: "mode-" + ws}); err != nil {
		t.Fatal(err)
	}
	want("a model call", false, protocol.BillingUse, false, true)
}
