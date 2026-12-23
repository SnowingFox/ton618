package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What a copy to Drive left in the sandbox joins whatever the rest of the save says, and is never lost beside it.
func TestDriveCopyJoinsTheSave(t *testing.T) {
	network := errors.New("no network")
	failed := driveCopy{failed: sandbox.NotCopied(errors.New("couldn't copy a.md"))}
	left := driveCopy{left: "a.md is not in Drive"}
	proven := sandbox.SavedWork{Branch: "ton/x", Commit: "abc", Complete: true}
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
		"failed":                    {failed, proven, nil, false, "", "couldn't copy a.md", sandbox.ErrNotCopied, sandbox.ErrNotInDrive},
		"failed, and a refusal":     {failed, proven, sandbox.ErrProtectedBranch, false, "", sandbox.ErrProtectedBranch.Error() + "; couldn't copy a.md", sandbox.ErrNotCopied, sandbox.ErrNotInDrive},
		"left":                      {left, proven, nil, false, "a.md is not in Drive", "", nil, nil},
		"left, and another doubt":   {left, sandbox.SavedWork{Doubt: "there is a stash"}, nil, false, "there is a stash; a.md is not in Drive", "", nil, nil},
		"left, and a refusal":       {left, proven, sandbox.ErrProtectedBranch, false, "", sandbox.ErrProtectedBranch.Error() + "; a.md is not in Drive", sandbox.ErrNotInDrive, sandbox.ErrNotCopied},
		"left, and nothing is sure": {left, sandbox.SavedWork{}, network, false, "", "no network; a.md is not in Drive", network, sandbox.ErrNotCopied},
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
