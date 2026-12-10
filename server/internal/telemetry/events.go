package telemetry

// Event types and data conventions the admin queries aggregate on. Components may emit other
// types; these are the ones with meaning in AdminOverview / AdminStability.
const (
	EventServerStarted = "server.started" // data: {version, addr, authMode}
	EventServerStopped = "server.stopped"

	EventRunStarted   = "run.started"
	EventRunCompleted = "run.completed"
	EventRunFailed    = "run.failed" // severity error; data: {error}
	EventRunCancelled = "run.cancelled"

	EventMachineCreated = "machine.created" // data: {size, provider, prebuildId?} — prebuildId set = prebuild hit
	EventMachineWaking  = "machine.waking"  // counted as a wake in stability series
	EventMachineSleep   = "machine.sleeping"
	EventMachineError   = "machine.error" // severity error; data: {error|message, code?}
	EventMachineOOM     = "machine.oom"   // data: {count?}

	EventCheckpointCommitted     = "checkpoint.committed" // data: {checkpointId, sizeBytes, fileCount}
	EventCheckpointFailed        = "checkpoint.failed"    // data: {phase: capture|restore, error}
	EventCheckpointRestored      = "checkpoint.restored"
	EventCheckpointRestoreFailed = "checkpoint.restore_failed"

	EventPrebuildReady  = "prebuild.ready"
	EventPrebuildFailed = "prebuild.failed"

	// EventNodeDisconnected is a daemon node dropping its /ws/nodes connection unexpectedly.
	EventNodeDisconnected = "node.disconnected"
	// EventReconcilerPrefix: any "reconciler.*" event is a repair (retry, orphan destroyed, state fixed).
	EventReconcilerPrefix = "reconciler."
)

// Span names recorded by the turn tracer (children of the root "turn" span).
const (
	SpanTurn               = "turn"
	SpanMachineEnsureReady = "machine.ensure_ready" // its duration is the run's wakeMs
	SpanHarnessStart       = "harness.start"        // its end marks the run's startup (coldStartMs)
)
