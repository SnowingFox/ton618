package agent37

import "strings"

// FormatRef is the ProviderRef (and VolumeRef) of an agent37 instance: "agent37/<instanceId>".
func FormatRef(instanceID string) string { return RefPrefix + instanceID }

// ParseRef returns the instance id of a ref from FormatRef (a bare instance id is accepted).
func ParseRef(ref string) (instanceID string, ok bool) {
	ref = strings.TrimSpace(ref)
	id := strings.TrimPrefix(ref, RefPrefix)
	if id == "" || strings.ContainsAny(id, "/@ ") {
		return "", false
	}
	return id, true
}

// MachineRef implements machines.RefInspector. An agent37 ref carries only the instance id;
// the machine and generation come from the instance's metadata, which MachineRef (no context,
// no HTTP) reads from what List, Create and Inspect last saw. Unknown refs return ok=false, so
// the orphan collector leaves them alone until a List has seen them.
func (p *Provider) MachineRef(ref string) (machineID string, generation int64, poolNodeID string, ok bool) {
	id, ok := ParseRef(ref)
	if !ok {
		return "", 0, "", false
	}
	p.mu.Lock()
	info, ok := p.refs[id]
	p.mu.Unlock()
	if !ok || info.machineID == "" {
		return "", 0, "", false
	}
	return info.machineID, info.generation, "", true
}

// remember caches the owner of an instance from its metadata. A reused instance's metadata may
// still carry the previous generation (it is updated once the new container runs), so a
// generation this server already recorded for the same machine is never lowered.
func (p *Provider) remember(in instance) {
	machineID := metaString(in.Metadata, MetaMachine)
	if in.ID == "" || machineID == "" {
		return
	}
	gen := metaInt(in.Metadata, MetaGeneration)
	p.mu.Lock()
	defer p.mu.Unlock()
	if prev, ok := p.refs[in.ID]; ok && prev.machineID == machineID && prev.generation > gen {
		gen = prev.generation
	}
	p.refs[in.ID] = refInfo{machineID: machineID, generation: gen}
}

func (p *Provider) rememberRef(id, machineID string, gen int64) {
	p.mu.Lock()
	p.refs[id] = refInfo{machineID: machineID, generation: gen}
	p.mu.Unlock()
}
