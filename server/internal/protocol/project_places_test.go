package protocol

import (
	"slices"
	"strings"
	"testing"
)

// Places and PlaceProblem are one rule (TON-369): what the app shows is what the server refuses.
func TestProjectPlaces(t *testing.T) {
	targets := map[string]ExecutionTarget{
		"mac": {ID: "mac", Kind: TargetKindLocal}, "linux": {ID: "linux", Kind: TargetKindSSH},
		"machine": {ID: "vm", Kind: TargetKindSSH, MachineID: "m"}, "cloud": {ID: "tgt-cloud-ws", Kind: TargetKindCloud}, "nowhere": {},
	}
	const address = "https://github.com/acme/web.git"
	for _, c := range []struct {
		name    string
		project Project
		allowed []string
		why     string
	}{
		{"shared", Project{TargetID: "mac"}, []string{"cloud", "linux", "mac", "machine", "nowhere"}, ""},
		{"its device only", Project{TargetID: "mac", OnlyUserID: "ada"}, []string{"mac"}, "runs only on its device"},
		{"with an address", Project{TargetID: "mac", OnlyUserID: "ada", RepoURL: address}, []string{"cloud", "linux", "mac", "nowhere"}, "everybody in the workspace sees"},
		{"device removed", Project{OnlyUserID: "ada"}, nil, "which was removed"},
	} {
		c.project.Name = "Notes"
		var allowed []string
		for name, tgt := range targets {
			why := c.project.PlaceProblem(tgt)
			if why == "" {
				allowed = append(allowed, name)
			} else if !strings.HasPrefix(why, "Notes ") || !strings.Contains(why, c.why) {
				t.Errorf("%s on %s: %q", c.name, name, why)
			}
		}
		if slices.Sort(allowed); !slices.Equal(allowed, c.allowed) {
			t.Errorf("%s runs on %v, want %v", c.name, allowed, c.allowed)
		}
	}
}
