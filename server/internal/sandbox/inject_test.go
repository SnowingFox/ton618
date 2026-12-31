package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type recordingInjector struct {
	mu    sync.Mutex
	steps []sandbox.InjectStep
	fail  map[sandbox.InjectStep]error
}

func (r *recordingInjector) Inject(_ context.Context, step sandbox.InjectStep, ic *sandbox.InjectContext) error {
	r.mu.Lock()
	r.steps = append(r.steps, step)
	err := r.fail[step]
	r.mu.Unlock()
	ic.Report(sandbox.StepReport{ID: string(step), Status: "completed"})
	return err
}

func TestInjectionRunsInOrder(t *testing.T) {
	e := newEnv(t, nil, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	inj := &recordingInjector{fail: map[sandbox.InjectStep]error{sandbox.StepRefresh: errors.New("setup script exited 1")}}
	var reported []string
	if err := e.svc.Inject(context.Background(), inj, &sandbox.InjectContext{Started: st, ThreadID: e.thread.ID,
		Report: func(r sandbox.StepReport) { reported = append(reported, r.ID) }}); err != nil {
		t.Fatalf("a non-git step failing must warn, not fail the start: %v", err)
	}
	want := []sandbox.InjectStep{sandbox.StepGitFetch, sandbox.StepGitCheckout, sandbox.StepLocalChanges, sandbox.StepEnvInject, sandbox.StepHarnessConfig, sandbox.StepRefresh, sandbox.StepStartup}
	if len(inj.steps) != len(want) {
		t.Fatalf("steps %v, want %v", inj.steps, want)
	}
	for i := range want {
		if inj.steps[i] != want[i] {
			t.Fatalf("step %d = %s, want %s (order %v)", i, inj.steps[i], want[i], inj.steps)
		}
	}
	if len(reported) != len(want) {
		t.Fatalf("every step reports to the Setup block: %v", reported)
	}
	// A git step failing stops the start.
	inj2 := &recordingInjector{fail: map[sandbox.InjectStep]error{sandbox.StepGitCheckout: errors.New("no such branch")}}
	if err := e.svc.Inject(context.Background(), inj2, &sandbox.InjectContext{Started: st}); err == nil {
		t.Fatal("a git step failing must fail the start")
	}
	if len(inj2.steps) != 2 {
		t.Fatalf("steps after a git failure must not run: %v", inj2.steps)
	}
}

type saver struct {
	mu       sync.Mutex
	calls    int
	branch   string
	commit   string
	left     []string // files the save left out
	err      error
	complete bool
	pulls    []int
}

func (s *saver) SaveWork(_ context.Context, st *sandbox.Started, threadID string) (sandbox.SavedWork, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return sandbox.SavedWork{Branch: s.branch, Commit: s.commit, NotSaved: s.left, Complete: s.complete, Pulls: s.pulls}, s.err
}

// Work in a used sandbox is pushed before the idle action. Whether that works or not, and whatever the
// action is, the sandbox is paused and kept.
func TestWorkIsPushedBeforeTheIdlePause(t *testing.T) {
	for name, sv := range map[string]*saver{
		"pushed":  {branch: "ton/x", commit: "1234567abc", complete: true},
		"refused": {branch: "main", err: sandbox.ErrProtectedBranch},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, longLived, "a") // the idle action is kill, the default
			e.svc.SetWorkSaver(sv)
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r := e.use(st)
			e.idle(r.ID)
			e.svc.Reconcile(context.Background())
			if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || (got.StateReason != "") != (sv.err != nil) {
				t.Fatalf("sandbox %s (%s), reason %q", got.State, got.EndReason, got.StateReason)
			}
			want := protocol.CloudEventWIPPushed
			if sv.err != nil {
				want = protocol.CloudEventWIPFailed
			}
			types := eventTypes(e.events(r.ID))
			if save, pause := slices.Index(types, want), slices.Index(types, protocol.CloudEventPausing); save < 0 || pause < save {
				t.Fatalf("events %v, want %s and then the pause", types, want)
			}
		})
	}
}

// A save that left secret files behind names them, and is not a plain success when nothing else
// was saved.
func TestSavedWorkEventNamesWhatStayedBehind(t *testing.T) {
	many := make([]string, 60)
	for i := range many {
		many[i] = fmt.Sprintf("keys/%02d.pem", i)
	}
	for name, tc := range map[string]struct {
		saver *saver
		typ   string
		err   string
		names int
	}{
		"pushed the rest":      {&saver{branch: "ton/x", commit: "1234567abc", left: []string{".env"}}, protocol.CloudEventWIPPushed, "", 1},
		"nothing else changed": {&saver{branch: "ton/x", left: []string{".env"}, complete: true}, protocol.CloudEventWIPPushed, "", 1},
		"only secret files":    {&saver{branch: "ton/x", left: []string{".env", "a\nb.pem"}}, protocol.CloudEventWIPFailed, `not saved: .env, "a\nb.pem"`, 2},
		"a folder of keys":     {&saver{branch: "ton/x", left: many}, protocol.CloudEventWIPFailed, "not saved: keys/00.pem, keys/01.pem, keys/02.pem and 57 more", protocol.MaxCloudFileNames},
		"secrets in a commit":  {&saver{branch: "ton/x", left: []string{".env"}, err: sandbox.SecretsInCommits([]string{".env"})}, protocol.CloudEventWIPFailed, "not pushed: commits on this branch contain .env", 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { c.TurnLeaseTTL = time.Hour }, "a")
			e.svc.SetWorkSaver(tc.saver)
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			e.use(st)
			e.svc.EndThread(context.Background(), st.Row.ThreadID, protocol.CloudEndMoved)
			if !hasEvent(e.events(st.Row.ID), tc.typ, func(ev db.CloudEventRow) bool {
				names, _ := ev.Data["not_saved"].([]any)
				msg, _ := ev.Data["error"].(string)
				return len(names) == tc.names && ev.Data["not_saved_count"] == float64(len(tc.saver.left)) && msg == tc.err
			}) {
				for _, ev := range e.events(st.Row.ID) {
					t.Logf("%s %v", ev.Type, ev.Data)
				}
				t.Fatalf("want %s with error %q and %d names", tc.typ, tc.err, tc.names)
			}
		})
	}
}

// When only a pull request on GitHub has the work, the ended sandbox and its event say which one (TON-469).
func TestAnEndedSandboxNamesThePullRequestWithItsWork(t *testing.T) {
	for name, pulls := range map[string][]int{"a branch has it": nil, "a pull request has it": {7}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { c.TurnLeaseTTL = time.Hour }, "a")
			e.svc.SetWorkSaver(&saver{branch: "ton/x", complete: true, pulls: pulls})
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			e.use(st)
			r, err := e.end(st.Row.ID)
			if err != nil {
				t.Fatal(err)
			}
			if v := e.svc.View(r); r.State != protocol.CloudSandboxKilled || !slices.Equal(v.SavedPulls, pulls) {
				t.Fatalf("sandbox %s, pull requests %v, want %v", r.State, v.SavedPulls, pulls)
			}
			if got := hasEvent(e.events(r.ID), protocol.CloudEventWIPPushed, func(ev db.CloudEventRow) bool {
				return fmt.Sprint(ev.Data["pulls"]) == "[7]"
			}); got != (pulls != nil) {
				t.Fatalf("the event names the pull request: %v", got)
			}
		})
	}
}

type scrubRunner struct {
	scrubErr error
	scrubbed bool
}

func (s *scrubRunner) RunSetup(context.Context, *sandbox.Started, sandbox.SetupJob, func(string)) (sandbox.SetupResult, error) {
	return sandbox.SetupResult{SourceCommit: "abc123", InputsHash: "h1"}, nil
}
func (s *scrubRunner) Scrub(context.Context, *sandbox.Started, func(string)) error {
	s.scrubbed = true
	return s.scrubErr
}

func waitSnapshot(t *testing.T, e *env, id string, want string) db.CloudSnapshotRow {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		row, err := e.store.GetCloudSnapshot(context.Background(), id)
		if err == nil && row.Status == want {
			return row
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot %s: %+v (want %s)", id, row, want)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func TestPrebuildScrubFailureMeansNoSnapshot(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	runner := &scrubRunner{scrubErr: errors.New("secrets file still present")}
	e.svc.SetSetupRunner(runner)
	repo := "github.com/acme/scrub-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	row, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo), e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSnapshot(t, e, row.ID, "failed")
	if got.SnapshotRef != "" || !strings.Contains(got.Error, "scrub") || !runner.scrubbed {
		t.Fatalf("a failed scrub must fail the build with no snapshot: %+v", got)
	}
	for _, d := range e.drivers {
		if len(d.Snapshots()) != 0 {
			t.Fatalf("no provider snapshot may exist: %v", d.Snapshots())
		}
	}
}

func mayRead(context.Context) error { return nil }

func TestSnapshotLookupAndExpiry(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	runner := &scrubRunner{}
	e.svc.SetSetupRunner(runner)
	repo := "github.com/acme/lookup-" + e.thread.ID[:6]
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	info := sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}
	main, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, info.Repo), e.ws, info, "")
	if err != nil {
		t.Fatal(err)
	}
	mainRow := waitSnapshot(t, e, main.ID, "ready")
	if mainRow.SnapshotRef == "" || !strings.Contains(mainRow.SnapshotRef, "ton618-") {
		t.Fatalf("named snapshot ref: %q", mainRow.SnapshotRef)
	}
	// A thread on a branch with no snapshot starts from the default-branch snapshot.
	st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, ProjectID: projectOf(t, e, repo), Repo: repo, Branch: "ton/feature", DefaultBranch: "main", MayRead: mayRead})
	if err != nil {
		t.Fatal(err)
	}
	if st.Snapshot == nil || st.Snapshot.ID != main.ID || st.Row.StartedFrom != "snapshot" {
		t.Fatalf("lookup must fall back to the default branch: %+v %+v", st.Snapshot, st.Row)
	}
	// Using it refreshed last_used_at.
	used, _ := e.store.GetCloudSnapshot(ctx, main.ID)
	if used.LastUsedAt == nil || time.Since(*used.LastUsedAt) > 5*time.Second {
		t.Fatalf("last_used_at not refreshed: %+v", used.LastUsedAt)
	}
	// A project has one snapshot: a thread's branch never gets one.
	if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, info.Repo), e.ws, info, "ton/feature"); err == nil {
		t.Fatal("a snapshot of a thread's branch was built")
	}
	if row, err := e.store.GetProjectCloudSnapshot(ctx, projectOf(t, e, repo)); err != nil || row.ID != main.ID || row.Branch != "main" {
		t.Fatalf("the project's: %+v %v", row, err)
	}
	// Evicted at the service: fall back and mark missing.
	for _, d := range e.drivers {
		for _, ref := range d.Snapshots() {
			if ref == st.Snapshot.SnapshotRef {
				_ = d.DeleteSnapshot(ctx, sandbox.CallMeta{}, ref)
			}
		}
	}
	e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
	st3, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, ProjectID: projectOf(t, e, repo), Repo: repo, Branch: "ton/feature", DefaultBranch: "main", MayRead: mayRead})
	if err != nil {
		t.Fatalf("an evicted snapshot must fall back: %v", err)
	}
	if !st3.SnapshotUnavailable || st3.Row.StartedFrom != "template" {
		t.Fatalf("fallback: unavailable=%v from=%s", st3.SnapshotUnavailable, st3.Row.StartedFrom)
	}
	if got, _ := e.store.GetCloudSnapshot(ctx, main.ID); got.Status != "missing" {
		t.Fatalf("evicted snapshot must be marked missing: %+v", got)
	}
	// Expiry: unused longer than SnapshotExpireAfter (500ms in tests) → deleted at the service,
	// row removed.
	e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
	time.Sleep(700 * time.Millisecond)
	e.svc.Reconcile(ctx)
	e.svc.Reconcile(ctx)
	if _, err := e.store.GetCloudSnapshot(ctx, main.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("an unused snapshot must expire: %v", err)
	}
	for _, d := range e.drivers {
		if len(d.Snapshots()) != 0 {
			t.Fatalf("expired snapshots must be deleted at the service: %v", d.Snapshots())
		}
	}
}

func TestSnapshotName(t *testing.T) {
	a := sandbox.SnapshotName("ws1", "github.com/acme/web", "ton/Fix-Login")
	if !strings.HasPrefix(a, "ton618-acme-web-") || !strings.HasSuffix(a, ":ton-fix-login") {
		t.Fatalf("name %q", a)
	}
	if b := sandbox.SnapshotName("ws2", "github.com/acme/web", "ton/Fix-Login"); b == a {
		t.Fatal("two workspaces must not share a snapshot name")
	}
	long := sandbox.SnapshotName("ws1", "github.com/acme/web", strings.Repeat("feature/", 20))
	if i := strings.Index(long, ":"); i < 0 || len(long[i+1:]) > 48 {
		t.Fatalf("long tag not capped: %q", long)
	}
}

func TestConfigDefaultsFollowE2B(t *testing.T) {
	c, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if c.IdleAction != sandbox.IdleEnd || c.IdleAfter != 5*time.Minute || c.TurnLeaseTTL != 5*time.Minute {
		t.Fatalf("E2B defaults: %+v", c)
	}
	if c.SnapshotExpireAfter != 7*24*time.Hour || c.DefaultSize != "large" {
		t.Fatalf("expiry/size defaults: %v %s", c.SnapshotExpireAfter, c.DefaultSize)
	}
	c2, err := sandbox.LoadConfig(func(k string) string {
		return map[string]string{"TON618_CLOUD_IDLE_ACTION": "pause", "TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER": "2s", "E2B_API_KEY": "k"}[k]
	})
	if err != nil || c2.IdleAction != sandbox.IdlePause || c2.SnapshotExpireAfter != 2*time.Second || c2.Provider != "e2b" {
		t.Fatalf("env overrides: %+v %v", c2, err)
	}
	if _, err := sandbox.LoadConfig(func(k string) string { return map[string]string{"TON618_CLOUD_DEFAULT_SIZE": "huge"}[k] }); err == nil {
		t.Fatal("a default size outside the ladder must be refused")
	}
}
