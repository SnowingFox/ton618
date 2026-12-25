package automations

import "github.com/SnowingFox/ton618/server/internal/db"

// runCause is the person who is confirmed to have caused a run, "" when that is not known (turns.caused_by, TON-499).
// A person set the automation up or approved it, to run as themselves, so its scheduled runs are their doing. Not known:
// the check of an outcome, which an agent can schedule, and the later tries of a run that somebody started by hand.
func runCause(a db.AutomationRecord, run db.AutomationRunRow, in LaunchInput) string {
	switch {
	case in.TriggerKind == "manual" || in.TriggerKind == "test":
		return in.CausedBy
	case a.OutcomeID != "" || run.StartedByUserID != "":
		return ""
	}
	return a.RunAsUserID
}
