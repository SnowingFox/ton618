package protocol

// CloudDesktopSession is POST /api/cloud/sandboxes/{id}/desktop/start (TON-225).
type CloudDesktopSession struct {
	Ready    bool   `json:"ready"`
	Port     int    `json:"port"`
	WSPath   string `json:"wsPath"`
	Display  string `json:"display,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	ViewOnly bool   `json:"viewOnly"`
}
