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
