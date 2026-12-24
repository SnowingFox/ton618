package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type startsATurn struct {
	*db.DB
	got db.CloudSandboxRow
}

// Another server starts its turn after the busy check, just before SaveNow counts its own use (TH-2784's case for #442).
func (s *startsATurn) UseCloudSandboxAlone(ctx context.Context, id string) (db.CloudSandboxRow, error) {
	var err error
	s.got, err = s.DB.TakeCloudHold(ctx, db.CloudHold{SandboxID: id, Server: "other", Number: 1, Holder: "tu-other"}, true)
	if err != nil {
		return s.got, err
	}
	return s.DB.UseCloudSandboxAlone(ctx, id)
}

func TestSaveNowLeavesANewTurnRunning(t *testing.T) {
	e := newSharedEnv(t, 2)
	st := &startsATurn{DB: e.store}
	svc, drv := e.sweeper(st)
	svc.SetWorkSaver(e.saver)
	_, err := svc.SaveNow(t.Context(), e.box.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: e.box.OwnerUserID})
	got := e.get(e.box.ID)
	t.Logf("save=%v before=%q after=%q state=%q provider=%q", err, st.got.BusyHolder, got.BusyHolder, got.State, drv.State(got.ProviderRef))
	if !errors.Is(err, db.ErrConflict) || !strings.Contains(err.Error(), "A turn has started in this sandbox") || !strings.Contains(err.Error(), "Save it again after that turn") {
		t.Errorf("the person reads %v", err)
	}
	if st.got.BusyHolder != "tu-other" {
		t.Fatal("setup: other turn did not start")
	}
	if got.BusyHolder != "tu-other" || got.State != protocol.CloudSandboxRunning {
		t.Error("SaveNow stopped the other server's running turn")
	}
}

// Whoever asks to save the work reads why that didn't work, and not how to delete it (TH-2829's finding in #442).
func TestSaveNowThatFailsSaysNothingAboutDeleting(t *testing.T) {
	e := newSharedEnv(t, 2)
	for _, id := range e.crew {
		e.saver.answers[id] = fixedSaver{saved: sandbox.SavedWork{Doubt: "there is a stash"}}
	}
	person := sandbox.Actor{Kind: protocol.CloudActorUser, ID: e.box.OwnerUserID}
	_, err := e.svc.SaveNow(t.Context(), e.box.ID, person)
	var kept *sandbox.KeptError
	if !errors.As(err, &kept) || !strings.Contains(err.Error(), "there is a stash") || !strings.Contains(err.Error(), "keeps the work at least until") || strings.Contains(err.Error(), "delete") {
		t.Errorf("Save now says %v", err)
	}
	if got := e.get(e.box.ID); got.State != protocol.CloudSandboxPaused || got.SaveOutcome == db.CloudSaveSaved {
		t.Errorf("afterwards it is %s, %q", got.State, got.SaveOutcome)
	}
}

// A turn that begins while the work is being saved goes on, and the save doesn't count (TH-2829's case 3b for #442).
func TestSaveNowIsOvertakenByATurn(t *testing.T) {
	e := newSharedEnv(t, 2)
	begun := false
	e.svc.SetWorkSaver(savesWhile{func() {
		if begun {
			return
		}
		begun = true
		if _, err := e.store.TakeCloudHold(t.Context(), db.CloudHold{SandboxID: e.box.ID, Server: "other", Number: 1, Holder: "tu-other"}, true); err != nil {
			t.Error(err)
		}
	}})
	_, err := e.svc.SaveNow(t.Context(), e.box.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: e.box.OwnerUserID})
	if err == nil || !strings.Contains(err.Error(), "A turn has started in this sandbox") || strings.Contains(err.Error(), "concurrent") {
		t.Errorf("the person reads %v", err)
	}
	if got := e.get(e.box.ID); !begun || got.State != protocol.CloudSandboxRunning || got.BusyHolder != "tu-other" || got.SaveOutcome == db.CloudSaveSaved {
		t.Errorf("the sandbox is %s, held by %q, save %q", got.State, got.BusyHolder, got.SaveOutcome)
	}
}

// savesWhile saves everything, and something happens meanwhile.
type savesWhile struct{ meanwhile func() }

func (s savesWhile) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	s.meanwhile()
	return sandbox.SavedWork{Complete: true}, nil
}
