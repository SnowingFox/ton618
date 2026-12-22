package turn

import "time"

// SetCheckoutRetryBackoffForTest shortens the pause before a sandbox clone or fetch retry
// (TON-212) and returns the restore func.
func SetCheckoutRetryBackoffForTest(d time.Duration) func() {
	old := checkoutRetryBackoff
	checkoutRetryBackoff = d
	return func() { checkoutRetryBackoff = old }
}

// SetReconnectNoticeDelay changes when the chat says "Reconnecting"; the returned func restores it.
func SetReconnectNoticeDelay(d time.Duration) (restore func()) {
	old := reconnectNoticeDelay
	reconnectNoticeDelay = d
	return func() { reconnectNoticeDelay = old }
}
