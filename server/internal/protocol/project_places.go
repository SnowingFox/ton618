package protocol

import (
	"slices"
	"strings"
)

// ErrCodeProjectPlace is the answer, and the error of a turn, when a project can't run in a place (PlaceProblem).
const ErrCodeProjectPlace = "project_device_only"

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

// WithoutComputer: a local folder whose computer was removed. Its person can put it on another one that they own (TON-577).
func (p Project) WithoutComputer() bool {
	return p.LocalFolder && (strings.TrimSpace(p.TargetID) == "" || p.ComputerRemoved)
}

// Places is where the project may run. A local folder stays on the computer it is on, by its id: not in the cloud, and not on
// another computer of the same person. Every other project goes everywhere, a personal one not to a legacy cloud machine, which
// is listed for the whole workspace with its project.
func (p Project) Places() ProjectPlaces {
	switch {
	case p.WithoutComputer():
		return ProjectPlaces{Why: p.Name + " has no folder on a computer any more, so nothing can run in it"}
	case p.LocalFolder:
		return ProjectPlaces{Devices: []string{p.TargetID}, Why: p.Name + " is a folder on one computer and runs only there"}
	case p.OnlyUserID == "":
		return ProjectPlaces{AnyDevice: true, Cloud: true, Machines: true}
	}
	return ProjectPlaces{AnyDevice: true, Cloud: true, Why: p.Name + " is only yours, and everybody in the workspace sees this cloud machine"}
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
