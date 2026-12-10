package protocol

// BrowserTab matches @ton618/core/protocol BrowserTab: one tab of the browser that runs in
// the ton618 desktop app and is driven by `ton browser ...` through /api/browser.
type BrowserTab struct {
	TabID        string `json:"tabId"`
	ThreadID     string `json:"threadId,omitempty"`
	URL          string `json:"url"`
	Title        string `json:"title"`
	Loading      bool   `json:"loading"`
	CanGoBack    bool   `json:"canGoBack,omitempty"`
	CanGoForward bool   `json:"canGoForward,omitempty"`
	CreatedAt    string `json:"createdAt"`
}
