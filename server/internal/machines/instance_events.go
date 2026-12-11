package machines

import "context"

// InstanceEventSink receives instance events a provider pushes (agent37's
// instance.status.updated webhook), so a sandbox that went down is recovered at once instead of
// after the reconciler's grace period. Implementations must be cheap and non-blocking: the
// caller is an HTTP handler that has to answer within seconds. generation is 0 when the event
// does not carry one.
type InstanceEventSink interface {
	OnInstanceDown(machineID string, generation int64, reason string)
}

// Restarter is implemented by providers that can rebuild a running instance's container in
// place: same disk and env, every process restarted. Prefer it over Stop+Start to recover a
// running instance whose daemon is lost, because a provider's Stop may keep processes (agent37
// sleeps the instance and restores the same processes on Start).
type Restarter interface {
	Restart(ctx context.Context, inst Instance) (InstanceStatus, error)
}
