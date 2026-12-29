package turn

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// moneyStop is what helps after a turn that credits or a spending cap stopped (TON-618): when it goes without anybody doing
// something, and who can add credits or raise the cap. Never an amount: whoever may open the thread reads it.
type moneyStop struct {
	resetsAt string
	raisedBy []protocol.PauseRaiser
}

// moneyStopOf asks billing about a turn that ended with code. Empty for all other codes, and when nobody knows.
func (c *Coordinator) moneyStopOf(ctx context.Context, m *managedTurn, thread protocol.Thread, code string) moneyStop {
	why := code
	switch code {
	case "model_out_of_credits":
		why = protocol.CloudErrOutOfCredits
	case protocol.CloudErrOutOfCredits, protocol.CloudErrMemberCap, protocol.CloudErrOrganizationCap:
	default:
		return moneyStop{}
	}
	p := m.unpaid.Load() // of the sandbox, when that was stopped
	if p == nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var err error
		if p, _, err = c.workPause(ctx, thread, m.isCloudMachine, m.actingUser); err != nil || p == nil {
			return moneyStop{}
		}
	}
	out := moneyStop{raisedBy: p.RaisedBy} // the same people for all three
	if p.Code == why {
		out.resetsAt = p.ResetsAt
	}
	return out
}
