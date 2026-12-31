package sandbox_test

import (
	"context"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The page gets what a save knows as fields, and never has to read it out of a sentence (TON-639).
func TestWhatASaveKnowsIsInFields(t *testing.T) {
	for name, tc := range map[string]struct {
		pushed sandbox.Pushed
		left   []string
		want   string
	}{
		"all":            {sandbox.PushedAll, nil, "all"},
		"all but a file": {sandbox.PushedAll, []string{".env"}, "all"},
		"not":            {sandbox.PushedNot, nil, "not"},
		"unknown":        {sandbox.PushedUnknown, nil, "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			e, sv, _, r := newFailingSaves(t, nil)
			sv.works()
			e.svc.SetWorkSaver(leftSaver{&lookingSaver{countingSaver: sv, found: tc.pushed}, tc.left})
			e.idle(r.ID)
			e.svc.Reconcile(context.Background())
			v := e.svc.View(e.get(r.ID))
			if v.Pushed != tc.want || !slices.Equal(v.Files, tc.left) || v.SaveReason != onlyYou || v.StateReason != protocol.CloudStateWaits {
				t.Errorf("%q, files %v, %q, %s", v.Pushed, v.Files, v.SaveReason, v.StateReason)
			}
		})
	}
}

type leftSaver struct {
	*lookingSaver
	left []string
}

func (o leftSaver) SaveWork(ctx context.Context, st *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	_, _ = o.countingSaver.SaveWork(ctx, st, thread)
	return sandbox.SavedWork{}, sandbox.WaitsForPerson(onlyYou, o.found, o.left)
}

// A server from before this writes only the error. Then nothing is known, and what an earlier look said isn't repeated.
func TestAnOlderServersErrorHasNoFields(t *testing.T) {
	e, _, _, r := allWasPushed(t)
	if v := e.svc.View(e.get(r.ID)); v.Pushed != "all" {
		t.Fatalf("setup: %q", v.Pushed)
	}
	e.sql(`UPDATE cloud_sandboxes SET error = 'Work in it isn''t pushed. '||$2 WHERE id = $1`, r.ID, onlyYou)
	if v := e.svc.View(e.get(r.ID)); v.Pushed != "" || v.SaveReason != "" || v.Files != nil {
		t.Errorf("the page reads %q, %v, %q", v.Pushed, v.Files, v.SaveReason)
	}
}

// Everything was pushed when somebody last looked. The remote can have lost it since, so without a look of its person the sandbox stays.
func TestPushedWorkThatNobodyWasToldAboutStays(t *testing.T) {
	e, _, d, r := allWasPushed(t)
	e.sql(`UPDATE cloud_sandboxes SET warned_at = NULL WHERE id = $1`, r.ID)
	e.setDate(r.ID, "-20 days")
	passes(e.svc, 4)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) == "" {
		t.Errorf("it is %s", got.State)
	}
}

// A push at the end of a later turn that leaves something open says so at once. The problem, its number and its warning stay (TON-640).
func TestWorkLeftAfterEverythingWasPushed(t *testing.T) {
	e, _, _, r := allWasPushed(t)
	before := e.get(r.ID)
	e.svc.NoteWorkLeft(context.Background(), r.ID, before.UseCount-1) // of an earlier use
	if v := e.svc.View(e.get(r.ID)); v.Pushed != "all" {
		t.Errorf("an old push says %q", v.Pushed)
	}
	e.svc.NoteWorkLeft(context.Background(), r.ID, before.UseCount)
	got := e.get(r.ID)
	if v := e.svc.View(got); v.Pushed != "not" || v.StateReason != protocol.CloudStateWaits {
		t.Errorf("the page reads %q, %s", v.Pushed, v.StateReason)
	}
	if got.Error != before.Error || got.SaveFailure != before.SaveFailure || (got.WarnedAt == nil) != (before.WarnedAt == nil) || got.UseCount != before.UseCount {
		t.Errorf("it is another problem now: %q %d %v, was %q %d %v", got.Error, got.SaveFailure, got.WarnedAt, before.Error, before.SaveFailure, before.WarnedAt)
	}
}

// The disk is what the provider says, also for a sandbox whose row has the size that was asked for.
func TestTheDiskIsWhatTheProviderSays(t *testing.T) {
	e, _, _, r := newFailingSaves(t, nil)
	real := e.get(r.ID).DiskMB
	e.sql(`UPDATE cloud_sandboxes SET disk_mb = $2 WHERE id = $1`, r.ID, 2*real)
	before := e.get(r.ID)
	e.svc.Reconcile(context.Background())
	if got := e.get(r.ID); real <= 0 || got.DiskMB != real || got.State != before.State || got.UseCount != before.UseCount || !got.KeepUntil.Equal(*before.KeepUntil) {
		t.Errorf("the disk is %d, want %d; %s", got.DiskMB, real, got.State)
	}
}
