package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-212: the upstream relay drops a sandbox's first clone; the injection retries once and the
// Fetch step says "retried once" (a muted note in its detail), and the turn runs.
func TestCloudTurnRetriesAFlakyCloneOnce(t *testing.T) {
	t.Cleanup(turn.SetCheckoutRetryBackoffForTest(10 * time.Millisecond))
	ctx := context.Background()
	remote := bareRemote(t)
	e := newCloudTurnEnv(t, remote, nil)
	var mu sync.Mutex
	dropped := 0
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if !isClone(r) {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if dropped > 0 {
			return nil
		}
		dropped++
		return &target.ExecResult{ExitCode: 128, Stderr: "fetch-pack: unexpected disconnect while reading sideband packet\nfatal: early EOF"}
	}
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	if len(*e.reqs) != 1 {
		t.Fatalf("harness runs = %d, want the turn to run after the retry", len(*e.reqs))
	}
	if n := e.f.mach.count(isClone); n != 2 {
		t.Fatalf("clone attempts = %d, want 2 (one retry)", n)
	}
	st := e.lastCheckout()
	if st == nil {
		t.Fatal("no Setup block")
	}
	var fetch *protocol.CheckoutStep
	for i := range st.Steps {
		if st.Steps[i].ID == protocol.CheckoutStepGitFetch {
			fetch = &st.Steps[i]
		}
	}
	if fetch == nil || fetch.Status != protocol.CheckoutStepCompleted || !strings.HasSuffix(fetch.Detail, "retried once") {
		t.Fatalf("Fetch step = %+v, want completed with \"retried once\"", fetch)
	}
}

// An auth failure is never retried: one clone attempt, the step fails with no retry note.
func TestCloudTurnNeverRetriesAnAuthFailure(t *testing.T) {
	t.Cleanup(turn.SetCheckoutRetryBackoffForTest(10 * time.Millisecond))
	ctx := context.Background()
	e := newCloudTurnEnv(t, bareRemote(t), nil)
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if isClone(r) {
			return &target.ExecResult{ExitCode: 128, Stderr: "remote: Invalid username or token.\nfatal: Authentication failed for 'https://github.com/acme/skills.git/'"}
		}
		return nil
	}
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
	if n := e.f.mach.count(isClone); n != 1 {
		t.Fatalf("clone attempts = %d, want 1 (auth never retries)", n)
	}
	st := e.lastCheckout()
	for _, s := range st.Steps {
		if s.ID == protocol.CheckoutStepGitFetch && (s.Status != protocol.CheckoutStepError || strings.Contains(s.Detail, "retried")) {
			t.Fatalf("Fetch step = %+v, want an error without a retry note", s)
		}
	}
}

func isFetch(r target.ExecRequest) bool {
	return r.Command == "git" && len(r.Args) > 0 && r.Args[0] == "fetch"
}

// Cloud injection fetch retry: when a checkout already exists (e.g. sandbox started from a
// snapshot), a transient git fetch drop retries once and the Fetch step shows "retried once".
func TestCloudTurnRetriesFlakyFetchOnExistingCheckout(t *testing.T) {
	t.Cleanup(turn.SetCheckoutRetryBackoffForTest(10 * time.Millisecond))
	ctx := context.Background()
	remote := bareRemote(t)
	e := newCloudTurnEnv(t, remote, nil)

	// Pre-populate the checkout as a snapshot would, then push a new commit to origin.
	checkoutDir := filepath.Join(e.f.mach.home, "skills")
	gitT(t, e.f.mach.home, "clone", remote, checkoutDir)
	work := filepath.Join(t.TempDir(), "push")
	gitT(t, filepath.Dir(work), "clone", remote, work)
	gitT(t, work, "commit", "--allow-empty", "-m", "upstream-update")
	gitT(t, work, "push", "origin", "HEAD:main")
	tip := gitT(t, work, "rev-parse", "HEAD")

	var mu sync.Mutex
	dropped := 0
	longNotice := strings.Repeat("remote: proxy notice padding for truncation\n", 12)
	e.f.mach.fail = func(r target.ExecRequest) *target.ExecResult {
		if !isFetch(r) {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if dropped > 0 {
			return nil
		}
		dropped++
		return &target.ExecResult{ExitCode: 128, Stderr: longNotice + "fatal: the remote end hung up unexpectedly"}
	}

	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	if len(*e.reqs) != 1 {
		t.Fatalf("harness runs = %d, want 1", len(*e.reqs))
	}
	if n := e.f.mach.count(isClone); n != 0 {
		t.Fatalf("clones = %d, want 0 (existing checkout)", n)
	}
	if n := e.f.mach.count(isFetch); n != 2 {
		t.Fatalf("fetches = %d, want 2 (one retry)", n)
	}
	if got := gitT(t, checkoutDir, "rev-parse", "origin/main"); got != tip {
		t.Fatalf("origin/main = %s, want %s", got, tip)
	}
	st := e.lastCheckout()
	var fetchStep *protocol.CheckoutStep
	for i := range st.Steps {
		if st.Steps[i].ID == protocol.CheckoutStepGitFetch {
			fetchStep = &st.Steps[i]
		}
	}
	if fetchStep == nil || fetchStep.Status != protocol.CheckoutStepCompleted || !strings.HasSuffix(fetchStep.Detail, "retried once") {
		t.Fatalf("Fetch step = %+v, want completed with \"retried once\"", fetchStep)
	}
}

// rewriteURLTarget wraps machineShellTarget so an https://example.test URL clones from a local
// bare repository with zero network access.
type rewriteURLTarget struct {
	*machineShellTarget
	fromURL string
	toURL   string
}

func (r *rewriteURLTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	cp := req
	cp.Env = make(map[string]string, len(req.Env)+3)
	for k, v := range req.Env {
		cp.Env[k] = v
	}
	cp.Env["GIT_CONFIG_COUNT"] = "1"
	cp.Env["GIT_CONFIG_KEY_0"] = "url." + r.toURL + ".insteadOf"
	cp.Env["GIT_CONFIG_VALUE_0"] = r.fromURL
	return r.machineShellTarget.ExecOnce(ctx, cp)
}

func waitPrebuildSnapshot(t *testing.T, pg *db.DB, id, want string) db.CloudSnapshotRow {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		row, err := pg.GetCloudSnapshot(context.Background(), id)
		if err == nil && row.Status == want {
			return row
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot %s = %+v (err %v), want %s", id, row, err, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Prebuild retry: cloudSetupRunner.RunSetup retries a flaky clone once on 5xx/transient errors,
// marks SnapshotStepClone with "retried once", logs the retry, and never retries auth failures.
func TestCloudPrebuildRetriesFlakyCloneOnceAndNeverRetriesAuth(t *testing.T) {
	t.Cleanup(turn.SetCheckoutRetryBackoffForTest(10 * time.Millisecond))
	ctx := context.Background()
	pg, wsID := cloudFixture(t)
	remote := bareRemote(t)
	const repoURL = "https://example.test/acme/skills.git"
	const normRepo = "example.test/acme/skills"

	runPrebuild := func(name string, failFn func(target.ExecRequest) *target.ExecResult, wantStatus string) (db.CloudSnapshotRow, *machineShellTarget) {
		svcID := fmt.Sprintf("svc_pb_%s_%d", name, time.Now().UnixNano())
		drv := fake.New(fake.Options{Record: true, TickEvery: 50 * time.Millisecond})
		t.Cleanup(drv.Close)
		if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: name, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
		})
		cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
		cfg.Provider = "e2b"
		cfg.SnapshotExpireAfter = time.Hour
		svc := sandbox.New(sandbox.Options{Store: pg, Config: cfg, Scope: "pb-test-" + name,
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("not this test's service")
				}
				return drv, nil
			}},
			Tokens: cloudTokens{}, Nodes: cloudNodesUp{}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example"})
		t.Cleanup(svc.Stop)
		if err := svc.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}

		proj, err := pg.CreateProject(ctx, protocol.Project{WorkspaceID: wsID, Name: "pb-" + name, RepoURL: repoURL, DefaultBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pg.DeleteProject(context.Background(), proj.ID) })

		f := newMachineTurnFixture(t, repoURL, protocol.Thread{ID: "th-pb-" + name, ProjectID: proj.ID, Title: "pb"})
		f.store.projects[proj.ID] = proj
		f.mach.fail = failFn
		rw := &rewriteURLTarget{machineShellTarget: f.mach, fromURL: repoURL, toURL: "file://" + remote}
		coord := turn.NewCoordinator(&cloudStore{memStore: f.store, reqs: map[string]string{}}, stubNodeResolver{rt: &stubNodeRuntime{tgt: rw}}, harness.NewRegistry(nil), nil, nil)
		coord.SetCloud(svc, nil)

		info := sandbox.RepoInfo{Repo: normRepo, DefaultBranch: "main", Enabled: true}
		row, err := svc.RebuildSnapshot(ctx, proj.ID, wsID, info, "main")
		if err != nil {
			t.Fatalf("RebuildSnapshot(%s): %v", name, err)
		}
		return waitPrebuildSnapshot(t, pg, row.ID, wantStatus), f.mach
	}

	// 1. Transient HTTP 520 on first attempt: retried once, snapshot becomes ready.
	var mu sync.Mutex
	dropped := 0
	readyRow, mach1 := runPrebuild("flaky", func(r target.ExecRequest) *target.ExecResult {
		if !isClone(r) {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if dropped > 0 {
			return nil
		}
		dropped++
		return &target.ExecResult{ExitCode: 128, Stderr: "fatal: unable to access 'https://example.test/acme/skills.git/': The requested URL returned error: 520"}
	}, string(protocol.CloudSnapshotReady))
	if n := mach1.count(isClone); n != 2 {
		t.Fatalf("prebuild clone attempts = %d, want 2", n)
	}
	if !strings.Contains(readyRow.BuildLog, "retrying") {
		t.Fatalf("prebuild log missing retry line: %q", readyRow.BuildLog)
	}
	var cloneStep *protocol.CheckoutStep
	for i := range readyRow.BuildSteps {
		if readyRow.BuildSteps[i].ID == protocol.SnapshotStepClone {
			cloneStep = &readyRow.BuildSteps[i]
		}
	}
	if cloneStep == nil || cloneStep.Status != protocol.CheckoutStepCompleted || !strings.HasSuffix(cloneStep.Detail, "retried once") {
		t.Fatalf("prebuild clone step = %+v, want completed with \"retried once\"", cloneStep)
	}

	// 2. Auth failure: never retried, fails with 1 clone attempt and no retry note.
	failedRow, mach2 := runPrebuild("auth", func(r target.ExecRequest) *target.ExecResult {
		if isClone(r) {
			return &target.ExecResult{ExitCode: 128, Stderr: "fatal: Authentication failed for 'https://example.test/acme/skills.git/'"}
		}
		return nil
	}, string(protocol.CloudSnapshotFailed))
	if n := mach2.count(isClone); n != 1 {
		t.Fatalf("prebuild auth clone attempts = %d, want 1", n)
	}
	for _, st := range failedRow.BuildSteps {
		if st.ID == protocol.SnapshotStepClone && (st.Status != protocol.CheckoutStepError || strings.Contains(st.Detail, "retried")) {
			t.Fatalf("prebuild auth clone step = %+v, want error without retry note", st)
		}
	}
}
