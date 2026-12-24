package protocol

// Threads that share one cloud sandbox (TON-430). Mirrors packages/core/protocol/cloud-shared-threads.ts.

// CrewPerSandboxInput is PATCH /api/cloud/crew-per-sandbox {crew} (0 = back to unset).
type CrewPerSandboxInput struct {
	Crew int `json:"crew"`
}

// CrewSandbox is where a new crew thread works, in the answer to a create with sandbox "share" or a crew's code (TON-430).
type CrewSandbox struct {
	Shared bool   `json:"shared"`
	With   string `json:"with,omitempty"` // the crew thread whose sandbox it shares (code)
	Why    string `json:"why,omitempty"`  // not shared: it gets a sandbox of its own, because of this
}

// CloudSharedThreads is what a reader learns about the other threads of a sandbox (TON-430). Everything is left out when it
// was never shared, and never in an event, because it depends on who reads.
type CloudSharedThreads struct {
	// SharedWith are the other threads that work there now and that the reader can open, SharedHidden how many more.
	SharedWith   []CloudThreadRef `json:"sharedWith,omitempty"`
	SharedHidden int              `json:"sharedHidden,omitempty"`
	// SharedClosed: nobody new may join, and the threads move out before their next turn.
	SharedClosed bool `json:"sharedClosed,omitempty"`
	// LeftUnsaved left, and their work is not proven saved. LeftUnsavedHidden counts deleted threads too.
	LeftUnsaved       []CloudThreadRef `json:"leftUnsaved,omitempty"`
	LeftUnsavedHidden int              `json:"leftUnsavedHidden,omitempty"`
	// NoThread: no thread uses it any more, it belongs only to its person.
	NoThread bool `json:"noThread,omitempty"`
	// WasShared: it has had more than one thread, also when only one is left.
	WasShared bool `json:"wasShared,omitempty"`
}
