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
			if !strings.Contains(r.Body, `"autoPause":true`) || !strings.Contains(r.Body, `"allowPublicTraffic":false`) {
				t.Fatalf("create body: %s", r.Body)
			}
		}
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
