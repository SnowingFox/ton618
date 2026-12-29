package sandbox

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A sandbox keeps the settings that it was created with (TON-454). One with older settings is never deleted because of that:
// the next message to its thread saves its work and starts a new one, but only when that save proves that everything is saved.

// olderSettings reports whether r was created with settings that its service no longer uses for new ones.
func olderSettings(e *svcEntry, r db.CloudSandboxRow) bool {
	if e == nil || e.driver == nil {
		return false
	}
	c := e.driver.Capabilities()
	return c.RootApart && !c.PTY && r.SettingsVersion < db.CloudSettingsNow
}

// replaceOlder ends the sandbox that st has just woken for a turn, when it has older settings and one save proves everything in
// it saved. was is how it slept. true: the turn starts in a new one. Otherwise the turn goes on in st as in every other one.
func (s *Service) replaceOlder(ctx context.Context, req StartRequest, was db.CloudSandboxRow, st *Started) bool {
	r, e := st.Row, s.entry(st.Row.ServiceID)
	if req.OnlyKept || req.TurnID == "" || was.State != protocol.CloudSandboxPaused || was.UseCount == 0 || was.SaveOutcome != db.CloudSaveSaved ||
		!olderSettings(e, r) || e.driver.Capabilities().SettingsVersion < db.CloudSettingsNow || !s.canSave(r) || !s.startsNew(ctx, req) {
		return false
	}
	if members, err := s.db.CloudSandboxMembers(ctx, r.ID); err != nil || len(members) > 0 {
		return false
	}
	if err := s.stopCommands(ctx, r, req.ThreadID); err != nil { // they could change what is saved
		s.logSandbox(r, "it keeps its older settings: its commands can't be stopped: %v", err)
		st.CommandsStopped = true // some of them
		return false
	}
	st.CommandsStopped = true
	ended := false
	if s.saveWholeDisk(ctx, r) == nil {
		s.logSandbox(r, "it keeps its older settings: not everything in it is proven saved")
	} else if ctx.Err() == nil {
		_, err := s.endAt(ctx, r.ID, anyVersion, db.CloudPermitReplaced, db.CloudDiskUse{}, Actor{Kind: protocol.CloudActorSystem}, protocol.CloudEndReplaced)
		if ended = err == nil; !ended {
			s.logSandbox(r, "it keeps its older settings: %v", err) // somebody has used it since the save
		}
	}
	if cur, err := s.db.GetCloudSandbox(context.WithoutCancel(ctx), r.ID); err == nil {
		st.Row, ended = cur, ended || cur.State == protocol.CloudSandboxKilling || cur.State.Terminal()
	}
	return ended
}

// startsNew reports whether a service takes a new sandbox for this person now. Without one the old one is better than none.
func (s *Service) startsNew(ctx context.Context, req StartRequest) bool {
	for _, e := range s.orderedHealthyServices(req.WorkspaceID, "", nil) {
		if s.keepsWork(ctx, e) && s.hasDisk(e, createDiskFloor) && s.balanceFor(ctx, e, req.OwnerUserID) {
			return true
		}
	}
	return false
}
