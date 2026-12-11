package cloudflare

import "strings"

// MachineRef implements machines.RefInspector: a Cloudflare ProviderRef is the machine id (one
// Durable Object per machine), so it carries no generation or pool node.
func (p *Provider) MachineRef(ref string) (machineID string, generation int64, poolNodeID string, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", 0, "", false
	}
	return ref, 0, "", true
}
