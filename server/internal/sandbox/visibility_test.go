package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// TON-209: what a prebuild did is recorded step by step (start → clone → initialize → scrub →
// snapshot → saved) with the build sandbox's request id, live and after it ends; a failure keeps
// the failed step with the last lines of its log.

type stepRunner struct {
	scrubErr error
	setupErr error
}

func (s *stepRunner) RunSetup(_ context.Context, _ *sandbox.Started, job sandbox.SetupJob, logf func(string)) (sandbox.SetupResult, error) {
	logf("cloning acme/web")
	job.Report(protocol.SnapshotStepClone, protocol.CheckoutStepCompleted, "main @ abc1234")
	if s.setupErr != nil {
		job.Report(protocol.SnapshotStepInit, protocol.CheckoutStepRunning, "npm ci")
		logf("npm ERR! code E404")
		return sandbox.SetupResult{}, s.setupErr
	}
	job.Report(protocol.SnapshotStepInit, protocol.CheckoutStepSkipped, "skipped: no initialize script")
	return sandbox.SetupResult{SourceCommit: "abc1234def", InputsHash: "h1"}, nil
}

func (s *stepRunner) Scrub(context.Context, *sandbox.Started, func(string)) error { return s.scrubErr }

func stepMap(steps []protocol.CheckoutStep) map[string]protocol.CheckoutStep {
	out := map[string]protocol.CheckoutStep{}
	for _, s := range steps {
		out[s.ID] = s
	}
	return out
}

func TestPrebuildRecordsSteps(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	e.svc.SetSetupRunner(&stepRunner{})
	repo := "github.com/acme/steps-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo), e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSnapshot(t, e, row.ID, "ready")
	if !strings.HasPrefix(got.BuildRequestID, "req_") {
		t.Fatalf("build request id = %q", got.BuildRequestID)
	}
	steps := stepMap(got.BuildSteps)
	want := map[string]string{
		protocol.SnapshotStepStart: protocol.CheckoutStepCompleted, protocol.SnapshotStepClone: protocol.CheckoutStepCompleted,
		protocol.SnapshotStepInit: protocol.CheckoutStepSkipped, protocol.SnapshotStepScrub: protocol.CheckoutStepCompleted,
		protocol.SnapshotStepSnapshot: protocol.CheckoutStepCompleted, protocol.SnapshotStepSaved: protocol.CheckoutStepCompleted,
	}
	for id, status := range want {
		if steps[id].Status != status {
			t.Fatalf("step %s = %+v, want %s (all: %+v)", id, steps[id], status, got.BuildSteps)
		}
	}
	if !strings.Contains(steps[protocol.SnapshotStepStart].Detail, got.BuildRequestID) {
		t.Fatalf("start step detail %q lacks the request id", steps[protocol.SnapshotStepStart].Detail)
	}
	if steps[protocol.SnapshotStepClone].Detail != "main @ abc1234" {
		t.Fatalf("clone detail %q", steps[protocol.SnapshotStepClone].Detail)
	}
	if !strings.HasPrefix(steps[protocol.SnapshotStepSaved].Detail, "ton618-") {
		t.Fatalf("saved detail %q", steps[protocol.SnapshotStepSaved].Detail)
	}
	// The view carries them, and the build sandbox's detail finds them by request id.
	if v := e.svc.SnapshotView(got); len(v.BuildSteps) != 6 || v.BuildRequestID != got.BuildRequestID || v.Name == "" {
		t.Fatalf("view = %+v", v)
	}
	sb, err := e.store.GetCloudSandboxByRequestID(ctx, got.BuildRequestID)
	if err != nil {
		t.Fatal(err)
	}
	if steps := e.svc.PrebuildSteps(ctx, sb); len(steps) != 6 {
		t.Fatalf("prebuild sandbox steps = %+v", steps)
	}
}

func TestPrebuildFailureKeepsFailedStepAndLogTail(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	e.svc.SetSetupRunner(&stepRunner{setupErr: errors.New("setup exited 1")})
	repo := "github.com/acme/stepsfail-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo), e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSnapshot(t, e, row.ID, "failed")
	steps := stepMap(got.BuildSteps)
	init := steps[protocol.SnapshotStepInit]
	if init.Status != protocol.CheckoutStepError || !strings.Contains(init.Output, "npm ERR! code E404") {
		t.Fatalf("initialize step = %+v", init)
	}
	if _, ok := steps[protocol.SnapshotStepSnapshot]; ok {
		t.Fatalf("steps after the failure must not be listed: %+v", got.BuildSteps)
	}
	if got.BuildRequestID == "" {
		t.Fatal("a failed build keeps its request id")
	}
}

// The keep-alive heartbeat and the meter tell viewers (TON-209: the footer's "Ends in" and the
// cost froze because both were written without a cloud_sandbox.updated broadcast).
func TestHeartbeatAndMeterBroadcast(t *testing.T) {
	e := newEnv(t, nil, "a")
	var mu sync.Mutex
	var seen []protocol.CloudSandbox
	e.svc.SetCallbacks(func(sb protocol.CloudSandbox) {
		mu.Lock()
		seen = append(seen, sb)
		mu.Unlock()
	}, nil, nil)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	release := e.svc.Hold(context.Background(), st, "trn_x", "")
	defer release(context.Background())
	mu.Lock()
	start := len(seen)
	firstExp := ""
	if start > 0 {
		firstExp = seen[start-1].ExpiresAt
	}
	mu.Unlock()
	time.Sleep(1100 * time.Millisecond) // > 1s so the RFC3339 deadline moves
	e.svc.Reconcile(context.Background())
	mu.Lock()
	defer mu.Unlock()
	moved := false
	for _, sb := range seen[start:] {
		if sb.ID == st.Row.ID && sb.ExpiresAt != "" && sb.ExpiresAt != firstExp {
			moved = true
		}
	}
	if !moved {
		t.Fatalf("no broadcast with a moved deadline after heartbeats (%d events)", len(seen)-start)
	}
}

func TestWorkspaceDefaultSizeIsOnTheLadder(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	if err := e.svc.SetWorkspaceDefaultSize(ctx, e.ws, "huge"); !errors.Is(err, sandbox.ErrUnknownSize) {
		t.Fatalf("unknown size err = %v", err)
	}
	if err := e.svc.SetWorkspaceDefaultSize(ctx, e.ws, "xlarge"); err != nil {
		t.Fatal(err)
	}
	cfg := e.svc.ConfigView(ctx, e.ws)
	if cfg.DefaultSize != "xlarge" || cfg.WorkspaceDefaultSize != "xlarge" || cfg.DeploymentDefaultSize != "large" {
		t.Fatalf("config = default %q ws %q deployment %q", cfg.DefaultSize, cfg.WorkspaceDefaultSize, cfg.DeploymentDefaultSize)
	}
	// The next sandbox uses it.
	st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "trn_sz",
		Size: e.svc.WorkspaceDefaultSize(ctx, e.ws)})
	if err != nil {
		t.Fatal(err)
	}
	if st.Row.Size != "xlarge" {
		t.Fatalf("sandbox size %q", st.Row.Size)
	}
	if err := e.svc.SetWorkspaceDefaultSize(ctx, e.ws, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.svc.ConfigView(ctx, e.ws); got.DefaultSize != "large" || got.WorkspaceDefaultSize != "" {
		t.Fatalf("reset: %+v", got)
	}
}

// A runner that already reported the failed step (clone, with its reason) keeps it: the failure
// isn't moved to the next step, and the log tail lands on it.
type cloneFailRunner struct{}

func (cloneFailRunner) RunSetup(_ context.Context, _ *sandbox.Started, job sandbox.SetupJob, logf func(string)) (sandbox.SetupResult, error) {
	logf("fatal: repository 'https://github.com/acme/missing.git/' not found")
	job.Report(protocol.SnapshotStepClone, protocol.CheckoutStepError, "Couldn't clone acme/missing: repository not found")
	return sandbox.SetupResult{}, errors.New("clone: Couldn't clone acme/missing: repository not found")
}
func (cloneFailRunner) Scrub(context.Context, *sandbox.Started, func(string)) error { return nil }

func TestPrebuildCloneFailureStaysOnTheCloneStep(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	e.svc.SetSetupRunner(cloneFailRunner{})
	repo := "github.com/acme/clonefail-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo), e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSnapshot(t, e, row.ID, "failed")
	steps := stepMap(got.BuildSteps)
	clone := steps[protocol.SnapshotStepClone]
	if clone.Status != protocol.CheckoutStepError || clone.Detail != "Couldn't clone acme/missing: repository not found" || !strings.Contains(clone.Output, "not found") {
		t.Fatalf("clone step = %+v", clone)
	}
	if _, ok := steps[protocol.SnapshotStepInit]; ok {
		t.Fatalf("initialize never ran and must not be listed: %+v", got.BuildSteps)
	}
}

// A build runs at the size the project's sandboxes start with now (the workspace default here),
// never the previous build's size, so a changed default rebuilds at it.
func TestPrebuildUsesTheCurrentDefaultSize(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	e.svc.SetSetupRunner(&stepRunner{})
	repo := "github.com/acme/size-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	info := sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, info.Repo), e.ws, info, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitSnapshot(t, e, row.ID, "ready"); got.Size != "large" {
		t.Fatalf("first build size %q", got.Size)
	}
	if err := e.svc.SetWorkspaceDefaultSize(ctx, e.ws, "xlarge"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, info.Repo), e.ws, info, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := e.store.GetCloudSnapshot(ctx, row.ID)
		if got.Status == "ready" && got.Size == "xlarge" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rebuild size %q status %s, want xlarge", got.Size, got.Status)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// A build cut off by a restart fails with its running step marked interrupted, not running.
func TestInterruptedBuildSettlesItsSteps(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	repo := "github.com/acme/interrupted-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.store.EnsureProjectCloudSnapshot(ctx, "snp_int_"+e.thread.ID[:6], e.ws, projectOf(t, e, repo), repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.QueueCloudSnapshotBuild(ctx, row.ID, protocol.CloudTriggerManual, "", protocol.Cause{}); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.store.StartCloudSnapshotBuild(ctx, row.ID, "", time.Now().Add(-time.Hour)); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	_ = e.store.SetCloudSnapshotBuildSteps(ctx, row.ID, []protocol.CheckoutStep{
		{ID: protocol.SnapshotStepStart, Label: "Start sandbox", Status: protocol.CheckoutStepCompleted},
		{ID: protocol.SnapshotStepInit, Label: "Run initialize script", Status: protocol.CheckoutStepRunning},
		{ID: protocol.SnapshotStepScrub, Label: "Scrub secrets", Status: protocol.CheckoutStepPending},
	}, "req_x")
	if _, err := e.store.FailStaleCloudSnapshotBuilds(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.GetCloudSnapshot(ctx, row.ID)
	steps := stepMap(got.BuildSteps)
	if got.Status != "failed" || steps[protocol.SnapshotStepInit].Status != protocol.CheckoutStepError || len(got.BuildSteps) != 2 {
		t.Fatalf("interrupted build = %s %+v", got.Status, got.BuildSteps)
	}
}
