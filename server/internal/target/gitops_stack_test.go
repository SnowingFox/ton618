package target_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestStackLayersReadsParentAheadBehindAndLanded(t *testing.T) {
	lt, repo, run := gitTestTarget(t)
	ctx := context.Background()
	gt, ok := target.Git(lt).(interface {
		SetBranchParent(ctx context.Context, cwd, branch, parent string) error
		StackLayers(ctx context.Context, cwd string, branches []string) ([]protocol.BranchLayer, error)
	})
	if !ok {
		t.Fatal("local target must provide the stack-layer git ops")
	}

	// main <- layer-1 <- layer-2 ; layer-1 gets a commit after layer-2 branched off it.
	run(repo, "switch", "-q", "-c", "layer-1")
	run(repo, "commit", "-q", "--allow-empty", "-m", "l1 interface")
	run(repo, "switch", "-q", "-c", "layer-2")
	run(repo, "commit", "-q", "--allow-empty", "-m", "l2 work")
	run(repo, "switch", "-q", "layer-1")
	run(repo, "commit", "-q", "--allow-empty", "-m", "l1 more")

	if err := gt.SetBranchParent(ctx, repo, "layer-1", "origin/main"); err != nil {
		t.Fatalf("SetBranchParent layer-1: %v", err)
	}
	if err := gt.SetBranchParent(ctx, repo, "layer-2", "layer-1"); err != nil {
		t.Fatalf("SetBranchParent layer-2: %v", err)
	}
	if err := gt.SetBranchParent(ctx, repo, "layer-2", "layer-2"); err == nil {
		t.Fatal("a branch cannot be its own parent")
	}
	if got := run(repo, "config", "--get", "branch.layer-1.galaxia-parent"); got != "main" {
		t.Fatalf("origin/ prefix must be stripped, got %q", got)
	}
	if got, want := run(repo, "config", "--get", "branch.layer-2.galaxia-parent-sha"), run(repo, "merge-base", "layer-1", "layer-2"); got != want {
		t.Fatalf("parent sha = %q, want fork point %q", got, want)
	}

	all, err := gt.StackLayers(ctx, repo, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("StackLayers(all): %+v err=%v", all, err)
	}
	byBranch := map[string]int{}
	for i, l := range all {
		byBranch[l.Branch] = i
	}
	l1, l2 := all[byBranch["layer-1"]], all[byBranch["layer-2"]]
	if l1.Parent != "main" || l1.Ahead != 2 || l1.Behind != 0 {
		t.Fatalf("layer-1: %+v", l1)
	}
	if l2.Parent != "layer-1" || l2.Ahead != 1 || l2.Behind != 1 || l2.Head == "" || l2.ParentHead == "" {
		t.Fatalf("layer-2 must be 1 ahead / 1 behind layer-1: %+v", l2)
	}

	run(repo, "config", "branch.layer-2.galaxia-landed", "layer-1")
	only, err := gt.StackLayers(ctx, repo, []string{"layer-2", "bad name", "layer-2"})
	if err != nil || len(only) != 1 || only[0].LandedInto != "layer-1" {
		t.Fatalf("StackLayers(named): %+v err=%v", only, err)
	}

	// An unstacked branch reports no parent.
	run(repo, "branch", "solo", "main")
	solo, err := gt.StackLayers(ctx, repo, []string{"solo"})
	if err != nil || len(solo) != 1 || solo[0].Parent != "" || solo[0].Behind != 0 {
		t.Fatalf("solo: %+v err=%v", solo, err)
	}
}

func TestParseStackLayers(t *testing.T) {
	got := target.ParseStackLayers("a\tmain\tsha1\tsha0\t3\t2\t\n\nb\t\t\t\t\t\t\nc\ta\tx\ty\t1\t0\ta\n")
	if len(got) != 3 || got[0].Ahead != 3 || got[0].Behind != 2 || got[1].Parent != "" || got[2].LandedInto != "a" {
		t.Fatalf("ParseStackLayers: %+v", got)
	}
}

func TestIsTrunkBranchName(t *testing.T) {
	for _, name := range []string{"main", "origin/main", "refs/heads/master", "develop"} {
		if !target.IsTrunkBranchName(name) {
			t.Fatalf("%q should be trunk", name)
		}
	}
	for _, name := range []string{"fix/signup-api", "main-2", "feat/main"} {
		if target.IsTrunkBranchName(name) {
			t.Fatalf("%q should not be trunk", name)
		}
	}
}

// TON-187: branches stacked before the rename carry ton-parent / ton-parent-sha / ton-landed
// in their git config. They are still read; the galaxia-* key wins when both exist.
func TestStackLayersReadsLegacyTonKeys(t *testing.T) {
	lt, repo, run := gitTestTarget(t)
	ctx := context.Background()
	stack, ok := target.Git(lt).(interface {
		SetBranchParent(ctx context.Context, cwd, branch, parent string) error
		StackLayers(ctx context.Context, cwd string, branches []string) ([]protocol.BranchLayer, error)
	})
	if !ok {
		t.Fatal("local target must provide the stack-layer git ops")
	}

	run(repo, "switch", "-q", "-c", "old-layer")
	run(repo, "commit", "-q", "--allow-empty", "-m", "old work")
	sha := run(repo, "rev-parse", "HEAD")
	// Written by the previous release: only the ton-* keys exist.
	run(repo, "config", "branch.old-layer.ton-parent", "main")
	run(repo, "config", "branch.old-layer.ton-parent-sha", sha)
	run(repo, "config", "branch.old-layer.ton-landed", "batch")

	// Listing with no branch arguments finds legacy-only stacked branches too.
	all, err := stack.StackLayers(ctx, repo, nil)
	if err != nil || len(all) != 1 || all[0].Branch != "old-layer" {
		t.Fatalf("StackLayers(all) with legacy keys: %+v err=%v", all, err)
	}
	if all[0].Parent != "main" || all[0].LandedInto != "batch" {
		t.Fatalf("legacy keys not read: %+v", all[0])
	}
	named, err := stack.StackLayers(ctx, repo, []string{"old-layer"})
	if err != nil || len(named) != 1 || named[0].Parent != "main" || named[0].ParentHead == "" {
		t.Fatalf("StackLayers(named) legacy: %+v err=%v", named, err)
	}

	// The new key wins when both are present.
	run(repo, "switch", "-q", "main")
	run(repo, "branch", "batch")
	if err := stack.SetBranchParent(ctx, repo, "old-layer", "batch"); err != nil {
		t.Fatal(err)
	}
	if got := run(repo, "config", "--get", "branch.old-layer.galaxia-parent"); got != "batch" {
		t.Fatalf("SetBranchParent wrote galaxia-parent = %q", got)
	}
	named, err = stack.StackLayers(ctx, repo, []string{"old-layer"})
	if err != nil || len(named) != 1 || named[0].Parent != "batch" {
		t.Fatalf("new key must win over the legacy one: %+v err=%v", named, err)
	}
}
