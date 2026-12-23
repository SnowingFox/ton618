package turn

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What a copy to Drive left in the sandbox joins whatever the rest of the save says, and is never lost beside it.
func TestDriveCopyJoinsTheSave(t *testing.T) {
	network := errors.New("no network")
	failed := driveCopy{failed: sandbox.NotCopied(errors.New("couldn't copy a.md"))}
	left := driveCopy{left: "couldn't copy a.md"}
	proven := sandbox.SavedWork{Branch: "ton/x", Commit: "abc", Complete: true}
	env := proven
	env.NotSaved = []string{".env"}
	refused := sandbox.ErrProtectedBranch
	for name, tc := range map[string]struct {
		copy     driveCopy
		saved    sandbox.SavedWork
		err      error
		complete bool
		doubt    string
		says     string
		is, not  error
	}{
		"nothing left":              {driveCopy{}, proven, nil, true, "", "", nil, nil},
		"nothing left, no push":     {driveCopy{}, sandbox.SavedWork{}, network, false, "", "no network", network, sandbox.ErrNotCopied},
		"failed":                    {failed, proven, nil, false, "", "couldn't copy a.md", sandbox.ErrNotCopied, sandbox.ErrInTheWork},
		"failed, and a refusal":     {failed, proven, refused, false, "", refused.Error() + "; couldn't copy a.md", sandbox.ErrNotCopied, sandbox.ErrInTheWork},
		"left":                      {left, proven, nil, false, "", "couldn't copy a.md", sandbox.ErrInTheWork, sandbox.ErrNotCopied},
		"left, and a secret file":   {left, env, nil, false, "", "couldn't copy a.md; .env can't be saved", sandbox.ErrInTheWork, sandbox.ErrNotCopied},
		"left, and another doubt":   {left, sandbox.SavedWork{Doubt: "there is a stash"}, nil, false, "there is a stash; couldn't copy a.md", "", nil, nil},
		"left, and no proof":        {left, sandbox.SavedWork{Commit: "abc"}, nil, false, "couldn't copy a.md", "", nil, nil},
		"left, and a refusal":       {left, proven, refused, false, "", refused.Error() + "; couldn't copy a.md", refused, sandbox.ErrNotCopied},
		"left, and nothing is sure": {left, sandbox.SavedWork{}, network, false, "", "no network; couldn't copy a.md", network, sandbox.ErrInTheWork},
	} {
		saved, err := tc.copy.also(tc.saved, tc.err)
		says := ""
		if err != nil {
			says = err.Error()
		}
		if saved.Complete != tc.complete || saved.Doubt != tc.doubt || says != tc.says || saved.Commit != tc.saved.Commit {
			t.Errorf("%s: %+v, %q", name, saved, says)
		}
		if tc.is != nil && !errors.Is(err, tc.is) || tc.not != nil && errors.Is(err, tc.not) {
			t.Errorf("%s: %v has the wrong mark", name, err)
		}
	}
}

type brokenThreadStore struct{ Store }

func (brokenThreadStore) GetThread(context.Context, string) (protocol.Thread, error) {
	return protocol.Thread{}, errors.New("the database is away")
}

// A captain that can't be looked up is not the same as none: the copy has to be tried again.
func TestDriveCopyKnowsAFailedLookup(t *testing.T) {
	ctx, crew := context.Background(), protocol.Thread{ID: "crew", WorkspaceID: "ws", CaptainID: "cap"}
	c := &Coordinator{store: brokenThreadStore{}}
	c.SetDriveSyncer(&stubDriveSyncer{})
	if err := c.pushCloudDrive(ctx, nil, "/workspace/.drive", crew); err == nil {
		t.Error("a failed lookup of the captain counts as a copy that worked")
	}
	c.store = &threadLookupStore{threads: map[string]protocol.Thread{}}
	if err := c.pushCloudDrive(ctx, nil, "/workspace/.drive", crew); err != nil {
		t.Errorf("a deleted captain: %v", err)
	}
}

// Only a copy that failed for nothing but the size of files is final.
func TestOnlyTooLarge(t *testing.T) {
	big, other := fmt.Errorf("a.mp4: %w (1 bytes)", drive.ErrTooLarge), errors.New("b.md: no network")
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"one":                       {big, true},
		"two":                       {errors.Join(big, big), true},
		"another reason too":        {errors.Join(big, other), false},
		"another reason, then this": {errors.Join(other, big), false},
		"another reason":            {errors.Join(other), false},
		"one file, both reasons":    {errors.Join(fmt.Errorf("a.mp4: %w", errors.Join(drive.ErrTooLarge, errors.New("read interrupted")))), false}, // TH-2784
		"one file, only its size":   {errors.Join(fmt.Errorf("a.mp4: %w", errors.Join(drive.ErrTooLarge))), true},
	} {
		if got := onlyTooLarge(tc.err); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
