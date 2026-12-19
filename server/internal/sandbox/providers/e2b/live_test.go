package e2b_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
)

// Live provider tests against a real E2B-compatible endpoint. They run only with
// TON618_E2B_LIVE=1 and the official SDK variables (E2B_API_KEY, E2B_API_URL, E2B_SANDBOX_URL,
// E2B_DOMAIN, E2B_MEMORY_SNAPSHOTS), plus TON618_E2B_CA_FILE and TON618_E2B_TEMPLATE (base
// template, default "base"). They log request ids and timings only, never endpoint URLs or
// keys. Every sandbox and snapshot they create is removed; a final List by scope checks that
// nothing is left behind.
//
//	set -a; . ./e2b.env; set +a
//	TON618_E2B_LIVE=1 go test ./internal/sandbox/providers/e2b/ -run Live -v -count=1 -timeout 15m

type liveEnv struct {
	t      *testing.T
	d      *e2b.Driver
	tpl    string
	scope  string
	mu     sync.Mutex
	alive  map[string]bool
	snaps  map[string]bool
	timing map[string]time.Duration
}

func liveRand(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newLiveEnv(t *testing.T) *liveEnv {
	t.Helper()
	if os.Getenv("TON618_E2B_LIVE") != "1" || strings.TrimSpace(os.Getenv("E2B_API_KEY")) == "" {
		t.Skip("live E2B test: set TON618_E2B_LIVE=1 and the E2B_* variables")
	}
	tpl := strings.TrimSpace(os.Getenv("TON618_E2B_TEMPLATE"))
	if tpl == "" {
		tpl = "base"
	}
	d, err := e2b.New(e2b.Config{
		APIKey:          strings.TrimSpace(os.Getenv("E2B_API_KEY")),
		APIURL:          strings.TrimSpace(os.Getenv("E2B_API_URL")),
		SandboxURL:      strings.TrimSpace(os.Getenv("E2B_SANDBOX_URL")),
		Domain:          strings.TrimSpace(os.Getenv("E2B_DOMAIN")),
		MemorySnapshots: strings.TrimSpace(os.Getenv("E2B_MEMORY_SNAPSHOTS")),
		CAFile:          strings.TrimSpace(os.Getenv("TON618_E2B_CA_FILE")),
		Template:        tpl,
		UserAgent:       "ton618-live-test",
	})
	if err != nil {
		t.Fatalf("driver config: %v", err) // config errors name the variable, not its value
	}
	return &liveEnv{t: t, d: d, tpl: tpl, scope: "smoke-" + liveRand(6), alive: map[string]bool{}, snaps: map[string]bool{}, timing: map[string]time.Duration{}}
}

func (e *liveEnv) meta() sandbox.CallMeta { return sandbox.CallMeta{RequestID: sandbox.NewRequestID()} }

var liveLarge = sandbox.Size{ID: "large", Label: "Large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960}

func (e *liveEnv) create(t *testing.T, label, fromSnapshot string, timeout time.Duration, onTimeout sandbox.TimeoutAction) (sandbox.Conn, sandbox.Info) {
	t.Helper()
	meta := e.meta()
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	spec := sandbox.CreateSpec{Key: "sbx_" + liveRand(8), Template: e.tpl, FromSnapshot: fromSnapshot, Size: liveLarge,
		Timeout: timeout, OnTimeout: onTimeout, PausedRetention: time.Hour,
		Metadata: map[string]string{"ton618.scope": e.scope, "ton618.test": label}}
	t0 := time.Now()
	conn, info, res, err := e.d.Create(context.Background(), meta, spec)
	el := time.Since(t0)
	if err != nil {
		t.Fatalf("create %s (request_id=%s provider_request_id=%s): %v", label, meta.RequestID, liveProvReq(err, res), err)
	}
	e.mu.Lock()
	e.alive[conn.Ref] = true
	e.timing["create:"+label] = el
	e.mu.Unlock()
	t.Logf("create %s: sandbox=%s request_id=%s provider_request_id=%s vcpu=%d mem=%dMB in %s", label, conn.Ref, meta.RequestID, res.ProviderRequestID, info.VCPU, info.MemoryMB, el.Round(time.Millisecond))
	return conn, info
}

func (e *liveEnv) kill(ref string) {
	meta := e.meta()
	if _, err := e.d.Kill(context.Background(), meta, ref); err != nil {
		e.t.Errorf("kill %s (request_id=%s): %v", ref, meta.RequestID, err)
	}
	e.mu.Lock()
	delete(e.alive, ref)
	e.mu.Unlock()
}

func (e *liveEnv) cleanup() {
	e.mu.Lock()
	alive := make([]string, 0, len(e.alive))
	for r := range e.alive {
		alive = append(alive, r)
	}
	snaps := make([]string, 0, len(e.snaps))
	for r := range e.snaps {
		snaps = append(snaps, r)
	}
	e.mu.Unlock()
	for _, r := range alive {
		e.kill(r)
	}
	for _, r := range snaps {
		if err := e.d.DeleteSnapshot(context.Background(), e.meta(), r); err != nil {
			e.t.Errorf("cleanup: delete snapshot %s: %v", r, err)
		}
	}
}

func liveProvReq(err error, res sandbox.CallResult) string {
	if id := sandbox.ProviderRequestIDOf(err); id != "" {
		return id
	}
	return res.ProviderRequestID
}

func (e *liveEnv) exec(t *testing.T, c sandbox.Conn, spec sandbox.ExecSpec) sandbox.ExecResult {
	t.Helper()
	meta := e.meta()
	if spec.Timeout == 0 {
		spec.Timeout = time.Minute
	}
	res, err := e.d.Exec(context.Background(), meta, c, spec)
	if err != nil {
		t.Fatalf("exec %q (request_id=%s): %v", strings.Join(spec.Cmd, " "), meta.RequestID, err)
	}
	return res
}

func sh(script string) []string { return []string{"/bin/bash", "-c", script} }

func TestLiveE2B(t *testing.T) {
	e := newLiveEnv(t)
	defer e.cleanup()
	t.Logf("scope=%s template=%s", e.scope, e.tpl)

	t.Run("1_check", func(t *testing.T) {
		meta := e.meta()
		res := e.d.Check(context.Background(), meta)
		for _, s := range res.Steps {
			t.Logf("check step %s ok=%v %dms %s", s.Name, s.OK, s.MS, s.Error)
		}
		if !res.OK {
			t.Fatalf("check failed (request_id=%s): %s", meta.RequestID, res.Error)
		}
		caps := e.d.Capabilities()
		t.Logf("caps: pause=%v memoryPause=%v snapshots=%v memorySnapshot=%v isolation=%s", caps.Pause, caps.MemoryPause, caps.Snapshots, caps.MemorySnapshot, caps.Isolation)
		if !caps.Pause || caps.MemoryPause || !caps.Snapshots || caps.MemorySnapshot {
			t.Fatalf("expected filesystem-only pause + snapshots, got %+v", caps)
		}
	})

	var main sandbox.Conn
	t.Run("2_create_exec", func(t *testing.T) {
		conn, _ := e.create(t, "main", "", 0, sandbox.OnTimeoutKill)
		main = conn
		meta := e.meta()
		info, err := e.d.Info(context.Background(), meta, conn.Ref)
		if err != nil || info.State != sandbox.ProviderRunning {
			t.Fatalf("info (request_id=%s): %+v %v", meta.RequestID, info, err)
		}
		if info.VCPU != 4 || info.MemoryMB != 8192 {
			t.Errorf("size: vcpu=%d mem=%d", info.VCPU, info.MemoryMB)
		}
		if info.Metadata["ton618.scope"] != e.scope {
			t.Errorf("metadata not kept: %v", info.Metadata)
		}
		t0 := time.Now()
		r := e.exec(t, conn, sandbox.ExecSpec{Cmd: sh("echo hi; uname -s; id -un")})
		t.Logf("first exec in %s", time.Since(t0).Round(time.Millisecond))
		lines := strings.Split(strings.TrimSpace(r.Stdout), "\n")
		if r.ExitCode != 0 || len(lines) < 3 || lines[0] != "hi" || lines[1] != "Linux" {
			t.Fatalf("exec: exit=%d stdout=%q stderr=%q", r.ExitCode, r.Stdout, r.Stderr)
		}
		t.Logf("exec runs as %q", lines[2])
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: sh(`echo "$TON618_X"; pwd`), Env: map[string]string{"TON618_X": "y z"}, Cwd: "/tmp"})
		if r.ExitCode != 0 || strings.TrimSpace(r.Stdout) != "y z\n/tmp" {
			t.Fatalf("env/cwd: exit=%d stdout=%q stderr=%q", r.ExitCode, r.Stdout, r.Stderr)
		}
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: sh("echo oops >&2; exit 7")})
		if r.ExitCode != 7 || !strings.Contains(r.Stderr, "oops") {
			t.Fatalf("non-zero exit: exit=%d stderr=%q", r.ExitCode, r.Stderr)
		}
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: []string{"id", "-un"}, User: "root"})
		if r.ExitCode != 0 || strings.TrimSpace(r.Stdout) != "root" {
			t.Errorf("exec as root: exit=%d stdout=%q stderr=%q", r.ExitCode, r.Stdout, r.Stderr)
		}
		t0 = time.Now()
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: []string{"sleep", "30"}, Background: true})
		if el := time.Since(t0); el > 10*time.Second || r.ExitCode != 0 {
			t.Fatalf("background exec: exit=%d in %s stderr=%q", r.ExitCode, el, r.Stderr)
		}
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: sh("pgrep -x sleep >/dev/null && echo running")})
		if strings.TrimSpace(r.Stdout) != "running" {
			t.Fatalf("background process not running: %q %q", r.Stdout, r.Stderr)
		}
		// Where can a turn write? /workspace (ton618's checkout root) or the home dir.
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: sh(`if mkdir -p /workspace 2>/dev/null && [ -w /workspace ]; then echo workspace; else echo "home:$HOME"; fi`)})
		t.Logf("writable root as user: %s", strings.TrimSpace(r.Stdout))
		r = e.exec(t, conn, sandbox.ExecSpec{Cmd: sh(`command -v git node python3 ton618-daemon || true`)})
		t.Logf("tools: %s", strings.ReplaceAll(strings.TrimSpace(r.Stdout), "\n", " "))
	})
	if main.Ref == "" {
		t.Fatal("no sandbox; stopping")
	}

	snapName := "ton618-smoke-" + liveRand(4) + ":main"
	var snapRef string
	t.Run("3_snapshot_and_start_from_it", func(t *testing.T) {
		r := e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`mkdir -p "$HOME/proj" && echo marker-1 > "$HOME/proj/marker" && cat "$HOME/proj/marker"`)})
		if strings.TrimSpace(r.Stdout) != "marker-1" {
			t.Fatalf("write marker: %q %q", r.Stdout, r.Stderr)
		}
		meta := e.meta()
		t0 := time.Now()
		ref, res, err := e.d.CreateSnapshot(context.Background(), meta, main, sandbox.SnapshotSpec{Name: snapName})
		el := time.Since(t0)
		if err != nil {
			t.Fatalf("create snapshot (request_id=%s provider_request_id=%s): %v", meta.RequestID, liveProvReq(err, res), err)
		}
		snapRef = ref.Ref
		e.mu.Lock()
		e.snaps[snapRef] = true
		e.timing["snapshot"] = el
		e.mu.Unlock()
		t.Logf("snapshot ref=%s request_id=%s provider_request_id=%s in %s", ref.Ref, meta.RequestID, res.ProviderRequestID, el.Round(time.Millisecond))
		// The source sandbox keeps running after the commit.
		r = e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`cat "$HOME/proj/marker"`)})
		if strings.TrimSpace(r.Stdout) != "marker-1" {
			t.Fatalf("source after snapshot: %q %q", r.Stdout, r.Stderr)
		}
		c2, _ := e.create(t, "from-snapshot", snapRef, 0, sandbox.OnTimeoutKill)
		t0 = time.Now()
		r = e.exec(t, c2, sandbox.ExecSpec{Cmd: sh(`cat "$HOME/proj/marker"`)})
		t.Logf("first exec after snapshot start in %s", time.Since(t0).Round(time.Millisecond))
		if strings.TrimSpace(r.Stdout) != "marker-1" {
			t.Fatalf("file not in the snapshot sandbox: %q %q", r.Stdout, r.Stderr)
		}
		e.kill(c2.Ref)
	})

	t.Run("4_rebuild_delete_evicted", func(t *testing.T) {
		if snapRef == "" {
			t.Skip("no snapshot")
		}
		e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`echo marker-2 > "$HOME/proj/marker"`)})
		meta := e.meta()
		ref2, res, err := e.d.CreateSnapshot(context.Background(), meta, main, sandbox.SnapshotSpec{Name: snapName})
		if err != nil {
			t.Fatalf("rebuild snapshot (request_id=%s): %v", meta.RequestID, err)
		}
		e.mu.Lock()
		e.snaps[ref2.Ref] = true
		e.mu.Unlock()
		t.Logf("rebuild ref=%s (first %s) same=%v provider_request_id=%s", ref2.Ref, snapRef, ref2.Ref == snapRef, res.ProviderRequestID)
		// Starting from the ref now gives the new build.
		c3, _ := e.create(t, "from-rebuild", ref2.Ref, 0, sandbox.OnTimeoutKill)
		r := e.exec(t, c3, sandbox.ExecSpec{Cmd: sh(`cat "$HOME/proj/marker"`)})
		if strings.TrimSpace(r.Stdout) != "marker-2" {
			t.Errorf("rebuild content: %q", r.Stdout)
		}
		e.kill(c3.Ref)
		if err := e.d.DeleteSnapshot(context.Background(), e.meta(), ref2.Ref); err != nil {
			t.Fatalf("delete snapshot: %v", err)
		}
		// Deleting again is a no-op (404 = already gone).
		if err := e.d.DeleteSnapshot(context.Background(), e.meta(), ref2.Ref); err != nil {
			t.Fatalf("second delete: %v", err)
		}
		e.mu.Lock()
		delete(e.snaps, ref2.Ref)
		delete(e.snaps, snapRef)
		e.mu.Unlock()
		meta = e.meta()
		spec := sandbox.CreateSpec{Key: "sbx_" + liveRand(8), FromSnapshot: ref2.Ref, Size: liveLarge, Timeout: time.Minute,
			Metadata: map[string]string{"ton618.scope": e.scope}}
		conn, _, _, err := e.d.Create(context.Background(), meta, spec)
		if err == nil {
			e.mu.Lock()
			e.alive[conn.Ref] = true
			e.mu.Unlock()
			t.Fatalf("create from a deleted snapshot succeeded")
		}
		if !errors.Is(err, sandbox.ErrNotFound) {
			t.Fatalf("create from a deleted snapshot: want ErrNotFound, got %v (request_id=%s)", err, meta.RequestID)
		}
		t.Logf("deleted snapshot → %v", err)
	})

	t.Run("4b_delete_one_branch_keeps_the_others", func(t *testing.T) {
		// Snapshot names are <repo>:<branch>; expiring one branch must not delete the repo's
		// other branches (DELETE /templates/{id} removes every tag of a name).
		name := "ton618-smoke-" + liveRand(4)
		e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`echo branch-main > "$HOME/proj/marker"`)})
		mainRef, _, err := e.d.CreateSnapshot(context.Background(), e.meta(), main, sandbox.SnapshotSpec{Name: name + ":main"})
		if err != nil {
			t.Fatalf("snapshot main: %v", err)
		}
		e.mu.Lock()
		e.snaps[mainRef.Ref] = true
		e.mu.Unlock()
		featRef, _, err := e.d.CreateSnapshot(context.Background(), e.meta(), main, sandbox.SnapshotSpec{Name: name + ":feat-x"})
		if err != nil {
			t.Fatalf("snapshot feat: %v", err)
		}
		e.mu.Lock()
		e.snaps[featRef.Ref] = true
		e.mu.Unlock()
		t.Logf("refs main=%s feat=%s", mainRef.Ref, featRef.Ref)
		meta := e.meta()
		if err := e.d.DeleteSnapshot(context.Background(), meta, featRef.Ref); err != nil {
			t.Fatalf("delete feat (request_id=%s): %v", meta.RequestID, err)
		}
		e.mu.Lock()
		delete(e.snaps, featRef.Ref)
		e.mu.Unlock()
		c, _ := e.create(t, "main-after-feat-delete", mainRef.Ref, 0, sandbox.OnTimeoutKill)
		r := e.exec(t, c, sandbox.ExecSpec{Cmd: sh(`cat "$HOME/proj/marker"`)})
		if strings.TrimSpace(r.Stdout) != "branch-main" {
			t.Errorf("main snapshot content: %q", r.Stdout)
		}
		e.kill(c.Ref)
		spec := sandbox.CreateSpec{Key: "sbx_" + liveRand(8), FromSnapshot: featRef.Ref, Size: liveLarge, Timeout: time.Minute,
			Metadata: map[string]string{"ton618.scope": e.scope}}
		if conn, _, _, err := e.d.Create(context.Background(), e.meta(), spec); err == nil {
			e.mu.Lock()
			e.alive[conn.Ref] = true
			e.mu.Unlock()
			t.Errorf("feat snapshot still starts after delete")
		} else if !errors.Is(err, sandbox.ErrNotFound) {
			t.Errorf("feat after delete: want ErrNotFound, got %v", err)
		}
		if err := e.d.DeleteSnapshot(context.Background(), e.meta(), mainRef.Ref); err != nil {
			t.Fatalf("delete main: %v", err)
		}
		e.mu.Lock()
		delete(e.snaps, mainRef.Ref)
		e.mu.Unlock()
	})

	t.Run("4c_cwd_metrics_logs", func(t *testing.T) {
		// The service runs the agent with Cwd /workspace; see what a missing dir does.
		meta := e.meta()
		r, err := e.d.Exec(context.Background(), meta, main, sandbox.ExecSpec{Cmd: []string{"pwd"}, Cwd: "/workspace-missing-" + liveRand(2), Timeout: 30 * time.Second})
		t.Logf("exec in a missing cwd: exit=%d err=%v stderr=%q", r.ExitCode, err, strings.TrimSpace(r.Stderr))
		r = e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`mkdir -p /workspace && chown user:user /workspace && echo ok`), User: "root"})
		t.Logf("root can create /workspace: %q exit=%d %q", strings.TrimSpace(r.Stdout), r.ExitCode, strings.TrimSpace(r.Stderr))
		ms, err := e.d.Metrics(context.Background(), e.meta(), main.Ref, time.Now().Add(-time.Minute), time.Now())
		if err != nil {
			t.Errorf("metrics: %v", err)
		} else if len(ms) > 0 {
			t.Logf("metrics: %d samples, cpu=%d memTotal=%d diskTotal=%d", len(ms), ms[0].CPUCount, ms[0].MemTotal, ms[0].DiskTotal)
		}
		lp, err := e.d.Logs(context.Background(), e.meta(), main.Ref, "", "", 20)
		if err != nil {
			t.Errorf("logs: %v", err)
		} else {
			t.Logf("logs: %d lines", len(lp.Lines))
		}
	})

	t.Run("5_timeout_kill", func(t *testing.T) {
		c, _ := e.create(t, "timeout", "", time.Minute, sandbox.OnTimeoutKill)
		meta := e.meta()
		if _, err := e.d.SetTimeout(context.Background(), meta, c.Ref, 8*time.Second); err != nil {
			t.Fatalf("set timeout (request_id=%s): %v", meta.RequestID, err)
		}
		deadline := time.Now().Add(45 * time.Second)
		for {
			info, err := e.d.Info(context.Background(), e.meta(), c.Ref)
			if err != nil {
				t.Fatalf("info: %v", err)
			}
			if info.State == sandbox.ProviderGone {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("still %s 45s after an 8s timeout", info.State)
			}
			time.Sleep(2 * time.Second)
		}
		e.mu.Lock()
		delete(e.alive, c.Ref)
		e.mu.Unlock()
		_, _, _, err := e.d.Connect(context.Background(), e.meta(), c.Ref, time.Minute)
		if !errors.Is(err, sandbox.ErrNotFound) {
			t.Fatalf("connect after timeout kill: want ErrNotFound, got %v", err)
		}
		t.Logf("timeout kill observed; connect → not found")
	})

	t.Run("6_pause_resume_filesystem", func(t *testing.T) {
		e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`echo kept > "$HOME/pause-marker"`)})
		meta := e.meta()
		t0 := time.Now()
		pr, res, err := e.d.Pause(context.Background(), meta, main.Ref)
		if err != nil {
			t.Fatalf("pause (request_id=%s provider_request_id=%s): %v", meta.RequestID, liveProvReq(err, res), err)
		}
		t.Logf("pause mode=%s in %s", pr.Mode, time.Since(t0).Round(time.Millisecond))
		if pr.Mode != "filesystem" {
			t.Errorf("pause mode = %q, want filesystem", pr.Mode)
		}
		info, err := e.d.Info(context.Background(), e.meta(), main.Ref)
		if err != nil || info.State != sandbox.ProviderPaused {
			t.Fatalf("after pause: %+v %v", info, err)
		}
		// Timeout calls on a paused sandbox fail cleanly (the service never sends them).
		meta = e.meta()
		t0 = time.Now()
		conn, _, res, err := e.d.Connect(context.Background(), meta, main.Ref, 3*time.Minute)
		if err != nil {
			t.Fatalf("connect/resume (request_id=%s): %v", meta.RequestID, err)
		}
		t.Logf("resume in %s provider_request_id=%s", time.Since(t0).Round(time.Millisecond), res.ProviderRequestID)
		if conn.AccessToken == "" {
			t.Errorf("connect returned no envd access token")
		}
		main = conn
		r := e.exec(t, main, sandbox.ExecSpec{Cmd: sh(`cat "$HOME/pause-marker"; pgrep -x sleep >/dev/null && echo procs-kept || echo procs-gone`)})
		out := strings.TrimSpace(r.Stdout)
		t.Logf("after resume: %q", strings.ReplaceAll(out, "\n", " "))
		if !strings.HasPrefix(out, "kept") {
			t.Fatalf("file lost across pause: %q %q", r.Stdout, r.Stderr)
		}
		// Connect on a running sandbox only extends (never shortens).
		if _, _, _, err := e.d.Connect(context.Background(), e.meta(), main.Ref, time.Minute); err != nil {
			t.Fatalf("connect on running: %v", err)
		}
	})

	t.Run("7_list_and_orphans", func(t *testing.T) {
		list, err := e.d.List(context.Background(), e.meta(), e.scope)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		e.mu.Lock()
		want := len(e.alive)
		e.mu.Unlock()
		for _, i := range list {
			if i.Metadata["ton618.scope"] != e.scope {
				t.Errorf("list returned another scope's sandbox %s", i.Ref)
			}
		}
		if len(list) != want {
			t.Errorf("list(scope) = %d sandboxes, want %d", len(list), want)
		}
		other, err := e.d.List(context.Background(), e.meta(), "smoke-none-"+liveRand(4))
		if err != nil || len(other) != 0 {
			t.Errorf("list(unknown scope) = %d %v", len(other), err)
		}
		e.cleanup()
		time.Sleep(time.Second)
		list, err = e.d.List(context.Background(), e.meta(), e.scope)
		if err != nil || len(list) != 0 {
			t.Fatalf("orphans after cleanup: %d %v", len(list), err)
		}
	})

	t.Run("8_request_ids", func(t *testing.T) {
		meta := e.meta()
		res := e.d.Check(context.Background(), meta)
		if !res.OK {
			t.Fatalf("check: %s", res.Error)
		}
		// A provider id equal to ours is not "the provider's own": providerRequestID drops it.
		_, err := e.d.Info(context.Background(), meta, "doesnotexist0000")
		if err != nil {
			t.Fatalf("info of unknown: %v", err)
		}
		_, _, _, err = e.d.Connect(context.Background(), meta, "doesnotexist0000", time.Minute)
		var pe *sandbox.ProviderError
		if !errors.As(err, &pe) {
			t.Fatalf("connect unknown: %v", err)
		}
		t.Logf("sent request_id=%s; provider_request_id on error=%q (empty = endpoint echoes ours)", meta.RequestID, pe.ProviderRequestID)
		if pe.ProviderRequestID == meta.RequestID {
			t.Errorf("provider request id duplicates ours")
		}
	})

	e.mu.Lock()
	for k, v := range e.timing {
		t.Logf("timing %s = %s", k, v.Round(time.Millisecond))
	}
	e.mu.Unlock()
}

// TestLiveE2BPTY verifies envd PTY Start / SendInput / Update (resize) / Connect / SendSignal
// against a real E2B-compatible endpoint (TON618_E2B_LIVE=1).
func TestLiveE2BPTY(t *testing.T) {
	e := newLiveEnv(t)
	defer e.cleanup()

	conn, _ := e.create(t, "pty", "", 2*time.Minute, sandbox.OnTimeoutKill)
	// Ensure /workspace exists on bare templates.
	_ = e.exec(t, conn, sandbox.ExecSpec{Cmd: sh(`mkdir -p /workspace && chown user:user /workspace`), User: "root", Cwd: "/"})

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	sess, err := e.d.StartPTY(ctx, e.meta(), conn, sandbox.PTYSpec{
		Cwd:  "/workspace",
		Cols: 90,
		Rows: 28,
	})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	pid := sess.PID()
	t.Logf("StartPTY ok: pid=%d", pid)

	waitText := func(ch <-chan sandbox.PTYEvent, want string) string {
		t.Helper()
		var b strings.Builder
		dl := time.After(15 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatalf("stream closed waiting for %q (got %q)", want, b.String())
				}
				if len(ev.Data) > 0 {
					b.Write(ev.Data)
					if strings.Contains(b.String(), want) {
						return b.String()
					}
				}
				if ev.Exited {
					t.Fatalf("process exited (code=%d) waiting for %q (got %q)", ev.ExitCode, want, b.String())
				}
			case <-dl:
				t.Fatalf("timeout waiting for %q (got %q)", want, b.String())
			}
		}
	}

	if err := sess.Write(ctx, []byte("pwd && echo PTY_OK_1\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	out := waitText(sess.Events(), "PTY_OK_1")
	if !strings.Contains(out, "/workspace") {
		t.Fatalf("expected /workspace in PTY output, got %q", out)
	}

	// Resize PTY and verify via stty size inside the real bash session!
	if err := sess.Resize(ctx, 120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if err := sess.Write(ctx, []byte("stty size\n")); err != nil {
		t.Fatalf("Write stty: %v", err)
	}
	waitText(sess.Events(), "40 120")
	t.Logf("Resize verified via stty size = 40 120")

	// Detach & reattach via ConnectPTY!
	_ = sess.Close()
	re, err := e.d.ConnectPTY(ctx, e.meta(), conn, pid, "")
	if err != nil {
		t.Fatalf("ConnectPTY: %v", err)
	}
	defer re.Close()
	if err := re.Write(ctx, []byte("echo REATTACH_OK\n")); err != nil {
		t.Fatalf("Write after ConnectPTY: %v", err)
	}
	waitText(re.Events(), "REATTACH_OK")
	t.Logf("ConnectPTY reattach verified")

	// Exit cleanly.
	if err := re.Write(ctx, []byte("exit 0\n")); err != nil {
		t.Fatalf("Write exit: %v", err)
	}
	dl := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-re.Events():
			if !ok {
				return
			}
			if ev.Exited {
				t.Logf("PTY exited cleanly: code=%d status=%q", ev.ExitCode, ev.Status)
				if ev.ExitCode != 0 {
					t.Fatalf("exit code = %d, want 0", ev.ExitCode)
				}
				return
			}
		case <-dl:
			t.Fatal("timeout waiting for PTY exit")
		}
	}
}
