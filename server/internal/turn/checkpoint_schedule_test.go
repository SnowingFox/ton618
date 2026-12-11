package turn

import (
	"context"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

type schedulingGate struct {
	machines.NoopGate
	mu        sync.Mutex
	scheduled []string
}

func (g *schedulingGate) ScheduleCheckpoint(machineID string) {
	g.mu.Lock()
	g.scheduled = append(g.scheduled, machineID)
	g.mu.Unlock()
}

type fakeTurnLease struct{ id string }

func (l fakeTurnLease) Release(context.Context) {}
func (l fakeTurnLease) MachineID() string       { return l.id }
func (l fakeTurnLease) Generation() int64       { return 1 }

func TestScheduleTurnCheckpointOnlyForMachineTurns(t *testing.T) {
	c := &Coordinator{}
	// No gate (NoopGate cannot schedule) and no lease: nothing happens, nothing panics.
	c.scheduleTurnCheckpoint(nil)
	c.scheduleTurnCheckpoint(&managedTurn{})
	c.scheduleTurnCheckpoint(&managedTurn{res: &turnResources{lease: fakeTurnLease{id: "m1"}}})

	g := &schedulingGate{}
	c.SetMachineGate(g)
	c.scheduleTurnCheckpoint(&managedTurn{res: &turnResources{}})                               // local / devbox turn
	c.scheduleTurnCheckpoint(&managedTurn{res: &turnResources{lease: fakeTurnLease{}}})         // no machine id
	c.scheduleTurnCheckpoint(&managedTurn{res: &turnResources{lease: fakeTurnLease{id: "m1"}}}) // cloud turn
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.scheduled) != 1 || g.scheduled[0] != "m1" {
		t.Fatalf("scheduled = %v", g.scheduled)
	}
}
