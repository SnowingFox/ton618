package sandbox_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// leaves starts the next turn of a thread that no longer fits on the shared disk.
func (f *sharedEnv) leaves(thread string) (db.CloudSandboxRow, error) {
	st, err := f.svc.Ensure(context.Background(), sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: thread, OwnerUserID: f.box.OwnerUserID})
	if err != nil {
		return db.CloudSandboxRow{}, err
	}
	return st.Row, nil
}

// deletedSaved deletes a thread after a save of the whole disk, as DELETE ?save=1 does.
func (f *sharedEnv) deletedSaved(thread string) {
	f.t.Helper()
	ctx := context.Background()
	r, err := f.svc.SaveNow(ctx, f.box.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.box.OwnerUserID})
	if err != nil || r.SaveUntil == nil {
		f.t.Fatalf("setup: save: %v", err)
	}
	if _, err := f.store.DeleteThreadTree(ctx, thread, nil, db.CloudSaveProof{SandboxID: f.box.ID, Until: *r.SaveUntil}); err != nil {
		f.t.Fatalf("setup: delete: %v", err)
	}
	if m := f.member(thread); m.DeletedAt == nil || m.SavedAt == nil {
		f.t.Fatalf("setup: %+v", m)
	}
}

// Found by TH-2829 in real sandboxes: after one thread of two was deleted, the other moved out, and the old sandbox stayed for
// good. Nobody could work in it, save it or end it by its date, and it kept a place at the provider.
func TestTheLastThreadThatMovesOutEndsTheSavedDisk(t *testing.T) {
	for name, asleep := range map[string]bool{"it runs": false, "it sleeps": true} {
		t.Run(name, func(t *testing.T) {
			f := newSharedEnv(t, 2)
			gone, stays := f.crew[0], f.crew[1]
			f.deletedSaved(gone)
			if !asleep {
				if _, err := f.svc.Resume(context.Background(), f.box.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.box.OwnerUserID}); err != nil {
					t.Fatal(err)
				}
			}
			f.saver.reset()
			own, err := f.leaves(stays)
			if err != nil || own.ID == f.box.ID {
				t.Fatalf("its next turn is in %s, %v", own.ID, err)
			}
			old := f.get(f.box.ID)
			if old.State != protocol.CloudSandboxKilled || old.EndPermit != db.CloudPermitMoved || f.drivers[old.ServiceID].State(old.ProviderRef) != "" {
				t.Errorf("the old disk is %s, permit %q, at the provider %q", old.State, old.EndPermit, f.drivers[old.ServiceID].State(old.ProviderRef))
			}
			if asked := f.saver.reset(); len(asked) != 1 || asked[0] != stays {
				t.Errorf("saved %v, want the one that leaves, once", asked)
			}
			if n := f.svc.NeedsOperator(context.Background()); n != 0 {
				t.Errorf("%d sandboxes need an operator", n)
			}
		})
	}
}

// The disk stays when anything on it isn't proven saved at that moment, whoever it belongs to. The thread moves out all the
// same once its own work is saved.
func TestTheLastThreadThatMovesOutLeavesUnsavedWorkBehind(t *testing.T) {
	for name, tc := range map[string]func(f *sharedEnv, gone, stays string){
		"a deleted thread was never saved": func(f *sharedEnv, gone, _ string) { f.deletedUnsaved(gone) },
		"a former one has a stash": func(f *sharedEnv, gone, _ string) {
			f.saver.answers[gone] = fixedSaver{saved: sandbox.SavedWork{Doubt: "there is a stash"}}
			f.svc.EndThread(context.Background(), gone, protocol.CloudEndMoved)
		},
		"a former one may not push": func(f *sharedEnv, gone, _ string) {
			f.saver.answers[gone] = fixedSaver{err: sandbox.ErrNoAccess}
			f.svc.EndThread(context.Background(), gone, protocol.CloudEndMoved)
		},
		"the work changed during the save": func(f *sharedEnv, gone, stays string) {
			f.deletedSaved(gone)
			f.saver.during = func(thread string) {
				f.sql(`UPDATE cloud_sandboxes SET save_until = save_until + INTERVAL '1 second' WHERE id = $1`, f.box.ID)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharedEnv(t, 2)
			gone, stays := f.crew[0], f.crew[1]
			tc(f, gone, stays)
			f.sql(`UPDATE threads SET visibility = 'private' WHERE id = $1`, stays)
			own, err := f.leaves(stays)
			if err != nil || own.ID == f.box.ID {
				t.Fatalf("its next turn is in %s, %v", own.ID, err)
			}
			f.saver.during = nil
			passes(f.svc, 3)
			old := f.get(f.box.ID)
			if old.State.Terminal() || old.State == protocol.CloudSandboxKilling || old.EndPermit != "" || old.ThreadID != "" || f.drivers[old.ServiceID].State(old.ProviderRef) == "" {
				t.Fatalf("a disk with unsaved work is %s, permit %q, of %q", old.State, old.EndPermit, old.ThreadID)
			}
			if f.svc.View(old).SavesFirst {
				t.Error("End promises to save it first, and nobody can")
			}
		})
	}
}

// Its own work can't be saved: it doesn't move, and the disk stays its.
func TestAThreadThatCannotSaveItsWorkStaysWithTheDisk(t *testing.T) {
	f := newSharedEnv(t, 2)
	gone, stays := f.crew[0], f.crew[1]
	f.deletedSaved(gone)
	f.saver.answers[stays] = fixedSaver{err: sandbox.ErrNoAccess}
	if _, err := f.leaves(stays); !errors.Is(err, sandbox.ErrWorkElsewhere) {
		t.Fatalf("its next turn: %v", err)
	}
	if old := f.get(f.box.ID); old.State.Terminal() || old.EndPermit != "" || old.ThreadID != stays {
		t.Fatalf("the disk of %q is %s, permit %q", old.ThreadID, old.State, old.EndPermit)
	}
}

// A side chat that reads on the disk keeps it: the end would cut it off.
func TestASideChatKeepsTheDiskOfTheLastThread(t *testing.T) {
	f := newSharedEnv(t, 2)
	ctx := context.Background()
	gone, stays := f.crew[0], f.crew[1]
	f.deletedSaved(gone)
	if _, err := f.svc.Resume(ctx, f.box.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.box.OwnerUserID}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.TakeCloudHold(ctx, db.CloudHold{SandboxID: f.box.ID, Server: "second", Number: 1, Holder: "tu-side", Side: true}, true); err != nil {
		t.Fatal(err)
	}
	f.sql(`UPDATE cloud_sandbox_holds SET seen_at = clock_timestamp() + INTERVAL '10 minutes' WHERE sandbox_id = $1`, f.box.ID)
	if own, err := f.leaves(stays); err != nil || own.ID == f.box.ID {
		t.Fatalf("its next turn is in %s, %v", own.ID, err)
	}
	if old := f.get(f.box.ID); old.State != protocol.CloudSandboxRunning || old.EndPermit != "" || old.BusyHolder != "tu-side" {
		t.Fatalf("the disk is %s, permit %q, held by %q", old.State, old.EndPermit, old.BusyHolder)
	}
}

// Its old sandbox was asleep. It is woken only to save the work, and nobody uses it after that: when it can't end, it goes to
// rest again.
func TestADiskWokenForAMoveRestsAgain(t *testing.T) {
	f := newSharedEnv(t, 2)
	if got := f.rest(); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("setup: %s", got.State)
	}
	f.deletedUnsaved(f.crew[0])
	if st, err := f.leaves(f.crew[1]); err != nil || st.ID == f.box.ID {
		t.Fatalf("move: %v", err)
	}
	old := f.get(f.box.ID)
	if old.State == protocol.CloudSandboxRunning && (old.ExpiresAt == nil || time.Until(*old.ExpiresAt) > f.cfg.IdleAfter+time.Minute) {
		t.Fatalf("nobody works there, and it runs until %v", old.ExpiresAt)
	}
	if got := f.rest(); got.State != protocol.CloudSandboxPaused || got.ThreadID != "" {
		t.Fatalf("the old disk of %q is %s", got.ThreadID, got.State)
	}
	f.setDate(f.box.ID, "-30 days")
	passes(f.svc, 3)
	if got := f.get(f.box.ID); got.State.Terminal() {
		t.Fatalf("a disk without a proof ended: %s, save %q", got.State, got.SaveOutcome)
	}
}
