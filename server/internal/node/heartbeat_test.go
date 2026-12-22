package node

import "time"

// setHeartbeatForTest shrinks the heartbeat; call the returned func to restore it.
func setHeartbeatForTest(interval, timeout time.Duration) (restore func()) {
	i, t := heartbeatInterval, heartbeatTimeout
	heartbeatInterval, heartbeatTimeout = interval, timeout
	return func() { heartbeatInterval, heartbeatTimeout = i, t }
}
