package turn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

type stubDriveSyncer struct {
	pulls  []string
	pushes []string
	bidir  []string
	clears []bool
}

func (s *stubDriveSyncer) SyncSandboxPull(_ context.Context, _ target.ExecutionTarget, _, _, captainID string) (int, error) {
	s.pulls = append(s.pulls, captainID)
	return 1, nil
}

func (s *stubDriveSyncer) SyncSandboxPush(_ context.Context, _ target.ExecutionTarget, _, _, captainID, _, _ string) (int, error) {
	s.pushes = append(s.pushes, captainID)
	return 1, nil
}

func (s *stubDriveSyncer) SyncSandboxBidirectional(_ context.Context, _ target.ExecutionTarget, _, _, captainID, _, _ string) (int, int, error) {
	s.bidir = append(s.bidir, captainID)
	return 1, 1, nil
}

func (s *stubDriveSyncer) ClearDisallowedSandboxDrive(_ context.Context, _ target.ExecutionTarget, _ string, hasDisallowed bool) (bool, error) {
	s.clears = append(s.clears, hasDisallowed)
	return true, nil
}

type threadLookupStore struct {
	Store
	threads map[string]protocol.Thread
}

func (s *threadLookupStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	th, ok := s.threads[id]
	if !ok {
		return protocol.Thread{}, db.ErrNotFound
	}
	return th, nil
}

// Finding #6: Never sync a private captain's Drive into a crew thread (or side thread)
// shared more widely than the captain itself.
func TestDriveCaptainForSyncPrivateCaptainVisibility(t *testing.T) {
	store := &threadLookupStore{
		threads: map[string]protocol.Thread{
			"cap-priv-owner": {
				ID: "cap-priv-owner", WorkspaceID: "ws-1", IsCaptain: true,
				Visibility: "private", CreatedByUserID: "alice",
			},
			"cap-priv-shared": {
				ID: "cap-priv-shared", WorkspaceID: "ws-1", IsCaptain: true,
				Visibility: "private", CreatedByUserID: "alice", EditorUserIDs: []string{"bob"},
			},
			"cap-ws": {
				ID: "cap-ws", WorkspaceID: "ws-1", IsCaptain: true,
				Visibility: "workspace", CreatedByUserID: "alice",
			},
			"crew-ws-of-priv": {
				ID: "crew-ws-of-priv", WorkspaceID: "ws-1", CaptainID: "cap-priv-owner",
				Visibility: "workspace", CreatedByUserID: "alice",
			},
			"crew-priv-extra-editor": {
				ID: "crew-priv-extra-editor", WorkspaceID: "ws-1", CaptainID: "cap-priv-owner",
				Visibility: "private", CreatedByUserID: "alice", EditorUserIDs: []string{"bob"},
			},
			"crew-priv-other-creator": {
				ID: "crew-priv-other-creator", WorkspaceID: "ws-1", CaptainID: "cap-priv-owner",
				Visibility: "private", CreatedByUserID: "bob",
			},
			"crew-priv-owner-only": {
				ID: "crew-priv-owner-only", WorkspaceID: "ws-1", CaptainID: "cap-priv-owner",
				Visibility: "private", CreatedByUserID: "alice",
			},
			"crew-priv-subset": {
				ID: "crew-priv-subset", WorkspaceID: "ws-1", CaptainID: "cap-priv-shared",
				Visibility: "private", CreatedByUserID: "bob", EditorUserIDs: []string{"alice"},
			},
			"crew-priv-superset": {
				ID: "crew-priv-superset", WorkspaceID: "ws-1", CaptainID: "cap-priv-shared",
				Visibility: "private", CreatedByUserID: "bob", EditorUserIDs: []string{"alice", "charlie"},
			},
			"crew-ws-of-ws": {
				ID: "crew-ws-of-ws", WorkspaceID: "ws-1", CaptainID: "cap-ws",
				Visibility: "workspace", CreatedByUserID: "bob",
			},
			"side-of-ws-crew": {
				ID: "side-of-ws-crew", WorkspaceID: "ws-1", ParentThreadID: "crew-ws-of-priv",
				Visibility: "private", CreatedByUserID: "alice",
			},
			"side-of-priv-crew": {
				ID: "side-of-priv-crew", WorkspaceID: "ws-1", ParentThreadID: "crew-priv-owner-only",
				Visibility: "private", CreatedByUserID: "alice",
			},
		},
	}

	coord := &Coordinator{store: store}
	syncer := &stubDriveSyncer{}
	coord.SetDriveSyncer(syncer)
	execTgt := target.NewLocalTarget(t.TempDir(), "", nil)
	cl := &cloudLaunch{exec: execTgt, root: t.TempDir()}

	cases := []struct {
		threadID string
		wantCap  string
		wantOK   bool
	}{
		{"cap-priv-owner", "cap-priv-owner", true},
		{"crew-ws-of-priv", "", false},
		{"crew-priv-extra-editor", "", false},
		{"crew-priv-other-creator", "", false},
		{"crew-priv-owner-only", "cap-priv-owner", true},
		{"crew-priv-subset", "cap-priv-shared", true},
		{"crew-priv-superset", "", false},
		{"crew-ws-of-ws", "cap-ws", true},
		{"side-of-ws-crew", "", false},
		{"side-of-priv-crew", "cap-priv-owner", true},
	}

	ctx := context.Background()
	for _, tc := range cases {
		th := store.threads[tc.threadID]
		gotCap, gotOK := coord.driveCaptainForSync(ctx, th)
		if gotOK != tc.wantOK || gotCap != tc.wantCap {
			t.Fatalf("driveCaptainForSync(%s) = (%q, %v); want (%q, %v)", tc.threadID, gotCap, gotOK, tc.wantCap, tc.wantOK)
		}
		beforePulls := len(syncer.pulls)
		beforeBidir := len(syncer.bidir)
		beforePushes := len(syncer.pushes)
		beforeClears := len(syncer.clears)
		_ = coord.pullCloudDrive(ctx, cl, th)
		coord.syncCloudDriveTurnEnd(cl, th)
		coord.saveCloudDriveBeforeKill(ctx, execTgt, th)

		wantDelta := 0
		wantClearDelta := 2 // pullCloudDrive + syncCloudDriveTurnEnd both purge disallowed mirrors
		if tc.wantOK {
			wantDelta = 1
			wantClearDelta = 0
		}
		if len(syncer.pulls)-beforePulls != wantDelta || len(syncer.bidir)-beforeBidir != wantDelta || len(syncer.pushes)-beforePushes != wantDelta || len(syncer.clears)-beforeClears != wantClearDelta {
			t.Fatalf("thread %s: sync counts mismatch (wantDelta=%d wantClearDelta=%d): pulls=%d bidir=%d pushes=%d clears=%d",
				tc.threadID, wantDelta, wantClearDelta, len(syncer.pulls)-beforePulls, len(syncer.bidir)-beforeBidir, len(syncer.pushes)-beforePushes, len(syncer.clears)-beforeClears)
		}
	}
}

// Finding #7: syncCloudDriveTurnEnd reloads fresh thread metadata from DB so mid-turn
// reassignment or detachment never publishes files to the stale captain.
func TestSyncCloudDriveTurnEndReloadsFreshThread(t *testing.T) {
	store := &threadLookupStore{
		threads: map[string]protocol.Thread{
			"cap-a": {ID: "cap-a", WorkspaceID: "ws-1", IsCaptain: true, Visibility: "workspace", CreatedByUserID: "alice"},
			"cap-b": {ID: "cap-b", WorkspaceID: "ws-1", IsCaptain: true, Visibility: "workspace", CreatedByUserID: "alice"},
			"crew":  {ID: "crew", WorkspaceID: "ws-1", CaptainID: "cap-a", Visibility: "workspace", CreatedByUserID: "alice"},
		},
	}
	coord := &Coordinator{store: store}
	syncer := &stubDriveSyncer{}
	coord.SetDriveSyncer(syncer)
	cl := &cloudLaunch{exec: target.NewLocalTarget(t.TempDir(), "", nil), root: t.TempDir()}

	staleAtTurnStart := store.threads["crew"]

	// Mid-turn, crew is detached from cap-a (standalone).
	detached := staleAtTurnStart
	detached.CaptainID = ""
	store.threads["crew"] = detached
	coord.syncCloudDriveTurnEnd(cl, staleAtTurnStart)
	if len(syncer.bidir) != 0 {
		t.Fatalf("expected detached thread not to sync to stale cap-a, got %v", syncer.bidir)
	}

	// Mid-turn, crew is reassigned to cap-b -> turn end uses cap-b (and manifest CaptainID binding inside Drive refuses stale cap-a files).
	reassigned := staleAtTurnStart
	reassigned.CaptainID = "cap-b"
	store.threads["crew"] = reassigned
	coord.syncCloudDriveTurnEnd(cl, staleAtTurnStart)
	if len(syncer.bidir) != 1 || syncer.bidir[0] != "cap-b" {
		t.Fatalf("expected reloaded captain cap-b, got %v", syncer.bidir)
	}
}

// TON-274: When a captain's visibility tightens (e.g. workspace -> private) while a wider-visibility
// crew sandbox was paused/offline, the next pullCloudDrive (and any active turn's syncCloudDriveTurnEnd)
// must clear /workspace/.drive instead of returning early and leaving private Drive files readable,
// while preserving local .drive files in standalone threads that never bound a captain.
func TestPullCloudDriveClearsMirrorWhenCaptainVisibilityTightened(t *testing.T) {
	dsn := testdb.DSN(t)
	ctx := context.Background()
	sqlDB, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(sqlDB.Close)
	if err := sqlDB.Migrate(ctx); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}
	if err := sqlDB.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	driveSvc := drive.NewService(sqlDB, blobs, drive.Options{})

	ws, err := sqlDB.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-274 Turn WS",
		Slug: "ton274-turn-" + strings.ToLower(t.Name()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	alice, err := sqlDB.CreateUser(ctx, protocol.User{
		WorkspaceID: ws.ID,
		Email:       "alice-ton274@turn.test",
		Name:        "Alice",
		Role:        "owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	capThread, err := sqlDB.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain",
		IsCaptain: true, Visibility: "workspace", CreatedByUserID: alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := driveSvc.PutFile(ctx, drive.PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: "secret.txt",
		Author: db.DriveAuthor{Kind: "user", ID: alice.ID, Name: "Alice"},
		Body:   strings.NewReader("top-secret-drive-data"),
	}); err != nil {
		t.Fatal(err)
	}

	crewThread := protocol.Thread{
		ID: "crew-ws", WorkspaceID: ws.ID, CaptainID: capThread.ID,
		Visibility: "workspace", CreatedByUserID: alice.ID,
	}
	standaloneThread := protocol.Thread{
		ID: "standalone-1", WorkspaceID: ws.ID,
		Visibility: "workspace", CreatedByUserID: alice.ID,
	}
	store := &threadLookupStore{
		threads: map[string]protocol.Thread{
			capThread.ID:        capThread,
			crewThread.ID:       crewThread,
			standaloneThread.ID: standaloneThread,
		},
	}
	coord := &Coordinator{store: store}
	coord.SetDriveSyncer(driveSvc)

	sbRoot := t.TempDir()
	driveDir := filepath.Join(sbRoot, drive.SandboxDriveDirName)
	cl := &cloudLaunch{exec: target.NewLocalTarget(sbRoot, "", nil), root: sbRoot}

	// 1. Initially captain is workspace-visible: pullCloudDrive populates /workspace/.drive/secret.txt.
	if err := coord.pullCloudDrive(ctx, cl, crewThread); err != nil {
		t.Fatalf("initial pullCloudDrive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(driveDir, "secret.txt")); err != nil {
		t.Fatalf("expected secret.txt synced on initial pull: %v", err)
	}

	// 2. Captain switches to private while paused sandbox holds both synced secret.txt and an
	// unsaved local draft: pullCloudDrive MUST purge secret.txt + manifest and preserve offline-draft.md
	// in a sibling .drive-unsaved-* quarantine directory (TON-274, YM-253-2).
	if err := os.WriteFile(filepath.Join(driveDir, "offline-draft.md"), []byte("unsaved-offline-work"), 0o600); err != nil {
		t.Fatal(err)
	}
	privateCap := capThread
	privateCap.Visibility = "private"
	store.threads[capThread.ID] = privateCap

	if err := coord.pullCloudDrive(ctx, cl, crewThread); err != nil {
		t.Fatalf("pullCloudDrive after visibility tighten: %v", err)
	}
	if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected pullCloudDrive to clear /workspace/.drive after captain became private; got %d entries err=%v", len(entries), err)
	}
	qDirs, err := filepath.Glob(filepath.Join(sbRoot, ".drive-unsaved-*"))
	if err != nil || len(qDirs) != 1 {
		t.Fatalf("expected 1 quarantine dir for offline-draft.md, got %v err=%v", qDirs, err)
	}
	if _, err := os.Stat(filepath.Join(qDirs[0], "secret.txt")); !os.IsNotExist(err) {
		t.Fatalf("clean mirrored secret.txt must not be kept in quarantine: err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(qDirs[0], "offline-draft.md")); err != nil || string(got) != "unsaved-offline-work" {
		t.Fatalf("unsaved offline-draft.md must be preserved in quarantine: err=%v got=%q", err, string(got))
	}

	// 3. Turn-end sync after captain tightens mid-turn MUST also clear /workspace/.drive.
	store.threads[capThread.ID] = capThread
	if err := coord.pullCloudDrive(ctx, cl, crewThread); err != nil {
		t.Fatalf("re-pull while workspace: %v", err)
	}
	store.threads[capThread.ID] = privateCap
	coord.syncCloudDriveTurnEnd(cl, crewThread)
	if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected syncCloudDriveTurnEnd to clear /workspace/.drive after captain became private mid-turn; got %d entries err=%v", len(entries), err)
	}

	// 4. Standalone thread with local files in .drive (no captain manifest) MUST NOT be cleared.
	sbStandalone := t.TempDir()
	standaloneDir := filepath.Join(sbStandalone, drive.SandboxDriveDirName)
	if err := os.MkdirAll(standaloneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localFile := filepath.Join(standaloneDir, "local-notes.txt")
	if err := os.WriteFile(localFile, []byte("keep-standalone"), 0o600); err != nil {
		t.Fatal(err)
	}
	clStandalone := &cloudLaunch{exec: target.NewLocalTarget(sbStandalone, "", nil), root: sbStandalone}
	if err := coord.pullCloudDrive(ctx, clStandalone, standaloneThread); err != nil {
		t.Fatalf("pullCloudDrive standalone: %v", err)
	}
	if got, err := os.ReadFile(localFile); err != nil || string(got) != "keep-standalone" {
		t.Fatalf("standalone .drive file must be preserved: err=%v got=%q", err, string(got))
	}
}
