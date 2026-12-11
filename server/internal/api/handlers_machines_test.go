package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// apiFakeProvider is a minimal docker-like provider: instances "run" instantly; the daemon
// never connects (no node), so machines stay in booting — enough for the API surface.
type apiFakeProvider struct {
	mu    sync.Mutex
	insts map[string]machines.InstanceState
}

func (p *apiFakeProvider) ID() machines.ProviderID { return machines.ProviderDocker }
func (p *apiFakeProvider) Capabilities() machines.Capabilities {
	return machines.Capabilities{PersistentDisk: true, StopStart: true, Local: true}
}
func (p *apiFakeProvider) Available(context.Context) error { return nil }
func (p *apiFakeProvider) Create(_ context.Context, req machines.CreateRequest) (machines.InstanceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ref := req.MachineID
	p.insts[ref] = machines.InstanceRunning
	return machines.InstanceStatus{ProviderRef: ref, VolumeRef: "vol-" + req.MachineID, State: machines.InstanceRunning}, nil
}
func (p *apiFakeProvider) Start(_ context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.insts[inst.ProviderRef] = machines.InstanceRunning
	return machines.InstanceStatus{ProviderRef: inst.ProviderRef, State: machines.InstanceRunning}, nil
}
func (p *apiFakeProvider) Stop(_ context.Context, inst machines.Instance) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.insts[inst.ProviderRef] = machines.InstanceStopped
	return nil
}
func (p *apiFakeProvider) Snapshot(context.Context, machines.Instance, string) (machines.NativeSnapshotRef, error) {
	return machines.NativeSnapshotRef{}, nil
}
func (p *apiFakeProvider) DeleteSnapshot(context.Context, string) error { return nil }
func (p *apiFakeProvider) Destroy(_ context.Context, inst machines.Instance, _ bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.insts, inst.ProviderRef)
	return nil
}
func (p *apiFakeProvider) DeleteVolume(context.Context, string, string) error { return nil }
func (p *apiFakeProvider) Inspect(_ context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.insts[inst.ProviderRef]
	if !ok {
		st = machines.InstanceMissing
	}
	return machines.InstanceStatus{ProviderRef: inst.ProviderRef, State: st}, nil
}
func (p *apiFakeProvider) List(context.Context) ([]machines.InstanceStatus, error) { return nil, nil }
func (p *apiFakeProvider) KeepAlive(context.Context, machines.Instance, time.Time) error {
	return nil
}

func newMachinesAPITestServer(t *testing.T) (*Server, *lifecycle.Controller) {
	t.Helper()
	return newMachinesAPITestServerWithAuth(t, nil)
}

// newMachinesAPITestServerWithAuth is newMachinesAPITestServer with an authenticator (nil: the
// default local-owner one).
func newMachinesAPITestServerWithAuth(t *testing.T, authn auth.Authenticator) (*Server, *lifecycle.Controller) {
	t.Helper()
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.Machines.Enabled = true
	cfg.Machines.DefaultProvider = "docker"
	reg := machines.NewRegistry()
	reg.Register(&apiFakeProvider{insts: map[string]machines.InstanceState{}})
	hub := node.NewNodeHub("default", nil)
	ctrl := lifecycle.NewController(lifecycle.Deps{Store: store, Registry: reg, Nodes: hub, Config: cfg})
	srv := NewServer(Dependencies{Config: cfg, DB: store, NodeHub: hub, Machines: ctrl, Auth: authn})
	return srv, ctrl
}

// testSandbox creates a sleeping machine through the controller (there is no POST
// /api/machines: sandboxes are created with their thread). threadID "" leaves it unbound.
func testSandbox(t *testing.T, srv *Server, name, threadID string) lifecycle.MachineDetail {
	t.Helper()
	d, err := srv.machines.Create(context.Background(), lifecycle.CreateInput{
		WorkspaceID: srv.workspaceID, OwnerUserID: srv.userID, Name: name, Size: "small", ThreadID: threadID,
	})
	if err != nil {
		t.Fatalf("create sandbox %s: %v", name, err)
	}
	t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), d.ID) })
	return d
}

func machinesDoJSON(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:50000"
	req.Host = "127.0.0.1:8618"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMachinesAPIRoutes(t *testing.T) {
	srv, _ := newMachinesAPITestServer(t)
	h := srv.Router()

	rec := doJSON(t, h, http.MethodGet, "/api/machines/config", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("config: %d %s", rec.Code, rec.Body.String())
	}
	var cfgView map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &cfgView)
	for _, k := range []string{"enabled", "sizes", "providers", "policy", "defaultProvider"} {
		if _, ok := cfgView[k]; !ok {
			t.Fatalf("config missing %q: %s", k, rec.Body.String())
		}
	}

	// A sandbox is created asleep until its first wake.
	created := testSandbox(t, srv, "api-test", "")
	if created.ID == "" || created.TargetID == "" {
		t.Fatalf("create returned %+v", created)
	}

	if rec = doJSON(t, h, http.MethodGet, "/api/machines/"+created.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodGet, "/api/machines", nil); rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(created.ID)) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodPatch, "/api/machines/"+created.ID, map[string]any{"name": "renamed"}); rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("renamed")) {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	// The overview is read-only: no standalone create, sleep, keep-awake, checkpoint, restore
	// or delete (a sandbox is deleted by archiving its thread).
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/api/machines"},
		{http.MethodPost, "/api/machines/" + created.ID + "/sleep"},
		{http.MethodPost, "/api/machines/" + created.ID + "/keep-awake"},
		{http.MethodDelete, "/api/machines/" + created.ID + "/keep-awake"},
		{http.MethodPost, "/api/machines/" + created.ID + "/checkpoint"},
		{http.MethodPost, "/api/machines/" + created.ID + "/restore"},
		{http.MethodDelete, "/api/machines/" + created.ID},
	} {
		if rec = doJSON(t, h, rt.method, rt.path, map[string]any{}); rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s must be gone, got %d %s", rt.method, rt.path, rec.Code, rec.Body.String())
		}
	}
	if rec = doJSON(t, h, http.MethodGet, "/api/machines/"+created.ID+"/events", nil); rec.Code != http.StatusOK {
		t.Fatalf("events: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodGet, "/api/machines/"+created.ID+"/metrics?range=1h", nil); rec.Code != http.StatusOK {
		t.Fatalf("metrics: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodGet, "/api/machines/does-not-exist", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown machine should be 404, got %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodPost, "/api/threads", map[string]any{"runOn": "cloud", "machineSize": "galactic"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad size should be 400, got %d %s", rec.Code, rec.Body.String())
	}

	// Browsing an asleep machine's target never wakes it.
	if rec = doJSON(t, h, http.MethodGet, "/api/targets/"+created.TargetID+"/files?cwd=/workspace", nil); rec.Code != http.StatusConflict || !bytes.Contains(rec.Body.Bytes(), []byte("machine_asleep")) {
		t.Fatalf("files on asleep machine: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodGet, "/api/targets/"+created.TargetID+"/branches?cwd=/workspace", nil); rec.Code != http.StatusConflict {
		t.Fatalf("branches on asleep machine: %d %s", rec.Code, rec.Body.String())
	}

	// A new thread never runs on an existing machine (by id or by its target).
	if rec = doJSON(t, h, http.MethodPost, "/api/threads", map[string]any{"machineId": created.ID, "title": "on a machine"}); rec.Code != http.StatusBadRequest ||
		!bytes.Contains(rec.Body.Bytes(), []byte("machineId is no longer supported")) {
		t.Fatalf("machineId on create must be 400 validation_error, got %d %s", rec.Code, rec.Body.String())
	}
	if rec = doJSON(t, h, http.MethodPost, "/api/threads", map[string]any{"targetId": created.TargetID, "title": "on its target"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("a sandbox target on create must be 400, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestMachinesAPIDisabled(t *testing.T) {
	store := openAPITestDB(t)
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: node.NewNodeHub("default", nil)})
	h := srv.Router()
	if rec := doJSON(t, h, http.MethodGet, "/api/machines", nil); rec.Code != http.StatusOK || rec.Body.String() != "[]\n" {
		t.Fatalf("list when disabled: %d %q", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/threads", map[string]any{"runOn": "cloud"}); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("cloud thread when disabled: %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodGet, "/api/machines/config", nil)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"enabled":false`)) {
		t.Fatalf("config when disabled: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMetricsCacheAndMerge(t *testing.T) {
	c := newMetricsCache()
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	for i := 0; i < maxMetricsHistory+10; i++ {
		c.put(telemetry.MetricSample{
			Time:       base.Add(time.Duration(i) * time.Second),
			MachineID:  "m1",
			NodeID:     "machine-m1",
			CPUPercent: float64(i),
		})
	}
	recent := c.recentMachine("m1", base)
	if len(recent) != maxMetricsHistory {
		t.Fatalf("expected capped ring buffer of %d samples, got %d", maxMetricsHistory, len(recent))
	}
	if recent[0].CPUPercent != 10 || recent[len(recent)-1].CPUPercent != float64(maxMetricsHistory+9) {
		t.Fatalf("unexpected ring bounds: first=%.0f last=%.0f", recent[0].CPUPercent, recent[len(recent)-1].CPUPercent)
	}

	db := []telemetry.MetricSample{
		{Time: base.Add(10 * time.Second), MachineID: "m1", CPUPercent: 11},
		{Time: base.Add(20 * time.Second), MachineID: "m1", CPUPercent: 22},
	}
	cached := []telemetry.MetricSample{
		{Time: base.Add(20 * time.Second), MachineID: "m1", CPUPercent: 99}, // duplicate second -> DB wins
		{Time: base.Add(25 * time.Second), MachineID: "m1", CPUPercent: 33},
	}
	merged := mergeMetricSamples(db, cached)
	if len(merged) != 3 {
		t.Fatalf("expected 3 merged samples, got %d: %+v", len(merged), merged)
	}
	if merged[1].CPUPercent != 22 || merged[2].CPUPercent != 33 {
		t.Fatalf("unexpected merge order/values: %+v", merged)
	}
}
