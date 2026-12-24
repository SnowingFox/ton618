package sandbox_test

import (
	"context"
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
	if st.got.BusyHolder != "tu-other" {
		t.Fatal("setup: other turn did not start")
	}
	if got.BusyHolder != "tu-other" || got.State != protocol.CloudSandboxRunning {
		t.Error("SaveNow stopped the other server's running turn")
	}
}
