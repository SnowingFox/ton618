package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

const testToken = "test-token"

// fakeWorker is an in-memory stand-in for deploy/cloudflare/machines-worker's /v1 API.
type fakeWorker struct {
	t  *testing.T
	mu sync.Mutex

	machines map[string]*fakeMachine
	requests []recorded
	snapSeq  int
	// failures queued per "METHOD /path" (without query): each entry answers one request.
	failures map[string][]fakeFailure
	// snapshot deletion (CF_API_TOKEN) configured on the worker.
	deletion  bool
	deletedSn []string
}

type fakeMachine struct {
	generation int64
	running    bool
	state      string
	snapshot   string
	owned      bool
	stopReason string
	env        map[string]string
	labels     map[string]string
	instance   json.RawMessage
	until      string
}

type recorded struct {
	Method string
	Path   string
	Query  string
	Auth   string
	Body   map[string]any
}

type fakeFailure struct {
	status     int
	code       string
	retryAfter string
	hang       time.Duration
}

func newFakeWorker(t *testing.T) (*fakeWorker, *httptest.Server) {
	t.Helper()
	w := &fakeWorker{t: t, machines: map[string]*fakeMachine{}, failures: map[string][]fakeFailure{}}
	srv := httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(srv.Close)
	return w, srv
}

func (w *fakeWorker) fail(method, path string, f ...fakeFailure) {
	w.mu.Lock()
	defer w.mu.Unlock()
	key := method + " " + path
	w.failures[key] = append(w.failures[key], f...)
}

func (w *fakeWorker) calls(method, path string) []recorded {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []recorded
	for _, r := range w.requests {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

func (w *fakeWorker) serve(rw http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	w.mu.Lock()
	w.requests = append(w.requests, recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"), Body: body})
	key := r.Method + " " + r.URL.Path
	var failure *fakeFailure
	if q := w.failures[key]; len(q) > 0 {
		f := q[0]
		w.failures[key] = q[1:]
		failure = &f
	}
	w.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+testToken {
		writeErr(rw, 401, "unauthorized", "missing or invalid bearer token")
		return
	}
	if failure != nil {
		if failure.hang > 0 {
			select {
			case <-time.After(failure.hang):
			case <-r.Context().Done():
				return
			}
		}
		if failure.retryAfter != "" {
			rw.Header().Set("Retry-After", failure.retryAfter)
		}
		writeErr(rw, failure.status, failure.code, "injected failure")
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	// Like the real worker: split the raw path, then decode each segment.
	parts := strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/")
	for i, seg := range parts {
		if dec, err := url.PathUnescape(seg); err == nil {
			parts[i] = dec
		}
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
		writeJSON(rw, 200, map[string]any{"ok": true, "version": "v1", "snapshotDeletion": w.deletion})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/machines":
		var list []map[string]any
		for id, m := range w.machines {
			e := map[string]any{"machineId": id, "generation": m.generation, "state": m.state}
			if m.owned {
				e["snapshotId"] = m.snapshot
			}
			list = append(list, e)
		}
		writeJSON(rw, 200, map[string]any{"machines": list})
	case len(parts) == 3 && parts[1] == "snapshots" && r.Method == http.MethodDelete:
		if !w.deletion {
			writeErr(rw, 501, "snapshot_deletion_unavailable", "snapshot deletion needs CF_API_TOKEN")
			return
		}
		w.deletedSn = append(w.deletedSn, parts[2])
		writeJSON(rw, 200, map[string]any{"snapshotId": parts[2], "deleted": true, "pending": false})
	case len(parts) == 3 && parts[1] == "machines":
		id := parts[2]
		m := w.machines[id]
		switch r.Method {
		case http.MethodGet:
			if m == nil {
				writeErr(rw, 404, "not_found", "unknown machine")
				return
			}
			writeJSON(rw, 200, w.status(id, m))
		case http.MethodDelete:
			if m != nil && r.URL.Query().Get("generation") != "" && r.URL.Query().Get("generation") != fmt.Sprint(m.generation) {
				writeErr(rw, 409, "stale_generation", "older generation")
				return
			}
			delete(w.machines, id)
			writeJSON(rw, 200, map[string]any{"deleted": true})
		}
	case len(parts) == 4 && parts[1] == "machines":
		w.action(rw, parts[2], parts[3], body)
	default:
		writeErr(rw, 404, "not_found", "no route")
	}
}

func (w *fakeWorker) action(rw http.ResponseWriter, id, action string, body map[string]any) {
	m := w.machines[id]
	gen := int64(0)
	if g, ok := body["generation"].(float64); ok {
		gen = int64(g)
	}
	switch action {
	case "start":
		if m != nil && gen < m.generation {
			writeErr(rw, 409, "stale_generation", "older generation")
			return
		}
		if m != nil && m.running && gen == m.generation {
			writeJSON(rw, 200, map[string]any{"started": false, "machine": w.status(id, m)})
			return
		}
		resume, _ := body["resume"].(bool)
		if resume && m == nil {
			writeErr(rw, 404, "not_found", "nothing to resume")
			return
		}
		next := &fakeMachine{generation: gen, running: true, state: "running"}
		if m != nil {
			*next = *m
			next.generation, next.running, next.state, next.stopReason = gen, true, "running", ""
		}
		if s, _ := body["snapshotId"].(string); s != "" {
			if m == nil || s != m.snapshot {
				next.owned = false
			}
			next.snapshot = s
		} else if !resume {
			next.snapshot, next.owned = "", false
		}
		if env, ok := body["env"].(map[string]any); ok {
			next.env = map[string]string{}
			for k, v := range env {
				next.env[k] = fmt.Sprint(v)
			}
		}
		if labels, ok := body["labels"].(map[string]any); ok {
			next.labels = map[string]string{}
			for k, v := range labels {
				next.labels[k] = fmt.Sprint(v)
			}
		}
		if inst, ok := body["instance"]; ok {
			next.instance, _ = json.Marshal(inst)
		}
		next.until, _ = body["keepAliveUntil"].(string)
		w.machines[id] = next
		writeJSON(rw, 200, map[string]any{"started": true, "machine": w.status(id, next)})
	case "keepalive":
		if m == nil {
			writeErr(rw, 404, "not_found", "unknown machine")
			return
		}
		if !m.running {
			writeErr(rw, 409, "not_running", "machine is not running")
			return
		}
		if gen != 0 && gen != m.generation {
			writeErr(rw, 409, "stale_generation", "other generation")
			return
		}
		m.until, _ = body["until"].(string)
		writeJSON(rw, 200, w.status(id, m))
	case "snapshot":
		if m == nil || !m.running {
			writeErr(rw, 409, "not_running", "machine is not running")
			return
		}
		w.snapSeq++
		m.snapshot, m.owned = fmt.Sprintf("snap-%d", w.snapSeq), true
		writeJSON(rw, 200, map[string]any{"snapshotId": m.snapshot, "name": body["name"], "sizeBytes": 4096, "expiresAt": "2027-01-10T00:00:00Z"})
	case "stop":
		if m == nil {
			writeErr(rw, 404, "not_found", "unknown machine")
			return
		}
		if gen != 0 && gen < m.generation {
			writeErr(rw, 409, "stale_generation", "older generation")
			return
		}
		if !m.running {
			writeJSON(rw, 200, map[string]any{"alreadyStopped": true, "machine": w.status(id, m)})
			return
		}
		if snap, _ := body["snapshot"].(bool); snap {
			w.snapSeq++
			m.snapshot, m.owned = fmt.Sprintf("snap-%d", w.snapSeq), true
		}
		m.running, m.state, m.stopReason = false, "stopped", "stop_requested"
		writeJSON(rw, 200, map[string]any{"alreadyStopped": false, "machine": w.status(id, m)})
	case "exec":
		if m == nil || !m.running {
			writeErr(rw, 409, "not_running", "machine is not running")
			return
		}
		writeJSON(rw, 200, map[string]any{"exitCode": 0, "stdout": "Linux fake 6.1.0 x86_64 GNU/Linux\n", "stderr": "", "timedOut": false, "truncated": false})
	default:
		writeErr(rw, 404, "not_found", "no route")
	}
}

func (w *fakeWorker) status(id string, m *fakeMachine) map[string]any {
	out := map[string]any{"machineId": id, "running": m.running, "state": m.state, "generation": m.generation, "labels": m.labels}
	if m.snapshot != "" {
		out["snapshotId"] = m.snapshot
		out["snapshotOwned"] = m.owned
	}
	if m.stopReason != "" {
		out["stopReason"] = m.stopReason
		out["exitCode"] = nil
	}
	return out
}

func writeJSON(rw http.ResponseWriter, status int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(v)
}

func writeErr(rw http.ResponseWriter, status int, code, msg string) {
	writeJSON(rw, status, map[string]string{"code": code, "error": msg, "message": msg})
}

type sleepRecorder struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (s *sleepRecorder) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.delays = append(s.delays, d)
	s.mu.Unlock()
	return ctx.Err()
}

var fixedNow = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

func newTestProvider(t *testing.T, srv *httptest.Server, mutate ...func(*Options)) (*Provider, *sleepRecorder) {
	t.Helper()
	rec := &sleepRecorder{}
	opts := Options{
		WorkerURL: srv.URL + "/",
		Token:     testToken,
		Sleep:     rec.sleep,
		Now:       func() time.Time { return fixedNow },
		Retry:     RetryPolicy{MaxAttempts: 4, BaseDelay: 100 * time.Millisecond, MaxDelay: time.Second, MaxRetryAfter: 5 * time.Second},
	}
	for _, m := range mutate {
		m(&opts)
	}
	p, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p, rec
}

func size(t *testing.T, id string) machines.Size {
	t.Helper()
	s, ok := machines.SizeByID(id)
	if !ok {
		t.Fatalf("unknown size %q", id)
	}
	return s
}

func createReq(t *testing.T, id string, gen int64) machines.CreateRequest {
	return machines.CreateRequest{
		MachineID:      id,
		WorkspaceID:    "ws-1",
		Generation:     gen,
		IdempotencyKey: fmt.Sprintf("%s/%d", id, gen),
		Size:           size(t, "small"),
		Env:            map[string]string{"GALAXIA_NODE_ID": machines.NodeIDFor(id), "GALAXIA_NODE_TOKEN": "ton_nt_secret"},
		Labels:         map[string]string{"galaxia.project": "p1"},
	}
}

// --- tests ---------------------------------------------------------------------------------

func TestCapabilities(t *testing.T) {
	_, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	if p.ID() != machines.ProviderCloudflare {
		t.Fatalf("ID = %q", p.ID())
	}
	c := p.Capabilities()
	want := machines.Capabilities{
		NativeSnapshot: true, SnapshotTTL: "720h", ManagedLifecycle: true,
		MaxVCPU: 4, MaxMemoryGB: 12, MaxDiskGB: 20, Sizes: []string{"small", "medium"},
	}
	if fmt.Sprint(c) != fmt.Sprint(want) {
		t.Fatalf("Capabilities = %+v, want %+v", c, want)
	}
	if d, err := time.ParseDuration(c.SnapshotTTL); err != nil || d != SnapshotTTL {
		t.Fatalf("SnapshotTTL %q does not parse to 30 days", c.SnapshotTTL)
	}
	// The scheduler uses Fits: only small and medium may land on Cloudflare.
	for _, s := range machines.Sizes {
		_, mapped := sizeInstances[s.ID]
		if c.Fits(s) != mapped {
			t.Errorf("Fits(%s) = %v, but mapping present = %v", s.ID, c.Fits(s), mapped)
		}
	}
}

func TestSizeMapping(t *testing.T) {
	cases := []struct {
		id   string
		want Instance
		err  bool
	}{
		{"small", Instance{VCPU: 1, MemoryMiB: 4096, DiskMB: 20_000}, false},
		{"medium", Instance{VCPU: 2, MemoryMiB: 8192, DiskMB: 20_000}, false},
		{"large", Instance{}, true},
		{"ultra", Instance{}, true},
		{"hyper", Instance{}, true},
		{"bigguy", Instance{}, true},
		{"", Instance{}, true},
	}
	for _, tc := range cases {
		got, err := InstanceForSize(tc.id)
		if tc.err {
			if !errors.Is(err, ErrUnsupportedSize) || !errors.Is(err, machines.ErrCapacity) {
				t.Errorf("InstanceForSize(%q) err = %v, want ErrUnsupportedSize/ErrCapacity", tc.id, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("InstanceForSize(%q) = %+v, %v; want %+v", tc.id, got, err, tc.want)
		}
	}
	// Every mapped size must fit Cloudflare's limits and match the canonical size's CPU/RAM.
	for id, inst := range sizeInstances {
		s := size(t, id)
		if inst.VCPU > MaxVCPU || inst.MemoryMiB > MaxMemoryGB*1024 || inst.DiskMB > MaxDiskGB*1000 {
			t.Errorf("%s instance %+v exceeds Cloudflare limits", id, inst)
		}
		if int(inst.VCPU) != s.VCPU || inst.MemoryMiB != s.MemoryGB*1024 {
			t.Errorf("%s instance %+v does not match size %+v", id, inst, s)
		}
		if inst.MemoryMiB < 256 || inst.DiskMB < 2000 {
			t.Errorf("%s instance %+v below Cloudflare minimums", id, inst)
		}
	}
	if len(sizeInstances) != len(SupportedSizes) {
		t.Fatalf("SupportedSizes %v out of sync with the mapping", SupportedSizes)
	}
}

func TestNewValidates(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"no url", Options{Token: "x"}},
		{"bad scheme", Options{WorkerURL: "ftp://x", Token: "x"}},
		{"relative", Options{WorkerURL: "/v1", Token: "x"}},
		{"no token", Options{WorkerURL: "https://w.example"}},
	} {
		if _, err := New(tc.opts); err == nil {
			t.Errorf("%s: New succeeded", tc.name)
		}
	}
}

func TestRegisterIfEnabled(t *testing.T) {
	reg := machines.NewRegistry()
	if err := RegisterIfEnabled(reg, config.Config{}); err != nil {
		t.Fatalf("disabled: %v", err)
	}
	if err := RegisterIfEnabled(reg, config.Config{Cloudflare: config.CloudflareConfig{WorkerURL: "https://w.example"}}); err != nil {
		t.Fatalf("url only: %v", err)
	}
	if ids := reg.IDs(); len(ids) != 0 {
		t.Fatalf("registered while disabled: %v", ids)
	}
	if err := RegisterIfEnabled(nil, config.Config{}); err != nil {
		t.Fatalf("nil registry while disabled must be a no-op: %v", err)
	}

	enabled := config.Config{Cloudflare: config.CloudflareConfig{WorkerURL: "https://w.example", Token: "t", Image: "machine"}}
	if err := RegisterIfEnabled(reg, enabled); err != nil {
		t.Fatalf("enabled: %v", err)
	}
	p, err := reg.Get(machines.ProviderCloudflare)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if p.(*Provider).image != "machine" {
		t.Fatalf("image = %q", p.(*Provider).image)
	}
	if err := RegisterIfEnabled(nil, enabled); err == nil {
		t.Fatal("nil registry while enabled must error")
	}
	bad := config.Config{Cloudflare: config.CloudflareConfig{WorkerURL: "not a url", Token: "t"}}
	if err := RegisterIfEnabled(machines.NewRegistry(), bad); err == nil {
		t.Fatal("invalid worker URL must error")
	}
}

func TestAvailable(t *testing.T) {
	_, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	if err := p.Available(context.Background()); err != nil {
		t.Fatalf("Available: %v", err)
	}
	wrong, _ := newTestProvider(t, srv, func(o *Options) { o.Token = "wrong" })
	err := wrong.Available(context.Background())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong token: %v, want ErrUnauthorized", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 || apiErr.Code != "unauthorized" {
		t.Fatalf("APIError = %+v", apiErr)
	}
}

func TestCreateFromImage(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	st, err := p.Create(context.Background(), createReq(t, "m1", 1))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if st.ProviderRef != "m1" || st.State != machines.InstanceRunning || st.VolumeRef != "" {
		t.Fatalf("status = %+v", st)
	}
	calls := w.calls("POST", "/v1/machines/m1/start")
	if len(calls) != 1 {
		t.Fatalf("start calls = %d", len(calls))
	}
	b := calls[0].Body
	if b["generation"].(float64) != 1 || b["image"] != "machine" || b["snapshotId"] != nil || b["resume"] != nil {
		t.Fatalf("start body = %v", b)
	}
	if inst := b["instance"].(map[string]any); inst["vcpu"].(float64) != 1 || inst["memoryMib"].(float64) != 4096 || inst["diskMb"].(float64) != 20000 {
		t.Fatalf("instance = %v", inst)
	}
	if env := b["env"].(map[string]any); env["GALAXIA_NODE_TOKEN"] != "ton_nt_secret" || env["GALAXIA_NODE_ID"] != "machine-m1" {
		t.Fatalf("env = %v", env)
	}
	labels := b["labels"].(map[string]any)
	if labels["ton618.ws"] != "ws-1" || labels["ton618.size"] != "small" || labels["galaxia.project"] != "p1" {
		t.Fatalf("labels = %v", labels)
	}
	if b["keepAliveUntil"] != fixedNow.Add(DefaultKeepAliveWindow).Format(time.RFC3339) {
		t.Fatalf("keepAliveUntil = %v", b["keepAliveUntil"])
	}
	if calls[0].Auth != "Bearer "+testToken {
		t.Fatalf("auth = %q", calls[0].Auth)
	}
}

func TestCreateFromSnapshotAndImageOverride(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv, func(o *Options) { o.Image = "custom" })

	req := createReq(t, "m1", 1)
	req.NativeSnapshot = "prebuild-snap"
	req.Image = "ignored-when-snapshot"
	st, err := p.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if b := w.calls("POST", "/v1/machines/m1/start")[0].Body; b["snapshotId"] != "prebuild-snap" || b["image"] != nil {
		t.Fatalf("start body = %v", b)
	}
	// A shared prebuild snapshot is not the machine's own volume.
	if st.VolumeRef != "" {
		t.Fatalf("VolumeRef = %q, want empty for a restored shared snapshot", st.VolumeRef)
	}

	req2 := createReq(t, "m2", 1)
	if _, err := p.Create(context.Background(), req2); err != nil {
		t.Fatal(err)
	}
	if b := w.calls("POST", "/v1/machines/m2/start")[0].Body; b["image"] != "custom" {
		t.Fatalf("default image not used: %v", b)
	}
	req3 := createReq(t, "m3", 1)
	req3.Image = "registry.cloudflare.com/acct/galaxia-machine@sha256:abc"
	if _, err := p.Create(context.Background(), req3); err != nil {
		t.Fatal(err)
	}
	if b := w.calls("POST", "/v1/machines/m3/start")[0].Body; b["image"] != req3.Image {
		t.Fatalf("image override not used: %v", b)
	}
}

func TestCreateRejects(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	big := createReq(t, "m1", 1)
	big.Size = size(t, "large")
	if _, err := p.Create(context.Background(), big); !errors.Is(err, machines.ErrCapacity) {
		t.Fatalf("large: %v, want ErrCapacity", err)
	}
	if _, err := p.Create(context.Background(), machines.CreateRequest{Generation: 1, Size: size(t, "small")}); err == nil {
		t.Fatal("missing machine id accepted")
	}
	if _, err := p.Create(context.Background(), createReq(t, "m1", 0)); err == nil {
		t.Fatal("generation 0 accepted")
	}
	if n := len(w.calls("POST", "/v1/machines/m1/start")); n != 0 {
		t.Fatalf("invalid requests reached the worker %d times", n)
	}
}

func TestCreateIdempotentAndFenced(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	if _, err := p.Create(ctx, createReq(t, "m1", 2)); err != nil {
		t.Fatal(err)
	}
	st, err := p.Create(ctx, createReq(t, "m1", 2))
	if err != nil || st.State != machines.InstanceRunning {
		t.Fatalf("retry: %+v, %v", st, err)
	}
	_, err = p.Create(ctx, createReq(t, "m1", 1))
	if !errors.Is(err, machines.ErrStaleGeneration) {
		t.Fatalf("older generation: %v, want ErrStaleGeneration", err)
	}
	if len(w.calls("POST", "/v1/machines/m1/start")) != 3 {
		t.Fatal("expected three start calls")
	}
}

func TestStopSnapshotsThenStartRestores(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	if _, err := p.Create(ctx, createReq(t, "m1", 1)); err != nil {
		t.Fatal(err)
	}
	inst := machines.Instance{MachineID: "m1", Generation: 1, Provider: machines.ProviderCloudflare, ProviderRef: "m1"}
	if err := p.Stop(ctx, inst); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	b := w.calls("POST", "/v1/machines/m1/stop")[0].Body
	if b["snapshot"] != true || b["generation"].(float64) != 1 || b["snapshotName"] != "galaxia-m1-g1-stop" || b["reuseSnapshotWithinMs"].(float64) != 60000 {
		t.Fatalf("stop body = %v", b)
	}
	st, err := p.Inspect(ctx, inst)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != machines.InstanceStopped || st.VolumeRef != "snap-1" || !strings.Contains(st.Detail, "stop_requested") {
		t.Fatalf("after stop: %+v", st)
	}

	next := machines.Instance{MachineID: "m1", Generation: 2, VolumeRef: st.VolumeRef}
	st2, err := p.Start(ctx, next)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	sb := w.calls("POST", "/v1/machines/m1/start")[1].Body
	if sb["resume"] != true || sb["snapshotId"] != "snap-1" || sb["generation"].(float64) != 2 || sb["env"] != nil {
		t.Fatalf("start body = %v", sb)
	}
	if st2.State != machines.InstanceRunning || st2.VolumeRef != "snap-1" {
		t.Fatalf("after start: %+v", st2)
	}
	// Stopping an already stopped or unknown machine is not an error.
	if err := p.Stop(ctx, machines.Instance{MachineID: "nope", Generation: 1}); err != nil {
		t.Fatalf("Stop unknown: %v", err)
	}
}

func TestStartWithoutSnapshotResumes(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	_, err := p.Start(context.Background(), machines.Instance{MachineID: "ghost", Generation: 1})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Start unknown: %v, want ErrNotFound", err)
	}
	if b := w.calls("POST", "/v1/machines/ghost/start")[0].Body; b["resume"] != true || b["snapshotId"] != nil {
		t.Fatalf("start body = %v", b)
	}
	if _, err := p.Start(context.Background(), machines.Instance{MachineID: "m", Generation: 0}); err == nil {
		t.Fatal("generation 0 accepted")
	}
}

func TestSnapshotAndDeleteSnapshot(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	inst := machines.Instance{MachineID: "m1", Generation: 1}
	if _, err := p.Snapshot(ctx, inst, "x"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("snapshot of unknown machine: %v, want ErrNotRunning", err)
	}
	if _, err := p.Create(ctx, createReq(t, "m1", 1)); err != nil {
		t.Fatal(err)
	}
	ref, err := p.Snapshot(ctx, inst, "")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ref.Ref != "snap-1" || ref.SizeBytes != 4096 || ref.ExpiresAt == nil || !ref.ExpiresAt.Equal(time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("ref = %+v", ref)
	}
	if b := w.calls("POST", "/v1/machines/m1/snapshot")[1].Body; b["name"] != "galaxia-m1-g1-snapshot" || b["generation"].(float64) != 1 {
		t.Fatalf("snapshot body = %v", b)
	}

	err = p.DeleteSnapshot(ctx, "snap-1")
	if !errors.Is(err, ErrSnapshotDeletionUnavailable) {
		t.Fatalf("DeleteSnapshot without CF_API_TOKEN: %v", err)
	}
	if calls := w.calls("DELETE", "/v1/snapshots/snap-1"); len(calls) != 1 {
		t.Fatalf("501 must not be retried, got %d calls", len(calls))
	}
	w.mu.Lock()
	w.deletion = true
	w.mu.Unlock()
	if err := p.DeleteSnapshot(ctx, "snap-1"); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}
	if err := p.DeleteVolume(ctx, "snap/2", ""); err != nil {
		t.Fatalf("DeleteVolume: %v", err)
	}
	if fmt.Sprint(w.deletedSn) != "[snap-1 snap/2]" {
		t.Fatalf("deleted = %v", w.deletedSn)
	}
	if calls := w.calls("DELETE", "/v1/snapshots/snap/2"); len(calls) != 1 {
		t.Fatalf("snapshot id must be path-escaped, got %d calls", len(calls))
	}
	if err := p.DeleteSnapshot(ctx, " "); err != nil {
		t.Fatalf("empty ref: %v", err)
	}
}

func TestDestroy(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	if _, err := p.Create(ctx, createReq(t, "m1", 3)); err != nil {
		t.Fatal(err)
	}
	inst := machines.Instance{MachineID: "m1", Generation: 3}
	// keepVolume (hibernate): destroy the container without a snapshot, keep the record.
	if err := p.Destroy(ctx, inst, true); err != nil {
		t.Fatalf("Destroy(keep): %v", err)
	}
	if b := w.calls("POST", "/v1/machines/m1/stop")[0].Body; b["snapshot"] != false || b["generation"].(float64) != 3 {
		t.Fatalf("stop body = %v", b)
	}
	if st, _ := p.Inspect(ctx, inst); st.State != machines.InstanceStopped {
		t.Fatalf("after hibernate: %+v", st)
	}
	// Full destroy: forget the machine, fenced by generation.
	if err := p.Destroy(ctx, machines.Instance{MachineID: "m1", Generation: 2}, false); !errors.Is(err, machines.ErrStaleGeneration) {
		t.Fatalf("stale destroy: %v", err)
	}
	if err := p.Destroy(ctx, inst, false); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if q := w.calls("DELETE", "/v1/machines/m1"); len(q) != 2 || q[1].Query != "generation=3" {
		t.Fatalf("delete calls = %+v", q)
	}
	st, err := p.Inspect(ctx, inst)
	if err != nil || st.State != machines.InstanceMissing {
		t.Fatalf("after destroy: %+v, %v", st, err)
	}
	if err := p.Destroy(ctx, machines.Instance{MachineID: "gone", Generation: 1}, true); err != nil {
		t.Fatalf("hibernate unknown: %v", err)
	}
}

func TestInspectGenerations(t *testing.T) {
	_, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	if _, err := p.Create(ctx, createReq(t, "m1", 2)); err != nil {
		t.Fatal(err)
	}
	cur, err := p.Inspect(ctx, machines.Instance{MachineID: "m1", Generation: 2})
	if err != nil || cur.State != machines.InstanceRunning || !strings.Contains(cur.Detail, "generation 2") {
		t.Fatalf("current: %+v, %v", cur, err)
	}
	old, err := p.Inspect(ctx, machines.Instance{MachineID: "m1", Generation: 1, VolumeRef: "old-snap"})
	if err != nil || old.State != machines.InstanceDestroyed || old.VolumeRef != "old-snap" {
		t.Fatalf("older generation: %+v, %v", old, err)
	}
	future, err := p.Inspect(ctx, machines.Instance{MachineID: "m1", Generation: 3})
	if err != nil || future.State != machines.InstanceMissing {
		t.Fatalf("unstarted generation: %+v, %v", future, err)
	}
}

func TestList(t *testing.T) {
	_, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		if _, err := p.Create(ctx, createReq(t, id, 1)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Stop(ctx, machines.Instance{MachineID: "b", Generation: 1}); err != nil {
		t.Fatal(err)
	}
	list, err := p.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]machines.InstanceStatus{}
	for _, st := range list {
		got[st.ProviderRef] = st
	}
	if len(got) != 2 || got["a"].State != machines.InstanceRunning || got["b"].State != machines.InstanceStopped || got["b"].VolumeRef != "snap-1" || got["a"].Detail != "generation 1" {
		t.Fatalf("List = %+v", list)
	}
}

func TestKeepAlive(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	inst := machines.Instance{MachineID: "m1", Generation: 1}
	until := fixedNow.Add(90 * time.Second)
	if err := p.KeepAlive(ctx, inst, until); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := p.Create(ctx, createReq(t, "m1", 1)); err != nil {
		t.Fatal(err)
	}
	if err := p.KeepAlive(ctx, inst, until); err != nil {
		t.Fatalf("KeepAlive: %v", err)
	}
	b := w.calls("POST", "/v1/machines/m1/keepalive")[1].Body
	if b["until"] != until.Format(time.RFC3339Nano) || b["generation"].(float64) != 1 {
		t.Fatalf("keepalive body = %v", b)
	}
	if err := p.KeepAlive(ctx, machines.Instance{MachineID: "m1", Generation: 7}, until); !errors.Is(err, machines.ErrStaleGeneration) {
		t.Fatalf("other generation: %v", err)
	}
	if err := p.Stop(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if err := p.KeepAlive(ctx, inst, until); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stopped: %v, want ErrNotRunning", err)
	}
}

func TestExec(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, _ := newTestProvider(t, srv)
	ctx := context.Background()
	inst := machines.Instance{MachineID: "m1", Generation: 1}
	if _, err := p.Exec(ctx, inst, nil, 0); err == nil {
		t.Fatal("empty argv accepted")
	}
	if _, err := p.Create(ctx, createReq(t, "m1", 1)); err != nil {
		t.Fatal(err)
	}
	res, err := p.Exec(ctx, inst, []string{"uname", "-a"}, 5*time.Second)
	if err != nil || res.ExitCode != 0 || !strings.HasPrefix(res.Stdout, "Linux") {
		t.Fatalf("Exec = %+v, %v", res, err)
	}
	if b := w.calls("POST", "/v1/machines/m1/exec")[0].Body; b["timeoutMs"].(float64) != 5000 {
		t.Fatalf("exec body = %v", b)
	}
	// Exec is not retried: a lost answer may mean the command already ran.
	w.fail("POST", "/v1/machines/m1/exec", fakeFailure{status: 503, code: "internal"})
	if _, err := p.Exec(ctx, inst, []string{"true"}, time.Second); err == nil {
		t.Fatal("503 not surfaced")
	}
	if n := len(w.calls("POST", "/v1/machines/m1/exec")); n != 2 {
		t.Fatalf("exec attempts = %d, want 2 (no retry)", n)
	}
}

func TestRetriesServerErrorsAndRateLimits(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, rec := newTestProvider(t, srv)
	w.fail("GET", "/v1/health",
		fakeFailure{status: 502, code: "start_failed"},
		fakeFailure{status: 429, code: "rate_limited", retryAfter: "3"},
		fakeFailure{status: 500, code: "internal", retryAfter: "120"},
	)
	if err := p.Available(context.Background()); err != nil {
		t.Fatalf("Available after retries: %v", err)
	}
	if n := len(w.calls("GET", "/v1/health")); n != 4 {
		t.Fatalf("attempts = %d, want 4", n)
	}
	// Exponential backoff, then Retry-After (3s), then Retry-After capped at MaxRetryAfter (5s).
	want := []time.Duration{100 * time.Millisecond, 3 * time.Second, 5 * time.Second}
	if fmt.Sprint(rec.delays) != fmt.Sprint(want) {
		t.Fatalf("delays = %v, want %v", rec.delays, want)
	}
}

func TestRetryGivesUpAndKeepsTypedError(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, rec := newTestProvider(t, srv)
	for i := 0; i < 4; i++ {
		w.fail("POST", "/v1/machines/m1/start", fakeFailure{status: 503, code: "start_failed"})
	}
	_, err := p.Create(context.Background(), createReq(t, "m1", 1))
	if !errors.Is(err, machines.ErrCapacity) {
		t.Fatalf("err = %v, want ErrCapacity", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 503 {
		t.Fatalf("APIError = %+v", apiErr)
	}
	if fmt.Sprint(rec.delays) != fmt.Sprint([]time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}) {
		t.Fatalf("delays = %v", rec.delays)
	}
}

func TestNoRetryOnClientErrors(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, rec := newTestProvider(t, srv)
	w.fail("POST", "/v1/machines/m1/start", fakeFailure{status: 400, code: "invalid_env"})
	_, err := p.Create(context.Background(), createReq(t, "m1", 1))
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err = %v, want ErrInvalidRequest", err)
	}
	if len(rec.delays) != 0 || len(w.calls("POST", "/v1/machines/m1/start")) != 1 {
		t.Fatalf("400 was retried: delays=%v", rec.delays)
	}
	if !strings.Contains(err.Error(), "invalid_env") || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("error text = %q", err.Error())
	}
}

func TestRetriesTransportTimeouts(t *testing.T) {
	w, srv := newFakeWorker(t)
	p, rec := newTestProvider(t, srv, func(o *Options) {
		o.HTTPClient = &http.Client{Timeout: 50 * time.Millisecond}
	})
	w.fail("GET", "/v1/health", fakeFailure{status: 500, hang: 2 * time.Second})
	if err := p.Available(context.Background()); err != nil {
		t.Fatalf("Available: %v", err)
	}
	if len(rec.delays) != 1 {
		t.Fatalf("delays = %v, want one retry after the timeout", rec.delays)
	}
}

func TestContextCancelStopsRetries(t *testing.T) {
	w, srv := newFakeWorker(t)
	ctx, cancel := context.WithCancel(context.Background())
	p, _ := newTestProvider(t, srv, func(o *Options) {
		o.Sleep = func(context.Context, time.Duration) error {
			cancel()
			return context.Canceled
		}
	})
	w.fail("GET", "/v1/health", fakeFailure{status: 503}, fakeFailure{status: 503})
	if err := p.Available(ctx); err == nil {
		t.Fatal("expected an error")
	}
	if n := len(w.calls("GET", "/v1/health")); n != 1 {
		t.Fatalf("attempts after cancel = %d, want 1", n)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"":                              0,
		"7":                             7 * time.Second,
		"0":                             0,
		"-3":                            0,
		"soon":                          0,
		"Fri, 11 Dec 2026 00:00:10 GMT": 10 * time.Second,
		"Thu, 10 Dec 2026 00:00:00 GMT": 0,
	}
	for in, want := range cases {
		if got := parseRetryAfter(in, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestAPIErrorMapping(t *testing.T) {
	cases := []struct {
		err    *APIError
		target error
		want   bool
	}{
		{&APIError{StatusCode: 401, Code: "unauthorized"}, ErrUnauthorized, true},
		{&APIError{StatusCode: 404, Code: "not_found"}, ErrNotFound, true},
		{&APIError{StatusCode: 404, Code: "other"}, ErrNotFound, false},
		{&APIError{StatusCode: 409, Code: "not_running"}, ErrNotRunning, true},
		{&APIError{StatusCode: 409, Code: "stale_generation"}, machines.ErrStaleGeneration, true},
		{&APIError{StatusCode: 501, Code: "snapshot_deletion_unavailable"}, ErrSnapshotDeletionUnavailable, true},
		{&APIError{StatusCode: 400, Code: "invalid_labels"}, ErrInvalidRequest, true},
		{&APIError{StatusCode: 502, Code: "start_failed"}, machines.ErrCapacity, true},
		{&APIError{StatusCode: 502, Code: "snapshot_failed"}, machines.ErrCapacity, false},
	}
	for _, tc := range cases {
		if got := errors.Is(fmt.Errorf("wrapped: %w", tc.err), tc.target); got != tc.want {
			t.Errorf("errors.Is(%v, %v) = %v, want %v", tc.err, tc.target, got, tc.want)
		}
	}
	for status, want := range map[int]bool{429: true, 500: true, 502: true, 503: true, 501: false, 400: false, 404: false, 409: false} {
		if got := (&APIError{StatusCode: status}).Retryable(); got != want {
			t.Errorf("Retryable(%d) = %v, want %v", status, got, want)
		}
	}
}

func TestContainerLabelsFitCloudflareLimits(t *testing.T) {
	labels := map[string]string{
		"ton618.machine":        "spoofed",
		"a-label-name-too-long": "x",
		"bad\x01name":           "x",
		"ok":                    "line\nbreak",
		"long":                  strings.Repeat("é", 40),
		"k1":                    "v", "k2": "v", "k3": "v", "k4": "v", "k5": "v", "k6": "v", "k7": "v",
	}
	out := containerLabels(machines.CreateRequest{WorkspaceID: "ws", Size: machines.Size{ID: "small"}, Labels: labels})
	if len(out) != maxCallerLabels {
		t.Fatalf("len = %d, want %d: %v", len(out), maxCallerLabels, out)
	}
	if out[LabelWorkspace] != "ws" || out[LabelSize] != "small" {
		t.Fatalf("identity labels missing: %v", out)
	}
	if _, ok := out["ton618.machine"]; ok {
		t.Fatal("caller overrode ton618.machine")
	}
	for k, v := range out {
		if len(k) > maxLabelNameBytes || len(v) > maxLabelValueBytes || hasControl(k) || hasControl(v) {
			t.Fatalf("label %q=%q violates limits", k, v)
		}
	}
	if out["long"] != "" && len(out["long"]) != 64 {
		t.Fatalf("multi-byte value cut badly: %d bytes", len(out["long"]))
	}
	if containerLabels(machines.CreateRequest{}) != nil {
		t.Fatal("empty request must give nil labels")
	}
}

func TestTruncateBytes(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 5, "abc"},
		{"abcdef", 3, "abc"},
		{"aé", 2, "a"},
		{"éé", 3, "é"},
		{"éé", 4, "éé"},
	} {
		if got := truncateBytes(tc.in, tc.n); got != tc.want {
			t.Errorf("truncateBytes(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestMapState(t *testing.T) {
	cases := []struct {
		state   string
		running bool
		want    machines.InstanceState
	}{
		{"running", true, machines.InstanceRunning},
		{"running", false, machines.InstanceStopped},
		{"stopped", false, machines.InstanceStopped},
		{"failed", false, machines.InstanceFailed},
		{"", false, machines.InstanceMissing},
	}
	for _, tc := range cases {
		if got := mapState(tc.state, tc.running); got != tc.want {
			t.Errorf("mapState(%q, %v) = %q, want %q", tc.state, tc.running, got, tc.want)
		}
	}
}

func TestSleepCtx(t *testing.T) {
	if err := sleepCtx(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("sleep: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepCtx(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sleep: %v", err)
	}
	if err := sleepCtx(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("zero sleep on cancelled ctx: %v", err)
	}
}

func TestTransportErrorIsRetriedThenSurfaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close() // connection refused
	p, rec := newTestProvider(t, srv)
	err := p.Available(context.Background())
	var tErr *transportError
	if !errors.As(err, &tErr) || !strings.Contains(err.Error(), "GET /v1/health") {
		t.Fatalf("err = %v, want a transportError", err)
	}
	if len(rec.delays) != 3 {
		t.Fatalf("delays = %v, want 3 retries", rec.delays)
	}
}
