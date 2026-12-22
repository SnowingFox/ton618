package protocol

// TurnHoldMessage is what a person reads when their message waits for an update (TON-386).
const TurnHoldMessage = "Updates are being installed. Your message is saved and will run afterwards."

// TurnHold is GET /api/admin/turn-hold: the hold on new turns.
type TurnHold struct {
	Active bool `json:"active"`
	// Ready: the server can be stopped. No turn runs, every crew update is stored, no sandbox starts.
	Ready     bool   `json:"ready"`
	StartedAt string `json:"startedAt,omitempty"`
	// StartedBy is a person's name, or what a script calls itself.
	StartedBy string `json:"startedBy,omitempty"`
	Reason    string `json:"reason,omitempty"`
	HeldUntil string `json:"heldUntil,omitempty"`
	EndedAt   string `json:"endedAt,omitempty"`
	EndedBy   string `json:"endedBy,omitempty"`
	// EndedReason: resumed (somebody ended it) | expired (its time was over).
	EndedReason string `json:"endedReason,omitempty"`
	// RunningTurns still run, on every server that shares the database.
	RunningTurns int `json:"runningTurns"`
	// AwaitingPerson: running turns that wait for an answer or an approval.
	AwaitingPerson int `json:"awaitingPerson"`
	// UnsavedUpdates: crew updates the server can't save right now. Their turns count as running.
	UnsavedUpdates int `json:"unsavedUpdates"`
	// StartingSandboxes: sandboxes that are being started or woken right now.
	StartingSandboxes int `json:"startingSandboxes"`
	WaitingMessages   int `json:"waitingMessages"`
	WaitingThreads    int `json:"waitingThreads"`
}
