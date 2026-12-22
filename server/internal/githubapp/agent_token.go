package githubapp

import "strings"

// Agent push credentials (TON-348): the endpoint behind `ton git-credential` mints with fixed
// positive lists instead of the shared read policy (ReadPermissions keeps every permission the
// app has at read level, which other server-side reads rely on). Both sets are capped by what the
// app was actually granted, so a narrower app gets a narrower token; nothing outside them is ever
// requested, whatever the app holds (administration, actions, members, workflows, secrets, ...).

// agentReadSet is everything a git fetch and the PR/issue reads around it touch, read-only.
var agentReadSet = []string{"metadata", "contents", "pull_requests", "issues", "checks", "statuses"}

// AgentReadPermissions bounds an agent's read (fetch, side-thread) token: agentReadSet at read
// level, for the permissions the app has at all.
func AgentReadPermissions(app map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range agentReadSet {
		if strings.TrimSpace(app[k]) != "" {
			out[k] = "read"
		}
	}
	if len(out) == 0 {
		out["contents"] = "read"
	}
	return out
}
