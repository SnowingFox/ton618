package protocol

// WorkPause is why new work waits (TON-621). JSON: @ton618/core/protocol WorkPause.
type WorkPause struct {
	Code     string        `json:"code"` // out_of_credits | member_cap | organization_cap
	Message  string        `json:"message"`
	ResetsAt string        `json:"resetsAt,omitempty"`
	RaisedBy []PauseRaiser `json:"raisedBy,omitempty"`
}

// PauseRaiser can add credits or raise the cap. Name is empty when only an email address is known.
type PauseRaiser struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}
