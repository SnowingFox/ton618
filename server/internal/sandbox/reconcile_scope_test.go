package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// TON-273: Reconcile.killOrphans must never kill unrelated E2B sandboxes lacking ton618.scope
// when the E2B endpoint ignores the metadata query filter, and must spare active
// testServerReachable sandboxes (ton618.kind=test) until StuckAfter elapses.
func TestReconcileKillOrphansSparesUnrelatedAndFreshTestSandboxes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	scope := "ton618-scope-" + uuid.NewString()[:8]
	startedAt := now.Format(time.RFC3339)

	var killedMu sync.Mutex
	killed, paused := map[string]bool{}, map[string]bool{}

	// E2B server that deliberately ignores ?metadata=... on GET /v2/sandboxes.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes":
			killedMu.Lock()
			entries := []map[string]any{
				{"sandboxID": "ext_no_meta", "state": "running", "startedAt": startedAt},
				{"sandboxID": "ext_other_app", "state": "running", "startedAt": startedAt, "metadata": map[string]string{"owner": "other"}},
				{"sandboxID": "ext_other_scope", "state": "running", "startedAt": startedAt, "metadata": map[string]string{"ton618.scope": "other-ton618"}},
				{"sandboxID": "test_probe_sbx", "state": "running", "startedAt": startedAt, "metadata": map[string]string{"ton618.scope": scope, "ton618.kind": "test"}},
				{"sandboxID": "real_orphan_sbx", "state": "running", "startedAt": startedAt, "metadata": map[string]string{"ton618.scope": scope, "ton618.sandbox": "sbx_deleted"}},
			}
			var live []map[string]any
			for _, item := range entries {
				if !killed[item["sandboxID"].(string)] {
					live = append(live, item)
				}
			}
			killedMu.Unlock()
			_ = json.NewEncoder(w).Encode(live)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/sandboxes/"):
			id := strings.TrimPrefix(r.URL.Path, "/sandboxes/")
			killedMu.Lock()
			state := map[bool]string{false: "running", true: "paused"}[paused[id]]
			gone := killed[id]
			killedMu.Unlock()
			if gone {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sandboxID": id, "state": state, "startedAt": startedAt})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/sandboxes/"):
			id := strings.TrimPrefix(r.URL.Path, "/sandboxes/")
			killedMu.Lock()
			killed[id] = true
			killedMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pause"):
			killedMu.Lock()
			paused[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/sandboxes/"), "/pause")] = true
			killedMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	svcID := "svc_scope_" + suffix
	cfgJSON, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: srv.URL, SandboxURL: srv.URL})
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "e2b-scope-" + suffix, Provider: string(sandbox.ProviderE2B),
		Enabled: true, Priority: 0, Source: "db", Config: cfgJSON, APIKey: "k",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.StuckAfter = 2 * time.Minute

	e2bDrv, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: scope, Clock: clock,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("not test service")
				}
				return e2bDrv, nil
			},
		},
		Billing: NoopBillingForTest{}, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// At t+30s (< StuckAfter) only real_orphan_sbx is touched. No row knows it, so it may have somebody's work: two
	// passes find it and give it a row, the next one pauses it. It is not deleted.
	// Unrelated sandboxes and the fresh ton618.kind=test sandbox MUST survive.
	advance(30 * time.Second)
	passes(svc, 3)

	killedMu.Lock()
	if killed["real_orphan_sbx"] || len(paused) != 1 || !paused["real_orphan_sbx"] {
		killedMu.Unlock()
		t.Fatalf("the orphan in our scope: killed=%v paused=%v, want only it paused", killed, paused)
	}
	for _, mustSurvive := range []string{"ext_no_meta", "ext_other_app", "ext_other_scope", "test_probe_sbx"} {
		if killed[mustSurvive] {
			killedMu.Unlock()
			t.Fatalf("sandbox %s must NOT be killed at t+30s, killed=%v", mustSurvive, killed)
		}
	}
	killedMu.Unlock()

	// At t+3m30s (> StuckAfter) stale test_probe_sbx IS reaped, through a row and a permit of its own, while unrelated sandboxes STILL survive.
	advance(3 * time.Minute)
	passes(svc, 3)

	killedMu.Lock()
	defer killedMu.Unlock()
	if !killed["test_probe_sbx"] {
		t.Fatalf("stale test sandbox older than StuckAfter should be reaped, killed=%v", killed)
	}
	for _, mustSurvive := range []string{"ext_no_meta", "ext_other_app", "ext_other_scope"} {
		if killed[mustSurvive] {
			t.Fatalf("unrelated sandbox %s must NEVER be killed, killed=%v", mustSurvive, killed)
		}
	}
}

// Defense in depth: even if a custom Driver.List erroneously returns a metadata-less sandbox,
// killOrphans must still refuse to kill it unless info.Metadata["ton618.scope"] == s.scope.
type leakyListDriver struct {
	*fake.Driver
	extra []sandbox.Info
}

func (d *leakyListDriver) List(ctx context.Context, meta sandbox.CallMeta, scope string) ([]sandbox.Info, error) {
	base, err := d.Driver.List(ctx, meta, scope)
	if err != nil {
		return nil, err
	}
	return append(base, d.extra...), nil
}

func TestKillOrphansDefenseInDepthRejectsWrongScopeFromDriverList(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	svcID := "svc_did_" + suffix

	base := fake.New(fake.Options{Record: true, TickEvery: time.Hour})
	t.Cleanup(base.Close)
	foreignConn, _, _, err := base.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{
		Key: "foreign", Timeout: time.Hour, Metadata: map[string]string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	drv := &leakyListDriver{
		Driver: base,
		extra: []sandbox.Info{{
			Ref:       foreignConn.Ref,
			State:     sandbox.ProviderRunning,
			StartedAt: time.Now().Add(-time.Hour),
			Metadata:  nil,
		}},
	}
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "did-" + suffix, Provider: string(sandbox.ProviderFake),
		Enabled: true, Priority: 0, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.StuckAfter = time.Minute
	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "scope-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return drv, nil
			},
		},
		Billing: NoopBillingForTest{}, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	svc.Reconcile(ctx)
	info, err := base.Info(ctx, sandbox.CallMeta{}, foreignConn.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if info.State != sandbox.ProviderRunning {
		t.Fatalf("metadata-less sandbox from leaky List must NOT be killed, got state=%s", info.State)
	}
}
