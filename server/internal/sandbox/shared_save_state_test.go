package sandbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Several threads on one disk: "all pushed" only when it is so for every one of them, and the reason never contradicts it (TON-640).
func TestTheStateOfASharedDisk(t *testing.T) {
	all := WaitsForPerson("Only you can push there", PushedAll, []string{".env"})
	for name, tc := range map[string]struct {
		failed []error
		saved  SavedWork
		want   string
		files  []string
	}{
		"all of all":          {[]error{all, all}, SavedWork{Complete: true}, db.CloudPushedAll, []string{".env"}},
		"another file":        {[]error{all}, SavedWork{Complete: true, NotSaved: []string{"key.pem"}}, db.CloudPushedAll, []string{".env", "key.pem"}},
		"one has work":        {[]error{all, WaitsForPerson("Only you can push there", PushedNot, nil)}, SavedWork{Complete: true}, db.CloudPushedNot, nil},
		"one can't be told":   {[]error{all, WaitsForPerson("Only you can push there", PushedUnknown, nil)}, SavedWork{Complete: true}, db.CloudPushedNot, nil},
		"one failed":          {[]error{all, errors.New("no network")}, SavedWork{Complete: true}, db.CloudPushedNot, nil},
		"a file for Drive":    {[]error{fmt.Errorf("%w; %w", all, NotCopied(errors.New("couldn't copy plan.pdf to Drive")))}, SavedWork{Complete: true}, db.CloudPushedNot, nil},
		"a doubt beside them": {[]error{all}, SavedWork{Doubt: "nobody knows"}, db.CloudPushedNot, nil},
	} {
		got := saveState(diskFailure(tc.failed, tc.saved))
		if got.Pushed != tc.want || !slices.Equal(got.Files, tc.files) {
			t.Errorf("%s: %+v", name, got)
		}
		if tc.want == db.CloudPushedAll && got.Reason != "Only you can push there" {
			t.Errorf("%s: the reason is %q", name, got.Reason)
		}
		if name == "a file for Drive" && !strings.Contains(got.Reason, "plan.pdf") {
			t.Errorf("%s: its person isn't told: %q", name, got.Reason)
		}
	}
}
