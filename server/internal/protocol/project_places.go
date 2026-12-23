package protocol

import (
	"slices"
	"strings"
)

// ProjectPlaces is where a project may run (TON-369). The app and the CLI go by it (projectPlaceProblem
// in @ton618/core), and the server refuses the same (PlaceProblem). The zero value is nowhere.
type ProjectPlaces struct {
	// AnyDevice: every device and SSH host of the person. Otherwise only Devices, by their ids.
	AnyDevice bool     `json:"anyDevice"`
	Devices   []string `json:"devices,omitempty"`
	Cloud     bool     `json:"cloud"`
	// Machines are the legacy cloud machines, which everybody in the workspace sees.
	Machines bool `json:"machines"`
	// Why is the reason when it isn't everywhere, for the person.
	Why string `json:"why,omitempty"`
}

// Places is where the project may run. One of one person whose Git address isn't saved stays on the
// device it was made on, by its id: not in the cloud, and not on another computer of the same person.
// With an address it goes everywhere but to a legacy cloud machine, which is listed for the whole
// workspace with its project.
func (p Project) Places() ProjectPlaces {
	switch {
	case p.OnlyUserID == "":
		return ProjectPlaces{AnyDevice: true, Cloud: true, Machines: true}
	case strings.TrimSpace(p.RepoURL) != "":
		return ProjectPlaces{AnyDevice: true, Cloud: true, Why: p.Name + " is only yours, and everybody in the workspace sees this cloud machine"}
	case p.TargetID == "":
		return ProjectPlaces{Why: p.Name + " ran only on its device, which was removed. Give it a Git address that works in the project's settings"}
	}
	return ProjectPlaces{Devices: []string{p.TargetID}, Why: p.Name + " runs only on its device until its Git address works. Check it again in the project's settings"}
}

// PlaceProblem is why the project can't run on tgt, "" when it can.
func (p Project) PlaceProblem(tgt ExecutionTarget) string {
	places := p.Places()
	allowed := places.AnyDevice || slices.Contains(places.Devices, tgt.ID)
	switch {
	case tgt.MachineID != "":
		allowed = places.Machines
	case tgt.Kind == TargetKindCloud:
		allowed = places.Cloud
	}
	if allowed {
		return ""
	}
	return places.Why
}
