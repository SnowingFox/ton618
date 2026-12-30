package turn

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// moveSessionHere moves the thread's last native session file from the machine it ran on to
// execTarget, when that is safe: same harness, a harness that keeps one file per session, the
// session holds the thread's newest turn, and both machines are reachable. It returns the
// session id to resume, or "" (the caller carries the transcript instead).
func (c *Coordinator) moveSessionHere(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, turnID, sender string, norm *Normalizer) string {
	st, ok := c.store.(SessionOriginStore)
	if !ok || execTarget == nil || !harness.SessionMoveSupported(thread.Harness) {
		return ""
	}
	origin, err := st.GetThreadSessionOrigin(ctx, thread.ID)
	if err != nil || origin == nil || origin.Harness != thread.Harness || strings.TrimSpace(origin.SessionID) == "" {
		return ""
	}
	if origin.TargetID == thread.TargetID {
		// Same machine: the session id was cleared on purpose (edit of the first turn,
		// harness switch back and forth). Nothing to move.
		return ""
	}
	if last := c.lastFinishedTurn(ctx, thread.ID, turnID); last == nil || last.ID != origin.LastTurnID {
		// Turns ran elsewhere since (another harness, a carried-over session): the file is
		// behind the thread. The transcript is the faithful record.
		return ""
	}
	if !c.moveSessionFile(ctx, thread, *origin, execTarget, req, turnID, sender, norm) {
		return ""
	}
	_ = c.store.UpdateThreadSessionID(ctx, thread.ID, origin.SessionID, true)
	return origin.SessionID
}

// moveSessionFile copies the file of the session origin to execTarget, for a turn in req's folder. False: it can't be read or
// written, or the turn's sender may not use the computer it is on.
func (c *Coordinator) moveSessionFile(ctx context.Context, thread protocol.Thread, origin protocol.SessionOrigin, execTarget target.ExecutionTarget, req harness.TurnRequest, turnID, sender string, norm *Normalizer) bool {
	srcCfg, err := c.store.GetTarget(ctx, origin.TargetID)
	if err != nil || (srcCfg.WorkspaceID != "" && thread.WorkspaceID != "" && srcCfg.WorkspaceID != thread.WorkspaceID) {
		return false
	}
	// The old machine must be one the turn's sender may use (someone else's personal device
	// is never read, TON-120); the node check below enforces workspace tenancy.
	if check := c.senderDeviceCheckFn(); check != nil {
		onOld := thread
		onOld.TargetID = origin.TargetID
		if !check(ctx, onOld, sender) {
			return false
		}
	}
	rt, err := c.resolveThreadNode(ctx, thread, srcCfg.NodeID)
	if err != nil {
		return false
	}
	src, err := rt.Target(srcCfg)
	if err != nil || src == nil {
		return false
	}
	mctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	file, err := harness.ReadSessionFile(mctx, src, thread.Harness, origin.SessionID, origin.ConfigDir)
	if err != nil {
		log.Printf("carryover: thread %s: read session %s on %s: %s", thread.ID, origin.SessionID, origin.TargetID, errkind.Of(err))
		return false
	}
	if err := harness.WriteSessionFile(mctx, execTarget, file, req.Cwd, harnessConfigDir(thread.Harness, req.ExtraEnv)); err != nil {
		log.Printf("carryover: thread %s: write session %s on %s: %s", thread.ID, origin.SessionID, thread.TargetID, errkind.Of(err))
		return false
	}
	if origin.TargetID == thread.TargetID {
		return true // to another folder of the same computer
	}
	in := map[string]any{"mode": protocol.CarryoverModeSessionMoved, "reason": carryoverReasonRuntime}
	if name := strings.TrimSpace(srcCfg.Name); name != "" {
		in["from"] = name
	}
	emitCarryoverStatus(ctx, norm, turnID, in)
	return true
}
