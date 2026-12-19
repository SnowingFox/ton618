package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestEnvironmentsVersionsAndPrebuilds(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	proj, err := store.CreateProject(ctx, protocol.Project{Name: "Env Project " + uuid.NewString()[:8], Cwd: "/tmp/env-proj", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	if err := store.SetProjectRepoURL(ctx, proj.ID, "https://github.com/acme/app.git"); err != nil {
		t.Fatal(err)
	}
	info, err := store.GetProjectRepoInfo(ctx, proj.ID)
	if err != nil || info.RepoURL != "https://github.com/acme/app.git" || info.DefaultBranch != "main" || info.EnvironmentID != "" {
		t.Fatalf("repo info: %+v %v", info, err)
	}
	if _, err := store.GetEnvironmentByProject(ctx, proj.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no env yet: %v", err)
	}

	spec := machines.EnvironmentSpec{FormatVersion: 1, Size: "small", Repositories: []machines.EnvironmentRepo{{URL: "https://github.com/acme/app.git", Branch: "main"}}}
	env, err := store.CreateEnvironment(ctx, machines.Environment{ProjectID: proj.ID, Name: proj.Name, Spec: spec}, "system", "default")
	if err != nil {
		t.Fatal(err)
	}
	if env.CurrentVersion != 1 || env.Source != "app" || env.WorkspaceID != db.DefaultWorkspaceID || len(env.Spec.Repositories) != 1 {
		t.Fatalf("env: %+v", env)
	}
	if _, err := store.CreateEnvironment(ctx, machines.Environment{ProjectID: proj.ID, Name: "dup", Spec: spec}, "", ""); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("second env for a project: %v", err)
	}
	if info, _ := store.GetProjectRepoInfo(ctx, proj.ID); info.EnvironmentID != env.ID {
		t.Fatalf("project not linked: %+v", info)
	}

	spec2 := spec
	spec2.Prebuild.Enabled = true
	spec2.Repositories = []machines.EnvironmentRepo{{URL: "https://github.com/acme/app.git", Branch: "main", Source: "repo", SourceRef: "abc"}}
	env2, err := store.AddEnvironmentVersion(ctx, env.ID, 1, spec2, "repo", "repo@abc", "synced")
	if err != nil || env2.CurrentVersion != 2 || !env2.PrebuildEnabled || env2.Source != "repo" || env2.Spec.Repositories[0].SourceRef != "abc" {
		t.Fatalf("v2: %+v %v", env2, err)
	}
	if _, err := store.AddEnvironmentVersion(ctx, env.ID, 1, spec, "app", "u", "stale"); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := store.AddEnvironmentVersion(ctx, "missing", 1, spec, "app", "u", ""); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("missing env: %v", err)
	}
	vs, err := store.ListEnvironmentVersions(ctx, env.ID)
	if err != nil || len(vs) != 2 || vs[0].Version != 2 || vs[0].Author != "repo@abc" || vs[1].Note != "default" {
		t.Fatalf("versions: %+v %v", vs, err)
	}
	if v1, err := store.GetEnvironmentVersion(ctx, env.ID, 1); err != nil || v1.Spec.Prebuild.Enabled {
		t.Fatalf("v1: %+v %v", v1, err)
	}
	enabled, err := store.ListPrebuildEnabledEnvironments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range enabled {
		found = found || e.ID == env.ID
	}
	if !found {
		t.Fatal("prebuild-enabled env not listed")
	}

	// Prebuilds: queued → building → ready (current) ; a second ready supersedes it; a failed
	// one leaves the current alone; test-lane builds never become current.
	in := machines.PrebuildInputs{BaseImage: "img", BaseImageID: "sha256:1", EnvVersion: 2, DiskTier: "64", Size: "small", Provider: "docker"}
	p1, err := store.InsertPrebuild(ctx, machines.Prebuild{EnvironmentID: env.ID, EnvVersion: 2, BuildKey: "k1", Provider: "docker", SizeTier: "64", Inputs: in})
	if err != nil || p1.Status != machines.PrebuildQueued || p1.Trigger != "manual" {
		t.Fatalf("insert: %+v %v", p1, err)
	}
	if got, err := store.FindActivePrebuild(ctx, env.ID, "k1", false); err != nil || got.ID != p1.ID {
		t.Fatalf("find queued: %+v %v", got, err)
	}
	if _, err := store.FindActivePrebuild(ctx, env.ID, "k1", true); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a real-lane build must not dedupe a test build: %v", err)
	}
	if err := store.MarkPrebuildBuilding(ctx, p1.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPrebuildBuilding(ctx, p1.ID); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("double start: %v", err)
	}
	if err := store.UpdatePrebuildLog(ctx, p1.ID, "line 1\n"); err != nil {
		t.Fatal(err)
	}
	p1, err = store.FinishPrebuild(ctx, p1.ID, machines.PrebuildReady, "galaxia/prebuild:a", "line 1\nline 2\n", "", 1234, true)
	if err != nil || !p1.IsCurrent || p1.NativeRef != "galaxia/prebuild:a" || p1.Log != "line 1\nline 2\n" || p1.DurationMS != 1234 || p1.StartedAt == nil || p1.CompletedAt == nil {
		t.Fatalf("finish p1: %+v %v", p1, err)
	}

	p2, _ := store.InsertPrebuild(ctx, machines.Prebuild{EnvironmentID: env.ID, EnvVersion: 2, BuildKey: "k2", Provider: "docker", SizeTier: "64", Inputs: in, Trigger: "hourly"})
	p2, err = store.FinishPrebuild(ctx, p2.ID, machines.PrebuildFailed, "", "boom", "boom", 10, true)
	if err != nil || p2.IsCurrent || p2.Status != machines.PrebuildFailed {
		t.Fatalf("failed p2: %+v %v", p2, err)
	}
	in.Test = true
	pt, _ := store.InsertPrebuild(ctx, machines.Prebuild{EnvironmentID: env.ID, EnvVersion: 2, BuildKey: "k3", Provider: "docker", SizeTier: "64", Inputs: in})
	pt, err = store.FinishPrebuild(ctx, pt.ID, machines.PrebuildTest, "galaxia/prebuild:t", "", "", 10, false)
	if err != nil || pt.IsCurrent || !pt.Inputs.Test {
		t.Fatalf("test lane: %+v %v", pt, err)
	}
	if got, err := store.FindActivePrebuild(ctx, env.ID, "k3", true); err != nil || got.ID != pt.ID {
		t.Fatalf("finished test build dedupes test lane: %+v %v", got, err)
	}
	cur, err := store.ListCurrentPrebuilds(ctx, env.ID)
	if err != nil || len(cur) != 1 || cur[0].ID != p1.ID || cur[0].Log != "" {
		t.Fatalf("current after failure/test: %+v %v", cur, err)
	}

	in.Test = false
	p3, _ := store.InsertPrebuild(ctx, machines.Prebuild{EnvironmentID: env.ID, EnvVersion: 2, BuildKey: "k4", Provider: "docker", SizeTier: "64", Inputs: in})
	if _, err := store.FinishPrebuild(ctx, p3.ID, machines.PrebuildReady, "galaxia/prebuild:b", "", "", 10, true); err != nil {
		t.Fatal(err)
	}
	cur, _ = store.ListCurrentPrebuilds(ctx, env.ID)
	if len(cur) != 1 || cur[0].ID != p3.ID {
		t.Fatalf("current after rebuild: %+v", cur)
	}
	if old, _ := store.GetPrebuild(ctx, p1.ID); old.IsCurrent || old.Status != machines.PrebuildSuperseded {
		t.Fatalf("p1 should be superseded: %+v", old)
	}
	// Another tier is independent.
	p4, _ := store.InsertPrebuild(ctx, machines.Prebuild{EnvironmentID: env.ID, EnvVersion: 2, BuildKey: "k5", Provider: "docker", SizeTier: "128", Inputs: in})
	_, _ = store.FinishPrebuild(ctx, p4.ID, machines.PrebuildReady, "galaxia/prebuild:c", "", "", 10, true)
	if cur, _ = store.ListCurrentPrebuilds(ctx, env.ID); len(cur) != 2 {
		t.Fatalf("two tiers current: %+v", cur)
	}
	list, err := store.ListPrebuilds(ctx, env.ID, 10)
	if err != nil || len(list) != 5 || list[0].ID != p4.ID || list[0].Log != "" {
		t.Fatalf("list: %d %v", len(list), err)
	}

	// Superseded / test builds with a snapshot are prunable; current ones never are.
	prunable, err := store.ListPrunablePrebuilds(ctx, env.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, p := range prunable {
		ids[p.ID] = true
	}
	if !ids[p1.ID] || !ids[pt.ID] || ids[p3.ID] || ids[p4.ID] || ids[p2.ID] {
		t.Fatalf("prunable: %+v", prunable)
	}
	if err := store.ClearPrebuildNativeRef(ctx, p1.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearPrebuildNativeRef(ctx, p3.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetPrebuild(ctx, p1.ID); got.NativeRef != "" {
		t.Fatalf("p1 ref not cleared: %+v", got)
	}
	if got, _ := store.GetPrebuild(ctx, p3.ID); got.NativeRef == "" {
		t.Fatal("a current prebuild's snapshot must never be cleared")
	}

	// Stale queued builds from a previous process are failed on start.
	p5, _ := store.InsertPrebuild(ctx, machines.Prebuild{EnvironmentID: env.ID, EnvVersion: 2, BuildKey: "k6", Provider: "docker", SizeTier: "64", Inputs: in})
	if n, err := store.FailStalePrebuilds(ctx, "restarted"); err != nil || n < 1 {
		t.Fatalf("fail stale: %d %v", n, err)
	}
	if got, _ := store.GetPrebuild(ctx, p5.ID); got.Status != machines.PrebuildFailed || got.Error != "restarted" {
		t.Fatalf("stale: %+v", got)
	}
}

func TestCheckpointRows(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	machineID := "m-w3-" + uuid.NewString()[:8]
	if _, err := store.Pool().Exec(ctx, `INSERT INTO machines (id, workspace_id, name, provider) VALUES ($1, $2, $3, 'docker')`,
		machineID, db.DefaultWorkspaceID, "checkpoint test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM machines WHERE id = $1`, machineID)
	})

	if _, err := store.LatestCommittedCheckpoint(ctx, machineID, machines.CheckpointPortable); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no checkpoints yet: %v", err)
	}
	base := time.Now().UTC().Add(-time.Minute)
	cp1, err := store.InsertCheckpoint(ctx, machines.Checkpoint{MachineID: machineID, Generation: 1, Reason: "idle", CreatedAt: base})
	if err != nil || cp1.Status != db.CheckpointPending || cp1.Kind != machines.CheckpointPortable {
		t.Fatalf("insert: %+v %v", cp1, err)
	}
	if err := store.UpdateCheckpointStatus(ctx, cp1.ID, db.CheckpointCommitted, "", 1024, 3, "checkpoints/x/1.json", "h1"); err != nil {
		t.Fatal(err)
	}
	cp2, _ := store.InsertCheckpoint(ctx, machines.Checkpoint{MachineID: machineID, Generation: 2, Reason: "manual", CreatedAt: base.Add(30 * time.Second)})
	if err := store.UpdateCheckpointStatus(ctx, cp2.ID, db.CheckpointFailed, "too big", 0, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	native, _ := store.InsertCheckpoint(ctx, machines.Checkpoint{MachineID: machineID, Kind: machines.CheckpointNative, NativeRef: "snap", Status: db.CheckpointCommitted, CreatedAt: base.Add(40 * time.Second)})

	latest, err := store.LatestCommittedCheckpoint(ctx, machineID, machines.CheckpointPortable)
	if err != nil || latest.ID != cp1.ID || latest.ContentHash != "h1" || latest.SizeBytes != 1024 || latest.FileCount != 3 || latest.ManifestKey != "checkpoints/x/1.json" {
		t.Fatalf("latest portable: %+v %v", latest, err)
	}
	if n, _ := store.LatestCommittedCheckpoint(ctx, machineID, machines.CheckpointNative); n.ID != native.ID {
		t.Fatalf("latest native: %+v", n)
	}
	list, err := store.ListCheckpoints(ctx, machineID, 10)
	if err != nil || len(list) != 3 || list[0].ID != native.ID || list[1].ID != cp2.ID || list[1].Error != "too big" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if got, err := store.GetCheckpoint(ctx, cp2.ID); err != nil || got.Status != db.CheckpointFailed {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := store.GetCheckpoint(ctx, "nope"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("get missing: %v", err)
	}
	if err := store.UpdateCheckpointStatus(ctx, "nope", "committed", "", 0, 0, "", ""); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}
