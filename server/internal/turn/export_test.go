package turn

import "time"

// SetCheckoutRetryBackoffForTest shortens the pause before a sandbox clone or fetch retry
// (TON-212) and returns the restore func.
func SetCheckoutRetryBackoffForTest(d time.Duration) func() {
	old := checkoutRetryBackoff
	checkoutRetryBackoff = d
	return func() { checkoutRetryBackoff = old }
}
