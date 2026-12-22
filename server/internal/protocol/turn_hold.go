package protocol

// TurnHoldMessage is what a person reads when their message waits for an update (TON-386).
const TurnHoldMessage = "Updates are being installed. Your message is saved and will run afterwards."

// TurnHold is GET /api/admin/turn-hold: the operator's hold on new turns.
type TurnHold struct {
	Active    bool   `json:"active"`
	StartedAt string `json:"startedAt,omitempty"`
	StartedBy string `json:"startedBy,omitempty"`
	HeldUntil string `json:"heldUntil,omitempty"`
	EndedAt   string `json:"endedAt,omitempty"`
	// EndedReason: resumed (an operator) | expired (its time was over).
	EndedReason string `json:"endedReason,omitempty"`
	// RunningTurns still run, on every server that shares the database.
	RunningTurns int `json:"runningTurns"`
	// AwaitingPerson: running turns that wait for an answer or an approval.
	AwaitingPerson  int `json:"awaitingPerson"`
	WaitingMessages int `json:"waitingMessages"`
	WaitingThreads  int `json:"waitingThreads"`
}
