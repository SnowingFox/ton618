package automations

import (
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// runCause is the person who is confirmed to have caused a run, "" when that is not known (turns.caused_by, TON-499).
// A person set the automation up or approved it, to run as themselves, so its scheduled runs are their doing. Not known:
// the check of an outcome, which an agent can schedule, and the later tries of a run that no trigger fired: somebody
// started it by hand, a person or an agent.
func runCause(a db.AutomationRecord, run db.AutomationRunRow, in LaunchInput) string {
	switch {
	case in.TriggerKind == "manual" || in.TriggerKind == "test":
		return in.CausedBy
	case a.OutcomeID != "" || run.TriggerID == "" || run.StartedByUserID != "":
		return ""
	}
	return a.RunAsUserID
}

// waitsUnread: the message started no turn and never will. A later turn of the thread reads it (turn.RouteNeedsPerson).
func waitsUnread(res turn.SendResult) bool { return res.Queued != nil && res.Queued.Waits != "" }
