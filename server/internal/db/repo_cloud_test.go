package db_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type testSealer struct{}

func (testSealer) Seal(p, aad []byte) ([]byte, error) {
	out := append([]byte("sealed:"+string(aad)+":"), p...)
	return out, nil
}
func (testSealer) Open(s, aad []byte) ([]byte, error) {
	prefix := "sealed:" + string(aad) + ":"
	if len(s) < len(prefix) || string(s[:len(prefix)]) != prefix {
		return nil, errors.New("bad aad")
	}
	return s[len(prefix):], nil
}

func TestCloudServicesSealedKeyAndOrder(t *testing.T) {
	store := openIssuesTestStore(t)
	store.SetSecretSealer(testSealer{})
	ctx := context.Background()
	suffix := uuid.NewString()[:6]
	a := db.CloudServiceRow{ID: "svc_a" + suffix, Name: "a-" + suffix, Provider: "e2b", Enabled: true, Priority: 5, APIKey: "e2b_secret_key_aaaa", Source: "db"}
	b := db.CloudServiceRow{ID: "svc_b" + suffix, Name: "b-" + suffix, Provider: "e2b", Enabled: true, Priority: 6, APIKey: "e2b_secret_key_bbbb", Source: "db"}
	for _, s := range []db.CloudServiceRow{a, b} {
		got, err := store.UpsertCloudService(ctx, s, false)
		if err != nil {
			t.Fatalf("UpsertCloudService: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteCloudService(context.Background(), got.ID) })
		if got.APIKey != s.APIKey || got.APIKeyHint != "…"+s.APIKey[len(s.APIKey)-4:] {
			t.Fatalf("key round trip: %+v", got)
		}
	}
	var plain string
	if err := store.Pool().QueryRow(ctx, `SELECT api_key FROM cloud_services WHERE id = $1`, a.ID).Scan(&plain); err != nil || plain != "" {
		t.Fatalf("plaintext column must be empty with a sealer, got %q (%v)", plain, err)
	}
	// PATCH without a key keeps it.
	a.Name = "a2-" + suffix
	a.APIKey = ""
	got, err := store.UpsertCloudService(ctx, a, true)
	if err != nil || got.APIKey != "e2b_secret_key_aaaa" || got.Name != a.Name {
		t.Fatalf("keep key on patch: %+v %v", got, err)
	}
	// Duplicate name per provider conflicts.
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{ID: "svc_c" + suffix, Name: b.Name, Provider: "e2b"}, false); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("duplicate name: want ErrConflict, got %v", err)
	}
	if err := store.ReorderCloudServices(ctx, []string{b.ID, a.ID}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	ga, _ := store.GetCloudService(ctx, a.ID)
	gb, _ := store.GetCloudService(ctx, b.ID)
	if !(gb.Priority < ga.Priority) {
		t.Fatalf("reorder: b should come first: a=%d b=%d", ga.Priority, gb.Priority)
	}
	open := time.Now().Add(time.Minute)
	if err := store.SetCloudServiceHealth(ctx, a.ID, db.CloudServiceHealthUpdate{Health: "unhealthy", Error: "down", CheckedAt: time.Now(), ConsecutiveFailures: 3, CircuitOpenUntil: &open}); err != nil {
		t.Fatalf("health: %v", err)
	}
	ga, _ = store.GetCloudService(ctx, a.ID)
	if ga.Health != "unhealthy" || ga.ConsecutiveFailures != 3 || ga.CircuitOpenUntil == nil {
		t.Fatalf("health not stored: %+v", ga)
	}
}

func TestCloudSandboxLifecycleRows(t *testing.T) {
	store := openIssuesTestStore(t)
	store.SetSecretSealer(testSealer{})
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "cloud " + suffix, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	id := "sbx_t" + suffix
	req := "req_t" + suffix
	row, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: id, RequestID: req, WorkspaceID: db.DefaultWorkspaceID, OwnerUserID: "", ThreadID: th.ID, Kind: "thread", Size: "large",
	}, db.CloudEventRow{Type: protocol.CloudEventRequested, ToState: "requested", ActorKind: protocol.CloudActorTurn, TurnID: "trn1"})
	if err != nil {
		t.Fatalf("CreateCloudSandbox: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	if row.State != protocol.CloudSandboxRequested || row.ThreadCode == "" {
		t.Fatalf("created row: %+v", row)
	}
	// A second live sandbox for the same thread is refused.
	if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{ID: id + "x", RequestID: req + "x", WorkspaceID: db.DefaultWorkspaceID, ThreadID: th.ID}, db.CloudEventRow{}); !errors.Is(err, db.ErrCloudThreadBusy) {
		t.Fatalf("second live sandbox: want ErrCloudThreadBusy, got %v", err)
	}
	svc := "svc_x"
	tok := "envd-token-xyz"
	ref := "e2b-ref-1"
	now := time.Now()
	row, err = store.TransitionCloudSandbox(ctx, id, row.StateVersion, protocol.CloudSandboxRunning, db.CloudSandboxPatch{
		ServiceID: &svc, ProviderRef: &ref, AccessToken: &tok, StartedAt: &now, LastRunningAt: &now, BumpExecution: true,
	}, &db.CloudEventRow{Type: protocol.CloudEventCreated, ActorKind: protocol.CloudActorProvider, ProviderRequestID: "prov-1"})
	if err != nil {
		t.Fatalf("transition running: %v", err)
	}
	if row.AccessToken != tok || row.ExecutionSeq != 1 || row.ServiceID != svc {
		t.Fatalf("running row: %+v", row)
	}
	// Stale version conflicts.
	if _, err := store.TransitionCloudSandbox(ctx, id, row.StateVersion-1, protocol.CloudSandboxPaused, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudStateConflict) {
		t.Fatalf("stale version: want conflict, got %v", err)
	}
	if err := store.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: id, Type: protocol.CloudEventCreateAttemptFailed, Data: map[string]any{"error": "503"}}); err != nil {
		t.Fatalf("append event: %v", err)
	}
	evs, err := store.ListCloudSandboxEvents(ctx, id, 0, 50)
	if err != nil || len(evs) != 3 {
		t.Fatalf("events: %d %v", len(evs), err)
	}
	for _, e := range evs {
		if e.RequestID != req {
			t.Fatalf("event %s request id = %q, want %q", e.Type, e.RequestID, req)
		}
	}
	if evs[1].FromState != "requested" || evs[1].ToState != "running" || evs[1].ServiceID != svc || evs[1].ProviderRequestID != "prov-1" {
		t.Fatalf("created event: %+v", evs[1])
	}
	// Search by request id and by provider request id.
	for _, q := range []string{req, "prov-1", th.Code} {
		page, _, err := store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{Query: q})
		if err != nil || len(page) != 1 || page[0].ID != id {
			t.Fatalf("search %q: %d %v", q, len(page), err)
		}
	}
	n, err := store.CountRunningCloudSandboxes(ctx, db.DefaultWorkspaceID, "")
	if err != nil || n < 1 {
		t.Fatalf("count running: %d %v", n, err)
	}
	end := time.Now()
	reason := protocol.CloudEndRequest
	if _, err := store.TransitionCloudSandbox(ctx, id, -1, protocol.CloudSandboxKilled, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason},
		&db.CloudEventRow{Type: protocol.CloudEventKilled, Reason: reason}); err != nil {
		t.Fatalf("kill: %v", err)
	}
	// A new live sandbox for the thread is allowed once the old one ended.
	id2 := id + "b"
	if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{ID: id2, RequestID: req + "b", WorkspaceID: db.DefaultWorkspaceID, ThreadID: th.ID}, db.CloudEventRow{}); err != nil {
		t.Fatalf("new sandbox after kill: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id2)
	})
	live, err := store.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil || live.ID != id2 {
		t.Fatalf("live thread sandbox: %+v %v", live, err)
	}
	// Cursor paging.
	page1, next, err := store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: th.ID, Limit: 1})
	if err != nil || len(page1) != 1 || next == "" {
		t.Fatalf("page1: %d %q %v", len(page1), next, err)
	}
	page2, next2, err := store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: th.ID, Limit: 1, Cursor: next})
	if err != nil || len(page2) != 1 || page2[0].ID == page1[0].ID || next2 != "" {
		t.Fatalf("page2: %+v %q %v", page2, next2, err)
	}
}

func TestCloudSnapshotsGitKeyed(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	repo := "github.com/acme/web-" + suffix
	// Two projects on the same repo share snapshots.
	var projects []string
	for i, url := range []string{"https://github.com/acme/web-" + suffix + ".git", "git@github.com:acme/web-" + suffix + ".git"} {
		p, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, Name: fmt.Sprintf("snap-%s-%d", suffix, i),
			TargetID: db.DefaultLocalTargetID, Cwd: fmt.Sprintf("/tmp/snap-%s-%d", suffix, i), RepoURL: url})
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteProject(context.Background(), p.ID) })
		projects = append(projects, p.ID)
	}
	ids, err := store.ProjectIDsForRepo(ctx, db.DefaultWorkspaceID, repo)
	if err != nil || len(ids) != 2 {
		t.Fatalf("ProjectIDsForRepo: %v %v (want both projects)", ids, err)
	}

	main, err := store.EnsureCloudSnapshot(ctx, "snp_main"+suffix, db.DefaultWorkspaceID, repo, "main", true)
	if err != nil || main.Status != "none" || !main.IsDefaultBranch {
		t.Fatalf("ensure: %+v %v", main, err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_snapshots WHERE repo = $1`, repo)
	})
	if again, _ := store.EnsureCloudSnapshot(ctx, "snp_other"+suffix, db.DefaultWorkspaceID, repo, "main", true); again.ID != main.ID {
		t.Fatal("ensure must return the existing row for the key")
	}
	row, queued, err := store.QueueCloudSnapshotBuild(ctx, main.ID, projects[0], protocol.CloudTriggerFirstUse, "ada", protocol.Cause{})
	if err != nil || !queued || row.Status != "queued" {
		t.Fatalf("queue: %+v %v %v", row, queued, err)
	}
	if _, queued, _ := store.QueueCloudSnapshotBuild(ctx, main.ID, projects[1], protocol.CloudTriggerManual, "", protocol.Cause{}); queued {
		t.Fatal("second queue while queued must not report queued")
	}
	if ok, err := store.StartCloudSnapshotBuild(ctx, main.ID, "sbx_build1", time.Now()); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	if again, _ := store.StartCloudSnapshotBuild(ctx, main.ID, "sbx_build2", time.Now()); again {
		t.Fatal("start must be single-flight")
	}
	if _, queued, _ := store.QueueCloudSnapshotBuild(ctx, main.ID, projects[0], protocol.CloudTriggerLockfile, "", protocol.Cause{}); queued {
		t.Fatal("queue while building must not report queued")
	}
	pending, err := store.FinishCloudSnapshotBuild(ctx, main.ID, db.CloudSnapshotResult{OK: true, Provider: "e2b", ServiceID: "svc_a", SnapshotRef: "ref-1",
		SnapshotAt: time.Now(), FinishedAt: time.Now(), SourceCommit: "abc", OtherRepoCommits: map[string]string{"github.com/acme/lib": "def"}})
	if err != nil || pending != protocol.CloudTriggerLockfile {
		t.Fatalf("finish 1: pending=%q %v", pending, err)
	}
	row, _ = store.GetCloudSnapshot(ctx, main.ID)
	if row.SnapshotRef != "ref-1" || row.Status != "queued" || row.LastUsedAt == nil || row.OtherRepoCommits["github.com/acme/lib"] != "def" {
		t.Fatalf("after first build: %+v", row)
	}
	// Rebuild on another service: the old ref is queued for deletion there.
	_, _ = store.StartCloudSnapshotBuild(ctx, main.ID, "sbx_build3", time.Now())
	if _, err := store.FinishCloudSnapshotBuild(ctx, main.ID, db.CloudSnapshotResult{OK: true, Provider: "e2b", ServiceID: "svc_b", SnapshotRef: "ref-2", SnapshotAt: time.Now(), FinishedAt: time.Now()}); err != nil {
		t.Fatalf("finish 2: %v", err)
	}
	row, _ = store.GetCloudSnapshot(ctx, main.ID)
	if row.SnapshotRef != "ref-2" || len(row.PendingDeletes) != 1 || row.PendingDeletes[0].Ref != "ref-1" || row.PendingDeletes[0].ServiceID != "svc_a" {
		t.Fatalf("after second build: %+v", row)
	}
	// A failed build keeps the previous snapshot.
	_, _, _ = store.QueueCloudSnapshotBuild(ctx, main.ID, projects[0], protocol.CloudTriggerManual, "", protocol.Cause{})
	_, _ = store.StartCloudSnapshotBuild(ctx, main.ID, "sbx_build4", time.Now())
	if _, err := store.FinishCloudSnapshotBuild(ctx, main.ID, db.CloudSnapshotResult{OK: false, Error: "initialize failed", FinishedAt: time.Now()}); err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	row, _ = store.GetCloudSnapshot(ctx, main.ID)
	if row.Status != "failed" || row.SnapshotRef != "ref-2" || row.Error == "" {
		t.Fatalf("after failed build: %+v", row)
	}

	// Branch snapshot + listing order (default first).
	br, _ := store.EnsureCloudSnapshot(ctx, "snp_br"+suffix, db.DefaultWorkspaceID, repo, "feature", false)
	list, err := store.ListCloudSnapshotsForRepo(ctx, db.DefaultWorkspaceID, repo)
	if err != nil || len(list) != 2 || list[0].Branch != "main" {
		t.Fatalf("list: %+v %v", list, err)
	}
	// Missing: the service evicted it.
	if _, err := store.MarkCloudSnapshotMissing(ctx, br.ID, br.SnapshotRef, "evicted"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetCloudSnapshot(ctx, br.ID); got.Status != "missing" {
		t.Fatalf("missing: %+v", got)
	}
	// Expiry: unused before the cutoff → removed, refs moved to the delete queue.
	old := time.Now().Add(-15 * 24 * time.Hour)
	if err := store.TouchCloudSnapshot(ctx, main.ID, old); err != nil {
		t.Fatal(err)
	}
	exp, err := store.ListExpiredCloudSnapshots(ctx, time.Now().Add(-14*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range exp {
		if e.ID == main.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("unused snapshot not listed as expired")
	}
	if _, err := store.ExpireCloudSnapshot(ctx, main.ID); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if _, err := store.GetCloudSnapshot(ctx, main.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expired row must be removed: %v", err)
	}
	dels, err := store.ListOrphanSnapshotDeletes(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, d := range dels {
		if d.Ref == "ref-1" || d.Ref == "ref-2" {
			refs = append(refs, d.Ref)
			defer func(id int64) { _ = store.ResolveOrphanSnapshotDelete(context.Background(), id, true, "") }(d.ID)
		}
	}
	if len(refs) != 2 {
		t.Fatalf("expired refs to delete: %v", refs)
	}
}

// Nothing is saved between the check of a save and its write, and a refused save writes nothing (TON-444).
func TestSaveCloudServiceChecksAndWritesInOneStep(t *testing.T) {
	ctx, store := context.Background(), openTestDB(t)
	suffix := uuid.NewString()[:8]
	row := func(name string) db.CloudServiceRow {
		return db.CloudServiceRow{ID: "svc_" + name + suffix, Name: name + suffix, Provider: "fake", Enabled: true, Source: "admin"}
	}
	first, second := row("first"), row("second")
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = ANY($1)`, []string{first.ID, second.ID})
	})
	has := func(all []db.CloudServiceRow, id string) bool {
		return slices.ContainsFunc(all, func(r db.CloudServiceRow) bool { return r.ID == id })
	}
	done := make(chan error, 1)
	if _, err := store.SaveCloudService(ctx, first, false, func(all []db.CloudServiceRow) error {
		if has(all, first.ID) || has(all, second.ID) {
			t.Errorf("the check sees a service that isn't there yet")
		}
		go func() {
			_, err := store.SaveCloudService(ctx, second, false, func(all []db.CloudServiceRow) error {
				if !has(all, first.ID) {
					return errors.New("the second save doesn't see the first one")
				}
				return nil
			})
			done <- err
		}()
		select {
		case err := <-done:
			t.Errorf("the second save ended during the first one: %v", err)
			done <- err
		case <-time.After(300 * time.Millisecond):
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	no := errors.New("no")
	changed := first
	changed.Name = "changed" + suffix
	if _, err := store.SaveCloudService(ctx, changed, false, func([]db.CloudServiceRow) error { return no }); !errors.Is(err, no) {
		t.Errorf("a refused save: %v", err)
	}
	if got, err := store.GetCloudService(ctx, first.ID); err != nil || got.Name != first.Name {
		t.Errorf("a refused save wrote %q, %v", got.Name, err)
	}
}
