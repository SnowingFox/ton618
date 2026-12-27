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
		{"a folder", Project{TargetID: "mac", OnlyUserID: "ada", LocalFolder: true}, []string{"mac"}, "runs only there"},
		{"a folder that others work in", Project{TargetID: "mac", LocalFolder: true}, []string{"mac"}, "runs only there"},
		{"with an address", Project{TargetID: "mac", OnlyUserID: "ada", RepoURL: address}, []string{"cloud", "linux", "mac", "nowhere"}, "everybody in the workspace sees"},
		{"its computer removed", Project{OnlyUserID: "ada", LocalFolder: true}, nil, "has no folder on a computer"},
		{"its computer removed, and still named", Project{TargetID: "mac", LocalFolder: true, ComputerRemoved: true}, nil, "has no folder on a computer"},
		{"with an address, its computer removed", Project{TargetID: "mac", RepoURL: address, ComputerRemoved: true}, []string{"cloud", "linux", "mac", "machine", "nowhere"}, ""},
	} {
		c.project.Name = "Notes"
		if gone := strings.HasPrefix(c.name, "its computer removed"); c.project.WithoutComputer() != gone {
			t.Errorf("%s: without a computer %t", c.name, !gone)
		}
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
