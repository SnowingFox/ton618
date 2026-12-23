package sandbox_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// "Saved" is a proof, not a missing error (TON-362). A save that leaves something out, or can't tell, never lets a
// disk end by itself, and a person who was promised a save hears what is missing.
func TestOnlyAProvenSaveEndsADisk(t *testing.T) {
	ctx := context.Background()
	const sha = "0123456789abcdef"
	for name, tc := range map[string]struct {
		saved sandbox.SavedWork
		ends  bool
	}{
		"everything is there":           {sandbox.SavedWork{Branch: "ton/x", Commit: sha, Complete: true}, true},
		"nothing pushed, one left out":  {sandbox.SavedWork{Branch: "ton/x", NotSaved: []string{".env"}, Complete: true}, false},
		"a commit pushed, one left out": {sandbox.SavedWork{Branch: "ton/x", Commit: sha, NotSaved: []string{".env"}, Complete: true}, false},
		"one left out, no proof":        {sandbox.SavedWork{Branch: "ton/x", Commit: sha, NotSaved: []string{".env"}}, false},
		"a commit pushed, no proof":     {sandbox.SavedWork{Branch: "ton/x", Commit: sha}, false},
		"nothing pushed, no proof":      {sandbox.SavedWork{Branch: "ton/x"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{saved: tc.saved})
			if _, err := e.svc.Pause(ctx, r.ID, person, "request"); err != nil {
				t.Fatal(err)
			}
			e.setDate(r.ID, "-2 days")
			passes(e.svc, 4)
			if got := e.get(r.ID); (d.State(r.ProviderRef) == "") != tc.ends {
				t.Errorf("after its date: provider %q, outcome %q, permit %q", d.State(r.ProviderRef), got.SaveOutcome, got.EndPermit)
			}

			e, d, r = newUsedEnv(t, sandbox.IdlePause, fixedSaver{saved: tc.saved})
			_, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest)
			var kept *sandbox.KeptError
			if (d.State(r.ProviderRef) == "") != tc.ends || errors.As(err, &kept) == tc.ends {
				t.Errorf("End that promised a save: provider %q, %v", d.State(r.ProviderRef), err)
			}
			if !tc.ends { // now they know
				if _, err := e.svc.Kill(ctx, r.ID, seenNow(t, e.store, r.ID), person, protocol.CloudEndRequest); err != nil || d.State(r.ProviderRef) != "" {
					t.Errorf("the second End: provider %q, %v", d.State(r.ProviderRef), err)
				}
			}
		})
	}
}

// All that is missing are files that are never saved, and nobody was warned (TH-2784).
func TestFilesLeftOutKeepTheSandbox(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{saved: sandbox.SavedWork{Branch: "own", NotSaved: []string{"left-out"}, Complete: true}})
	if _, err := e.svc.Pause(ctx, r.ID, person, "request"); err != nil {
		t.Fatal(err)
	}
	e.setDate(r.ID, "-2 days")
	passes(e.svc, 4)
	out := e.get(r.ID)
	if d.State(r.ProviderRef) == "" {
		t.Errorf("disk ended on last save reporting only omitted work, outcome=%q, warned=%v permit=%s events=%v", out.SaveOutcome, out.WarnedAt, out.EndPermit, eventTypes(e.events(r.ID)))
	}
}

// End promised a save, and the save left files out (TH-2784).
func TestEndKeepsFilesThatWereLeftOut(t *testing.T) {
	e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{saved: sandbox.SavedWork{Branch: "own", NotSaved: []string{"local-file"}, Complete: true}})
	seen := sandbox.Seen{Disk: r.Disk()}
	_, err := e.svc.Kill(context.Background(), r.ID, seen, person, protocol.CloudEndRequest)
	var confirm *sandbox.KeptError
	if d.State(r.ProviderRef) == "" || !errors.As(err, &confirm) {
		t.Errorf("End that promised to save got %v, disk state=%q, events=%v", err, d.State(r.ProviderRef), eventTypes(e.events(r.ID)))
	}
}

// They chose End because the work is saved first. A save has failed since (TH-2784).
func TestEndAsksAgainWhenThePromisedSaveCannotRun(t *testing.T) {
	ctx := context.Background()
	e, _, d, r := newFailingSaves(t, errors.New("network"))
	seen := sandbox.Seen{Disk: r.Disk()}
	e.svc.NotePush(ctx, r.ID, r.UseCount, "branch", nil, false, errors.New("network"))
	var request *sandbox.DisksInUseError
	if _, err := e.svc.Kill(ctx, r.ID, seen, person, protocol.CloudEndRequest); !errors.As(err, &request) || d.State(r.ProviderRef) == "" {
		t.Errorf("old End choice: %v", err)
	}
}

// The look at the first warning arrives late: a complete save has settled that one, and another failure came since (TH-2784).
func TestALateLookAtAnOldWarningCountsForNothing(t *testing.T) {
	ctx := context.Background()
	e, _, d, r := newFailingSaves(t, sandbox.ErrProtectedBranch)
	e.svc.NotePush(ctx, r.ID, r.UseCount, "branch", nil, false, errors.New("first problem"))
	first := e.get(r.ID)
	if first.SaveFailedAt == nil || first.WarnedAt != nil {
		t.Fatal("expected first warning")
	}
	// The owner saw the first warning. Its acknowledgement is still in flight.
	e.svc.NotePush(ctx, r.ID, r.UseCount, "branch", nil, true, nil)
	if e.get(r.ID).SaveFailedAt != nil {
		t.Fatal("expected a complete save")
	}
	if err := e.svc.Use(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	next := e.get(r.ID)
	e.svc.NotePush(ctx, r.ID, next.UseCount, "branch", nil, false, sandbox.ErrProtectedBranch)
	if e.get(r.ID).SaveFailedAt == nil {
		t.Fatal("expected another failure")
	}
	if _, err := e.svc.PersonWarned(ctx, first.Disk()); err != nil {
		t.Fatal(err)
	}
	if e.get(r.ID).WarnedAt != nil {
		t.Errorf("old acknowledgement counted for a new warning")
	}
	e.near(r.ID, "-5 days")
	passes(e.svc, 3)
	if d.State(r.ProviderRef) == "" {
		t.Errorf("disk ended without the owner seeing the new failure")
	}
}

// They chose End while the sandbox ran, because its work is saved first. Before the click somebody paused it, so nothing can
// be saved any more. No save has failed, and still that is not what they decided.
func TestEndAsksAgainWhenItWasPausedSince(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.IdlePause, proven)
	if !e.svc.View(r).SavesFirst {
		t.Fatal("a running sandbox promises a save")
	}
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	var ask *sandbox.DisksInUseError
	if _, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest); !errors.As(err, &ask) || d.State(r.ProviderRef) == "" {
		t.Fatalf("End = %v, provider %q, want the question again", err, d.State(r.ProviderRef))
	}
}

// A save has shown that something stays behind, and the provider refuses the pause, so the sandbox runs on. The next End is
// the person's choice to delete it. It doesn't try the same save again and again.
func TestTheSecondEndDeletesARunningSandbox(t *testing.T) {
	ctx := context.Background()
	for name, saved := range map[string]sandbox.SavedWork{
		"files left out": {Branch: "ton/x", NotSaved: []string{".env"}, Complete: true},
		"no proof":       {Branch: "ton/x"},
	} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{saved: saved})
			d.FailNext("pause", errors.New("too many paused"))
			if _, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest); err == nil {
				t.Fatal("the first End deleted it")
			}
			now := e.get(r.ID)
			if now.State != protocol.CloudSandboxRunning || e.svc.View(now).SavesFirst {
				t.Fatalf("sandbox %s, promises a save %v", now.State, e.svc.View(now).SavesFirst)
			}
			if _, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: now.Disk(), NoSave: true}, person, protocol.CloudEndRequest); err != nil || d.State(r.ProviderRef) != "" {
				t.Fatalf("the second End = %v, provider %q", err, d.State(r.ProviderRef))
			}
		})
	}
}

// Files for Drive are only in the sandbox, and the rest of the save was refused. A refusal alone would let the sandbox
// end at its date, but it says nothing about these files (TON-362).
func TestARefusalDoesNotCoverFilesForDrive(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		err     error
		outcome string
	}{
		"only the refusal":         {sandbox.ErrProtectedBranch, "refused"},
		"a copy that can go again": {sandbox.NotCopied(sandbox.ErrProtectedBranch), ""},
		"a file no copy takes":     {sandbox.NotInDrive(sandbox.ErrProtectedBranch), "unproven"},
	} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{err: tc.err})
			_, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, person, protocol.CloudEndRequest)
			var kept *sandbox.KeptError
			if got := e.get(r.ID); !errors.As(err, &kept) || string(got.SaveOutcome) != tc.outcome || d.State(r.ProviderRef) == "" {
				t.Errorf("outcome %q, want %q, provider %q, %v", got.SaveOutcome, tc.outcome, d.State(r.ProviderRef), err)
			}
		})
	}
}
