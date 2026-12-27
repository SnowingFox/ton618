package protocol

// WaitsForOwner is something that waits for the person who reads the thread. Another person set it off in their captain: it
// started no turn, and their next message brings it along (TON-499). Or it is ReadNow. It matches @ton618/core/protocol WaitsForOwner.
type WaitsForOwner struct {
	ID         string            `json:"id"`
	Kind       MessageSourceKind `json:"kind,omitempty"`
	ThreadCode string            `json:"threadCode,omitempty"` // the crew thread it comes from
	Status     string            `json:"status,omitempty"`     // crew_update: completed, failed, question_requested, ...
	PersonName string            `json:"personName,omitempty"` // who set it off, "" = not known, or the reader
	// ReadNow: their next message leaves it behind, because the model or the Git host of the thread needs a confirmed person.
	// It waits until they take it in themselves (TurnIntentReadWaiting, TON-541).
	ReadNow bool `json:"readNow,omitempty"`
}
