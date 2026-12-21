package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestWorkstreamTrackerHandoff(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	legacy, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: ws, CreatedByUserID: f.creator.ID, Visibility: "private", Title: "Legacy team",
		TargetID: "tgt-" + ws, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatal(err)
	}
	// This separate connection uses the previous generation's workspace-only projection.
	old, err := f.store.Pool().Acquire(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Release()
	assertUnpublished := func() {
		t.Helper()
		var rooms, trackers int
		err := old.QueryRow(f.ctx, `SELECT
			(SELECT count(*) FROM threads WHERE workspace_id=$1 AND captain_kind='workstream'),
			(SELECT count(*) FROM issues WHERE workspace_id=$1)`, ws).Scan(&rooms, &trackers)
		if err != nil || rooms != 1 || trackers != 0 {
			t.Fatalf("legacy projection got %d rooms and %d trackers before drain: %v", rooms, trackers, err)
		}
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	entered, drained, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	run := f.srv.PrepareWorkstreamTracking(ctx, func(ctx context.Context) error {
		close(entered)
		select {
		case <-drained:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	assertBlocked := func() {
		t.Helper()
		r := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]string{
			"name": "Pending team", "runOn": "target", "targetId": "tgt-" + ws,
		})
		if r.Code != http.StatusServiceUnavailable || r.Header().Get("Retry-After") == "" {
			t.Errorf("expected retryable creation during handoff, got %d", r.Code)
		}
		assertUnpublished()
	}
	assertBlocked() // Inherited listener can already be accepting requests.
	go func() { defer close(stopped); run() }()
	defer func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(3 * time.Second):
			t.Error("backfill did not stop")
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("never checked compatibility")
	}
	assertBlocked() // READY sent but old generation still draining.
	old.Release()
	close(drained)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if code, err := f.store.WorkstreamIssueCode(f.ctx, ws, legacy.ID); err == nil && code != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no legacy tracker after drain")
		}
		time.Sleep(10 * time.Millisecond)
	}
	room := privateRoom(t, f)
	if room.Issue == nil {
		t.Fatal("tracker not created atomically after drain")
	}
	if r := f.do(f.viewerTok, ws, "GET", "/api/issues/"+room.Issue.ID, nil); r.Code != 404 {
		t.Errorf("nonmember could read tracker after drain: %d", r.Code)
	}
}

func TestWorkstreamTrackingCancelledHandoff(t *testing.T) {
	f := newSharingFixture(t)
	ctx, cancel := context.WithCancel(f.ctx)
	run := f.srv.PrepareWorkstreamTracking(ctx, func(context.Context) error { return ctx.Err() })
	cancel()
	run()
	r := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/workstreams", map[string]string{
		"name": "Cancelled", "runOn": "target", "targetId": "tgt-" + f.teamWS.ID,
	})
	if r.Code != http.StatusServiceUnavailable {
		t.Fatalf("cancelled handoff opened tracker writes: %d", r.Code)
	}
}
