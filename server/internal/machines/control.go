package machines

import "errors"

// ErrMachineNotFound means no machines row has that id (or target). Store implementations wrap
// it together with their own not-found error.
var ErrMachineNotFound = errors.New("machine not found")

// RefInspector is implemented by providers whose instance refs (InstanceStatus.ProviderRef from
// Create/Inspect/List) identify the machine and generation they belong to. The reconciler uses
// it to find orphan instances and the pool node a volume lives on. generation is 0 when the ref
// does not carry one (one instance per machine, e.g. Cloudflare's Durable Object).
type RefInspector interface {
	MachineRef(ref string) (machineID string, generation int64, poolNodeID string, ok bool)
}
