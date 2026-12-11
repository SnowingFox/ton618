package lifecycle

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// --- clock ---

type fakeClock struct {
	mu     sync.Mutex
	offset time.Duration
	frozen time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.frozen.IsZero() {
		return c.frozen
	}
	return time.Now().UTC().Add(c.offset)
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset += d
	if !c.frozen.IsZero() {
		c.frozen = c.frozen.Add(d)
	}
}

func (c *fakeClock) Freeze(t time.Time) {
	c.mu.Lock()
	c.frozen = t.UTC()
	c.mu.Unlock()
}

// --- store ---

type fakeStore struct {
	mu             sync.Mutex
	machines       map[string]machines.Machine
	order          []string
	targets        map[string]protocol.ExecutionTarget
	instances      map[string]machines.Instance // by instance id
	leases         map[string]machines.Lease
	leaseOrder     []string
	threads        map[string][]string
	removedTargets []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		machines: map[string]machines.Machine{}, targets: map[string]protocol.ExecutionTarget{},
		instances: map[string]machines.Instance{}, leases: map[string]machines.Lease{}, threads: map[string][]string{},
	}
}

func notFound(id string) error { return fmt.Errorf("machine %s: %w", id, machines.ErrMachineNotFound) }

func (s *fakeStore) CreateMachine(_ context.Context, m machines.Machine, tgt *protocol.ExecutionTarget) (machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.machines[m.ID]; ok {
		return machines.Machine{}, fmt.Errorf("duplicate machine %s", m.ID)
	}
	if tgt != nil {
		s.targets[tgt.ID] = *tgt
		m.TargetID = tgt.ID
	}
	m.NodeID = machines.NodeIDFor(m.ID)
	m.StateVersion = 0
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	m.UpdatedAt = m.CreatedAt
	s.machines[m.ID] = m
	s.order = append(s.order, m.ID)
	return m, nil
}

// put inserts or replaces a machine row as is (test setup).
func (s *fakeStore) put(m machines.Machine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.machines[m.ID]; !ok {
		s.order = append(s.order, m.ID)
	}
	m.NodeID = machines.NodeIDFor(m.ID)
	s.machines[m.ID] = m
}

func (s *fakeStore) GetMachine(_ context.Context, id string) (machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.machines[id]
	if !ok {
		return machines.Machine{}, notFound(id)
	}
	return m, nil
}

func (s *fakeStore) GetMachineByTarget(_ context.Context, targetID string) (machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		if m := s.machines[id]; m.TargetID == targetID && targetID != "" {
			return m, nil
		}
	}
	return machines.Machine{}, notFound(targetID)
}

func (s *fakeStore) ListMachines(_ context.Context, ws, project string) ([]machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []machines.Machine{}
	for _, id := range s.order {
		m := s.machines[id]
		if m.State == machines.StateDeleted || (ws != "" && m.WorkspaceID != ws) || (project != "" && m.ProjectID != project) {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *fakeStore) TransitionMachine(_ context.Context, id string, expect int64, mutate func(*machines.Machine)) (machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.machines[id]
	if !ok {
		return machines.Machine{}, notFound(id)
	}
	if cur.StateVersion != expect {
		return cur, machines.ErrStateConflict
	}
	next := cur
	if mutate != nil {
		mutate(&next)
	}
	next.StateVersion = cur.StateVersion + 1
	if next.UpdatedAt.Equal(cur.UpdatedAt) || next.UpdatedAt.IsZero() {
		next.UpdatedAt = time.Now().UTC()
	}
	s.machines[id] = next
	return next, nil
}

func (s *fakeStore) UpdateMachineFields(_ context.Context, id string, p machines.MachinePatch) (machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.machines[id]
	if !ok {
		return machines.Machine{}, notFound(id)
	}
	if p.Name != nil {
		m.Name = *p.Name
	}
	if p.Size != nil {
		m.Size = *p.Size
	}
	if p.ClearKeepAwake {
		m.KeepAwakeUntil = nil
	} else if p.KeepAwakeUntil != nil {
		t := *p.KeepAwakeUntil
		m.KeepAwakeUntil = &t
	}
	if p.LastActiveAt != nil && p.LastActiveAt.After(m.LastActiveAt) {
		m.LastActiveAt = *p.LastActiveAt
	}
	if p.LastCheckpointID != nil {
		m.LastCheckpointID = *p.LastCheckpointID
	}
	if len(p.Metadata) > 0 {
		meta := map[string]string{}
		for k, v := range m.Metadata {
			meta[k] = v
		}
		for k, v := range p.Metadata {
			if v == "" {
				delete(meta, k)
			} else {
				meta[k] = v
			}
		}
		m.Metadata = meta
	}
	s.machines[id] = m
	return m, nil
}

func (s *fakeStore) SoftDeleteMachine(_ context.Context, id string) (machines.Machine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.machines[id]
	if !ok {
		return machines.Machine{}, notFound(id)
	}
	m.State, m.DesiredState, m.AwakeSince, m.KeepAwakeUntil = machines.StateDeleted, machines.StateDeleted, nil, nil
	m.StateVersion++
	s.machines[id] = m
	return m, nil
}

func (s *fakeStore) CreateInstance(_ context.Context, inst machines.Instance) (machines.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if inst.ID == "" {
		inst.ID = fmt.Sprintf("%s-g%d", inst.MachineID, inst.Generation)
	}
	if inst.State == "" {
		inst.State = machines.InstanceCreating
	}
	if prev, ok := s.instances[inst.ID]; ok {
		if inst.ProviderRef == "" {
			inst.ProviderRef = prev.ProviderRef
		}
		if inst.VolumeRef == "" {
			inst.VolumeRef = prev.VolumeRef
		}
		inst.CreatedAt = prev.CreatedAt
	}
	if inst.CreatedAt.IsZero() {
		inst.CreatedAt = time.Now().UTC()
	}
	s.instances[inst.ID] = inst
	return inst, nil
}

func (s *fakeStore) UpdateInstance(_ context.Context, inst machines.Instance) (machines.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, ok := s.instances[inst.ID]
	if !ok {
		return machines.Instance{}, fmt.Errorf("instance %s not found", inst.ID)
	}
	inst.CreatedAt = prev.CreatedAt
	s.instances[inst.ID] = inst
	return inst, nil
}

func (s *fakeStore) ListInstances(_ context.Context, machineID string, limit int) ([]machines.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []machines.Instance{}
	for _, in := range s.instances {
		if in.MachineID == machineID {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Generation > out[j].Generation })
	if limit <= 0 {
		limit = 50
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStore) instance(machineID string, gen int64) (machines.Instance, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.instances[fmt.Sprintf("%s-g%d", machineID, gen)]
	return in, ok
}

func (s *fakeStore) AcquireLease(_ context.Context, l machines.Lease) (machines.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.MaxUntil != nil && l.ExpiresAt.After(*l.MaxUntil) {
		l.ExpiresAt = *l.MaxUntil
	}
	if l.CreatedAt.IsZero() {
		l.CreatedAt = time.Now().UTC()
	}
	s.leases[l.ID] = l
	s.leaseOrder = append(s.leaseOrder, l.ID)
	return l, nil
}

func (s *fakeStore) RenewLease(_ context.Context, id string, expiresAt, now time.Time) (machines.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.leases[id]
	if !ok || l.ReleasedAt != nil || !l.ExpiresAt.After(now) {
		return machines.Lease{}, machines.ErrLeaseGone
	}
	if l.MaxUntil != nil && expiresAt.After(*l.MaxUntil) {
		expiresAt = *l.MaxUntil
	}
	l.ExpiresAt = expiresAt
	s.leases[id] = l
	return l, nil
}

func (s *fakeStore) ReleaseLease(_ context.Context, id string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.leases[id]; ok && l.ReleasedAt == nil {
		l.ReleasedAt = &now
		s.leases[id] = l
	}
	return nil
}

func (s *fakeStore) ReleaseMachineLeases(_ context.Context, machineID string, kind machines.LeaseKind, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for id, l := range s.leases {
		if l.MachineID == machineID && l.ReleasedAt == nil && (kind == "" || l.Kind == kind) {
			l.ReleasedAt = &now
			s.leases[id] = l
			n++
		}
	}
	return n, nil
}

func (s *fakeStore) activeLocked(machineID string, now time.Time) []machines.Lease {
	out := []machines.Lease{}
	for _, id := range s.leaseOrder {
		l := s.leases[id]
		if l.MachineID == machineID && l.ReleasedAt == nil && l.ExpiresAt.After(now) {
			out = append(out, l)
		}
	}
	return out
}

func (s *fakeStore) ActiveLeases(_ context.Context, machineID string, now time.Time) ([]machines.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeLocked(machineID, now), nil
}

func (s *fakeStore) ActiveLeasesFor(_ context.Context, ids []string, now time.Time) (map[string][]machines.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]machines.Lease{}
	for _, id := range ids {
		if l := s.activeLocked(id, now); len(l) > 0 {
			out[id] = l
		}
	}
	return out, nil
}

func (s *fakeStore) ExpireLeases(_ context.Context, _ string, now time.Time) ([]machines.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []machines.Lease
	for _, id := range s.leaseOrder {
		l := s.leases[id]
		if l.ReleasedAt == nil && !l.ExpiresAt.After(now) {
			t := l.ExpiresAt
			l.ReleasedAt = &t
			s.leases[id] = l
			out = append(out, l)
			if m, ok := s.machines[l.MachineID]; ok && t.After(m.LastActiveAt) {
				m.LastActiveAt = t
				s.machines[m.ID] = m
			}
		}
	}
	return out, nil
}

func (s *fakeStore) ListThreadIDsForMachine(_ context.Context, id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.threads[id]...), nil
}

func (s *fakeStore) ListThreadIDsForMachines(_ context.Context, ids []string) (map[string][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]string{}
	for _, id := range ids {
		if t := s.threads[id]; len(t) > 0 {
			out[id] = append([]string{}, t...)
		}
	}
	return out, nil
}

func (s *fakeStore) RemoveMachineTarget(_ context.Context, targetID, _, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removedTargets = append(s.removedTargets, targetID)
	delete(s.targets, targetID)
	return true, nil
}

// --- nodes ---

type fakeNodes struct {
	mu          sync.Mutex
	connected   map[string]bool
	disconnects []string
	listeners   []func(string)
}

func newFakeNodes() *fakeNodes { return &fakeNodes{connected: map[string]bool{}} }

func (n *fakeNodes) GetNode(id string) (node.NodeRuntime, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return nil, n.connected[id]
}

func (n *fakeNodes) Disconnect(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.connected[id] = false
	n.disconnects = append(n.disconnects, id)
}

func (n *fakeNodes) set(id string, on bool) {
	n.mu.Lock()
	n.connected[id] = on
	n.mu.Unlock()
}

func (n *fakeNodes) AddDisconnectListener(fn func(string)) {
	n.mu.Lock()
	n.listeners = append(n.listeners, fn)
	n.mu.Unlock()
}

// drop simulates a daemon whose WebSocket closed on its own (crash, OOM, network): the node
// goes offline and the hub's disconnect listeners run.
func (n *fakeNodes) drop(id string) {
	n.mu.Lock()
	n.connected[id] = false
	ls := append([]func(string){}, n.listeners...)
	n.mu.Unlock()
	for _, fn := range ls {
		fn(id)
	}
}

// --- provider ---

type fakeInst struct {
	machineID string
	gen       int64
	state     machines.InstanceState
	volume    string
	detail    string
}

type fakeProvider struct {
	id    machines.ProviderID
	caps  machines.Capabilities
	nodes *fakeNodes

	mu          sync.Mutex
	autoConnect bool
	startDelay  time.Duration
	availErr    error
	insts       map[string]*fakeInst
	creates     []machines.CreateRequest
	starts      int
	stops       int
	destroys    []string // "<ref> keep=<bool>"
	volDeletes  []string
	keepAlives  int
	listExtra   []machines.InstanceStatus
	lostVolumes map[string]bool // VolumeExists reports these as gone
}

func newFakeProvider(id machines.ProviderID, caps machines.Capabilities, nodes *fakeNodes) *fakeProvider {
	return &fakeProvider{id: id, caps: caps, nodes: nodes, autoConnect: true, insts: map[string]*fakeInst{}}
}

// docker-like refs are "pool/m-<machine>-g<gen>"; cloudflare-like refs are the machine id.
func (p *fakeProvider) dockerLike() bool { return p.caps.StopStart }

func (p *fakeProvider) ref(machineID string, gen int64) string {
	if p.dockerLike() {
		return fmt.Sprintf("pool/m-%s-g%d", machineID, gen)
	}
	return machineID
}

func (p *fakeProvider) MachineRef(ref string) (string, int64, string, bool) {
	if !p.dockerLike() {
		return ref, 0, "", ref != ""
	}
	pool, name, ok := strings.Cut(ref, "/")
	if !ok || !strings.HasPrefix(name, "m-") {
		return "", 0, "", false
	}
	i := strings.LastIndex(name, "-g")
	gen, err := strconv.ParseInt(name[i+2:], 10, 64)
	if i < 0 || err != nil {
		return "", 0, "", false
	}
	return name[2:i], gen, pool, true
}

func (p *fakeProvider) ID() machines.ProviderID             { return p.id }
func (p *fakeProvider) Capabilities() machines.Capabilities { return p.caps }
func (p *fakeProvider) Available(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.availErr
}

func (p *fakeProvider) status(ref string) machines.InstanceStatus {
	in, ok := p.insts[ref]
	if !ok {
		return machines.InstanceStatus{ProviderRef: ref, State: machines.InstanceMissing}
	}
	return machines.InstanceStatus{ProviderRef: ref, VolumeRef: in.volume, State: in.state, Detail: in.detail}
}

// crash makes the machine's current instance exit on its own (detail as docker reports it) and
// drops its daemon, like a container killed under a running turn.
func (p *fakeProvider) crash(machineID string, gen int64, state machines.InstanceState, detail string) {
	p.mu.Lock()
	ref := p.ref(machineID, gen)
	if state == machines.InstanceMissing {
		delete(p.insts, ref)
	} else if in, ok := p.insts[ref]; ok {
		in.state, in.detail = state, detail
	}
	p.mu.Unlock()
	p.nodes.drop(machines.NodeIDFor(machineID))
}

func (p *fakeProvider) loseVolume(ref string) {
	p.mu.Lock()
	if p.lostVolumes == nil {
		p.lostVolumes = map[string]bool{}
	}
	p.lostVolumes[ref] = true
	p.mu.Unlock()
}

func (p *fakeProvider) VolumeExists(_ context.Context, ref, _ string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.lostVolumes[ref], nil
}

func (p *fakeProvider) up(machineID string) {
	p.mu.Lock()
	auto, delay := p.autoConnect, p.startDelay
	p.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	if auto {
		p.nodes.set(machines.NodeIDFor(machineID), true)
	}
}

func (p *fakeProvider) Create(_ context.Context, req machines.CreateRequest) (machines.InstanceStatus, error) {
	p.mu.Lock()
	p.creates = append(p.creates, req)
	ref := p.ref(req.MachineID, req.Generation)
	vol := ""
	if p.caps.PersistentDisk {
		vol = req.VolumeRef
		if vol == "" {
			vol = "vol-" + req.MachineID
		}
	}
	p.insts[ref] = &fakeInst{machineID: req.MachineID, gen: req.Generation, state: machines.InstanceRunning, volume: vol}
	delete(p.lostVolumes, vol) // creating the instance creates its volume again
	st := p.status(ref)
	p.mu.Unlock()
	p.up(req.MachineID)
	return st, nil
}

func (p *fakeProvider) Start(_ context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	p.mu.Lock()
	p.starts++
	in, ok := p.insts[inst.ProviderRef]
	if !ok {
		st := p.status(inst.ProviderRef)
		p.mu.Unlock()
		return st, fmt.Errorf("start %s: missing", inst.ProviderRef)
	}
	in.state, in.detail = machines.InstanceRunning, ""
	st := p.status(inst.ProviderRef)
	p.mu.Unlock()
	p.up(inst.MachineID)
	return st, nil
}

func (p *fakeProvider) Stop(_ context.Context, inst machines.Instance) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stops++
	if in, ok := p.insts[inst.ProviderRef]; ok {
		in.state = machines.InstanceStopped
		if !p.caps.PersistentDisk && p.caps.NativeSnapshot {
			in.volume = fmt.Sprintf("snap-%s-g%d", inst.MachineID, inst.Generation)
		}
	}
	p.nodes.set(machines.NodeIDFor(inst.MachineID), false)
	return nil
}

func (p *fakeProvider) Snapshot(_ context.Context, inst machines.Instance, name string) (machines.NativeSnapshotRef, error) {
	return machines.NativeSnapshotRef{Ref: name}, nil
}
func (p *fakeProvider) DeleteSnapshot(context.Context, string) error { return nil }

func (p *fakeProvider) Destroy(_ context.Context, inst machines.Instance, keep bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.destroys = append(p.destroys, fmt.Sprintf("%s keep=%v", inst.ProviderRef, keep))
	if in, ok := p.insts[inst.ProviderRef]; ok {
		in.state = machines.InstanceDestroyed
	}
	p.nodes.connected[machines.NodeIDFor(inst.MachineID)] = false
	return nil
}

func (p *fakeProvider) DeleteVolume(_ context.Context, ref, pool string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.volDeletes = append(p.volDeletes, ref+"@"+pool)
	return nil
}

func (p *fakeProvider) Inspect(_ context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status(inst.ProviderRef), nil
}

func (p *fakeProvider) List(context.Context) ([]machines.InstanceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := append([]machines.InstanceStatus{}, p.listExtra...)
	for ref, in := range p.insts {
		if in.state != machines.InstanceDestroyed {
			out = append(out, p.status(ref))
		}
	}
	return out, nil
}

func (p *fakeProvider) KeepAlive(context.Context, machines.Instance, time.Time) error {
	p.mu.Lock()
	p.keepAlives++
	p.mu.Unlock()
	return nil
}

func (p *fakeProvider) snapshot() (creates []machines.CreateRequest, starts, stops int, destroys, volDeletes []string, keepAlives int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]machines.CreateRequest{}, p.creates...), p.starts, p.stops,
		append([]string{}, p.destroys...), append([]string{}, p.volDeletes...), p.keepAlives
}

// --- tokens, billing, checkpoints, env, telemetry ---

type issuedToken struct {
	nodeID, machineID string
	gen               int64
	token             string
}

type fakeTokens struct {
	mu      sync.Mutex
	issued  []issuedToken
	revoked []string
}

func (t *fakeTokens) IssueNodeToken(_ context.Context, _, nodeID, kind, machineID string, gen int64, _ time.Duration) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if kind != "machine" {
		return "", fmt.Errorf("unexpected kind %q", kind)
	}
	tok := fmt.Sprintf("ton_nt_%s_%d", machineID[:4], gen)
	t.issued = append(t.issued, issuedToken{nodeID: nodeID, machineID: machineID, gen: gen, token: tok})
	return tok, nil
}

func (t *fakeTokens) RevokeNodeTokens(_ context.Context, nodeID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.revoked = append(t.revoked, nodeID)
	return nil
}

func (t *fakeTokens) snapshot() ([]issuedToken, []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]issuedToken{}, t.issued...), append([]string{}, t.revoked...)
}

type fakeBilling struct {
	mu     sync.Mutex
	admit  func(size string) billing.Admission
	usages []billing.MachineUsage
}

func (b *fakeBilling) RecordMachineUsage(_ context.Context, u billing.MachineUsage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.usages = append(b.usages, u)
	return nil
}
func (b *fakeBilling) RecordModelUsage(context.Context, billing.ModelUsage) error { return nil }
func (b *fakeBilling) AdmitMachine(_ context.Context, _, size string, _ int) billing.Admission {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.admit != nil {
		return b.admit(size)
	}
	return billing.Admission{Allowed: true}
}
func (b *fakeBilling) AdmitModel(context.Context, string) billing.Admission {
	return billing.Admission{Allowed: true}
}
func (b *fakeBilling) setAdmit(f func(string) billing.Admission) {
	b.mu.Lock()
	b.admit = f
	b.mu.Unlock()
}
func (b *fakeBilling) usage() []billing.MachineUsage {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]billing.MachineUsage{}, b.usages...)
}

type fakeCheckpoints struct {
	mu       sync.Mutex
	n        int
	all      []machines.Checkpoint
	restores []string
}

func (f *fakeCheckpoints) Capture(_ context.Context, m machines.Machine, reason string) (machines.Checkpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	cp := machines.Checkpoint{
		ID: fmt.Sprintf("cp-%d", f.n), MachineID: m.ID, ThreadID: machines.CheckpointKey(m), Kind: machines.CheckpointPortable, Generation: m.Generation,
		Reason: reason, Status: "committed", CreatedAt: time.Now().UTC(),
	}
	f.all = append(f.all, cp)
	return cp, nil
}

func (f *fakeCheckpoints) Restore(_ context.Context, m machines.Machine, cp machines.Checkpoint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restores = append(f.restores, fmt.Sprintf("%s@g%d", cp.ID, m.Generation))
	return nil
}

func (f *fakeCheckpoints) Latest(_ context.Context, threadID string) (machines.Checkpoint, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.all) - 1; i >= 0; i-- {
		if f.all[i].ThreadID == threadID {
			return f.all[i], true
		}
	}
	return machines.Checkpoint{}, false
}

func (f *fakeCheckpoints) List(_ context.Context, threadID string, _ int) ([]machines.Checkpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []machines.Checkpoint{}
	for _, cp := range f.all {
		if cp.ThreadID == threadID {
			out = append(out, cp)
		}
	}
	return out, nil
}

func (f *fakeCheckpoints) Get(_ context.Context, id string) (machines.Checkpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, cp := range f.all {
		if cp.ID == id {
			return cp, nil
		}
	}
	return machines.Checkpoint{}, machines.ErrCheckpointNotFound
}

func (f *fakeCheckpoints) counts() (captures int, restores []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n, append([]string{}, f.restores...)
}

type fakeEnv struct {
	mu    sync.Mutex
	plan  machines.BootPlan
	boots []bool
}

func (e *fakeEnv) ResolveBoot(context.Context, machines.Machine) (machines.BootPlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plan, nil
}

func (e *fakeEnv) RunBoot(_ context.Context, _ machines.Machine, _ machines.BootPlan, fresh bool, progress machines.ProgressFunc) error {
	e.mu.Lock()
	e.boots = append(e.boots, fresh)
	e.mu.Unlock()
	progress("setup", "Running startup tasks…")
	return nil
}

func (e *fakeEnv) freshFlags() []bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]bool{}, e.boots...)
}

type fakeSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	events []telemetry.Event
}

func (s *fakeSink) Event(ev telemetry.Event) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *fakeSink) find(typ string) []telemetry.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []telemetry.Event
	for _, e := range s.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// --- harness ---

var dockerCaps = machines.Capabilities{PersistentDisk: true, StopStart: true, NativeSnapshot: true, Local: true}

var cloudflareCaps = machines.Capabilities{
	NativeSnapshot: true, SnapshotTTL: "720h", MaxVCPU: 4, MaxMemoryGB: 12, ManagedLifecycle: true,
	Sizes: []string{"small", "medium"},
}

type harness struct {
	t      *testing.T
	c      *Controller
	store  *fakeStore
	prov   *fakeProvider
	nodes  *fakeNodes
	tokens *fakeTokens
	bill   *fakeBilling
	cps    *fakeCheckpoints
	env    *fakeEnv
	sink   *fakeSink
	clock  *fakeClock
	cfg    config.Config

	bmu        sync.Mutex
	broadcasts []protocol.WorkspaceEvent
}

func testPolicy() machines.Policy {
	p := machines.DefaultPolicy()
	p.BootTimeout = 2 * time.Second
	p.WakeTimeout = 5 * time.Second
	p.RunLeaseHeartbeat = 20 * time.Millisecond
	p.RunLeaseTTL = time.Second
	return p
}

func newHarness(t *testing.T, provID machines.ProviderID, caps machines.Capabilities, tweak func(*machines.Policy)) *harness {
	t.Helper()
	h := &harness{
		t: t, store: newFakeStore(), nodes: newFakeNodes(), tokens: &fakeTokens{}, bill: &fakeBilling{},
		cps: &fakeCheckpoints{}, env: &fakeEnv{plan: machines.BootPlan{Image: "ton618/machine:test", Env: map[string]string{"NODE_ENV": "development"}}},
		sink: &fakeSink{}, clock: &fakeClock{},
	}
	h.prov = newFakeProvider(provID, caps, h.nodes)
	reg := machines.NewRegistry()
	reg.Register(h.prov)
	h.cfg = config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"}
	h.cfg.Machines.Enabled = true
	h.cfg.Machines.Image = "ton618/machine:test"
	h.cfg.Machines.DefaultProvider = string(provID)
	pol := testPolicy()
	if tweak != nil {
		tweak(&pol)
	}
	h.c = NewController(Deps{
		Store: h.store, Registry: reg, Nodes: h.nodes, Tokens: h.tokens, Billing: h.bill, Telemetry: h.sink,
		Checkpoints: h.cps, Env: h.env, Policy: pol, Config: h.cfg, Now: h.clock.Now,
		Broadcast: func(ev protocol.WorkspaceEvent) {
			h.bmu.Lock()
			h.broadcasts = append(h.broadcasts, ev)
			h.bmu.Unlock()
		},
	})
	h.c.poll = 5 * time.Millisecond
	h.c.reconnectGrace = 20 * time.Millisecond
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		h.c.Stop(ctx)
	})
	return h
}

func (h *harness) broadcastTypes(machineID string) []string {
	h.bmu.Lock()
	defer h.bmu.Unlock()
	var out []string
	for _, ev := range h.broadcasts {
		if ev.MachineID == machineID {
			out = append(out, ev.Type)
		}
	}
	return out
}

func (h *harness) machine(id string) machines.Machine {
	h.t.Helper()
	m, err := h.store.GetMachine(context.Background(), id)
	if err != nil {
		h.t.Fatalf("get machine %s: %v", id, err)
	}
	return m
}

// waitFor polls cond for up to 5s.
func (h *harness) waitFor(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) waitState(id string, want machines.State) machines.Machine {
	h.t.Helper()
	h.waitFor(fmt.Sprintf("machine %s to be %s", id, want), func() bool {
		m, _ := h.store.GetMachine(context.Background(), id)
		return m.State == want && !h.c.busy(id)
	})
	return h.machine(id)
}

// createReady creates and starts a machine and waits until it is ready.
func (h *harness) createReady() machines.Machine {
	h.t.Helper()
	d, err := h.c.Create(context.Background(), CreateInput{Name: "dev", Size: "small", Start: true})
	if err != nil {
		h.t.Fatalf("create: %v", err)
	}
	return h.waitState(d.ID, machines.StateReady)
}

// sleepNow puts a ready machine to sleep and waits for it.
func (h *harness) sleepNow(id string) machines.Machine {
	h.t.Helper()
	if _, err := h.c.Sleep(context.Background(), id, "manual"); err != nil {
		h.t.Fatalf("sleep: %v", err)
	}
	return h.waitState(id, machines.StateSleeping)
}

// stageRecorder collects progress stages.
type stageRecorder struct {
	mu     sync.Mutex
	stages []string
}

func (r *stageRecorder) fn(stage, _ string) {
	r.mu.Lock()
	r.stages = append(r.stages, stage)
	r.mu.Unlock()
}

func (r *stageRecorder) get() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.stages...)
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
