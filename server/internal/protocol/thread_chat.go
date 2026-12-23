package protocol

// ChatMessage is one message of a thread's conversation, without the work between: what a person or another
// agent wrote, or what the thread answered (`ton threads chat`, TON-428).
type ChatMessage struct {
	// Ref names the message for `ton threads chat --ref` and `--quote`: the turn id, plus "/<steer id>" for a
	// message that arrived while the turn ran, or "/answer".
	Ref       string `json:"ref"`
	TurnID    string `json:"turnId"`
	TurnIndex int    `json:"turnIndex"`
	// From: "person", "thread" (Source names it), "system" (a wake-up, a crew update …) or "self", the answer.
	From        string           `json:"from"`
	Source      *MessageSource   `json:"source,omitempty"`
	Text        string           `json:"text"`
	Attachments []TurnAttachment `json:"attachments,omitempty"`
	At          string           `json:"at,omitempty"`
}

// ThreadChat is GET /api/threads/{id}/chat, oldest message first.
type ThreadChat struct {
	ThreadID   string        `json:"threadId"`
	ThreadCode string        `json:"threadCode,omitempty"`
	Title      string        `json:"title,omitempty"`
	IsCaptain  bool          `json:"isCaptain,omitempty"`
	Messages   []ChatMessage `json:"messages"`
	// Before is the turn index to ask for older messages with (0 = this is the start).
	Before int `json:"before,omitempty"`
}

// SharedDriveFile is GET /api/drive/{captainId}/by-id/{entryId}: the Drive file a message hands over.
type SharedDriveFile struct {
	CaptainID string `json:"captainId"`
	EntryID   string `json:"entryId"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Version   int    `json:"version"`
	MimeType  string `json:"mimeType"`
	SizeBytes int64  `json:"sizeBytes"`
	URL       string `json:"url"`
}
