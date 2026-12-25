package turn

import "fmt"

// What a captain whose crew run in Cloud is told about their sandboxes.

// botCrewSandboxRule (TON-430): only for a captain whose crew run in Cloud. The workspace's limit, the memory in use and who
// may see the threads are checked by the server.
const botCrewSandboxRule = "- Crew sandboxes: each crew gets its own. Only for reading, reviews and small edits next to work that is running, share one: `ton threads create --crew --sandbox share` (or `--sandbox TH-n`). " +
	"Not for builds, long test runs, fixed ports or risky changes: crew in one sandbox share its CPU and memory and stop together. Subagents always work in the crew's own sandbox. " +
	"Look with `ton cloud show TH-n`; when one hangs, `ton cloud restart TH-n` (also `wake`, `pause`): refused while any crew's turn runs there. A sandbox pauses after its longest run (`ton cloud`), so split longer work."

// crewSandboxRules are the rules of a server that lets crew share a sandbox, or that runs at most most of one person at once. The
// number that runs now isn't here: it would change the instructions of every turn.
func crewSandboxRules(shares bool, most int) (rules []string) {
	instead := "wait"
	if shares {
		rules, instead = append(rules, botCrewSandboxRule), "share one or wait"
	}
	if most > 0 {
		rules = append(rules, fmt.Sprintf("- At most %d Cloud sandboxes of one person run at once, over all their threads and workspaces: `ton cloud` and every `ton threads create --crew` say how many do. "+
			"One that crew share counts once, a paused one not at all. At the limit an idle one is paused for a new crew. When all of them work, the new crew waits for one to finish and gives up after 30 minutes, so %s instead of starting more.", most, instead))
	}
	return rules
}
