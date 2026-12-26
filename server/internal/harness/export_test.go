package harness

import "time"

// SetSteerNudgeGraceForTest shortens how long a steer waits on a foreground tool call before
// the call moves to the background; the returned func restores the default.
func SetSteerNudgeGraceForTest(d time.Duration) func() {
	prev := steerNudgeGrace
	steerNudgeGrace = d
	return func() { steerNudgeGrace = prev }
}

// SetIdleCloseGraceForTest shortens the post-task-completion stdin grace timer for tests;
// the returned func restores the default.
func SetIdleCloseGraceForTest(d time.Duration) func() {
	prev := idleCloseGrace
	idleCloseGrace = d
	return func() { idleCloseGrace = prev }
}

// SetCodexLimitsForTest shortens how long a Codex runner waits for a resume and for its other steps before a turn.
func SetCodexLimitsForTest(r *CodexRunner, resume, other time.Duration) {
	r.resumeTimeout, r.handshakeTimeout, r.promptTimeout = resume, other, other
}
