package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// A publication and a read-only side thread keep each other out, whoever comes first and on whichever server.
func TestPublishingAndSideThreadsKeepEachOtherOut(t *testing.T) {
	f := newMemberFixture(t)
	ctx := t.Context()
	side := db.CloudHold{SandboxID: f.sandbox, Server: "second", Number: 1, Holder: "tu-side", Side: true}
	main := db.CloudHold{SandboxID: f.sandbox, Server: "first", Number: 1, Holder: "tu-main"}

	number, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.TakeCloudHold(ctx, side, true); !errors.Is(err, db.ErrConflict) || !errors.Is(err, db.ErrCloudPublishing) {
		t.Errorf("a side thread gets in during a publication: %v", err)
	}
	if _, err := f.store.TakeCloudHold(ctx, main, true); err != nil {
		t.Errorf("an ordinary turn has to wait for a publication: %v", err)
	}
	if _, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute); !errors.Is(err, db.ErrConflict) {
		t.Errorf("two publications at once: %v", err)
	}
	if err := f.store.EndCloudPublish(ctx, f.sandbox, number-1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.TakeCloudHold(ctx, side, true); !errors.Is(err, db.ErrConflict) {
		t.Errorf("an older claim ended this one: %v", err)
	}
	if err := f.store.EndCloudPublish(ctx, f.sandbox, number); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.TakeCloudHold(ctx, side, true); err != nil {
		t.Fatalf("a side thread after the publication: %v", err)
	}
	if _, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute); !errors.Is(err, db.ErrConflict) {
		t.Errorf("a publication while a side thread reads: %v", err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE cloud_sandbox_holds SET seen_at = NOW() - INTERVAL '1 minute' WHERE sandbox_id = $1 AND side`, f.sandbox); err != nil {
		t.Fatal(err)
	}
	f.sql(`UPDATE cloud_sandboxes SET op_until = NOW() + INTERVAL '1 minute' WHERE id = $1`, f.sandbox)
	if _, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute); !errors.Is(err, db.ErrConflict) {
		t.Errorf("a publication during another operation on the sandbox: %v", err)
	}
	if err := f.store.JoinCloudSandbox(ctx, f.sandbox, f.crew(nil).ID, 3); !errors.Is(err, db.ErrCloudNotShared) {
		t.Errorf("a thread joins during another operation on the sandbox: %v", err)
	}
	f.sql(`UPDATE cloud_sandboxes SET op_until = NULL WHERE id = $1`, f.sandbox)
	if _, err := f.store.ClaimCloudPublish(ctx, f.sandbox, -time.Second); err != nil {
		t.Errorf("the server of the side thread is gone: %v", err)
	}
	if _, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute); err != nil {
		t.Errorf("a claim whose time is over: %v", err)
	}
}

// Where the work belongs is written once, and stays until that work is proven saved.
func TestWhereTheWorkBelongsStaysUntilItIsSaved(t *testing.T) {
	f := newMemberFixture(t)
	ctx := t.Context()
	joined := f.crew(nil)
	if err := f.store.JoinCloudSandbox(ctx, f.sandbox, joined.ID, 3); err != nil {
		t.Fatal(err)
	}
	first := db.CloudWorkBinding{ProjectID: "p1", Repo: "github.com/acme/app", Branch: "ton/a", GitPerson: f.person}
	second := db.CloudWorkBinding{ProjectID: "p2", Repo: "github.com/acme/other", Branch: "ton/b", GitPerson: "somebody"}
	bind := func(when string, b, want db.CloudWorkBinding) {
		t.Helper()
		if got, err := f.store.BindCloudWork(ctx, f.sandbox, joined.ID, b); err != nil || got != want {
			t.Errorf("%s: %+v, %v, want %+v", when, got, err, want)
		}
	}
	rejoin := func(saved bool) {
		t.Helper()
		if left, err := f.store.LeaveCloudSandbox(ctx, f.sandbox, joined.ID, "", saved); err != nil || !left {
			t.Fatal(left, err)
		}
		if _, err := f.store.BindCloudWork(ctx, f.sandbox, joined.ID, second); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("a thread that left binds: %v", err)
		}
		if _, ok, err := f.store.CloudWorkBindingOf(ctx, f.sandbox, joined.ID); err != nil || !ok {
			t.Errorf("a thread that left has no binding: %v, %v", ok, err)
		}
		if err := f.store.JoinCloudSandbox(ctx, f.sandbox, joined.ID, 3); err != nil {
			t.Fatal(err)
		}
	}
	bind("half a binding", db.CloudWorkBinding{Repo: "x"}, db.CloudWorkBinding{})
	bind("the first", first, first)
	bind("another one later", second, first)
	rejoin(false)
	bind("back, with work that is not saved", second, first)
	rejoin(true)
	bind("back, with everything saved", second, second)
	if _, ok, err := f.store.CloudWorkBindingOf(ctx, f.sandbox, f.crew(nil).ID); ok || err != nil {
		t.Errorf("a stranger has a binding: %v, %v", ok, err)
	}
	if err := f.store.DeleteThread(ctx, joined.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.store.CloudWorkBindingOf(ctx, f.sandbox, joined.ID); ok || err != nil {
		t.Errorf("the work of a deleted thread may be saved: %v, %v", ok, err)
	}
}
