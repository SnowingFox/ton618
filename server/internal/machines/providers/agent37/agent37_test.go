package agent37

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

const testKey = "sk_live_test_0123456789"

// fakeAgent37 is an in-memory stand-in for the agent37 Sandbox API (/v1).
type fakeAgent37 struct {
	t  *testing.T
	mu sync.Mutex

	instances map[string]*fakeInstance
	templates map[string]*fakeTemplate
	idem      map[string]string // Idempotency-Key → instance id
	billing   map[string]any
	logs      map[string]map[string]any // instance id → health
	requests  []recorded
	seq       int
	// failures queued per "METHOD /path": each entry answers one request.
	failures map[string][]fakeFailure
	// createStatus is the status a create answers with (default running).
	createStatus string
	// snapshotPolls is how many GET /templates/{name} reads a new snapshot stays "saving".
	snapshotPolls int
	// startPending makes POST start answer 202 with the instance still starting for this many
	// GETs.
	startPending int
	// badSnapshots rejects creates from these templates with invalid_request.
	badSnapshots map[string]bool
	// failSnapshots makes new snapshots end "failed" instead of "ready".
	failSnapshots bool
}

type fakeInstance struct {
	ID        string
	Status    string
	Template  string
	Resources Resources
	Metadata  map[string]any
	Env       map[string]string
	Name      string
	MountPath string
	AutoSleep bool
	pending   int // GETs left reading "starting" before "running"
}

type fakeTemplate struct {
	Name     string
	Status   string
	Revision int64
	Sizes    map[int64]int64
	saving   int
	fails    bool
}

type recorded struct {
	Method string
	Path   string
	Auth   string
	Idem   string
	Body   map[string]any
}

type fakeFailure struct {
	status     int
	code       string
	retryAfter string
	flat       bool // routing-layer flat {"error":"code"}
}

func newFake(t *testing.T) (*fakeAgent37, *httptest.Server) {
	t.Helper()
	f := &fakeAgent37{
		t: t, instances: map[string]*fakeInstance{}, templates: map[string]*fakeTemplate{}, idem: map[string]string{},
		billing:  map[string]any{"balance_usd": 42.5, "tier": 0, "memory_limit_gb": 32, "instance_limit": 8, "auto_top_up": nil, "past_due": false},
		logs:     map[string]map[string]any{},
		failures: map[string][]fakeFailure{}, createStatus: "running", badSnapshots: map[string]bool{},
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func newTestProvider(t *testing.T, srv *httptest.Server, mutate ...func(*Options)) *Provider {
	t.Helper()
	clock := time.Unix(1_800_000_000, 0)
	var cmu sync.Mutex
	opts := Options{
		BaseURL: srv.URL + "/v1", APIKey: testKey, Template: "ton618-machine", Region: "us", Type: "default", Scope: "srv-test",
		Retry:        RetryPolicy{MaxAttempts: 4, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond, MaxRetryAfter: 5 * time.Millisecond},
		PollInterval: time.Second,
		Now: func() time.Time {
			cmu.Lock()
			defer cmu.Unlock()
			return clock
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			cmu.Lock()
			clock = clock.Add(d)
			cmu.Unlock()
			return ctx.Err()
		},
	}
	for _, m := range mutate {
		m(&opts)
	}
	p, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fakeAgent37) fail(method, path string, ff ...fakeFailure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := method + " " + path
	f.failures[key] = append(f.failures[key], ff...)
}

func (f *fakeAgent37) calls(method, path string) []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recorded
	for _, r := range f.requests {
		if r.Method == method && (path == "" || r.Path == path) {
			out = append(out, r)
		}
	}
	return out
}

func (f *fakeAgent37) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.requests))
	for _, r := range f.requests {
		out = append(out, r.Method+" "+r.Path)
	}
	return out
}

// set runs fn with the fake's lock held (the server goroutine reads this state under it).
func (f *fakeAgent37) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// status returns an instance's status.
func (f *fakeAgent37) status(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.instances[id].Status
}

// add seeds an instance.
func (f *fakeAgent37) add(in *fakeInstance) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	if in.Env == nil {
		in.Env = map[string]string{}
	}
	if in.Resources == (Resources{}) {
		in.Resources = Resources{CPU: 4, Memory: 16, Disk: 40}
	}
	f.instances[in.ID] = in
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func (in *fakeInstance) json() map[string]any {
	var name any
	if in.Name != "" {
		name = in.Name
	}
	var meta any
	if len(in.Metadata) > 0 {
		meta = in.Metadata
	}
	out := map[string]any{
		"id": in.ID, "status": in.Status, "status_reason": nil, "template": in.Template, "template_revision": nil,
		"image_ref": nil, "image_digest": "sha256:abc", "type": "default", "region": "us", "mount_path": in.MountPath,
		"resources": in.Resources, "url": "https://" + in.ID + ".agent37.app", "domain_urls": []string{}, "public_ports": []any{},
		"name": name, "metadata": meta, "auto_sleep": in.AutoSleep, "idle_timeout_seconds": 900, "auto_delete_seconds": nil,
		"network": "allow-all", "past_due": false, "created": 1781222400,
	}
	if in.Status == "failed" {
		out["status_reason"] = map[string]any{"code": "provisioning_failed", "message": "container exited", "detail": "boom", "operation": "restart", "at": 1781222500}
	}
	return out
}

func (f *fakeAgent37) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	f.requests = append(f.requests, recorded{Method: r.Method, Path: path, Auth: r.Header.Get("Authorization"), Idem: r.Header.Get("Idempotency-Key"), Body: body})
	if r.Header.Get("Authorization") != "Bearer "+testKey {
		apiError(w, 401, "invalid_api_key", "bad key")
		return
	}
	key := r.Method + " " + path
	if q := f.failures[key]; len(q) > 0 {
		ff := q[0]
		f.failures[key] = q[1:]
		if ff.retryAfter != "" {
			w.Header().Set("Retry-After", ff.retryAfter)
		}
		if ff.flat {
			writeJSON(w, ff.status, map[string]any{"error": ff.code})
		} else {
			apiError(w, ff.status, ff.code, "injected "+ff.code)
		}
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case r.Method == "GET" && path == "/billing":
		writeJSON(w, 200, f.billing)
	case r.Method == "GET" && path == "/instances":
		ids := make([]string, 0, len(f.instances))
		for id := range f.instances {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		data := []any{}
		for _, id := range ids {
			data = append(data, f.instances[id].json())
		}
		writeJSON(w, 200, map[string]any{"data": data})
	case r.Method == "POST" && path == "/instances":
		f.create(w, r, body)
	case len(parts) >= 2 && parts[0] == "instances":
		in, ok := f.instances[parts[1]]
		if !ok || in.Status == "deleted" {
			apiError(w, 404, "not_found", "No instance with that id")
			return
		}
		action := ""
		if len(parts) == 3 {
			action = parts[2]
		}
		f.instanceOp(w, r, in, action, body)
	case len(parts) == 2 && parts[0] == "templates":
		t, ok := f.templates[parts[1]]
		if !ok {
			apiError(w, 404, "not_found", "No template with that name")
			return
		}
		switch r.Method {
		case "GET":
			switch {
			case t.saving > 0:
				t.saving--
			case t.fails:
				t.Status = "failed"
			default:
				t.Status = "ready"
			}
			writeJSON(w, 200, t.json(true))
		case "DELETE":
			delete(f.templates, t.Name)
			writeJSON(w, 200, map[string]any{"name": t.Name, "deleted": true})
		}
	default:
		apiError(w, 404, "not_found", "unknown path "+path)
	}
}

func (t *fakeTemplate) json(detail bool) map[string]any {
	out := map[string]any{"name": t.Name, "scope": "workspace", "status": t.Status, "agents": []string{}, "revision": t.Revision,
		"image_digest": "sha256:abc", "description": "x", "default_port": nil, "entrypoint": nil, "public": false, "created": 1, "updated": 2}
	if detail {
		revs := []any{}
		for rev := t.Revision; rev >= 1; rev-- {
			revs = append(revs, map[string]any{"revision": rev, "image_digest": "sha256:abc", "created": 1, "snapshot_id": fmt.Sprintf("snap_%d", rev), "size_bytes": t.Sizes[rev]})
		}
		out["revisions"] = revs
	}
	return out
}

func (f *fakeAgent37) create(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		if id, ok := f.idem[k]; ok {
			if in := f.instances[id]; in != nil && in.Status != "deleted" && in.Status != "failed" {
				writeJSON(w, 200, in.json())
				return
			}
		}
	}
	tmpl, _ := body["template"].(string)
	if f.badSnapshots[tmpl] {
		apiError(w, 400, "invalid_request", "disk can only grow from the snapshot's 40 GB")
		return
	}
	f.seq++
	in := &fakeInstance{ID: fmt.Sprintf("in%08d", f.seq), Status: f.createStatus, Template: tmpl, Metadata: map[string]any{}, Env: map[string]string{}}
	if res, ok := body["resources"].(map[string]any); ok {
		in.Resources = Resources{CPU: num(res["cpu"]), Memory: num(res["memory"]), Disk: num(res["disk"])}
	}
	if m, ok := body["metadata"].(map[string]any); ok {
		in.Metadata = m
	}
	if e, ok := body["env"].(map[string]any); ok {
		for k, v := range e {
			in.Env[k], _ = v.(string)
		}
	}
	in.Name, _ = body["name"].(string)
	in.MountPath, _ = body["mount_path"].(string)
	in.AutoSleep, _ = body["auto_sleep"].(bool)
	if in.Status == "provisioning" {
		in.pending = 1
	}
	f.instances[in.ID] = in
	if k := r.Header.Get("Idempotency-Key"); k != "" {
		f.idem[k] = in.ID
	}
	writeJSON(w, 201, in.json())
}

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func (f *fakeAgent37) instanceOp(w http.ResponseWriter, r *http.Request, in *fakeInstance, action string, body map[string]any) {
	ack := func(status int) { writeJSON(w, status, map[string]any{"id": in.ID, "status": in.Status}) }
	switch {
	case r.Method == "GET" && action == "":
		if in.pending > 0 {
			in.pending--
			if in.pending == 0 && (in.Status == "starting" || in.Status == "provisioning") {
				defer func() { in.Status = "running" }()
			}
		}
		writeJSON(w, 200, in.json())
	case r.Method == "GET" && action == "logs":
		h, ok := f.logs[in.ID]
		if !ok {
			h = map[string]any{"running": in.Status == "running", "restart_count": 0, "exit_code": nil, "oom_suspected": false,
				"resource_verdict": map[string]any{"memory": "healthy", "cpu": "healthy", "disk": "healthy", "overall": "healthy"}}
		}
		writeJSON(w, 200, map[string]any{"logs": "booting\n", "truncated": false, "health": h})
	case r.Method == "PATCH" && action == "":
		if m, ok := body["metadata"].(map[string]any); ok {
			for k, v := range m {
				in.Metadata[k] = v
			}
		}
		if e, ok := body["env"].(map[string]any); ok {
			for k, v := range e {
				if v == nil {
					delete(in.Env, k)
				} else {
					in.Env[k], _ = v.(string)
				}
			}
		}
		writeJSON(w, 200, in.json())
	case r.Method == "DELETE" && action == "":
		in.Status = "deleted"
		writeJSON(w, 200, map[string]any{"id": in.ID, "deleted": true})
	case r.Method == "POST" && action == "start":
		if f.startPending > 0 {
			in.Status, in.pending = "starting", f.startPending
			ack(202)
			return
		}
		in.Status = "running"
		ack(200)
	case r.Method == "POST" && action == "stop":
		in.Status = "stopped"
		ack(200)
	case r.Method == "POST" && action == "sleep":
		if in.Status != "running" && in.Status != "sleeping" {
			apiError(w, 400, "invalid_request", "instance is "+in.Status)
			return
		}
		in.Status = "sleeping"
		ack(200)
	case r.Method == "POST" && action == "restart":
		if in.Status != "running" {
			apiError(w, 400, "invalid_request", "instance must be running to restart")
			return
		}
		ack(200)
	case r.Method == "POST" && action == "resize":
		if c, ok := body["cpu"]; ok {
			in.Resources.CPU = num(c)
		}
		if m, ok := body["memory"]; ok {
			in.Resources.Memory = num(m)
		}
		if d, ok := body["disk"]; ok {
			in.Resources.Disk = num(d)
		}
		writeJSON(w, 200, map[string]any{"id": in.ID, "status": in.Status, "resources": in.Resources})
	case r.Method == "POST" && action == "snapshot":
		name, _ := body["name"].(string)
		t := f.templates[name]
		if t == nil {
			t = &fakeTemplate{Name: name, Sizes: map[int64]int64{}}
			f.templates[name] = t
		}
		t.Revision++
		t.Status = "saving"
		t.saving = f.snapshotPolls
		t.Sizes[t.Revision] = int64(in.Resources.Disk) * 1_000_000_000 / 4
		t.fails = f.failSnapshots
		if t.fails && t.saving == 0 {
			t.saving = 1
		}
		if t.saving == 0 {
			t.Status = "ready"
		}
		writeJSON(w, 201, t.json(false))
	default:
		apiError(w, 404, "not_found", "unknown action "+action)
	}
}

func size(id string) machines.Size {
	s, _ := machines.SizeByID(id)
	return s
}

func createReq(machineID string, gen int64, sizeID string) machines.CreateRequest {
	return machines.CreateRequest{
		MachineID: machineID, WorkspaceID: "ws-1", Generation: gen, IdempotencyKey: fmt.Sprintf("%s/%d", machineID, gen),
		Size: size(sizeID), Image: "ton618/machine:latest",
		Env: map[string]string{"TON618_SERVER_WS": "wss://ton.example.com/ws/nodes", "TON618_NODE_TOKEN": "ton_nt_secret", "lower_case": "x", "AGENT37_INSTANCE_ID": "nope"},
	}
}

func TestCreateMapsRequest(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()

	st, err := p.Create(ctx, createReq("4f6c0d8e-1111-2222-3333-444455556666", 1, "large"))
	if err != nil {
		t.Fatal(err)
	}
	creates := f.calls("POST", "/instances")
	if len(creates) != 1 {
		t.Fatalf("creates: %d", len(creates))
	}
	c := creates[0]
	if c.Idem != "ton618-4f6c0d8e-1111-2222-3333-444455556666-1" {
		t.Fatalf("idempotency key %q", c.Idem)
	}
	b := c.Body
	if b["template"] != "ton618-machine" || b["mount_path"] != "/workspace" || b["region"] != "us" || b["type"] != "default" {
		t.Fatalf("body: %v", b)
	}
	if v, ok := b["auto_sleep"]; !ok || v != false {
		t.Fatalf("auto_sleep must be sent as false: %v", b)
	}
	res := b["resources"].(map[string]any)
	if res["cpu"] != 4.0 || res["memory"] != 16.0 || res["disk"] != 40.0 {
		t.Fatalf("large resources: %v", res)
	}
	if b["name"] != "ton618-4f6c0d8e-g1" {
		t.Fatalf("name %v", b["name"])
	}
	meta := b["metadata"].(map[string]any)
	if meta[MetaMachine] != "4f6c0d8e-1111-2222-3333-444455556666" || meta[MetaGeneration] != "1" || meta[MetaWorkspace] != "ws-1" || meta[MetaScope] != "srv-test" || meta[MetaSize] != "large" {
		t.Fatalf("metadata: %v", meta)
	}
	env := b["env"].(map[string]any)
	if env["TON618_SERVER_WS"] != "wss://ton.example.com/ws/nodes" || env["TON618_NODE_TOKEN"] != "ton_nt_secret" ||
		env["TON618_MACHINE_ID"] != "4f6c0d8e-1111-2222-3333-444455556666" || env["TON618_MACHINE_GENERATION"] != "1" ||
		env["TON618_NODE_ID"] != "machine-4f6c0d8e-1111-2222-3333-444455556666" {
		t.Fatalf("env: %v", env)
	}
	if _, bad := env["lower_case"]; bad {
		t.Fatal("lowercase env key passed to agent37 (it refuses them)")
	}
	if _, bad := env["AGENT37_INSTANCE_ID"]; bad {
		t.Fatal("reserved agent37 env passed")
	}
	if st.State != machines.InstanceRunning || st.ProviderRef != "agent37/in00000001" || st.VolumeRef != st.ProviderRef {
		t.Fatalf("status: %+v", st)
	}
	if c.Auth != "Bearer "+testKey {
		t.Fatalf("auth header %q", c.Auth)
	}

	// A retried Create (same key) returns the same instance and creates nothing.
	st2, err := p.Create(ctx, createReq("4f6c0d8e-1111-2222-3333-444455556666", 1, "large"))
	if err != nil || st2.ProviderRef != st.ProviderRef {
		t.Fatalf("retry: %+v %v", st2, err)
	}
	f.set(func() {
		if len(f.instances) != 1 {
			t.Errorf("instances after retry: %d", len(f.instances))
		}
	})
	if id, gen, pool, ok := p.MachineRef(st.ProviderRef); !ok || id != "4f6c0d8e-1111-2222-3333-444455556666" || gen != 1 || pool != "" {
		t.Fatalf("MachineRef after create: %q %d %q %v", id, gen, pool, ok)
	}
}

func TestSizeMapping(t *testing.T) {
	for _, tc := range []struct {
		size             string
		cpu, mem, diskGB int
	}{
		{"small", 2, 4, 12}, {"medium", 4, 8, 20}, {"large", 4, 16, 40}, {"ultra", 4, 32, 64},
	} {
		res, err := ResourcesForSize(size(tc.size))
		if err != nil || res != (Resources{CPU: tc.cpu, Memory: tc.mem, Disk: tc.diskGB}) {
			t.Fatalf("%s: %+v %v", tc.size, res, err)
		}
	}
	for _, s := range []string{"hyper", "bigguy"} {
		if _, err := ResourcesForSize(size(s)); !errors.Is(err, machines.ErrCapacity) {
			t.Fatalf("%s: want capacity error, got %v", s, err)
		}
	}
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	if _, err := p.Create(context.Background(), createReq("m1", 1, "hyper")); !errors.Is(err, ErrUnsupportedSize) {
		t.Fatalf("hyper create: %v", err)
	}
	if len(f.calls("POST", "/instances")) != 0 {
		t.Fatal("hyper reached agent37")
	}
	caps := p.Capabilities()
	if !caps.PersistentDisk || !caps.StopStart || !caps.NativeSnapshot || caps.SnapshotTTL != "" || caps.ManagedLifecycle || caps.Local ||
		caps.MaxVCPU != 4 || caps.MaxMemoryGB != 32 || caps.MaxDiskGB != 64 || strings.Join(caps.Sizes, ",") != "small,medium,large,ultra" {
		t.Fatalf("caps: %+v", caps)
	}
	if !caps.Fits(size("large")) || caps.Fits(size("hyper")) {
		t.Fatal("caps.Fits")
	}
	if p.ID() != machines.ProviderAgent37 {
		t.Fatal("id")
	}
}

func TestCreateFromSnapshotAndFallback(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()

	req := createReq("m-snap", 1, "large")
	req.NativeSnapshot = "ton618-pproj-64-abcd1234@2"
	if _, err := p.Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	c := f.calls("POST", "/instances")[0]
	if c.Body["template"] != "ton618-pproj-64-abcd1234@2" {
		t.Fatalf("snapshot template: %v", c.Body["template"])
	}
	if _, ok := c.Body["region"]; ok {
		t.Fatal("a snapshot create must not name a region (it comes from the snapshot)")
	}
	if _, ok := c.Body["type"]; ok {
		t.Fatal("a snapshot create must not name a type")
	}

	// A snapshot that cannot boot this size falls back to the base template.
	f.set(func() { f.badSnapshots["ton618-pproj-64-big@1"] = true })
	req = createReq("m-small", 1, "small")
	req.NativeSnapshot = "ton618-pproj-64-big@1"
	st, err := p.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	all := f.calls("POST", "/instances")
	last := all[len(all)-1]
	if last.Body["template"] != "ton618-machine" || !strings.Contains(st.Detail, "could not boot this size") {
		t.Fatalf("fallback: %v %q", last.Body["template"], st.Detail)
	}
	if all[len(all)-2].Idem == last.Idem {
		t.Fatal("snapshot and fallback creates must use different idempotency keys (different bodies)")
	}
}

func TestCreateWaitsForProvisioning(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	f.set(func() { f.createStatus = "provisioning" })
	st, err := p.Create(context.Background(), createReq("m-prov", 1, "small"))
	if err != nil || st.State != machines.InstanceRunning {
		t.Fatalf("%+v %v", st, err)
	}
	if len(f.calls("GET", "/instances/in00000001")) == 0 {
		t.Fatal("did not poll the provisioning instance")
	}
}

func TestCreateWithVolumeRefReusesInstance(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()

	for _, status := range []string{"stopped", "running", "sleeping"} {
		t.Run(status, func(t *testing.T) {
			id := "vol" + status
			f.add(&fakeInstance{ID: id, Status: status, Template: "ton618-machine",
				Metadata: map[string]any{MetaMachine: "m-reuse-" + status, MetaGeneration: "1", MetaScope: "srv-test"},
				Env:      map[string]string{"TON618_NODE_TOKEN": "old", "TON618_MACHINE_GENERATION": "1"}})
			before := len(f.calls("POST", "/instances"))
			req := createReq("m-reuse-"+status, 2, "large")
			req.VolumeRef = FormatRef(id)
			st, err := p.Create(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if st.ProviderRef != FormatRef(id) || st.State != machines.InstanceRunning {
				t.Fatalf("status: %+v", st)
			}
			if len(f.calls("POST", "/instances")) != before {
				t.Fatal("a reused disk created a new instance")
			}
			var token, envGen, metaGen any
			f.set(func() {
				in := f.instances[id]
				token, envGen, metaGen = in.Env["TON618_NODE_TOKEN"], in.Env["TON618_MACHINE_GENERATION"], in.Metadata[MetaGeneration]
			})
			if token != "ton_nt_secret" || envGen != "2" {
				t.Fatalf("env not updated: %v %v", token, envGen)
			}
			if metaGen != "2" {
				t.Fatalf("generation metadata: %v", metaGen)
			}
			if p := f.calls("PATCH", "/instances/"+id); len(p) == 0 || p[0].Body["name"] != "ton618-m-reuse-"+status+"-g2" {
				t.Fatalf("name not updated: %+v", p)
			}
			// The env must reach the container: a rebuild (restart) happened after the PATCH.
			if status != "stopped" && len(f.calls("POST", "/instances/"+id+"/restart")) != 1 {
				t.Fatalf("%s: no restart after the env change: %v", status, f.paths())
			}
			if status != "running" && len(f.calls("POST", "/instances/"+id+"/start")) != 1 {
				t.Fatalf("%s: not started", status)
			}
			if mid, gen, _, ok := p.MachineRef(st.ProviderRef); !ok || mid != "m-reuse-"+status || gen != 2 {
				t.Fatalf("MachineRef: %q %d %v", mid, gen, ok)
			}
		})
	}

	t.Run("resize on size change", func(t *testing.T) {
		f.add(&fakeInstance{ID: "volresize", Status: "stopped", Resources: Resources{CPU: 2, Memory: 4, Disk: 12},
			Metadata: map[string]any{MetaMachine: "m-resize", MetaGeneration: "3"}})
		req := createReq("m-resize", 4, "large")
		req.VolumeRef = FormatRef("volresize")
		if _, err := p.Create(ctx, req); err != nil {
			t.Fatal(err)
		}
		rs := f.calls("POST", "/instances/volresize/resize")
		if len(rs) != 1 || rs[0].Body["cpu"] != 4.0 || rs[0].Body["memory"] != 16.0 || rs[0].Body["disk"] != 40.0 {
			t.Fatalf("resize: %+v", rs)
		}
	})

	t.Run("gone instance creates a new one", func(t *testing.T) {
		before := len(f.calls("POST", "/instances"))
		req := createReq("m-gone", 2, "small")
		req.VolumeRef = FormatRef("doesnotexist")
		st, err := p.Create(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.calls("POST", "/instances")) != before+1 || st.ProviderRef == FormatRef("doesnotexist") || !strings.Contains(st.Detail, "disk lost") {
			t.Fatalf("expected a fresh instance: %+v", st)
		}
	})

	t.Run("another machine's instance is refused", func(t *testing.T) {
		f.add(&fakeInstance{ID: "volother", Status: "stopped", Metadata: map[string]any{MetaMachine: "someone-else"}})
		req := createReq("m-thief", 2, "small")
		req.VolumeRef = FormatRef("volother")
		if _, err := p.Create(ctx, req); err == nil || !strings.Contains(err.Error(), "belongs to machine") {
			t.Fatalf("want refusal, got %v", err)
		}
	})
}

func TestStartStopDestroyDeleteVolume(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()
	f.add(&fakeInstance{ID: "life1", Status: "stopped", Metadata: map[string]any{MetaMachine: "m-life", MetaGeneration: "1"}})
	inst := machines.Instance{MachineID: "m-life", Generation: 1, ProviderRef: FormatRef("life1")}

	// Start answers 202 while the instance moves hosts; Start polls until running.
	f.set(func() { f.startPending = 2 })
	st, err := p.Start(ctx, inst)
	if err != nil || st.State != machines.InstanceRunning {
		t.Fatalf("start: %+v %v", st, err)
	}
	f.set(func() { f.startPending = 0 })

	// Stop is a sleep (memory kept).
	if err := p.Stop(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if f.status("life1") != "sleeping" || len(f.calls("POST", "/instances/life1/stop")) != 0 {
		t.Fatalf("stop should sleep: %s", f.status("life1"))
	}
	// A sleep that agent37 refuses (4xx) falls back to /stop.
	f.set(func() { f.instances["life1"].Status = "running" })
	f.fail("POST", "/instances/life1/sleep", fakeFailure{status: 502, code: "provisioning_failed"})
	if err := p.Stop(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if f.status("life1") != "stopped" || len(f.calls("POST", "/instances/life1/sleep")) != 2 {
		t.Fatalf("a failed sleep must fall back to stop without repeating: %s", f.status("life1"))
	}
	// try_again (a checkpoint still being written) is repeated.
	f.set(func() { f.instances["life1"].Status = "running" })
	f.fail("POST", "/instances/life1/sleep", fakeFailure{status: 409, code: "try_again"})
	if err := p.Stop(ctx, inst); err != nil || f.status("life1") != "sleeping" {
		t.Fatalf("try_again sleep: %v %s", err, f.status("life1"))
	}
	// memory_not_saved still counts as asleep (no stop).
	f.set(func() { f.instances["life1"].Status = "running" })
	stops := len(f.calls("POST", "/instances/life1/stop"))
	f.fail("POST", "/instances/life1/sleep", fakeFailure{status: 502, code: "memory_not_saved"})
	if err := p.Stop(ctx, inst); err != nil || len(f.calls("POST", "/instances/life1/stop")) != stops {
		t.Fatalf("memory_not_saved: %v", err)
	}

	// Destroy(keepVolume) stops; the instance (disk) survives.
	f.set(func() { f.instances["life1"].Status = "running" })
	if err := p.Destroy(ctx, inst, true); err != nil {
		t.Fatal(err)
	}
	if f.status("life1") != "stopped" {
		t.Fatalf("destroy keepVolume: %s", f.status("life1"))
	}
	// Destroy without keepVolume deletes; repeating it (404) is fine.
	if err := p.Destroy(ctx, inst, false); err != nil {
		t.Fatal(err)
	}
	if f.status("life1") != "deleted" {
		t.Fatal("not deleted")
	}
	if err := p.Destroy(ctx, inst, false); err != nil {
		t.Fatalf("repeat delete: %v", err)
	}
	if err := p.Stop(ctx, inst); err != nil {
		t.Fatalf("stop of a gone instance: %v", err)
	}
	if _, _, _, ok := p.MachineRef(inst.ProviderRef); ok {
		t.Fatal("deleted instance still cached")
	}

	// DeleteVolume deletes the instance.
	f.add(&fakeInstance{ID: "vol2", Status: "stopped"})
	if err := p.DeleteVolume(ctx, FormatRef("vol2"), ""); err != nil || f.status("vol2") != "deleted" {
		t.Fatalf("delete volume: %v", err)
	}
	if err := p.DeleteVolume(ctx, FormatRef("vol2"), ""); err != nil {
		t.Fatalf("repeat delete volume: %v", err)
	}

	// Start of a gone instance reports missing.
	st, err = p.Start(ctx, machines.Instance{ProviderRef: FormatRef("vol2")})
	if err == nil || st.State != machines.InstanceMissing {
		t.Fatalf("start gone: %+v %v", st, err)
	}

	// Restart rebuilds a running instance; a stopped one is started.
	f.add(&fakeInstance{ID: "rs1", Status: "running"})
	if _, err := p.Restart(ctx, machines.Instance{ProviderRef: FormatRef("rs1")}); err != nil || len(f.calls("POST", "/instances/rs1/restart")) != 1 {
		t.Fatalf("restart: %v", err)
	}
	f.set(func() { f.instances["rs1"].Status = "stopped" })
	if st, err := p.Restart(ctx, machines.Instance{ProviderRef: FormatRef("rs1")}); err != nil || st.State != machines.InstanceRunning {
		t.Fatalf("restart stopped: %+v %v", st, err)
	}
	if err := p.KeepAlive(ctx, inst, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestInspectMapsStatus(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()
	for status, want := range map[string]machines.InstanceState{
		"provisioning": machines.InstanceCreating,
		"running":      machines.InstanceRunning, "starting": machines.InstanceRunning, "restarting": machines.InstanceRunning,
		"updating": machines.InstanceRunning, "waking": machines.InstanceRunning,
		"sleeping": machines.InstanceStopped, "stopped": machines.InstanceStopped, "stopping": machines.InstanceStopped,
		"failed": machines.InstanceFailed, "deleting": machines.InstanceDestroyed,
	} {
		id := "st" + status
		f.add(&fakeInstance{ID: id, Status: status, Metadata: map[string]any{MetaMachine: "m-" + status, MetaGeneration: "3"}})
		st, err := p.Inspect(ctx, machines.Instance{ProviderRef: FormatRef(id)})
		if err != nil || st.State != want {
			t.Fatalf("%s: %+v %v", status, st, err)
		}
		if !strings.HasPrefix(st.Detail, status) {
			t.Fatalf("%s detail: %q", status, st.Detail)
		}
		if want != machines.InstanceDestroyed && st.VolumeRef != FormatRef(id) {
			t.Fatalf("%s: volume ref %q", status, st.VolumeRef)
		}
	}
	if st, _ := p.Inspect(ctx, machines.Instance{ProviderRef: FormatRef("stfailed")}); !strings.Contains(st.Detail, "provisioning_failed: container exited") {
		t.Fatalf("failed detail: %q", st.Detail)
	}
	// Unknown → missing, no volume.
	st, err := p.Inspect(ctx, machines.Instance{ProviderRef: FormatRef("nope")})
	if err != nil || st.State != machines.InstanceMissing || st.VolumeRef != "" {
		t.Fatalf("missing: %+v %v", st, err)
	}
	// OOM from the health readout reaches Detail.
	f.add(&fakeInstance{ID: "oom1", Status: "running"})
	f.set(func() {
		f.logs["oom1"] = map[string]any{"running": true, "restart_count": 3, "exit_code": 137, "oom_suspected": true,
			"resource_verdict": map[string]any{"memory": "critical"}}
	})
	st, err = p.Inspect(ctx, machines.Instance{ProviderRef: FormatRef("oom1")})
	if err != nil || !strings.Contains(st.Detail, "out of memory") || !strings.Contains(st.Detail, "exit 137") || !strings.Contains(st.Detail, "restarted 3 times") {
		t.Fatalf("oom detail: %+v %v", st, err)
	}
	// Health is only read for running/failed instances, and a logs failure is ignored.
	logsBefore := len(f.calls("GET", "/instances/stsleeping/logs"))
	_, _ = p.Inspect(ctx, machines.Instance{ProviderRef: FormatRef("stsleeping")})
	if len(f.calls("GET", "/instances/stsleeping/logs")) != logsBefore {
		t.Fatal("read logs of a sleeping instance")
	}
	f.fail("GET", "/instances/strunning/logs", fakeFailure{status: 502, code: "provisioning_failed", flat: true})
	if st, err := p.Inspect(ctx, machines.Instance{ProviderRef: FormatRef("strunning")}); err != nil || st.State != machines.InstanceRunning {
		t.Fatalf("logs failure must not fail inspect: %+v %v", st, err)
	}
	if mid, gen, _, ok := p.MachineRef(FormatRef("strunning")); !ok || mid != "m-running" || gen != 3 {
		t.Fatalf("MachineRef from inspect: %q %d %v", mid, gen, ok)
	}
}

func TestListFiltersScope(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	f.add(&fakeInstance{ID: "a1", Status: "running", Metadata: map[string]any{MetaMachine: "m-a", MetaGeneration: "2", MetaScope: "srv-test"}})
	f.add(&fakeInstance{ID: "b1", Status: "sleeping", Metadata: map[string]any{MetaMachine: "m-b", MetaGeneration: "1", MetaScope: "srv-other"}})
	f.add(&fakeInstance{ID: "c1", Status: "running", Metadata: map[string]any{"user": "u_42"}})                                   // not ton618
	f.add(&fakeInstance{ID: "d1", Status: "stopped", Metadata: map[string]any{MetaMachine: "prebuild-x", MetaScope: "srv-test"}}) // build machine
	list, err := p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, st := range list {
		refs = append(refs, st.ProviderRef)
	}
	if strings.Join(refs, ",") != "agent37/a1,agent37/d1" {
		t.Fatalf("list: %v", refs)
	}
	if mid, gen, _, ok := p.MachineRef("agent37/a1"); !ok || mid != "m-a" || gen != 2 {
		t.Fatalf("MachineRef a1: %q %d %v", mid, gen, ok)
	}
	if _, _, _, ok := p.MachineRef("agent37/b1"); ok {
		t.Fatal("another scope's instance became known")
	}
	if _, _, _, ok := p.MachineRef("agent37/zz"); ok {
		t.Fatal("unknown ref resolved")
	}
	if _, _, _, ok := p.MachineRef("pool/ton618-m-x-g1"); ok {
		t.Fatal("docker ref resolved")
	}
}

func TestSnapshotNamingPollingAndDelete(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()
	f.add(&fakeInstance{ID: "snap1", Status: "running", Resources: Resources{CPU: 4, Memory: 16, Disk: 40}})
	f.set(func() { f.snapshotPolls = 2 })
	inst := machines.Instance{MachineID: "prebuild-abc", Generation: 1, ProviderRef: FormatRef("snap1")}

	ref, err := p.Snapshot(ctx, inst, "ton618-p0f3a-64-deadbeef")
	if err != nil {
		t.Fatal(err)
	}
	if ref.Ref != "ton618-p0f3a-64-deadbeef@1" || ref.SizeBytes != 10_000_000_000 {
		t.Fatalf("ref: %+v", ref)
	}
	if n := len(f.calls("GET", "/templates/ton618-p0f3a-64-deadbeef")); n < 3 {
		t.Fatalf("polled %d times, want until ready", n)
	}
	if b := f.calls("POST", "/instances/snap1/snapshot")[0].Body; b["name"] != "ton618-p0f3a-64-deadbeef" {
		t.Fatalf("snapshot body: %v", b)
	}

	// Names are fitted to agent37's template rules (the build runner passes env-prebuild-…).
	f.set(func() { f.snapshotPolls = 0 })
	ref, err = p.Snapshot(ctx, inst, "env-Prebuild_ABC.1")
	if err != nil || ref.Ref != "env-prebuild-abc-1@1" {
		t.Fatalf("sanitized: %+v %v", ref, err)
	}
	for in, want := range map[string]string{
		"9lives": "t-9lives", "agent37-hermes": "t-agent37-hermes", "--": "", "a": "", strings.Repeat("x", 80): strings.Repeat("x", 63),
	} {
		if got := TemplateName(in); got != want {
			t.Fatalf("TemplateName(%q) = %q, want %q", in, got, want)
		}
	}

	// try_again (the instance is mid-transition) is retried; a snapshot that fails surfaces.
	f.fail("POST", "/instances/snap1/snapshot", fakeFailure{status: 409, code: "try_again"})
	f.set(func() { f.snapshotPolls = 1 })
	if _, err := p.Snapshot(ctx, inst, "env-ok"); err != nil {
		t.Fatalf("try_again must be retried: %v", err)
	}
	f.set(func() { f.failSnapshots = true })
	if _, err := p.Snapshot(ctx, inst, "env-broken"); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("failed snapshot: %v", err)
	}
	f.set(func() { f.failSnapshots = false })
	// Other errors are not retried (a repeat would publish a second revision).
	f.fail("POST", "/instances/snap1/snapshot", fakeFailure{status: 502, code: "internal_error"})
	before := len(f.calls("POST", "/instances/snap1/snapshot"))
	if _, err := p.Snapshot(ctx, inst, "env-502"); err == nil || len(f.calls("POST", "/instances/snap1/snapshot")) != before+1 {
		t.Fatalf("snapshot 502 must fail once: %v", err)
	}

	// DeleteSnapshot deletes the template (all revisions) and tolerates 404.
	if err := p.DeleteSnapshot(ctx, "ton618-p0f3a-64-deadbeef@1"); err != nil {
		t.Fatal(err)
	}
	if d := f.calls("DELETE", "/templates/ton618-p0f3a-64-deadbeef"); len(d) != 1 {
		t.Fatalf("delete calls: %d", len(d))
	}
	if err := p.DeleteSnapshot(ctx, "ton618-p0f3a-64-deadbeef@1"); err != nil {
		t.Fatalf("repeat delete (404) must succeed: %v", err)
	}
	if err := p.DeleteSnapshot(ctx, ""); err != nil {
		t.Fatal(err)
	}
	// The base template and system templates are never deleted through snapshots.
	for _, ref := range []string{"ton618-machine", "ton618-machine@3", "agent37-base"} {
		if err := p.DeleteSnapshot(ctx, ref); err == nil {
			t.Fatalf("deleted %s", ref)
		}
	}
	if len(f.calls("DELETE", "/templates/ton618-machine")) != 0 {
		t.Fatal("base template delete reached agent37")
	}
}

func TestAvailableChecksWallet(t *testing.T) {
	f, srv := newFake(t)
	ctx := context.Background()
	if err := newTestProvider(t, srv).Available(ctx); err != nil {
		t.Fatalf("funded: %v", err)
	}
	f.set(func() { f.billing["past_due"] = true })
	if err := newTestProvider(t, srv).Available(ctx); err == nil || !strings.Contains(err.Error(), "past due") {
		t.Fatalf("past due: %v", err)
	}
	f.set(func() { f.billing["past_due"], f.billing["balance_usd"] = false, 0.0 })
	if err := newTestProvider(t, srv).Available(ctx); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("zero balance: %v", err)
	}
	f.set(func() { f.billing["balance_usd"] = -3.2 })
	if err := newTestProvider(t, srv).Available(ctx); err == nil {
		t.Fatal("negative balance must be unavailable")
	}
	// A healthy answer is cached briefly.
	f.set(func() { f.billing["balance_usd"] = 10.0 })
	p := newTestProvider(t, srv)
	_ = p.Available(ctx)
	n := len(f.calls("GET", "/billing"))
	_ = p.Available(ctx)
	if len(f.calls("GET", "/billing")) != n {
		t.Fatal("billing not cached")
	}
}

func TestRetriesAndErrors(t *testing.T) {
	f, srv := newFake(t)
	p := newTestProvider(t, srv)
	ctx := context.Background()

	// 429 (with Retry-After) and 503 try_again are retried, then succeed.
	f.fail("GET", "/billing", fakeFailure{status: 429, code: "rate_limited", retryAfter: "1"}, fakeFailure{status: 503, code: "try_again"})
	if err := p.Available(ctx); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if n := len(f.calls("GET", "/billing")); n != 3 {
		t.Fatalf("billing calls %d, want 3", n)
	}

	// Create with an Idempotency-Key is retried on 503, keeping the key.
	f.fail("POST", "/instances", fakeFailure{status: 503, code: "no_capacity"})
	if _, err := p.Create(ctx, createReq("m-retry", 1, "small")); err != nil {
		t.Fatal(err)
	}
	cs := f.calls("POST", "/instances")
	if len(cs) != 2 || cs[0].Idem != cs[1].Idem || cs[0].Idem == "" {
		t.Fatalf("create retries: %+v", cs)
	}
	// provisioning_failed on create is not repeated (a definite image failure).
	f.fail("POST", "/instances", fakeFailure{status: 502, code: "provisioning_failed"})
	_, err := p.Create(ctx, createReq("m-bad", 1, "small"))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "provisioning_failed" || apiErr.StatusCode != 502 {
		t.Fatalf("want provisioning_failed APIError, got %v", err)
	}
	if n := len(f.calls("POST", "/instances")); n != 3 {
		t.Fatalf("provisioning_failed was retried: %d calls", n)
	}

	// Errors surface agent37's code and map onto sentinels; 4xx are not retried.
	f.fail("POST", "/instances", fakeFailure{status: 409, code: "instance_limit_reached"})
	_, err = p.Create(ctx, createReq("m-limit", 1, "ultra"))
	if !errors.As(err, &apiErr) || apiErr.Code != "instance_limit_reached" || !errors.Is(err, machines.ErrCapacity) {
		t.Fatalf("limit: %v", err)
	}
	f.fail("POST", "/instances", fakeFailure{status: 402, code: "insufficient_balance"})
	if _, err = p.Create(ctx, createReq("m-broke", 1, "small")); !errors.Is(err, machines.ErrCapacity) {
		t.Fatalf("balance: %v", err)
	}
	f.fail("GET", "/instances/x1", fakeFailure{status: 404, code: "not_found", flat: true})
	if _, err := p.get(ctx, "x1"); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("flat not_found: %v", err)
	}

	// A bad key is unauthorized, and the key never appears in an error.
	bad := newTestProvider(t, srv, func(o *Options) { o.APIKey = "sk_live_wrong_secret_value" })
	err = bad.Available(ctx)
	if !errors.Is(err, ErrUnauthorized) || strings.Contains(err.Error(), "sk_live_wrong_secret_value") || strings.Contains(err.Error(), testKey) {
		t.Fatalf("unauthorized: %v", err)
	}

	// Transport errors on idempotent calls are retried; the server being gone fails.
	srv.Close()
	if err := newTestProvider(t, srv).Available(ctx); err == nil {
		t.Fatal("closed server must fail")
	}
}

func TestRegisterIfEnabled(t *testing.T) {
	base := config.Config{PublicURL: "https://ton.example.com", Agent37: config.Agent37Config{APIKey: testKey, BaseURL: DefaultBaseURL, Template: "ton618-machine"}}
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
		reason string
	}{
		{"no key", func(c *config.Config) { c.Agent37.APIKey = "" }, "TON618_AGENT37_API_KEY"},
		{"no public url", func(c *config.Config) { c.PublicURL = "" }, "TON618_PUBLIC_URL is not set"},
		{"loopback public url", func(c *config.Config) { c.PublicURL = "http://127.0.0.1:8618" }, "not reachable"},
		{"private public url", func(c *config.Config) { c.PublicURL = "http://192.168.1.10:8618" }, "not reachable"},
		{"localhost", func(c *config.Config) { c.PublicURL = "http://localhost:8618" }, "not reachable"},
		{"garbage", func(c *config.Config) { c.PublicURL = "ton.example.com" }, "not an absolute"},
	} {
		cfg := base
		tc.mutate(&cfg)
		reason := DisabledReason(cfg)
		if !strings.Contains(reason, tc.reason) || strings.Contains(reason, testKey) {
			t.Fatalf("%s: reason %q", tc.name, reason)
		}
		reg := machines.NewRegistry()
		if err := RegisterIfEnabled(reg, cfg, "srv-x"); err != nil || len(reg.List()) != 0 {
			t.Fatalf("%s: registered anyway (%v)", tc.name, err)
		}
	}
	if r := DisabledReason(base); r != "" {
		t.Fatalf("enabled config: %q", r)
	}
	reg := machines.NewRegistry()
	if err := RegisterIfEnabled(reg, base, "srv-x"); err != nil {
		t.Fatal(err)
	}
	p, err := reg.Get(machines.ProviderAgent37)
	if err != nil || p.(*Provider).scope != "srv-x" || p.(*Provider).template != "ton618-machine" {
		t.Fatalf("registered: %v %+v", err, p)
	}
	if _, err := New(Options{APIKey: ""}); err == nil {
		t.Fatal("New without key")
	}
	if _, err := New(Options{APIKey: testKey, BaseURL: "ftp://x"}); err == nil {
		t.Fatal("New with a bad URL")
	}
}

func TestRefs(t *testing.T) {
	if FormatRef("ab12cd34ef") != "agent37/ab12cd34ef" {
		t.Fatal("format")
	}
	for ref, want := range map[string]string{"agent37/ab12cd34ef": "ab12cd34ef", "ab12cd34ef": "ab12cd34ef", "": "", "agent37/": "", "pool/x": "", "a b": ""} {
		got, ok := ParseRef(ref)
		if got != want || ok != (want != "") {
			t.Fatalf("ParseRef(%q) = %q %v", ref, got, ok)
		}
	}
	if k := idempotencyKey(machines.CreateRequest{MachineID: "m", Generation: 2, IdempotencyKey: "m/2"}); k != "ton618-m-2" {
		t.Fatalf("idem key %q", k)
	}
}
