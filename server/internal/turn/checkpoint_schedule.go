package turn

import "github.com/SnowingFox/ton618/server/internal/machines"

// scheduleTurnCheckpoint asks the machine gate to checkpoint the turn's cloud sandbox once the
// thread goes quiet (machines.CheckpointScheduler, debounced by the lifecycle controller). It
// does nothing for turns that did not run on a managed machine or when the gate cannot
// schedule checkpoints. It never blocks.
func (c *Coordinator) scheduleTurnCheckpoint(m *managedTurn) {
	if m == nil || m.res == nil || m.res.lease == nil {
		return
	}
	machineID := m.res.lease.MachineID()
	if machineID == "" {
		return
	}
	if s, ok := c.gate().(machines.CheckpointScheduler); ok {
		s.ScheduleCheckpoint(machineID)
	}
}
