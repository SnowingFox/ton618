package automations

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestRunCause(t *testing.T) {
	a := db.AutomationRecord{AutomationRow: db.AutomationRow{RunAsUserID: "alice", CausedVia: protocol.SignInWeb}}
	made, cli := protocol.Cause{By: "alice", Via: protocol.SignInWeb}, protocol.Cause{By: "alice", Via: protocol.SignInCLI, Directly: true}
	check := a
	check.OutcomeID = "oc"
	for name, tc := range map[string]struct {
		a    db.AutomationRecord
		run  db.AutomationRunRow
		in   LaunchInput
		want protocol.Cause
	}{
		"its schedule":                      {a, db.AutomationRunRow{TriggerID: "tr"}, LaunchInput{TriggerKind: "schedule"}, made},
		"a later try of a scheduled run":    {a, db.AutomationRunRow{TriggerID: "tr"}, LaunchInput{TriggerKind: "retry"}, made},
		"started by a person":               {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "manual", Cause: protocol.Cause{By: "alice", Via: protocol.SignInDesktop, Directly: true}}, protocol.Cause{By: "alice", Via: protocol.SignInDesktop}},
		"started by a person from the CLI":  {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "test", Cause: cli}, cli.Follows()},
		"started by somebody else":          {a, db.AutomationRunRow{StartedByUserID: "bob"}, LaunchInput{TriggerKind: "manual", Cause: protocol.Cause{By: "bob", Via: protocol.SignInWeb, Directly: true}}, protocol.Cause{By: "bob"}},
		"started by an agent, nobody known": {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "manual"}, protocol.Cause{}},
		"a later try of a run made by hand": {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "retry"}, protocol.Cause{}},
		"a later try that says no more":     {a, db.AutomationRunRow{}, LaunchInput{TriggerKind: "retry"}, protocol.Cause{}},
		"the check of an outcome":           {check, db.AutomationRunRow{TriggerID: "tr"}, LaunchInput{TriggerKind: "schedule"}, protocol.Cause{}},
	} {
		if got := runCause(tc.a, tc.run, tc.in); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}
