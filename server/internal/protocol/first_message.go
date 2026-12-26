package protocol

// FirstMessage says what became of the message a thread was created with (TON-543). A thread that is there says nothing
// about it: a client keeps the text until it is stored.
type FirstMessage struct {
	// Stored: it is in the thread, as its first turn or waiting to become one.
	Stored bool `json:"stored"`
	// Waits is why it has not started yet, in words. "" = it has.
	Waits string `json:"waits,omitempty"`
}
