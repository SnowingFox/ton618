package e2b_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

func newDriver(t *testing.T, srv *e2btest.Server, memSnapshots string) *e2b.Driver {
	t.Helper()
	d, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, MemorySnapshots: memSnapshots, Template: "ton618-agent"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d
}

func TestE2BCreateSendsRequestIDAndIdempotencyKey(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k"})
	defer srv.Close()
	d := newDriver(t, srv, "auto")
	ctx := context.Background()
	meta := sandbox.CallMeta{RequestID: "req_abc"}
	spec := sandbox.CreateSpec{Key: "sbx_1", Template: "ton618-agent", Size: sandbox.Size{ID: "large", VCPU: 4, MemoryMB: 8192},
		Timeout: 15 * time.Minute, OnTimeout: sandbox.OnTimeoutPause, PausedRetention: 7 * 24 * time.Hour,
		Metadata: map[string]string{"ton618.scope": "s1"}}
	conn, info, res, err := d.Create(ctx, meta, spec)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if conn.Ref == "" || conn.AccessToken == "" || info.VCPU != 4 || res.ProviderRequestID == "" {
		t.Fatalf("create result: %+v %+v %+v", conn, info, res)
	}
	// Retrying with the same key returns the same sandbox (idempotency).
	conn2, _, _, err := d.Create(ctx, meta, spec)
	if err != nil || conn2.Ref != conn.Ref {
		t.Fatalf("idempotent create: %v %s vs %s", err, conn2.Ref, conn.Ref)
	}
	for _, r := range srv.Requests() {
		if r.RequestID != "req_abc" {
			t.Fatalf("request %s %s without X-Request-Id", r.Method, r.Path)
		}
		if r.Method == http.MethodPost && r.Path == "/v2/sandboxes" {
			if r.IdempotencyKey != "sbx_1" {
				t.Fatalf("Idempotency-Key = %q", r.IdempotencyKey)
			}
			if !strings.Contains(r.Body, `"autoPause":true`) || !strings.Contains(r.Body, `"allowPublicTraffic":false`) || !strings.Contains(r.Body, `"ton618.hostname":"cloud"`) {
				t.Fatalf("create body: %s", r.Body)
			}
		}
	}
	// Caller's Metadata map must not be mutated and custom Hostname is propagated.
	if _, mutated := spec.Metadata["ton618.hostname"]; mutated {
		t.Fatal("Create must not mutate spec.Metadata")
	}
	cCustom, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{
		Key: "sbx_host", Template: "ton618-agent", Hostname: "WorkBox",
		Size: sandbox.Size{ID: "large", VCPU: 4, MemoryMB: 8192}, Timeout: time.Minute,
	})
	if err != nil {
		t.Fatalf("Create with custom hostname: %v", err)
	}
	if sb := srv.Sandbox(cCustom.Ref); sb == nil || sb.Hostname != "workbox" {
		t.Fatalf("custom hostname not propagated: %+v", sb)
	}
}

func TestE2BLifecycleVerbs(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k"})
	defer srv.Close()
	d := newDriver(t, srv, "auto")
	ctx := context.Background()
	meta := sandbox.CallMeta{RequestID: "req_x"}
	conn, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Key: "k1", Size: sandbox.Size{VCPU: 2, MemoryMB: 2048}, Timeout: time.Minute,
		OnTimeout: sandbox.OnTimeoutPause, Metadata: map[string]string{"ton618.scope": "scope-a"}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := d.SetTimeout(ctx, meta, conn.Ref, 10*time.Minute); err != nil {
		t.Fatalf("SetTimeout: %v", err)
	}
	pr, _, err := d.Pause(ctx, meta, conn.Ref)
	if err != nil || pr.Mode != "full" {
		t.Fatalf("Pause: %+v %v", pr, err)
	}
	info, err := d.Info(ctx, meta, conn.Ref)
	if err != nil || info.State != sandbox.ProviderPaused || info.PauseMode != "full" {
		t.Fatalf("Info paused: %+v %v", info, err)
	}
	c2, _, _, err := d.Connect(ctx, meta, conn.Ref, 5*time.Minute)
	if err != nil || c2.AccessToken == "" {
		t.Fatalf("Connect (resume): %+v %v", c2, err)
	}
	if info, _ := d.Info(ctx, meta, conn.Ref); info.State != sandbox.ProviderRunning {
		t.Fatalf("after connect: %s", info.State)
	}
	list, err := d.List(ctx, meta, "scope-a")
	if err != nil || len(list) != 1 {
		t.Fatalf("List: %d %v", len(list), err)
	}
	if other, _ := d.List(ctx, meta, "scope-b"); len(other) != 0 {
		t.Fatalf("List must filter by scope, got %d", len(other))
	}
	res, err := d.Exec(ctx, meta, c2, sandbox.ExecSpec{Cmd: []string{"echo", "hi"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("Exec: %+v %v", res, err)
	}
	if sb := srv.Sandbox(conn.Ref); sb == nil || len(sb.Execs) != 1 || sb.Execs[0][0] != "echo" {
		t.Fatalf("exec not recorded: %+v", sb)
	}
	// Header routing on envd calls.
	var sawHeader bool
	for _, r := range srv.Requests() {
		if strings.HasPrefix(r.Path, "/process.Process/") && r.SandboxHeader == conn.Ref {
			sawHeader = true
		}
	}
	if !sawHeader {
		t.Fatal("envd call without E2b-Sandbox-Id header")
	}
	if _, err := d.Kill(ctx, meta, conn.Ref); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if _, err := d.Kill(ctx, meta, conn.Ref); err != nil {
		t.Fatalf("Kill twice must be nil (404 = gone): %v", err)
	}
	if info, err := d.Info(ctx, meta, conn.Ref); err != nil || info.State != sandbox.ProviderGone {
		t.Fatalf("Info after kill: %+v %v", info, err)
	}
}

func TestE2BTimeoutPausesOnItsOwn(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k", TickEvery: 10 * time.Millisecond})
	defer srv.Close()
	d := newDriver(t, srv, "auto")
	ctx := context.Background()
	conn, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "k", Timeout: time.Second, OnTimeout: sandbox.OnTimeoutPause})
	if err != nil {
		t.Fatal(err)
	}
	srv.Expire(conn.Ref) // the heartbeat stopped (ton618 died)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if sb := srv.Sandbox(conn.Ref); sb != nil && sb.State == "paused" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("provider did not pause the sandbox on its own at the timeout")
}

func TestE2BErrorsClassified(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k"})
	defer srv.Close()
	d := newDriver(t, srv, "auto")
	ctx := context.Background()
	srv.FailNext("POST /v2/sandboxes", 503)
	_, _, _, err := d.Create(ctx, sandbox.CallMeta{RequestID: "req_1"}, sandbox.CreateSpec{Key: "a"})
	if !errors.Is(err, sandbox.ErrRetryable) || sandbox.ProviderRequestIDOf(err) == "" {
		t.Fatalf("503 must be retryable with a provider request id: %v", err)
	}
	bad, _ := e2b.New(e2b.Config{APIKey: "wrong", APIURL: srv.URL, SandboxURL: srv.URL})
	if _, _, _, err := bad.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "b"}); !errors.Is(err, sandbox.ErrAuth) {
		t.Fatalf("bad key must be ErrAuth: %v", err)
	}
	srv.SetDown(true)
	chk := d.Check(ctx, sandbox.CallMeta{RequestID: "req_chk"})
	if chk.OK || len(chk.Steps) == 0 {
		t.Fatalf("Check on a down endpoint: %+v", chk)
	}
	srv.SetDown(false)
	if chk := d.Check(ctx, sandbox.CallMeta{}); !chk.OK {
		t.Fatalf("Check on a healthy endpoint: %+v", chk)
	}
}

func TestE2BSnapshotsAndFilesystemOnly(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k", FSOnly: true})
	defer srv.Close()
	d := newDriver(t, srv, "false")
	ctx := context.Background()
	if caps := d.Capabilities(); caps.MemoryPause || caps.MemorySnapshot {
		t.Fatalf("E2B_MEMORY_SNAPSHOTS=false must report no memory: %+v", caps)
	}
	conn, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "s", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := d.CreateSnapshot(ctx, sandbox.CallMeta{RequestID: "req_s"}, conn, sandbox.SnapshotSpec{Name: "ton618-prj-x"})
	if err != nil || snap.Ref == "" {
		t.Fatalf("CreateSnapshot: %+v %v", snap, err)
	}
	// A new sandbox from the snapshot.
	c2, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "s2", FromSnapshot: snap.Ref, Timeout: time.Minute})
	if err != nil || c2.Ref == "" {
		t.Fatalf("create from snapshot: %v", err)
	}
	if err := d.DeleteSnapshot(ctx, sandbox.CallMeta{}, snap.Ref); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}
	if err := d.DeleteSnapshot(ctx, sandbox.CallMeta{}, snap.Ref); err != nil {
		t.Fatalf("DeleteSnapshot twice must be nil: %v", err)
	}
	if len(srv.Snapshots()) != 0 {
		t.Fatalf("snapshot not deleted: %v", srv.Snapshots())
	}
	// Auto-detection: an "auto" driver learns filesystem-only from pauseMode.
	auto := newDriver(t, srv, "auto")
	c3, _, _, _ := auto.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "s3", Timeout: time.Minute})
	pr, _, err := auto.Pause(ctx, sandbox.CallMeta{}, c3.Ref)
	if err != nil || pr.Mode != "filesystem" || auto.Capabilities().MemoryPause {
		t.Fatalf("auto-detect filesystem-only: %+v %v %+v", pr, err, auto.Capabilities())
	}
}

func TestE2BPartialEndpoint(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k", NoPause: true, NoSnapshots: true})
	defer srv.Close()
	d := newDriver(t, srv, "auto")
	ctx := context.Background()
	conn, _, _, _ := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "p", Timeout: time.Minute})
	if _, _, err := d.Pause(ctx, sandbox.CallMeta{}, conn.Ref); err == nil {
		t.Fatal("pause on an endpoint without pause must fail")
	}
	if _, _, err := d.CreateSnapshot(ctx, sandbox.CallMeta{}, conn, sandbox.SnapshotSpec{}); err == nil {
		t.Fatal("snapshot on an endpoint without snapshots must fail")
	}
}

func TestE2BConfigValidation(t *testing.T) {
	if _, err := e2b.New(e2b.Config{APIKey: "k", APIURL: "ftp://x"}); err == nil {
		t.Fatal("non-http API URL must be refused")
	}
	if _, err := e2b.New(e2b.Config{APIKey: "k", CAPEM: "not a pem"}); err == nil {
		t.Fatal("a CA without certificates must be refused")
	}
	d, err := e2b.New(e2b.Config{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Capabilities().Isolation != sandbox.IsolationMicroVM {
		t.Fatalf("e2b.app default must be microvm: %+v", d.Capabilities())
	}
}

// Named snapshots follow E2B: "<name>:<tag>" gives the id "<namespace>/<name>:<tag>", rebuilding
// the same name and tag keeps the id, and deleting one tag (one branch) keeps the name's other
// tags. A deleted or unknown snapshot is a clean not-found on create.
func TestE2BNamedSnapshotTags(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k", FSOnly: true})
	defer srv.Close()
	d := newDriver(t, srv, "false")
	ctx := context.Background()
	conn, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "n", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	main, _, err := d.CreateSnapshot(ctx, sandbox.CallMeta{}, conn, sandbox.SnapshotSpec{Name: "ton618-web-abc123:main"})
	if err != nil || main.Ref != e2btest.SnapshotNamespace+"/ton618-web-abc123:main" {
		t.Fatalf("snapshot id: %q %v", main.Ref, err)
	}
	again, _, err := d.CreateSnapshot(ctx, sandbox.CallMeta{}, conn, sandbox.SnapshotSpec{Name: "ton618-web-abc123:main"})
	if err != nil || again.Ref != main.Ref {
		t.Fatalf("rebuild keeps the id: %q vs %q %v", again.Ref, main.Ref, err)
	}
	feat, _, err := d.CreateSnapshot(ctx, sandbox.CallMeta{}, conn, sandbox.SnapshotSpec{Name: "ton618-web-abc123:feat-x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteSnapshot(ctx, sandbox.CallMeta{RequestID: "req_del"}, feat.Ref); err != nil {
		t.Fatalf("delete one tag: %v", err)
	}
	if got := srv.Snapshots(); len(got) != 1 || got[0] != main.Ref {
		t.Fatalf("deleting a branch's tag must keep the others: %v", got)
	}
	var sawTagDelete bool
	for _, r := range srv.Requests() {
		if r.Method == http.MethodDelete && r.Path == "/templates/tags" {
			sawTagDelete = strings.Contains(r.Body, `"name":"sandbox/ton618-web-abc123"`) && strings.Contains(r.Body, `"tags":["feat-x"]`)
		}
		if r.Method == http.MethodDelete && strings.HasPrefix(r.Path, "/templates/sandbox") {
			t.Fatalf("a tagged ref must not delete the whole template: %s", r.Path)
		}
	}
	if !sawTagDelete {
		t.Fatal("no DELETE /templates/tags {name, tags}")
	}
	if err := d.DeleteSnapshot(ctx, sandbox.CallMeta{}, feat.Ref); err != nil {
		t.Fatalf("deleting a gone tag must be nil: %v", err)
	}
	if _, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "f", FromSnapshot: feat.Ref, Timeout: time.Minute}); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("create from a deleted tag: want ErrNotFound, got %v", err)
	}
	if _, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "m", FromSnapshot: main.Ref, Timeout: time.Minute}); err != nil {
		t.Fatalf("create from the kept tag: %v", err)
	}
	// An endpoint without the tags route falls back to deleting the template.
	srv2 := e2btest.New(e2btest.Options{APIKey: "k", FSOnly: true, NoTagDelete: true})
	defer srv2.Close()
	d2 := newDriver(t, srv2, "false")
	c2, _, _, _ := d2.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "o", Timeout: time.Minute})
	s2, _, _ := d2.CreateSnapshot(ctx, sandbox.CallMeta{}, c2, sandbox.SnapshotSpec{Name: "ton618-api-def456:main"})
	if err := d2.DeleteReleasedSnapshot(ctx, sandbox.CallMeta{}, s2.Ref, true); err == nil || len(srv2.Snapshots()) != 1 {
		t.Fatalf("an unavailable tags route must not delete a shared template: %v %v", err, srv2.Snapshots())
	}
	if err := d2.DeleteReleasedSnapshot(ctx, sandbox.CallMeta{}, s2.Ref, false); err != nil || len(srv2.Snapshots()) != 0 {
		t.Fatalf("non-shared template delete: %v %v", err, srv2.Snapshots())
	}
	var sawBareTemplateDelete bool
	for _, r := range srv2.Requests() {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.Path, "/templates/") && r.Path != "/templates/tags" {
			if strings.Contains(r.Path, ":") {
				t.Fatalf("DELETE /templates/{id} must strip :tag, got %q", r.Path)
			}
			sawBareTemplateDelete = true
		}
	}
	if !sawBareTemplateDelete {
		t.Fatal("expected DELETE /templates/{name} without :tag")
	}
	s3, _, _ := d2.CreateSnapshot(ctx, sandbox.CallMeta{}, c2, sandbox.SnapshotSpec{Name: "ton618-api-ghi789:main"})
	if err := d2.DeleteSnapshot(ctx, sandbox.CallMeta{}, s3.Ref); err != nil || len(srv2.Snapshots()) != 0 {
		t.Fatalf("fallback delete: %v %v", err, srv2.Snapshots())
	}
	// Empty or leading-colon refs must no-op without calling the provider.
	before := len(srv2.Requests())
	for _, blank := range []string{"", "   ", ":main", " :tag "} {
		if err := d2.DeleteReleasedSnapshot(ctx, sandbox.CallMeta{}, blank, false); err != nil {
			t.Fatalf("DeleteReleasedSnapshot(%q, false) = %v", blank, err)
		}
		if err := d2.DeleteReleasedSnapshot(ctx, sandbox.CallMeta{}, blank, true); err != nil {
			t.Fatalf("DeleteReleasedSnapshot(%q, true) = %v", blank, err)
		}
		if err := d2.DeleteSnapshot(ctx, sandbox.CallMeta{}, blank); err != nil {
			t.Fatalf("DeleteSnapshot(%q) = %v", blank, err)
		}
	}
	if len(srv2.Requests()) != before {
		t.Fatalf("blank/colon refs sent %d provider requests, want 0", len(srv2.Requests())-before)
	}
}

func TestE2BTemplateCapabilitiesAutoAndOverrides(t *testing.T) {
	srv := e2btest.New(e2btest.Options{
		APIKey: "k",
		Templates: map[string]e2btest.TemplateMeta{
			"ton618-agent": {
				OS: "ubuntu-24.04",
				Capabilities: &e2btest.TemplateCapabilities{
					PTY:         true,
					Desktop:     true,
					Ports:       true,
					DesktopPort: 6080,
				},
			},
			"debian-12": {
				OS: "debian-12",
				Capabilities: &e2btest.TemplateCapabilities{
					PTY:     true,
					Desktop: false,
					Ports:   true,
				},
			},
		},
	})
	defer srv.Close()

	// Default auto mode: PTY + Ports on immediately, Desktop off until Check probes the template alias.
	d, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "ton618-agent"})
	if err != nil {
		t.Fatal(err)
	}
	before := d.Capabilities()
	if !before.PTY || !before.Ports || before.Desktop || before.DesktopPort != 0 || before.Template != "ton618-agent" {
		t.Fatalf("caps before Check: %+v", before)
	}

	chk := d.Check(context.Background(), sandbox.CallMeta{RequestID: "req_caps"})
	if !chk.OK || chk.Caps == nil {
		t.Fatalf("Check failed: %+v", chk)
	}
	var sawTemplateStep bool
	for _, st := range chk.Steps {
		if st.Name == "template" && st.OK {
			sawTemplateStep = true
		}
	}
	if !sawTemplateStep {
		t.Fatalf("expected template check step, got %+v", chk.Steps)
	}
	after := d.Capabilities()
	if !after.PTY || !after.Ports || !after.Desktop || after.DesktopPort != 6080 || after.OS != "ubuntu-24.04" {
		t.Fatalf("caps after Check: %+v", after)
	}

	// Repointing the alias to metadata without desktop/os clears previously cached fields on next Check.
	srv.SetTemplate("ton618-agent", &e2btest.TemplateMeta{})
	if chk2 := d.Check(context.Background(), sandbox.CallMeta{}); !chk2.OK {
		t.Fatalf("Check #2 failed: %+v", chk2)
	}
	cleared := d.Capabilities()
	if cleared.Desktop || cleared.DesktopPort != 0 || cleared.OS != "" || !cleared.PTY || !cleared.Ports {
		t.Fatalf("stale template metadata must clear on next Check: %+v", cleared)
	}
	// Restore for subsequent checks in this test, then verify deleting the alias (404) clears cached metadata too.
	srv.SetTemplate("ton618-agent", &e2btest.TemplateMeta{
		OS:           "ubuntu-24.04",
		Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6080},
	})
	_ = d.Check(context.Background(), sandbox.CallMeta{})
	if !d.Capabilities().Desktop {
		t.Fatal("expected desktop=true after restoring template alias")
	}
	srv.SetTemplate("ton618-agent", nil)
	if chk3 := d.Check(context.Background(), sandbox.CallMeta{}); !chk3.OK {
		t.Fatalf("Check #3 after alias delete failed: %+v", chk3)
	}
	if c3 := d.Capabilities(); c3.Desktop || c3.DesktopPort != 0 || c3.OS != "" {
		t.Fatalf("deleting template alias (404) must clear cached metadata: %+v", c3)
	}
	srv.SetTemplate("ton618-agent", &e2btest.TemplateMeta{
		OS:           "ubuntu-24.04",
		Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6080},
	})

	// Explicit desktop=false overrides template metadata desktop=true.
	off, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "ton618-agent", Desktop: "false"})
	if err != nil {
		t.Fatal(err)
	}
	_ = off.Check(context.Background(), sandbox.CallMeta{})
	if caps := off.Capabilities(); caps.Desktop || caps.DesktopPort != 0 || caps.OS != "ubuntu-24.04" {
		t.Fatalf("desktop=false must override template: %+v", caps)
	}

	// Explicit desktop=true + custom desktopPort overrides debian-12 desktop=false.
	on, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "debian-12", Desktop: "true", DesktopPort: 6090})
	if err != nil {
		t.Fatal(err)
	}
	_ = on.Check(context.Background(), sandbox.CallMeta{})
	if caps := on.Capabilities(); !caps.Desktop || caps.DesktopPort != 6090 {
		t.Fatalf("desktop=true + custom port: %+v", caps)
	}

	// Missing template alias metadata does not break Check health.
	bare, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "unknown-alias"})
	if err != nil {
		t.Fatal(err)
	}
	if chk := bare.Check(context.Background(), sandbox.CallMeta{}); !chk.OK || chk.Caps.Desktop || !chk.Caps.PTY || !chk.Caps.Ports {
		t.Fatalf("bare endpoint check: %+v %+v", chk, chk.Caps)
	}

	// Invalid desktop config rejected (including reserved envd port 49983).
	if _, err := e2b.New(e2b.Config{APIKey: "k", Desktop: "maybe"}); err == nil {
		t.Fatal("invalid desktop mode must be refused")
	}
	if _, err := e2b.New(e2b.Config{APIKey: "k", DesktopPort: 70000}); err == nil {
		t.Fatal("out-of-range desktopPort must be refused")
	}
	if _, err := e2b.New(e2b.Config{APIKey: "k", DesktopPort: e2b.EnvdPort}); err == nil {
		t.Fatal("reserved envd port 49983 must be refused as desktopPort")
	}

	// Template alias claiming reserved envd port 49983 must be ignored (fall back to DefaultDesktopPort).
	srv.SetTemplate("envd-port-tpl", &e2btest.TemplateMeta{
		OS:           "ubuntu-24.04",
		Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: e2b.EnvdPort},
	})
	envdPortDrv, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "envd-port-tpl"})
	if err != nil {
		t.Fatal(err)
	}
	_ = envdPortDrv.Check(context.Background(), sandbox.CallMeta{})
	if c := envdPortDrv.Capabilities(); !c.Desktop || c.DesktopPort != sandbox.DefaultDesktopPort {
		t.Fatalf("reserved envd port from template probe must fall back to %d, got %+v", sandbox.DefaultDesktopPort, c)
	}

	// MarkCapabilityUnsupported("desktop") is recoverable on the next fresh trusted template probe reporting Desktop: true.
	d.MarkCapabilityUnsupported("desktop")
	if d.Capabilities().Desktop {
		t.Fatal("expected Desktop=false after MarkCapabilityUnsupported")
	}
	if chkRec := d.Check(context.Background(), sandbox.CallMeta{RequestID: "req_recover"}); !chkRec.OK || !d.Capabilities().Desktop {
		t.Fatalf("fresh template probe reporting Desktop=true must recover unsupported desktop mark: chk=%+v caps=%+v", chkRec, d.Capabilities())
	}

	// SeedCapabilities preserves previously detected hints across restarts ONLY when the config
	// fingerprint and template match, ignores reserved envd port, and never treats forced-off
	// memorySnapshots="false" as runtime-detected FS-only.
	srcFS := e2btest.New(e2btest.Options{APIKey: "k", FSOnly: true, Templates: map[string]e2btest.TemplateMeta{
		"ton618-agent": {OS: "ubuntu-24.04", Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6080}},
	}})
	defer srcFS.Close()

	// Forced-off memorySnapshots="false" must never export DetectedFSOnly=true.
	forcedOff, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srcFS.URL, SandboxURL: srcFS.URL, Template: "ton618-agent", MemorySnapshots: "false"})
	if err != nil {
		t.Fatal(err)
	}
	_ = forcedOff.Check(context.Background(), sandbox.CallMeta{})
	offHints := forcedOff.ExportCapabilityHints()
	if offHints.DetectedFSOnly {
		t.Fatalf("memorySnapshots=false must not export DetectedFSOnly=true: %+v", offHints)
	}
	switchedAuto, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srcFS.URL, SandboxURL: srcFS.URL, Template: "ton618-agent", MemorySnapshots: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	switchedAuto.SeedCapabilities(offHints)
	if c := switchedAuto.Capabilities(); !c.MemoryPause || !c.MemorySnapshot || c.Desktop {
		t.Fatalf("hints from memorySnapshots=false must be rejected by memorySnapshots=auto: %+v", c)
	}

	// Runtime-detected FS-only in "auto" mode IS restored for matching config (even across API key rotation),
	// and ignored if template/endpoint/mode differs or if fingerprint is empty.
	autoSrc, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srcFS.URL, SandboxURL: srcFS.URL, Template: "ton618-agent", MemorySnapshots: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	_ = autoSrc.Check(context.Background(), sandbox.CallMeta{})
	connFS, _, _, err := autoSrc.Create(context.Background(), sandbox.CallMeta{}, sandbox.CreateSpec{Key: "fs1", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := autoSrc.Pause(context.Background(), sandbox.CallMeta{}, connFS.Ref); err != nil {
		t.Fatal(err)
	}
	autoHints := autoSrc.ExportCapabilityHints()
	if !autoHints.DetectedFSOnly || !autoHints.Desktop || autoHints.OS != "ubuntu-24.04" || autoHints.ConfigFingerprint == "" {
		t.Fatalf("auto runtime hints: %+v", autoHints)
	}

	// Matching config with rotated API key restores all runtime hints (and ignores reserved port 49983).
	rotated, err := e2b.New(e2b.Config{APIKey: "k-new", APIURL: srcFS.URL, SandboxURL: srcFS.URL, Template: "ton618-agent", MemorySnapshots: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	badPortHints := autoHints
	badPortHints.DesktopPort = e2b.EnvdPort
	rotated.SeedCapabilities(badPortHints)
	if c := rotated.Capabilities(); !c.Desktop || c.DesktopPort != sandbox.DefaultDesktopPort || c.OS != "ubuntu-24.04" || c.MemoryPause {
		t.Fatalf("matching fingerprint seed must restore hints and reject envd port: %+v", c)
	}

	// Empty fingerprint or changed endpoint/template must be ignored.
	noFP := autoHints
	noFP.ConfigFingerprint = ""
	freshAuto, _ := e2b.New(e2b.Config{APIKey: "k", APIURL: srcFS.URL, SandboxURL: srcFS.URL, Template: "ton618-agent", MemorySnapshots: "auto"})
	freshAuto.SeedCapabilities(noFP)
	if c := freshAuto.Capabilities(); c.Desktop || c.OS != "" || !c.MemoryPause {
		t.Fatalf("empty fingerprint seed must be ignored: %+v", c)
	}
	otherEndpoint, _ := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "ton618-agent", MemorySnapshots: "auto"})
	otherEndpoint.SeedCapabilities(autoHints)
	if c := otherEndpoint.Capabilities(); c.Desktop || c.OS != "" || !c.MemoryPause {
		t.Fatalf("different endpoint seed must be ignored: %+v", c)
	}
	otherTemplate, _ := e2b.New(e2b.Config{APIKey: "k", APIURL: srcFS.URL, SandboxURL: srcFS.URL, Template: "debian-12", MemorySnapshots: "auto"})
	otherTemplate.SeedCapabilities(autoHints)
	if c := otherTemplate.Capabilities(); c.Desktop || c.OS != "" || !c.MemoryPause {
		t.Fatalf("different template seed must be ignored: %+v", c)
	}
}

func TestE2BTemplateCapabilitiesPerTemplate(t *testing.T) {
	srv := e2btest.New(e2btest.Options{
		APIKey: "k",
		Templates: map[string]e2btest.TemplateMeta{
			"headless-default": {
				OS:           "debian-12",
				Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: false, Ports: true},
			},
			"ubuntu-desktop": {
				OS:           "ubuntu-24.04",
				Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6090},
			},
		},
	})
	defer srv.Close()

	// Headless default service: default caps say Desktop=false, but TemplateCapabilities for
	// "ubuntu-desktop" (e.g. per-size override) reports Desktop=true with DesktopPort=6090.
	d, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "headless-default"})
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Check(context.Background(), sandbox.CallMeta{})
	if d.Capabilities().Desktop {
		t.Fatalf("expected default headless caps Desktop=false, got %+v", d.Capabilities())
	}
	deskCaps, ok := d.TemplateCapabilities(context.Background(), sandbox.CallMeta{RequestID: "req_t1"}, "ubuntu-desktop")
	if !ok || !deskCaps.Desktop || deskCaps.DesktopPort != 6090 || deskCaps.Template != "ubuntu-desktop" || deskCaps.OS != "ubuntu-24.04" {
		t.Fatalf("per-size desktop template caps: ok=%v %+v", ok, deskCaps)
	}
	// Cached lookup does not re-hit the server.
	reqsBefore := len(srv.Requests())
	deskCaps2, ok2 := d.TemplateCapabilities(context.Background(), sandbox.CallMeta{RequestID: "req_t2"}, "ubuntu-desktop")
	if !ok2 || deskCaps2 != deskCaps || len(srv.Requests()) != reqsBefore {
		t.Fatalf("expected cached template probe without extra request: ok=%v reqs=%d->%d", ok2, reqsBefore, len(srv.Requests()))
	}

	// Desktop default service: legacy headless template ("headless-default" and 404 "legacy-v1")
	// must resolve to Desktop=false rather than inheriting the default template's Desktop=true.
	dDesk, err := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "ubuntu-desktop"})
	if err != nil {
		t.Fatal(err)
	}
	_ = dDesk.Check(context.Background(), sandbox.CallMeta{})
	if !dDesk.Capabilities().Desktop {
		t.Fatalf("expected default desktop caps Desktop=true, got %+v", dDesk.Capabilities())
	}
	legacyCaps, ok := dDesk.TemplateCapabilities(context.Background(), sandbox.CallMeta{}, "headless-default")
	if !ok || legacyCaps.Desktop || legacyCaps.DesktopPort != 0 {
		t.Fatalf("legacy headless template must reject Desktop: ok=%v %+v", ok, legacyCaps)
	}
	missingCaps, ok := dDesk.TemplateCapabilities(context.Background(), sandbox.CallMeta{}, "legacy-v1")
	if !ok || missingCaps.Desktop || missingCaps.DesktopPort != 0 {
		t.Fatalf("missing alias legacy template must reject Desktop: ok=%v %+v", ok, missingCaps)
	}

	// Transient 503 during probe returns ok=false and is NOT cached.
	srv.FailNext("GET /templates/*/ubuntu-desktop", 503)
	dFresh, _ := e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "headless-default"})
	if _, ok := dFresh.TemplateCapabilities(context.Background(), sandbox.CallMeta{}, "ubuntu-desktop"); ok {
		t.Fatal("expected ok=false on transient 503 template probe")
	}
	if caps, ok := dFresh.TemplateCapabilities(context.Background(), sandbox.CallMeta{}, "ubuntu-desktop"); !ok || !caps.Desktop {
		t.Fatalf("subsequent template probe after 503 must retry and succeed: ok=%v %+v", ok, caps)
	}
}
