package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// An agent in a shared sandbox makes a branch of its own. The save goes there, and nowhere when it only looks at somebody else's.
func TestAServerSaveFollowsTheBranchThatTheAgentMade(t *testing.T) {
	for _, tc := range []struct {
		name, on, want string
		change         func(d *savedDisk)
	}{
		{"made here", "own", "own", func(d *savedDisk) { d.git(d.joinDir, "checkout", "-q", "-b", "own") }},
		{"somebody else's", "theirs", "", func(d *savedDisk) {
			d.git(d.joinDir, "update-ref", "refs/remotes/origin/theirs", "HEAD")
			d.git(d.joinDir, "checkout", "-q", "theirs")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newSavedDisk(t)
			ctx := t.Context()
			d.write(d.ownerDir, "a.txt", "a")
			d.write(d.git(d.joinDir, "rev-parse", "--absolute-git-dir"), "ton618-thread", d.joined.ID+"\nton/b\n") // from its last turn
			tc.change(d)
			d.write(d.joinDir, "b.txt", "b")
			_, err := d.svc.SaveNow(ctx, d.st.Row.ID, sandbox.Actor{ID: d.creator.ID})
			th, terr := d.store.GetThread(ctx, d.joined.ID)
			bound, _, berr := d.store.CloudWorkBindingOf(ctx, d.st.Row.ID, d.joined.ID)
			if terr != nil || berr != nil {
				t.Fatal(terr, berr)
			}
			if tc.want == "" {
				if err == nil || d.at(tc.on, "b.txt") != "" || th.Branch != "ton/b" || bound.Branch != "ton/b" {
					t.Errorf("saved: %v; pushed %q, the thread is on %q, its work belongs to %q", err, d.at(tc.on, "b.txt"), th.Branch, bound.Branch)
				}
				return
			}
			if d.at(tc.want, "b.txt") != "b" || d.at("ton/a", "a.txt") != "a" || d.at("ton/b", "b.txt") != "" || th.Branch != tc.want || bound.Branch != tc.want {
				t.Errorf("%v: on %s %q, the thread is on %q, its work belongs to %q", err, tc.want, d.at(tc.want, "b.txt"), th.Branch, bound.Branch)
			}
		})
	}
}
