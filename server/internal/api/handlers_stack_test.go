package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestBuildBotStackLayersLinksParentsChildrenAndRestack(t *testing.T) {
	raw := []protocol.BranchLayer{
		{Branch: "feat/ui", Parent: "feat/api", Ahead: 2, Behind: 3},
		{Branch: "feat/api", Parent: "batch/x", Ahead: 4},
		{Branch: "feat/done", Parent: "batch/x", Behind: 5, LandedInto: "batch/x"},
		{Branch: "solo"},
	}
	byBranch := map[string]protocol.Thread{
		"feat/api": {ID: "t-api", Code: "TH-1", Title: "API", Status: protocol.ThreadStatusRunning},
		"feat/ui":  {ID: "t-ui", Code: "TH-2", Title: "UI"},
	}
	got := buildBotStackLayers(raw, byBranch)
	if len(got) != 3 {
		t.Fatalf("unstacked branches must be dropped: %+v", got)
	}
	// Bottom-up: depth-1 layers (on batch/x) before feat/ui.
	if got[0].Branch != "feat/api" || got[1].Branch != "feat/done" || got[2].Branch != "feat/ui" {
		t.Fatalf("order: %v %v %v", got[0].Branch, got[1].Branch, got[2].Branch)
	}
	api, ui := got[0], got[2]
	if api.ThreadCode != "TH-1" || len(api.Children) != 1 || api.Children[0] != "feat/ui" || api.NeedsRestack {
		t.Fatalf("feat/api: %+v", api)
	}
	if !ui.NeedsRestack || ui.ParentThreadID != "t-api" || ui.ThreadID != "t-ui" {
		t.Fatalf("feat/ui must need a restack under TH-1: %+v", ui)
	}
	if got[1].NeedsRestack {
		t.Fatal("a landed layer never needs a restack")
	}
}
