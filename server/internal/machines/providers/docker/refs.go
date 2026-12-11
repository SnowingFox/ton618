package docker

// MachineRef implements machines.RefInspector: a ProviderRef from FormatRef names the pool node
// and the container `ton618-m-<machineId>-g<generation>`.
func (p *Provider) MachineRef(ref string) (machineID string, generation int64, poolNodeID string, ok bool) {
	pool, container := ParseRef(ref)
	machineID, generation, ok = ParseContainerName(container)
	if !ok {
		return "", 0, "", false
	}
	return machineID, generation, p.pool(pool), true
}
