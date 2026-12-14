package turn

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// AgentEnv returns the self-awareness env every agent turn gets, whatever the harness:
// who it is (thread/project/target/captain) and where it works (worktree/branch), plus the
// API URL the `ton` CLI talks to. Values from the target's own Env win for TON618_API_URL.
func AgentEnv(thread protocol.Thread, apiURL string) map[string]string {
	env := map[string]string{
		"TON618_API_URL":   apiURL,
		"TON618_THREAD_ID": thread.ID,
		"TON618_TARGET_ID": thread.TargetID,
	}
	if v := strings.TrimSpace(thread.Code); v != "" {
		env["TON618_THREAD_CODE"] = v
	}
	if v := strings.TrimSpace(thread.ProjectID); v != "" {
		env["TON618_PROJECT_ID"] = v
	}
	if v := strings.TrimSpace(thread.WorktreePath); v != "" {
		env["TON618_WORKTREE_PATH"] = v
	}
	if v := strings.TrimSpace(thread.Branch); v != "" {
		env["TON618_BRANCH"] = v
	}
	switch {
	case thread.IsCaptain:
		env["TON618_CAPTAIN_ID"] = thread.ID
		// Captains are bots: `ton bot soul|memory` default to this id.
		env["TON618_BOT_ID"] = thread.ID
	case strings.TrimSpace(thread.IntegrationBotID) != "":
		// An integration thread speaks as its captain: `ton bot soul|memory` and crew commands
		// act for that captain (crew it starts record this thread as their origin).
		env["TON618_CAPTAIN_ID"] = thread.IntegrationBotID
		env["TON618_BOT_ID"] = thread.IntegrationBotID
	case strings.TrimSpace(thread.CaptainID) != "":
		env["TON618_CAPTAIN_ID"] = thread.CaptainID
	}
	return env
}

// BuildAgentWorkspaceBrief is the short (<=10 lines) system note for non-captain threads,
// only added when the `ton` CLI is resolvable on the target.
func BuildAgentWorkspaceBrief(thread protocol.Thread) string {
	var sb strings.Builder
	sb.WriteString("You are running inside ton618 (thread $TON618_THREAD_ID). Branches and worktrees are yours to manage:\n")
	sb.WriteString("- Plain git works (`git switch -c`, `git worktree add`); ton618 notices and updates the UI.\n")
	sb.WriteString("- `ton worktree list|current|create --branch <b> [--new]|switch <b>|rm <path>` (add --json); `create` moves this thread into the new worktree for later turns, so `cd` there now.\n")
	sb.WriteString("- `ton threads whoami` shows your thread, cwd, branch and worktree; `ton fleet` shows peers.\n")
	if strings.TrimSpace(thread.WorktreePath) != "" {
		sb.WriteString("- You are in an isolated worktree on branch `" + thread.Branch + "`; other agents may work in sibling worktrees of the same repo.\n")
	}
	return strings.TrimSpace(sb.String())
}

// tonCLIProbe caches whether `ton` is on PATH per target (a remote exec per probe).
type tonCLIProbe struct {
	mu    sync.Mutex
	cache map[string]tonProbeEntry
}

type tonProbeEntry struct {
	ok bool
	at time.Time
}

const tonProbeTTL = 10 * time.Minute

func (p *tonCLIProbe) available(ctx context.Context, targetID string, execTarget target.ExecutionTarget) bool {
	p.mu.Lock()
	if p.cache == nil {
		p.cache = make(map[string]tonProbeEntry)
	}
	if e, ok := p.cache[targetID]; ok && time.Since(e.at) < tonProbeTTL {
		p.mu.Unlock()
		return e.ok
	}
	p.mu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(probeCtx, target.ExecRequest{
		Command: "command -v ton >/dev/null 2>&1",
		Shell:   true,
		Timeout: 4 * time.Second,
	})
	ok := err == nil && res != nil && res.ExitCode == 0

	p.mu.Lock()
	p.cache[targetID] = tonProbeEntry{ok: ok, at: time.Now()}
	p.mu.Unlock()
	return ok
}

// invalidate forgets the cached answer for targetID (the CLI there was just (re)installed).
func (p *tonCLIProbe) invalidate(targetID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.cache, targetID)
}
