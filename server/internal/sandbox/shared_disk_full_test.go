package sandbox_test

import (
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// By TH-2784, from the review of #434. Use the same clock and calendar as TestAFullDiskIsFinalAfterThreeDays.
// The third day changes a full disk from a retry to a refusal. That does
// not establish anything about the work of the other member.
func TestAFullDiskNeverDecidesAboutTheOtherThreads(t *testing.T) {
	for _, reason := range []string{"stash", "unsaved deleted member", "retry", "saved control"} {
		for _, fullIndex := range []int{0, 1} {
			order := []string{"full first", "full last"}[fullIndex]
			t.Run(reason+" "+order, func(t *testing.T) {
				f := newSharedEnv(t, 2)
				full, other := f.crew[fullIndex], f.crew[1-fullIndex]
				f.saver.answers[full] = fixedSaver{err: sandbox.DiskFull(errors.New("the disk of this sandbox is full"))}
				switch reason {
				case "stash":
					f.saver.answers[other] = fixedSaver{saved: sandbox.SavedWork{Doubt: "there is a stash"}}
				case "unsaved deleted member":
					if _, err := f.store.DeleteThreadTree(t.Context(), other, nil); err != nil {
						t.Fatal(err)
					}
					if m := f.member(other); m.DeletedAt == nil || m.SavedAt != nil {
						t.Fatalf("member=%+v", m)
					}
				case "retry":
					f.saver.answers[other] = fixedSaver{err: errors.New("connection lost")}
				default:
					f.saver.answers[other] = fixedSaver{saved: sandbox.SavedWork{Complete: true}}
				}
				r := f.rest()
				if r.State != protocol.CloudSandboxPaused || r.SaveOutcome == db.CloudSaveRefused {
					t.Fatalf("first save: %s %q", r.State, r.SaveOutcome)
				}
				f.setDate(r.ID, "-8 days") // Include all three days in this use, even with the one-hour test retention.
				for range 2 {
					f.sql("UPDATE cloud_sandbox_events SET at = at - INTERVAL '1 day' WHERE sandbox_id = $1", r.ID)
					f.sql("UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 second' WHERE id = $1", r.ID)
					passes(f.svc, 2)
				}
				third := f.get(r.ID)
				t.Logf("day 3: outcome=%q warning=%q", third.SaveOutcome, third.Error)
				if third.SaveOutcome == db.CloudSaveRefused {
					f.knownForDays(r.ID)
					f.sql("UPDATE cloud_sandbox_events SET at = at - INTERVAL '4 days' WHERE sandbox_id = $1", r.ID)
				}
				passes(f.svc, 4)
				got := f.get(r.ID)
				provider := f.drivers[r.ServiceID].State(r.ProviderRef)
				t.Logf("after warning window: state=%s outcome=%q permit=%q provider=%q", got.State, got.SaveOutcome, got.EndPermit, provider)
				if reason == "saved control" {
					if got.State != protocol.CloudSandboxKilled {
						t.Fatal("a full disk alone should follow the three-day rule")
					}
				} else if got.State.Terminal() || got.EndPermit != "" || provider == "" {
					t.Error("a full disk warning authorized deletion despite another member's unverified work")
				}
			})
		}
	}
}
