package sandbox_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// planEnv is a service that we pay from a balance, with a project's snapshot row that the test ages.
func planEnv(t *testing.T, mutate func(*sandbox.Config)) (*env, *paidDriver, sandbox.RepoInfo) {
	t.Helper()
	e := newEnv(t, nil, "a")
	cfg := e.cfg
	cfg.Person = sandbox.PersonLimits{BalanceLow: 1.5, BalanceStop: 0.75}
	cfg.SnapshotExpireAfter, cfg.SnapshotsMax, cfg.SnapshotsMaxGB = time.Hour, 20, 40
	if mutate != nil {
		mutate(&cfg)
	}
	var drv *paidDriver
	for _, d := range e.drivers {
		drv = &paidDriver{Driver: d, usd: 5}
	}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: cfg, Scope: e.svc.Scope(), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[row.ID] == nil {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}}})
	t.Cleanup(e.svc.Stop)
	if err := e.svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.svc.SetSetupRunner(&scrubRunner{}) // commit abc123, inputs h1
	repo := sandbox.RepoInfo{Repo: "github.com/acme/plan-" + e.thread.ID[:6], DefaultBranch: "main", Enabled: true}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo.Repo)
	})
	return e, drv, repo
}

func TestWhenASnapshotIsBuiltAgain(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	ctx := context.Background()
	plan := func(commit, inputs string) string {
		return e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{Commit: commit, InputsHash: inputs}).ID
	}
	id := plan("abc123", "h1")
	if id == "" {
		t.Fatal("the first use builds none")
	}
	row := waitSnapshot(t, e, id, "ready")
	age := func(finished, taken string) {
		e.sql(`UPDATE cloud_snapshots SET build_finished_at = NOW() - $2::interval, snapshot_at = NOW() - $3::interval WHERE id = $1`, id, finished, taken)
	}
	for _, tc := range []struct{ name, finished, taken, commit, inputs, want string }{
		{"nothing changed, however old it is", "50 hours", "50 hours", "abc123", "h1", ""},
		{"other inputs, but it was built just now", "5 minutes", "5 minutes", "def", "h2", ""},
		{"new commits within a day", "3 hours", "3 hours", "def", "h1", ""},
		{"nothing is known about main", "50 hours", "50 hours", "", "", ""},
		{"other inputs", "2 hours", "2 hours", "def", "h2", protocol.CloudTriggerLockfile},
		{"new commits after a day", "25 hours", "25 hours", "def", "h1", protocol.CloudTriggerMoved},
	} {
		age(tc.finished, tc.taken)
		before, _ := e.store.GetCloudSnapshot(ctx, id)
		if got := plan(tc.commit, tc.inputs); (got != "") != (tc.want != "") {
			t.Errorf("%s: planned %q", tc.name, got)
			continue
		}
		if tc.want == "" {
			continue
		}
		for i := 0; ; i++ {
			now, _ := e.store.GetCloudSnapshot(ctx, id)
			if now.Status == "ready" && now.SnapshotRef != before.SnapshotRef {
				if now.Trigger != tc.want {
					t.Errorf("%s: because of %q", tc.name, now.Trigger)
				}
				break
			}
			if i > 100 {
				t.Fatalf("%s: not replaced: %+v", tc.name, now)
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	// A build that failed isn't tried again by every thread.
	e.svc.SetSetupRunner(&scrubRunner{scrubErr: errors.New("a token is left")})
	age("2 hours", "2 hours")
	plan("def", "h2")
	failed := waitSnapshot(t, e, id, "failed")
	if failed.SnapshotRef == "" {
		t.Error("a failed build lost the snapshot before it")
	}
	if got := plan("def", "h2"); got != "" {
		t.Error("it was tried again at once")
	}
	e.svc.Reconcile(ctx)
	if left := allSnapshots(e); len(left) != 1 || left[0] != failed.SnapshotRef {
		t.Errorf("stored: %v, want %s (the first was %s)", left, failed.SnapshotRef, row.SnapshotRef)
	}
}

// People's sandboxes come first: with a low or unknown balance, or too many stored ones, nothing is built.
func TestSnapshotsKeepTheBalanceForSandboxes(t *testing.T) {
	e, drv, repo := planEnv(t, func(c *sandbox.Config) { c.SnapshotsMax = 1 })
	ctx := context.Background()
	why := func() string { return e.svc.WhyNoSnapshot(ctx, &sandbox.Started{}, projectOf(t, e, repo.Repo), repo) }
	const noRoom = "there is no room for a snapshot right now"
	for _, b := range []struct {
		usd float64
		err error
	}{{1.49, nil}, {5, errors.New("away")}} {
		drv.set(b.usd, b.err)
		if p := e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{}); p.ID != "" || why() != noRoom {
			t.Errorf("balance %v %v: planned %q, says %q", b.usd, b.err, p.ID, why())
		}
		if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo.Repo), e.ws, repo, ""); err == nil || err.Error() != noRoom {
			t.Errorf("balance %v %v: a person builds one: %v", b.usd, b.err, err)
		}
	}
	drv.set(5, nil)
	row := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{}).ID, "ready")
	other := repo
	other.Repo += "-other"
	t.Cleanup(func() { _, _ = e.store.Pool().Exec(ctx, `DELETE FROM cloud_snapshots WHERE repo = $1`, other.Repo) })
	if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, other.Repo), e.ws, other, ""); err == nil || len(allSnapshots(e)) != 1 {
		t.Errorf("more than TON618_CLOUD_SNAPSHOTS_MAX: %v, %v", err, allSnapshots(e))
	}
	if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo.Repo), e.ws, repo, ""); err != nil {
		t.Errorf("the one that is there can't be replaced: %v", err)
	}
	waitSnapshot(t, e, row.ID, "ready")
	// What is stored counts in the balance that has to stay.
	e.sql(`UPDATE cloud_snapshots SET snapshot_bytes = $2 WHERE id = $1`, row.ID, int64(41)<<30)
	if _, bytes, err := e.store.CloudSnapshotStorage(ctx, row.ServiceID); err != nil || bytes != int64(41)<<30 {
		t.Errorf("stored: %d %v", bytes, err)
	}
	e.sql(`UPDATE cloud_snapshots SET build_finished_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, row.ID)
	if p := e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{InputsHash: "h2"}); p.ID != "" {
		t.Error("more than TON618_CLOUD_SNAPSHOTS_MAX_GB")
	}
}

// Without a question about the person's access, or without a yes, there is no snapshot.
func TestASnapshotNeedsAYes(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	ctx := context.Background()
	row := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{}).ID, "ready")
	for name, tc := range map[string]struct {
		ask  func(context.Context) error
		from string
	}{"nobody asks": {nil, "template"}, "no": {func(context.Context) error { return errors.New("no access") }, "template"}, "yes": {mayRead, "snapshot"}} {
		st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, ProjectID: projectOf(t, e, repo.Repo), Repo: repo.Repo, DefaultBranch: "main", MayRead: tc.ask})
		if err != nil {
			t.Fatal(err)
		}
		if st.Row.StartedFrom != tc.from || st.SnapshotNotTheirs != (tc.from == "template") {
			t.Errorf("%s: from %s, not theirs %v", name, st.Row.StartedFrom, st.SnapshotNotTheirs)
		}
		if why := e.svc.WhyNoSnapshot(ctx, st, projectOf(t, e, repo.Repo), repo); tc.from == "template" && !strings.Contains(why, "access to the repository isn't confirmed") {
			t.Errorf("%s: says %q", name, why)
		}
		e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
	}
	if now, _ := e.store.GetCloudSnapshot(ctx, row.ID); now.SnapshotRef != row.SnapshotRef {
		t.Errorf("the snapshot changed: %+v", now)
	}
}

func TestWhyThereIsNoSnapshot(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	ctx := context.Background()
	off, host, none := repo, repo, repo
	off.Enabled, host.NoSnapshots, none.Repo = false, true, ""
	for want, r := range map[string]sandbox.RepoInfo{"turned off in this project's environment": off, "its Git host allows no snapshots of its code": host, "no git remote to key a snapshot on": none, "there is none yet": repo} {
		if got := e.svc.WhyNoSnapshot(ctx, &sandbox.Started{}, projectOf(t, e, repo.Repo), r); got != want {
			t.Errorf("says %q, want %q", got, want)
		}
	}
}

// The server ended while the provider made a snapshot. Nobody else knows of it, and it would be paid for ever.
func TestASnapshotInTheMakingIsNotForgotten(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	ctx := context.Background()
	row := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{}).ID, "ready")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	ref, _, err := e.drivers[row.ServiceID].CreateSnapshot(ctx, sandbox.CallMeta{}, st.Conn, sandbox.SnapshotSpec{Name: "ton618-half-made"})
	if err != nil {
		t.Fatal(err)
	}
	note := func(until time.Time) {
		if err := e.store.NoteCloudSnapshotInMaking(ctx, row.ID, row.ServiceID, ref.Ref, until); err != nil {
			t.Fatal(err)
		}
	}
	note(time.Now().Add(time.Hour))
	e.svc.Reconcile(ctx)
	if !slices.Contains(allSnapshots(e), ref.Ref) {
		t.Fatal("it was deleted while a build makes it")
	}
	if n, _, err := e.store.CloudSnapshotStorage(ctx, row.ServiceID); err != nil || n != 2 {
		t.Errorf("%d count, %v", n, err)
	}
	e.sql(`UPDATE cloud_snapshots SET pending_deletes = '[]' WHERE id = $1`, row.ID)
	note(time.Now().Add(-time.Second))
	e.svc.Reconcile(ctx)
	if got := allSnapshots(e); !slices.Equal(got, []string{row.SnapshotRef}) {
		t.Errorf("stored: %v, want only %s", got, row.SnapshotRef)
	}
}

// freeOnly lets nobody start a sandbox but a person with free time left.
type freeOnly struct{ billing }

func (b *freeOnly) AdmitSandbox(_ context.Context, _, userID string) (bool, string, string) {
	return userID != "", "", ""
}

// A workspace that has only its people's free time gets a snapshot too: the build is theirs whose thread asked for it.
func TestAPersonsFreeTimeBuildsTheSnapshot(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	bill := &freeOnly{}
	cfg := e.cfg
	cfg.SnapshotExpireAfter = time.Hour
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: cfg, Scope: e.svc.Scope(), Billing: bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d := e.drivers[row.ID]; d != nil {
				return d, nil
			}
			return nil, errors.New("not this test's service")
		}}})
	t.Cleanup(svc.Stop)
	ctx := context.Background()
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetSetupRunner(&scrubRunner{})
	row, err := svc.RebuildSnapshot(gitperson.With(ctx, "usr-ada"), projectOf(t, e, repo.Repo), e.ws, repo, "")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, row.ID, "ready")
}

// causeRunner keeps who a build was caused by, and what the database says about it while it runs.
type causeRunner struct {
	scrubRunner
	store *db.DB
	seen  protocol.Cause
	row   db.CloudSnapshotRow
}

func (r *causeRunner) RunSetup(ctx context.Context, st *sandbox.Started, job sandbox.SetupJob, logf func(string)) (sandbox.SetupResult, error) {
	r.seen = auth.CauseOf(ctx)
	r.row, _ = r.store.GetCloudSnapshotBuiltIn(ctx, st.Row.ID)
	return r.scrubRunner.RunSetup(ctx, st, job, logf)
}

// A Git host may insist on who caused a build, and how they were signed in. It can ask for that while the build goes on, and not after.
func TestABuildKnowsWhoCausedIt(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	runner := &causeRunner{store: e.store}
	e.svc.SetSetupRunner(runner)
	ctx := auth.WithCauseOf(gitperson.With(context.Background(), "usr-ada"), protocol.Cause{By: "usr-ada", Via: protocol.SignInWeb, Directly: true})
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo.Repo), e.ws, repo, "")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, row.ID, "ready")
	want := protocol.Cause{By: "usr-ada", Via: protocol.SignInWeb}
	if runner.seen != want || runner.row.ID != row.ID || runner.row.BuildCause != want || runner.row.BuildUserID != "usr-ada" {
		t.Errorf("caused by %+v, in the database %+v for %q", runner.seen, runner.row.BuildCause, runner.row.BuildUserID)
	}
	if _, err := e.store.GetCloudSnapshotBuiltIn(ctx, runner.row.BuildSandboxID); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("after the build: %v", err)
	}
}

// Two projects of one repository, with different setups: neither starts from the other's snapshot, and neither lists it.
func TestAProjectNeverUsesTheSnapshotOfAnother(t *testing.T) {
	e, _, repo := planEnv(t, nil)
	ctx := context.Background()
	a, b := repoProject(t, e, "https://"+repo.Repo).ID, repoProject(t, e, "git@github.com:"+strings.TrimPrefix(repo.Repo, "github.com/")+".git").ID
	first := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, a, e.ws, repo, sandbox.DefaultBranchNow{}).ID, "ready")
	from := func(project string) string {
		t.Helper()
		st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, ProjectID: project, Repo: repo.Repo, DefaultBranch: "main", MayRead: mayRead})
		if err != nil {
			t.Fatal(err)
		}
		e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
		return st.Row.SnapshotRef
	}
	if got := from(b); got != "" {
		t.Errorf("the second project starts from %q", got)
	}
	if list, err := e.svc.ProjectSnapshots(ctx, b, repo); err != nil || len(list.Snapshots) != 0 {
		t.Errorf("the second project lists %+v, %v", list.Snapshots, err)
	}
	second := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, b, e.ws, repo, sandbox.DefaultBranchNow{}).ID, "ready")
	if from(a) != first.SnapshotRef || from(b) != second.SnapshotRef || first.SnapshotRef == second.SnapshotRef {
		t.Errorf("each has its own: %s, %s", first.SnapshotRef, second.SnapshotRef)
	}
	renamed := repo
	renamed.DefaultBranch = "trunk"
	if list, err := e.svc.ProjectSnapshots(ctx, a, renamed); err != nil || len(list.Snapshots) != 0 {
		t.Errorf("a snapshot of the former default branch is listed: %+v %v", list.Snapshots, err)
	}
	waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, a, e.ws, renamed, sandbox.DefaultBranchNow{}).ID, "ready")
	e.svc.Reconcile(ctx)
	if left := allSnapshots(e); len(left) != 2 || slices.Contains(left, first.SnapshotRef) {
		t.Errorf("stored: %v, %s is of the former default branch", left, first.SnapshotRef)
	}
}

// Found by TH-2784: a snapshot that is stored elsewhere makes no room here when it is replaced.
func TestAReplacementFromAnotherServiceNeedsRoom(t *testing.T) {
	e, _, repo := planEnv(t, func(c *sandbox.Config) { c.SnapshotsMax = 1 })
	ctx := context.Background()
	full := waitSnapshot(t, e, e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{}).ID, "ready")
	other := repo
	other.Repo += "-move"
	row, err := e.store.EnsureProjectCloudSnapshot(ctx, "snp_mv_"+e.thread.ID[:6], e.ws, projectOf(t, e, other.Repo), other.Repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE cloud_snapshots SET status = 'ready', service_id = 'svc_previous', snapshot_ref = 'old-elsewhere', snapshot_bytes = 200 WHERE id = $1`, row.ID)
	if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, other.Repo), e.ws, other, ""); err == nil {
		t.Error("it is built")
	}
	if n, _, err := e.store.CloudSnapshotStorage(ctx, full.ServiceID); err != nil || n != 1 {
		t.Errorf("%d are stored, %v", n, err)
	}
}
