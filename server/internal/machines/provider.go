package machines

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Capabilities describes what a provider can do; the controller picks lifecycle strategies
// from these instead of assuming every provider has the same stop/start semantics.
type Capabilities struct {
	PersistentDisk   bool     `json:"persistentDisk"`   // disk survives Stop (docker volume, EBS)
	StopStart        bool     `json:"stopStart"`        // Stop keeps the instance restartable
	NativeSnapshot   bool     `json:"nativeSnapshot"`   // provider-native filesystem snapshot
	SnapshotTTL      string   `json:"snapshotTtl"`      // e.g. "720h" for Cloudflare, "" = none
	MemorySnapshot   bool     `json:"memorySnapshot"`   // RAM/process restore (none today)
	PortForward      bool     `json:"portForward"`      // preview URLs
	MaxVCPU          int      `json:"maxVcpu"`          // 0 = unlimited
	MaxMemoryGB      int      `json:"maxMemoryGb"`      // 0 = unlimited
	MaxDiskGB        int      `json:"maxDiskGb"`        // 0 = unlimited
	Sizes            []string `json:"sizes,omitempty"`  // allowed size ids; empty = all fitting Max*
	ManagedLifecycle bool     `json:"managedLifecycle"` // provider may stop instances on its own (CF inactivity)
	Local            bool     `json:"local"`            // runs on this server's node(s)
}

// CreateRequest asks a provider for a new instance of a machine generation.
type CreateRequest struct {
	MachineID      string
	WorkspaceID    string
	Generation     int64
	IdempotencyKey string // machineID/generation: retries must not create twice
	Size           Size
	EffectiveCPU   float64           // after local clamping (docker --cpus)
	EffectiveMemMB int               // after local clamping (docker --memory)
	Image          string            // base image or prebuild image / native snapshot ref
	NativeSnapshot string            // restore from this provider snapshot instead of Image
	VolumeRef      string            // reuse this volume (docker) when hibernated
	PoolNodeID     string            // docker: node whose docker daemon to use
	Env            map[string]string // daemon env: TON618_SERVER_WS, TON618_NODE_TOKEN, TON618_NODE_ID, ...
	Labels         map[string]string
}

// InstanceStatus is what a provider reports about an instance.
type InstanceStatus struct {
	ProviderRef string
	VolumeRef   string
	State       InstanceState
	Detail      string
}

// NativeSnapshotRef is an opaque provider snapshot handle.
type NativeSnapshotRef struct {
	Ref       string
	SizeBytes int64
	ExpiresAt *time.Time
}

// Provider manages compute instances. Implementations: providers/docker, providers/cloudflare.
// All methods must be idempotent for the same (MachineID, Generation).
type Provider interface {
	ID() ProviderID
	Capabilities() Capabilities
	// Available reports whether the provider can currently place instances (configured, reachable).
	Available(ctx context.Context) error
	Create(ctx context.Context, req CreateRequest) (InstanceStatus, error)
	Start(ctx context.Context, inst Instance) (InstanceStatus, error)
	// Stop releases compute. With PersistentDisk the disk survives; otherwise callers must
	// Snapshot first (the controller does this).
	Stop(ctx context.Context, inst Instance) error
	// Snapshot captures a native filesystem snapshot of a running instance (NativeSnapshot only).
	Snapshot(ctx context.Context, inst Instance, name string) (NativeSnapshotRef, error)
	DeleteSnapshot(ctx context.Context, ref string) error
	// Destroy removes the instance. keepVolume keeps the persistent volume (hibernate).
	Destroy(ctx context.Context, inst Instance, keepVolume bool) error
	// DeleteVolume removes a kept volume (reclaim).
	DeleteVolume(ctx context.Context, volumeRef string, poolNodeID string) error
	Inspect(ctx context.Context, inst Instance) (InstanceStatus, error)
	// List returns provider refs of all instances this server manages (for orphan GC).
	List(ctx context.Context) ([]InstanceStatus, error)
	// KeepAlive tells providers with ManagedLifecycle that the instance is still wanted
	// (CF: re-arm setInactivityTimeout). No-op elsewhere.
	KeepAlive(ctx context.Context, inst Instance, until time.Time) error
}

// VolumeInspector is implemented by providers whose kept volumes can disappear on their own
// (removed by hand, lost with a host). VolumeExists reports whether volumeRef still exists, so
// a wake recreates the sandbox from its snapshot and checkpoint instead of an empty disk.
type VolumeInspector interface {
	VolumeExists(ctx context.Context, volumeRef, poolNodeID string) (bool, error)
}

// Registry holds configured providers.
type Registry struct {
	mu        sync.RWMutex
	providers map[ProviderID]Provider
	order     []ProviderID // placement preference
}

// NewRegistry returns an empty provider registry.
func NewRegistry() *Registry {
	return &Registry{providers: map[ProviderID]Provider{}}
}

// Register adds p; earlier registrations are preferred by the scheduler.
func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[p.ID()]; !exists {
		r.order = append(r.order, p.ID())
	}
	r.providers[p.ID()] = p
}

// Get returns a provider by id.
func (r *Registry) Get(id ProviderID) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	if !ok {
		return nil, fmt.Errorf("machine provider %q is not configured", id)
	}
	return p, nil
}

// List returns providers in preference order.
func (r *Registry) List() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.providers[id])
	}
	return out
}

// IDs returns configured provider ids sorted.
func (r *Registry) IDs() []ProviderID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ProviderID, 0, len(r.providers))
	for id := range r.providers {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Fits reports whether size s is allowed by capabilities c.
func (c Capabilities) Fits(s Size) bool {
	if len(c.Sizes) > 0 {
		for _, id := range c.Sizes {
			if id == s.ID {
				return true
			}
		}
		return false
	}
	if c.MaxVCPU > 0 && s.VCPU > c.MaxVCPU {
		return false
	}
	if c.MaxMemoryGB > 0 && s.MemoryGB > c.MaxMemoryGB {
		return false
	}
	return true
}
