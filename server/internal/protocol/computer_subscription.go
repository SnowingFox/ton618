package protocol

import "strings"

// Computer subscriptions are explicit. An unqualified model key must never
// select a device login just because that device happened to be online.
const ComputerRoutePrefix = "subscription:computer:"

func ComputerRoute(provider, nodeID string) string {
	return ComputerRoutePrefix + provider + ":" + nodeID
}
func ParseComputerRoute(route string) (provider, nodeID string, ok bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(route), ComputerRoutePrefix)
	if !ok {
		return "", "", false
	}
	provider, nodeID, _ = strings.Cut(raw, ":")
	return provider, nodeID, true
}
func ComputerHarness(provider string) HarnessID {
	switch provider {
	case "chatgpt":
		return HarnessCodex
	case "grok":
		return HarnessOpenCode
	}
	return ""
}
