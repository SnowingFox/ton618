package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
)

func TestCrewFlowBrief(t *testing.T) {
	if CrewFlowBrief(nil) != "" {
		t.Fatal("no refs, no brief")
	}
	got := CrewFlowBrief([]db.FlowStepRef{{
		FlowCode: "FL-3", FlowTitle: "Safari login fix", StepKey: "fix", StepTitle: "Restore return URL",
		After: []string{"repro"}, Next: []string{"land"},
	}})
	for _, want := range []string{
		"## Flow",
		"You are step `fix` (Restore return URL) of `FL-3` Safari login fix.",
		"After: repro.",
		"Waiting on you: land.",
		"`galaxia flows propose FL-3 '<what>' --detail '<why>'`",
		"`galaxia flows step note FL-3 fix '...'`",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("brief missing %q:\n%s", want, got)
		}
	}
}
