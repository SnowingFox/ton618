package protocol

// CloudLimits are the workspace's effective lifecycle limits.
type CloudLimits struct {
	MaxRunning                 int    `json:"maxRunning"`
	IdleAction                 string `json:"idleAction"` // pause | kill
	IdleAfterSeconds           int64  `json:"idleAfterSeconds"`
	PausedRetentionSeconds     int64  `json:"pausedRetentionSeconds"`
	MaxRunSeconds              int64  `json:"maxRunSeconds"`
	SnapshotExpireAfterSeconds int64  `json:"snapshotExpireAfterSeconds"`
}

// CloudRunning is how many sandboxes of one person run now, over all their workspaces, and how many may (TON-495). One that crew
// share counts once, sleeping ones don't count.
type CloudRunning struct {
	Running int `json:"running"`
	Allowed int `json:"allowed"`
}
