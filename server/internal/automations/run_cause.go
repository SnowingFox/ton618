package automations

import (
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// runCause is who is confirmed to have caused a run, and how they were signed in (turns.caused_by, TON-499, TON-528). A
// person set the automation up or approved it, to run as themselves, so its scheduled runs are their doing, and go back to
// how they made it. Not known: the check of an outcome, which an agent can schedule, and the later tries of a run that no
// trigger fired: somebody started it by hand, a person or an agent. It is never the person's own message.
func runCause(a db.AutomationRecord, run db.AutomationRunRow, in LaunchInput) protocol.Cause {
	made := protocol.Cause{By: a.RunAsUserID, Via: a.CausedVia}
	switch {
	case in.TriggerKind == "manual" || in.TriggerKind == "test":
		if in.Cause.By != a.RunAsUserID { // whoever runs it doesn't know how it was made
			return protocol.Cause{By: in.Cause.By}
		}
		return in.Cause.With(made).Follows()
	case a.OutcomeID != "" || run.TriggerID == "" || run.StartedByUserID != "":
		return protocol.Cause{}
	}
	return made
}

// waitsUnread: the message started no turn and never will. A later turn of the thread reads it (turn.RouteNeedsPerson).
func waitsUnread(res turn.SendResult) bool { return res.Queued != nil && res.Queued.Waits != "" }
