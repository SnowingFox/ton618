package automations

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
)

func TestRunCause(t *testing.T) {
	a := db.AutomationRecord{AutomationRow: db.AutomationRow{RunAsUserID: "alice"}}
	check := a
	check.OutcomeID = "oc"
	for name, tc := range map[string]struct {
		a    db.AutomationRecord
		run  db.AutomationRunRow
		in   LaunchInput
		want string
	}{
		"its schedule":                      {a, db.AutomationRunRow{TriggerID: "tr"}, LaunchInput{TriggerKind: "schedule"}, "alice"},
		"a later try of a scheduled run":    {a, db.AutomationRunRow{TriggerID: "tr"}, LaunchInput{TriggerKind: "retry"}, "alice"},
		"started by a person":               {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "manual", CausedBy: "alice"}, "alice"},
		"started by an agent, nobody known": {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "manual"}, ""},
		"a later try of a run made by hand": {a, db.AutomationRunRow{StartedByUserID: "alice"}, LaunchInput{TriggerKind: "retry"}, ""},
		"a later try that says no more":     {a, db.AutomationRunRow{}, LaunchInput{TriggerKind: "retry"}, ""},
		"the check of an outcome":           {check, db.AutomationRunRow{TriggerID: "tr"}, LaunchInput{TriggerKind: "schedule"}, ""},
	} {
		if got := runCause(tc.a, tc.run, tc.in); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
