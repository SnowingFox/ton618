package envs_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

func appSpec() machines.EnvironmentSpec {
	return machines.EnvironmentSpec{
		Repositories: []machines.EnvironmentRepo{
			{URL: "https://github.com/acme/app", Branch: "main", Scripts: machines.SetupScripts{Initialize: "pnpm install", Refresh: "pnpm install --offline"}},
			{URL: "https://github.com/acme/api", Scripts: machines.SetupScripts{Initialize: "make deps"}},
			{URL: "https://github.com/acme/docs", Lazy: true},
		},
		Startup: []machines.StartupTask{
			{Name: "db", Command: "docker compose up -d --wait postgres"},
			{Name: "web", Command: "pnpm dev", Port: 3000, Timeout: 5},
		},
		EnvVars: map[string]string{"NODE_ENV": "development"},
	}
}

func indexOf(scripts []string, sub string) int {
	for i, s := range scripts {
		if strings.Contains(s, sub) {
			return i
		}
	}
	return -1
}

func TestRunBootFreshClonesInitializesAndStartsInOrder(t *testing.T) {
	h := newHarness(t)
	env := h.project(t, "p1", appSpec())
	h.machine.listenOn[3000] = 3
	h.machine.exitTasks["db"] = "0"
	m := machines.Machine{ID: "m1", ProjectID: "p1", EnvironmentID: env.ID}

	var stages []string
	report, err := h.svc.Boot(context.Background(), m, machines.BootPlan{Env: map[string]string{"EXTRA": "1"}}, true, func(stage, msg string) { stages = append(stages, stage+":"+msg) })
	if err != nil {
		t.Fatal(err)
	}
	sc := h.machine.recorded()
	order := []string{
		"git clone --branch 'main' -- 'https://github.com/acme/app.git' '/workspace/app'",
		"[/workspace/app] pnpm install",
		"[/workspace/app] : > '/workspace/app/.git/ton618-initialized'",
		"git clone -- 'https://github.com/acme/api.git' '/workspace/api'",
		"[/workspace/api] make deps",
		"docker compose up -d --wait postgres",
		"pnpm dev",
	}
	last := -1
	for _, want := range order {
		i := indexOf(sc, want)
		if i < 0 || i < last {
			t.Fatalf("step %q missing or out of order (at %d after %d):\n%s", want, i, last, strings.Join(sc, "\n"))
		}
		last = i
	}
	if indexOf(sc, "acme/docs") >= 0 {
		t.Fatal("lazy repositories must not be cloned at boot")
	}
	if strings.Contains(strings.Join(sc, "\n"), "pnpm install --offline") {
		t.Fatal("refresh must not run on a fresh clone")
	}
	// Startup entries run detached in named sessions with their logs under .ton618/logs.
	if i := indexOf(sc, "pnpm dev"); !strings.Contains(sc[i], "setsid nohup") || !strings.Contains(sc[i], "/workspace/.ton618/logs/web.log") {
		t.Fatalf("startup launch: %s", sc[i])
	}
	if len(report.Warnings) != 0 || len(report.Startup) != 2 || report.Startup[0].Status != "ready" || report.Startup[1].Status != "listening" {
		t.Fatalf("report: %+v", report)
	}
	if report.Repos[0].Phase != "clone+initialize" || report.Repos[2].Phase != "lazy" {
		t.Fatalf("repos: %+v", report.Repos)
	}
	if len(stages) == 0 || !strings.HasPrefix(stages[0], "setup:") || stages[len(stages)-1] != "setup:Workspace ready" {
		t.Fatalf("stages: %v", stages)
	}
	if len(h.sink.byType(envs.EventBootWarning)) != 0 {
		t.Fatal("clean boot must not warn")
	}
}

func TestRunBootRestoredFetchesAndRefreshesOnlyWhenHeadMoved(t *testing.T) {
	h := newHarness(t)
	env := h.project(t, "p1", appSpec())
	h.machine.repos["/workspace/app"], h.machine.heads["/workspace/app"] = "initialized", "h1"
	h.machine.afterPull["/workspace/app"] = "h2" // app moved
	h.machine.repos["/workspace/api"], h.machine.heads["/workspace/api"] = "initialized", "a1"
	h.machine.listenOn[3000] = 1
	h.machine.exitTasks["db"] = "0"
	m := machines.Machine{ID: "m1", EnvironmentID: env.ID}

	report, err := h.svc.Boot(context.Background(), m, machines.BootPlan{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := strings.Join(h.machine.recorded(), "\n")
	if strings.Contains(sc, "git clone") || strings.Contains(sc, "pnpm install\n") || strings.Contains(sc, "make deps") {
		t.Fatalf("restored checkouts must not clone or initialize:\n%s", sc)
	}
	if !strings.Contains(sc, "[/workspace/app] pnpm install --offline") {
		t.Fatalf("refresh must run when HEAD moved:\n%s", sc)
	}
	if !strings.Contains(sc, "git merge --ff-only") {
		t.Fatal("restored checkouts fast-forward")
	}
	if report.Repos[0].Phase != "refresh" || !report.Repos[0].HeadMoved || report.Repos[1].Phase != "none" {
		t.Fatalf("repos: %+v", report.Repos)
	}
}

func TestRunBootFailuresDegradeButNeverFail(t *testing.T) {
	h := newHarness(t)
	env := h.project(t, "p1", appSpec())
	h.machine.failIn["make deps"] = 2
	h.machine.exitTasks["db"] = "1"
	h.machine.listenOn[3000] = 0 // never listens → not ready after its 5 s timeout
	spec := appSpec()
	spec.Startup[1].Timeout = 1
	if _, err := h.svc.Update(context.Background(), env.ID, spec, "u", ""); err != nil {
		t.Fatal(err)
	}
	m := machines.Machine{ID: "m1", WorkspaceID: "default", EnvironmentID: env.ID}
	report, err := h.svc.Boot(context.Background(), m, machines.BootPlan{}, true, nil)
	if err != nil {
		t.Fatalf("boot must not fail: %v", err)
	}
	if len(report.Warnings) != 3 {
		t.Fatalf("warnings: %v", report.Warnings)
	}
	if report.Repos[1].Status != "failed" || !strings.Contains(report.Repos[1].Detail, "exit 2") {
		t.Fatalf("api: %+v", report.Repos[1])
	}
	if report.Startup[0].Status != "failed" || !strings.Contains(report.Startup[0].Detail, "last line of db") || report.Startup[1].Status != "not_ready" {
		t.Fatalf("startup: %+v", report.Startup)
	}
	// The failed initialize leaves no marker, so the next boot retries it.
	if h.machine.repos["/workspace/api"] != "present" {
		t.Fatalf("api state %q", h.machine.repos["/workspace/api"])
	}
	evs := h.sink.byType(envs.EventBootWarning)
	if len(evs) != 1 || evs[0].MachineID != "m1" || !strings.Contains(evs[0].Data["note"].(string), "web: not ready") {
		t.Fatalf("boot.warning: %+v", evs)
	}
	delete(h.machine.failIn, "make deps")
	h.machine.scripts = nil
	if _, err := h.svc.Boot(context.Background(), m, machines.BootPlan{}, false, nil); err != nil {
		t.Fatal(err)
	}
	if indexOf(h.machine.recorded(), "[/workspace/api] make deps") < 0 {
		t.Fatal("a failed initialize must be retried on the next boot")
	}
}

func TestRunBootWithoutEnvironmentIsNoop(t *testing.T) {
	h := newHarness(t)
	if err := h.svc.RunBoot(context.Background(), machines.Machine{ID: "m1"}, machines.BootPlan{}, true, nil); err != nil {
		t.Fatal(err)
	}
	if len(h.machine.recorded()) != 0 {
		t.Fatal("no environment → nothing to run")
	}
}

func TestResolveBootPicksPrebuildByTier(t *testing.T) {
	h := newHarness(t)
	spec := appSpec()
	spec.Size = "large"
	spec.Image = ""
	env := h.project(t, "p1", spec)
	ctx := context.Background()

	plan, err := h.svc.ResolveBoot(ctx, machines.Machine{ID: "m", EnvironmentID: env.ID, Size: "medium", Provider: machines.ProviderDocker})
	if err != nil || plan.Image != "ton618/machine:latest" || plan.NativeSnapshot != "" || plan.Env["NODE_ENV"] != "development" || plan.Size != "medium" {
		t.Fatalf("no prebuild → base image: %+v %v", plan, err)
	}
	// A ready current prebuild built at "large" (tier 64).
	pb, _ := h.store.InsertPrebuild(ctx, machines.Prebuild{ID: "pb1", EnvironmentID: env.ID, BuildKey: "k", Provider: machines.ProviderDocker, SizeTier: "64",
		Status: machines.PrebuildQueued, Inputs: machines.PrebuildInputs{Size: "large", DiskTier: "64"}})
	_, _ = h.store.FinishPrebuild(ctx, pb.ID, machines.PrebuildReady, "ton618/prebuild:env-1", "", "", 1, true)

	cases := []struct {
		size     string
		provider machines.ProviderID
		want     string
	}{
		{"small", machines.ProviderDocker, "pb1"},
		{"large", machines.ProviderDocker, "pb1"},
		{"ultra", machines.ProviderDocker, ""}, // bigger than the snapshot's baked size
		{"hyper", machines.ProviderDocker, ""}, // other disk tier
		{"small", machines.ProviderCloudflare, ""},
	}
	for _, c := range cases {
		plan, err := h.svc.ResolveBoot(ctx, machines.Machine{ID: "m", EnvironmentID: env.ID, Size: c.size, Provider: c.provider})
		if err != nil || plan.PrebuildID != c.want {
			t.Fatalf("%s/%s: plan %+v err %v, want prebuild %q", c.size, c.provider, plan, err, c.want)
		}
		if c.want != "" && plan.NativeSnapshot != "ton618/prebuild:env-1" {
			t.Fatalf("native snapshot %q", plan.NativeSnapshot)
		}
	}
	// Environment image override; unknown environment falls back to the base image.
	spec.Image = "acme/dev:1"
	if _, err := h.svc.Update(ctx, env.ID, spec, "u", ""); err != nil {
		t.Fatal(err)
	}
	if plan, _ := h.svc.ResolveBoot(ctx, machines.Machine{ID: "m", EnvironmentID: env.ID, Size: "ultra"}); plan.Image != "acme/dev:1" {
		t.Fatalf("image override: %+v", plan)
	}
	if plan, err := h.svc.ResolveBoot(ctx, machines.Machine{ID: "m", EnvironmentID: "gone"}); err != nil || plan.Image != "ton618/machine:latest" {
		t.Fatalf("missing env must not gate boot: %+v %v", plan, err)
	}
}

func TestEnvironmentVersionsAndRollback(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.store.projects["p9"] = dbProjectInfo("p9", "https://github.com/acme/app.git", "trunk")

	env, err := h.svc.GetForProject(ctx, "p9")
	if err != nil {
		t.Fatal(err)
	}
	if env.CurrentVersion != 1 || len(env.Spec.Repositories) != 1 || env.Spec.Repositories[0].Branch != "trunk" || env.Spec.Size != "small" {
		t.Fatalf("default env: %+v", env)
	}
	again, _ := h.svc.GetForProject(ctx, "p9")
	if again.ID != env.ID {
		t.Fatal("GetForProject must create once")
	}
	spec := env.Spec
	spec.Repositories[0].Scripts.Initialize = "npm ci"
	v2, err := h.svc.Update(ctx, env.ID, spec, "user-1", "add initialize")
	if err != nil || v2.CurrentVersion != 2 {
		t.Fatalf("update: %+v %v", v2, err)
	}
	bad := spec
	bad.Size = "nope"
	if _, err := h.svc.Update(ctx, env.ID, bad, "u", ""); !errors.Is(err, envs.ErrInvalidSpec) {
		t.Fatalf("invalid update: %v", err)
	}
	v3, err := h.svc.Rollback(ctx, env.ID, 1, "user-1")
	if err != nil || v3.CurrentVersion != 3 || v3.Spec.Repositories[0].Scripts.Initialize != "" {
		t.Fatalf("rollback: %+v %v", v3, err)
	}
	vs, _ := h.svc.Versions(ctx, env.ID)
	if len(vs) != 3 || vs[0].Version != 3 || !strings.Contains(vs[0].Note, "rollback to version 1") || vs[1].Author != "user-1" {
		t.Fatalf("versions: %+v", vs)
	}
	if _, err := h.svc.Rollback(ctx, env.ID, 42, "u"); !errors.Is(err, envs.ErrNotFound) {
		t.Fatalf("rollback to unknown version: %v", err)
	}
	if _, err := h.svc.Get(ctx, "nope"); !errors.Is(err, envs.ErrNotFound) {
		t.Fatalf("unknown env: %v", err)
	}
	// A local-only default branch is not pinned (machines clone the remote default branch).
	h.store.projects["p10"] = dbProjectInfo("p10", "https://github.com/acme/app.git", "local-feature")
	env10, err := h.svc.GetForProject(ctx, "p10")
	if err != nil || env10.Spec.Repositories[0].Branch != "" {
		t.Fatalf("local-only branch pinned: %+v %v", env10.Spec.Repositories, err)
	}
}

// A server that doesn't work with GitHub asks it for no setup file, also for a repository there (TON-534).
func TestAServerWithoutGitHubReadsNoSetupFile(t *testing.T) {
	h := newHarness(t)
	svc := envs.NewService(h.store, envs.Options{Repos: h.repos, NoGitHub: true})
	env := h.project(t, "p1", appSpec())
	h.repos.files["github.com/acme/api"] = `{"format_version":1}`
	res, err := svc.SyncRepo(context.Background(), env.ID)
	if err != nil || res.Changed || h.repos.lsCalls != 0 || len(res.Repos) != 3 || res.Repos[1].Status != "skipped" {
		t.Errorf("%+v, asked %d times (%v)", res, h.repos.lsCalls, err)
	}
}

func TestSyncRepoAppliesSetupFile(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	env := h.project(t, "p1", appSpec())
	h.repos.files["github.com/acme/api"] = `{"format_version":1,"scripts":{"initialize":"make all"},"startup":[{"name":"api","command":"make run","port":8080}]}`

	res, err := h.svc.SyncRepo(ctx, env.ID)
	if err != nil || !res.Changed {
		t.Fatalf("sync: %+v %v", res, err)
	}
	got := res.Environment
	if got.CurrentVersion != 2 || got.Source != "repo" || got.Spec.Repositories[1].Scripts.Initialize != "make all" || got.Spec.Repositories[1].SourceRef != "a1" {
		t.Fatalf("synced env: %+v", got)
	}
	vs, _ := h.svc.Versions(ctx, env.ID)
	if vs[0].Author != "repo@a1" {
		t.Fatalf("author %q", vs[0].Author)
	}
	// Unchanged file: no new version.
	res, err = h.svc.SyncRepo(ctx, env.ID)
	if err != nil || res.Changed || res.Environment.CurrentVersion != 2 {
		t.Fatalf("resync: %+v %v", res, err)
	}
	// Another commit with the same file is no new version either: each version rebuilds the snapshot (TON-610).
	h.repos.heads["github.com/acme/api"] = "a2"
	if res, err = h.svc.SyncProject(ctx, "p1", h.repos); err != nil || res.Changed || res.Environment.CurrentVersion != 2 {
		t.Fatalf("the same file at another commit: %+v %v", res, err)
	}
	if _, err := h.svc.SyncProject(ctx, "p-without", h.repos); !errors.Is(err, envs.ErrNotFound) {
		t.Fatalf("a project that isn't there: %v", err)
	}
	// The app can't edit the file-owned repo.
	spec := res.Environment.Spec
	spec.Repositories[1].Scripts.Initialize = "rm -rf /"
	if _, err := h.svc.Update(ctx, env.ID, spec, "u", ""); !errors.Is(err, envs.ErrInvalidSpec) {
		t.Fatalf("edit of repo-owned entry: %v", err)
	}
	// An invalid file is reported and changes nothing.
	h.repos.files["github.com/acme/api"] = `{"format_version":1,"timeouts":{"initialize":5}}`
	if _, err := h.svc.SyncRepo(ctx, env.ID); !errors.Is(err, envs.ErrInvalidSpec) {
		t.Fatalf("invalid file: %v", err)
	}
	// Removing the file releases the repo (new version, values kept).
	delete(h.repos.files, "github.com/acme/api")
	res, err = h.svc.SyncRepo(ctx, env.ID)
	if err != nil || !res.Changed || res.Environment.Source != "app" || res.Environment.Spec.Repositories[1].Scripts.Initialize != "make all" {
		t.Fatalf("release: %+v %v", res, err)
	}
}

// Two repositories with a setup file: other commits with the same files make no new version, and neither entry changes its place
// (TON-611).
func TestTwoSetupFilesKeepTheirPlaces(t *testing.T) {
	h, ctx := newHarness(t), context.Background()
	env := h.project(t, "p1", machines.EnvironmentSpec{FormatVersion: 1, Size: "small", Repositories: []machines.EnvironmentRepo{{URL: "https://github.com/acme/app.git"}, {URL: "https://github.com/acme/api.git"}}})
	for _, name := range []string{"app", "api"} {
		h.repos.files["github.com/acme/"+name] = `{"format_version":1,"startup":[{"name":"` + name + `","command":"run"}],"commands":[{"name":"` + name + `-test","command":"test"}]}`
		h.repos.heads["github.com/acme/"+name] = name + "1"
	}
	first, err := h.svc.SyncRepo(ctx, env.ID)
	if err != nil || !first.Changed || len(first.Environment.Spec.Startup) != 2 {
		t.Fatalf("%+v, %v", first, err)
	}
	h.repos.heads["github.com/acme/app"], h.repos.heads["github.com/acme/api"] = "app2", "api2"
	if again, err := h.svc.SyncRepo(ctx, env.ID); err != nil || again.Changed || again.Environment.CurrentVersion != first.Environment.CurrentVersion {
		t.Fatalf("the same files at other commits: %+v, %v", again, err)
	}
	h.repos.files["github.com/acme/app"] = `{"format_version":1,"startup":[{"name":"app","command":"run faster"}],"commands":[{"name":"app-test","command":"test"}]}`
	changed, err := h.svc.SyncRepo(ctx, env.ID)
	if err != nil || !changed.Changed {
		t.Fatalf("a changed file: %+v, %v", changed, err)
	}
	if s := changed.Environment.Spec; s.Startup[0].Command != "run faster" || s.Startup[1].Name != "api" || s.Commands[0].Name != "app-test" || s.Commands[1].Name != "api-test" {
		t.Fatalf("the entries changed places: %+v %+v", s.Startup, s.Commands)
	}
}

func waitPrebuild(t *testing.T, h *harness, id string, want ...machines.PrebuildStatus) machines.Prebuild {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p, err := h.svc.GetPrebuild(context.Background(), id)
		if err == nil {
			for _, w := range want {
				if p.Status == w {
					return p
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("prebuild %s stuck in %s (want %v)", id, p.Status, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPrebuildStateMachine(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	spec := appSpec()
	spec.Prebuild.Enabled = true
	env := h.project(t, "p1", spec)

	// 1. First build becomes current.
	p1, err := h.svc.StartPrebuild(ctx, env.ID, false, "manual")
	if err != nil || p1.Status != machines.PrebuildQueued {
		t.Fatalf("start: %+v %v", p1, err)
	}
	p1 = waitPrebuild(t, h, p1.ID, machines.PrebuildReady, machines.PrebuildFailed)
	if p1.Status != machines.PrebuildReady || !p1.IsCurrent || p1.NativeRef == "" || p1.DurationMS < 0 || !strings.Contains(p1.Log, "building small") {
		t.Fatalf("p1: %+v", p1)
	}
	if len(p1.Inputs.Repos) != 2 || p1.Inputs.Repos[0].Commit != "c1" || p1.Inputs.BaseImageID != "sha256:base1" {
		t.Fatalf("inputs: %+v", p1.Inputs)
	}
	// The build ran only prebuild repos (lazy docs excluded).
	if got := h.builder.specs[0].Repositories; len(got) != 2 {
		t.Fatalf("built repos: %+v", got)
	}
	cur, _ := h.svc.Get(ctx, env.ID)
	if cur.CurrentPrebuild == nil || cur.CurrentPrebuild.ID != p1.ID {
		t.Fatalf("env current prebuild: %+v", cur.CurrentPrebuild)
	}

	// 2. Identical inputs never rebuild (manual or hourly).
	same, err := h.svc.StartPrebuild(ctx, env.ID, false, "manual")
	if err != nil || same.ID != p1.ID {
		t.Fatalf("dedupe: %+v %v", same, err)
	}
	if err := h.svc.CheckPrebuilds(ctx); err != nil {
		t.Fatal(err)
	}
	if h.builder.calls != 1 {
		t.Fatalf("identical inputs rebuilt: %d builds", h.builder.calls)
	}

	// 3. A failed build keeps the previous one current.
	h.repos.heads["github.com/acme/app"] = "c2"
	h.builder.fail = errors.New("initialize exploded")
	if err := h.svc.CheckPrebuilds(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ := h.svc.ListPrebuilds(ctx, env.ID)
	failed := waitPrebuild(t, h, list[0].ID, machines.PrebuildFailed)
	if failed.Trigger != "hourly" || failed.IsCurrent || !strings.Contains(failed.Error, "initialize exploded") {
		t.Fatalf("failed: %+v", failed)
	}
	if again, _ := h.svc.GetPrebuild(ctx, p1.ID); !again.IsCurrent || again.Status != machines.PrebuildReady {
		t.Fatalf("previous prebuild must stay current: %+v", again)
	}
	if len(h.sink.byType("prebuild.failed")) != 1 {
		t.Fatal("prebuild.failed event")
	}

	// 4. Test lane: builds the new inputs, never activates, previous stays current.
	h.builder.fail = nil
	tp, err := h.svc.StartPrebuild(ctx, env.ID, true, "manual")
	if err != nil {
		t.Fatal(err)
	}
	tp = waitPrebuild(t, h, tp.ID, machines.PrebuildTest, machines.PrebuildFailed)
	if tp.Status != machines.PrebuildTest || tp.IsCurrent || !tp.Inputs.Test {
		t.Fatalf("test lane: %+v", tp)
	}
	testRef := ""
	for _, l := range strings.Split(tp.Log, "\n") {
		if r, ok := strings.CutPrefix(l, "snapshot "); ok {
			testRef = r
		}
	}
	if testRef == "" || tp.NativeRef != "" || !strings.Contains(tp.Log, "deleted test snapshot "+testRef) {
		t.Fatalf("a test-lane snapshot is discarded after the build: ref=%q log=%q", tp.NativeRef, tp.Log)
	}
	if again, _ := h.svc.GetPrebuild(ctx, p1.ID); !again.IsCurrent {
		t.Fatal("test lane must not supersede the current prebuild")
	}

	// 5. The retry on the next pass succeeds and supersedes the old one.
	if err := h.svc.CheckPrebuilds(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ = h.svc.ListPrebuilds(ctx, env.ID)
	p2 := waitPrebuild(t, h, list[0].ID, machines.PrebuildReady)
	if !p2.IsCurrent || p2.Inputs.Repos[0].Commit != "c2" {
		t.Fatalf("p2: %+v", p2)
	}
	if old, _ := h.svc.GetPrebuild(ctx, p1.ID); old.IsCurrent || old.Status != machines.PrebuildSuperseded || old.NativeRef != "" {
		t.Fatalf("p1 must be superseded and its snapshot deleted: %+v", old)
	}
	deleted := strings.Join(h.prov.deletedRefs(), ",")
	if !strings.Contains(deleted, p1.NativeRef) || !strings.Contains(deleted, testRef) || strings.Contains(deleted, p2.NativeRef) {
		t.Fatalf("deleted snapshots %q (p1 %s, test %s, current %s)", deleted, p1.NativeRef, testRef, p2.NativeRef)
	}
	if len(h.sink.byType("prebuild.ready")) != 3 {
		t.Fatalf("prebuild.ready events: %d", len(h.sink.byType("prebuild.ready")))
	}
	// Broadcasts carry the environment and never the log.
	sawUpdate := false
	for len(h.events) > 0 {
		ev := <-h.events
		if ev.Type == "prebuild.updated" && ev.EnvironmentID == env.ID {
			sawUpdate = true
			if p, ok := ev.Prebuild.(machines.Prebuild); !ok || p.Log != "" {
				t.Fatalf("broadcast payload: %#v", ev.Prebuild)
			}
		}
	}
	if !sawUpdate {
		t.Fatal("no prebuild.updated broadcast")
	}
}

func TestPrebuildDisabledEnvironmentsAreNotChecked(t *testing.T) {
	h := newHarness(t)
	h.project(t, "p1", appSpec()) // prebuild disabled
	if err := h.svc.CheckPrebuilds(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.builder.calls != 0 || h.repos.lsCalls != 0 {
		t.Fatal("disabled environments must not be checked or built")
	}
}

func TestPrebuildLogIsCapped(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	env := h.project(t, "p1", appSpec())
	big := strings.Repeat("x", 1024)
	h.svc = envs.NewService(h.store, envs.Options{
		Repos: h.repos, Images: fakeImages{id: "img"}, DefaultProvider: machines.ProviderDocker,
		Builder: builderFunc(func(log func(string)) (string, error) {
			for i := 0; i < 400; i++ {
				log(big)
			}
			return "ref", nil
		}),
	})
	p, err := h.svc.StartPrebuild(ctx, env.ID, false, "")
	if err != nil {
		t.Fatal(err)
	}
	p = waitPrebuild(t, h, p.ID, machines.PrebuildReady)
	if len(p.Log) > envs.MaxPrebuildLogBytes || !strings.HasPrefix(p.Log, "[earlier output truncated]") {
		t.Fatalf("log len %d", len(p.Log))
	}
}

type builderFunc func(log func(string)) (string, error)

func (f builderFunc) RunBuild(_ context.Context, _ machines.EnvironmentSpec, _ machines.Size, _ machines.ProviderID, log func(string)) (string, error) {
	return f(log)
}
