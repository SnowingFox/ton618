package automations_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

func TestAnAgentsWakeupHasNoToken(t *testing.T) {
	const token = "ghs_A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	f := newFixture(t)
	for by, want := range map[string]string{f.captain.ID: "look at " + hiddentoken.ShownGitHub, "": "look at " + token} {
		w, err := f.svc.ScheduleWakeup(context.Background(), automations.WakeupInput{WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID,
			FireAt: f.clock.Add(time.Hour), Message: "look at " + token, CreatedByThreadID: by})
		if err != nil {
			t.Fatal(err)
		}
		row, err := f.store.GetWakeup(context.Background(), w.ID)
		if err != nil || w.Message != want || row.Message != want {
			t.Errorf("by %q: %q, stored %q, %v", by, w.Message, row.Message, err)
		}
	}
}
