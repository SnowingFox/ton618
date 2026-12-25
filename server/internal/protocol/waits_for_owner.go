package protocol

// WaitsForOwner is something that another person set off in a captain. It started no turn, and the owner's next
// message brings it along (TON-499). It matches @ton618/core/protocol WaitsForOwner.
type WaitsForOwner struct {
	ID         string            `json:"id"`
	Kind       MessageSourceKind `json:"kind,omitempty"`
	ThreadCode string            `json:"threadCode,omitempty"` // the crew thread it comes from
	Status     string            `json:"status,omitempty"`     // crew_update: completed, failed, question_requested, ...
	PersonName string            `json:"personName,omitempty"` // who set it off, "" = not known
}
