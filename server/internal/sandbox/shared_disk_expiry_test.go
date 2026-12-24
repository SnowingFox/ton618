package sandbox_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// By TH-2784, from the review of #434. An owner sees a refusal for one checkout. That warning should never give
// cleanup permission to discard another member's unverified work.
func TestUnknownWorkOfAMemberOutlivesTheDate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		deleted bool
		refusal int
	}{
		{"unverified first", false, 1},
		{"unverified last", false, 0},
		{"deleted first", true, 1},
		{"deleted last", true, 0},
		{"only unverified", false, -1},
		{"only deleted", true, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSharedEnv(t, 2)
			unknown := f.crew[1]
			if tc.refusal == 1 {
				unknown = f.crew[0]
			}
			if tc.deleted {
				if _, err := f.store.DeleteThreadTree(t.Context(), unknown, nil); err != nil {
					t.Fatal(err)
				}
				m := f.member(unknown)
				if m.DeletedAt == nil || m.SavedAt != nil {
					t.Fatalf("setup: %+v", m)
				}
			} else {
				f.saver.answers[unknown] = fixedSaver{saved: sandbox.SavedWork{Doubt: "there is a stash"}}
			}
			if tc.refusal >= 0 {
				f.saver.answers[f.crew[tc.refusal]] = fixedSaver{err: sandbox.ErrProtectedBranch}
			}
			r := f.rest()
			if r.State != protocol.CloudSandboxPaused {
				t.Fatalf("setup: state %s", r.State)
			}
			t.Logf("paused: result=%q warning=%q, unknown member saved=%v", r.SaveOutcome, r.Error, f.member(unknown).SavedAt != nil)
			f.setDate(r.ID, "-1 day")
			if r.SaveOutcome == db.CloudSaveRefused {
				f.knownForDays(r.ID)
			}
			passes(f.svc, 4)
			got := f.get(r.ID)
			state := f.drivers[r.ServiceID].State(r.ProviderRef)
			t.Logf("after expiry: state=%s result=%q permit=%q provider=%q calls=%d", got.State, got.SaveOutcome, got.EndPermit, state, len(f.saver.reset()))
			if got.State.Terminal() || got.EndPermit != "" || state == "" {
				t.Fatal("cleanup discarded a disk with unverified work")
			}
		})
	}
}
