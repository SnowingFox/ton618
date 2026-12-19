package turn

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type stubDriveSyncer struct {
	pulls  []string
	pushes []string
	bidir  []string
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
		_ = coord.pullCloudDrive(ctx, cl, th)
		coord.syncCloudDriveTurnEnd(cl, th)
		coord.saveCloudDriveBeforeKill(ctx, execTgt, th)

		wantDelta := 0
		if tc.wantOK {
			wantDelta = 1
		}
		if len(syncer.pulls)-beforePulls != wantDelta || len(syncer.bidir)-beforeBidir != wantDelta || len(syncer.pushes)-beforePushes != wantDelta {
			t.Fatalf("thread %s: sync counts mismatch (wantDelta=%d): pulls=%d bidir=%d pushes=%d",
				tc.threadID, wantDelta, len(syncer.pulls)-beforePulls, len(syncer.bidir)-beforeBidir, len(syncer.pushes)-beforePushes)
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
