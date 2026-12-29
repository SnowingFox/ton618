package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A cloud sandbox runs only so long without a pause (TON-418). Its turns then end with that reason, push their branch and
// let the sandbox go, which pauses it.

type cloudTurnEnder struct{ c *Coordinator }

func (e cloudTurnEnder) EndTurns(nodeID string, limit sandbox.RunLimit) {
	for _, m := range e.c.turnsOnNode(nodeID) {
		if limit.Unpaid != "" && m.runLimit.Load() == nil {
			m.unpaid.CompareAndSwap(nil, e.c.whoCanHelp(m))
		}
		if !m.runLimit.CompareAndSwap(nil, &limit) {
			continue // it is ending
		}
		m.cancelCtx()
		if active := e.c.harnessTurn(m); active != nil {
			go func() { _ = active.Cancel(context.Background()) }()
		}
	}
}

// whoCanHelp is billing's answer for the sandbox of m: until when, and who can change that. nil: nobody knows.
func (c *Coordinator) whoCanHelp(m *managedTurn) *protocol.WorkPause {
	c.cfgMu.RLock()
	fn := c.workPauseFn
	c.cfgMu.RUnlock()
	if fn == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	thread, err := c.store.GetThread(ctx, m.threadID)
	if err != nil {
		return nil
	}
	owner, _, err := c.cloudSandboxOwner(ctx, thread)
	if err != nil {
		return nil
	}
	pause, _, err := fn(ctx, PausedWork{WorkspaceID: owner.WorkspaceID, UserID: m.actingUser, SandboxOwner: firstNonEmptyStr(owner.CreatedByUserID, m.actingUser), Cloud: true})
	if err != nil {
		return nil
	}
	return pause
}

// unpaidText is why nothing pays for the sandbox any more, and what helps. Everybody who may open the thread reads it.
func unpaidText(code string, p *protocol.WorkPause) string {
	why, helps, who := "The credits of this workspace are used up", "after a top-up", "add credits"
	switch code {
	case protocol.CloudErrMemberCap:
		why, helps, who = "A personal spending cap is reached", "once it is raised", "raise it"
	case protocol.CloudErrOrganizationCap:
		why, helps, who = "The spending cap of this workspace is reached", "once it is raised", "raise it"
	}
	text := why + ", so the agent stopped. The files are kept. Send a message to continue " + helps
	if p == nil || p.Code != code {
		return text + "."
	}
	if at, err := time.Parse(time.RFC3339, p.ResetsAt); err == nil {
		text += ", or on " + at.UTC().Format("Jan 2")
	}
	var names []string
	for _, r := range p.RaisedBy {
		if r.Name != "" {
			names = append(names, r.Name)
		}
	}
	switch n := len(names); n {
	case 0:
		return text + "."
	case 1:
		return text + ". " + names[0] + " can " + who + "."
	default:
		return text + ". " + strings.Join(names[:n-1], ", ") + " or " + names[n-1] + " can " + who + "."
	}
}

// overRunLimit is why the turn was ended, unless somebody pressed Stop or the server stops.
func (m *managedTurn) overRunLimit() (turnFailureResult, bool) {
	limit := m.runLimit.Load()
	if limit == nil || m.stopped.Load() || m.shutdown.Load() {
		return turnFailureResult{}, false
	}
	if limit.Unpaid != "" {
		return turnFailureResult{Code: limit.Unpaid, Sanitized: true, Message: unpaidText(limit.Unpaid, m.unpaid.Load())}, true
	}
	where := "A cloud sandbox"
	if limit.Free {
		where = "On free Cloud time a sandbox"
	}
	return turnFailureResult{Code: protocol.CloudErrRunLimit, Sanitized: true,
		Message: where + " runs for at most " + runLength(limit.Max) + " without a pause, so the agent stopped. The files are kept. Send a message to continue."}, true
}

func runLength(d time.Duration) string {
	n, unit := int64(d/time.Minute), "minute"
	if d >= time.Hour && d%time.Hour == 0 {
		n, unit = int64(d/time.Hour), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}
