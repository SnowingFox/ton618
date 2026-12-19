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
// API URL the `galaxia` CLI talks to. Values from the target's own Env win for GALAXIA_API_URL.
func AgentEnv(thread protocol.Thread, apiURL string) map[string]string {
	env := map[string]string{
		"GALAXIA_API_URL":   apiURL,
		"GALAXIA_THREAD_ID": thread.ID,
		"GALAXIA_TARGET_ID": thread.TargetID,
	}
	if v := strings.TrimSpace(thread.Code); v != "" {
		env["GALAXIA_THREAD_CODE"] = v
	}
	if v := strings.TrimSpace(thread.ProjectID); v != "" {
		env["GALAXIA_PROJECT_ID"] = v
	}
	if v := strings.TrimSpace(thread.WorktreePath); v != "" {
		env["GALAXIA_WORKTREE_PATH"] = v
	}
	if v := strings.TrimSpace(thread.Branch); v != "" {
		env["GALAXIA_BRANCH"] = v
	}
	switch {
	case thread.IsCaptain:
		env["GALAXIA_CAPTAIN_ID"] = thread.ID
		// Captains are bots: `galaxia bot soul|memory` default to this id.
		env["GALAXIA_BOT_ID"] = thread.ID
	case strings.TrimSpace(thread.IntegrationBotID) != "":
		// An integration thread speaks as its captain: `galaxia bot soul|memory` and crew commands
		// act for that captain (crew it starts record this thread as their origin).
		env["GALAXIA_CAPTAIN_ID"] = thread.IntegrationBotID
		env["GALAXIA_BOT_ID"] = thread.IntegrationBotID
	case strings.TrimSpace(thread.CaptainID) != "":
		env["GALAXIA_CAPTAIN_ID"] = thread.CaptainID
	}
	return env
}

// LegacyEnvPrefix is the pre-rename (TON-187) environment prefix. Agents still running the
// previous CLI read TON618_*; both names are injected for this release and the TON618_* names
// are deprecated.
const LegacyEnvPrefix = "TON618_"

// IsReservedEnvKey reports whether k is one of the platform's own environment variables
// (GALAXIA_*, or the deprecated TON618_* alias): a bot's EnvVars or a project's setup.json
// may not set those.
func IsReservedEnvKey(k string) bool {
	up := strings.ToUpper(strings.TrimSpace(k))
	return strings.HasPrefix(up, "GALAXIA_") || strings.HasPrefix(up, LegacyEnvPrefix)
}

// WithLegacyEnvAliases returns a copy of env with a deprecated TON618_* twin for every
// GALAXIA_* entry (GALAXIA_TOKEN -> TON618_TOKEN, ...). The turn environment is injected under
// both names for one release so agents still running the old `ton` CLI keep working; existing
// TON618_* entries are never overwritten.
func WithLegacyEnvAliases(env map[string]string) map[string]string {
	out := make(map[string]string, len(env)*2)
	for k, v := range env {
		out[k] = v
	}
	for k, v := range env {
		if !strings.HasPrefix(k, "GALAXIA_") {
			continue
		}
		legacy := LegacyEnvPrefix + strings.TrimPrefix(k, "GALAXIA_")
		if _, exists := out[legacy]; !exists {
			out[legacy] = v
		}
	}
	return out
}

// BuildAgentWorkspaceBrief is the short (<=10 lines) system note for non-captain threads,
// only added when the `galaxia` CLI is resolvable on the target.
func BuildAgentWorkspaceBrief(thread protocol.Thread) string {
	var sb strings.Builder
	sb.WriteString("You are running inside galaxia (thread $GALAXIA_THREAD_ID). Branches and worktrees are yours to manage:\n")
	sb.WriteString("- Plain git works (`git switch -c`, `git worktree add`); galaxia notices and updates the UI.\n")
	sb.WriteString("- `galaxia worktree list|current|create --branch <b> [--new]|switch <b>|rm <path>` (add --json); `create` moves this thread into the new worktree for later turns, so `cd` there now.\n")
	sb.WriteString("- `galaxia threads whoami` shows your thread, cwd, branch and worktree; `galaxia fleet` shows peers.\n")
	if strings.TrimSpace(thread.WorktreePath) != "" {
		sb.WriteString("- You are in an isolated worktree on branch `" + thread.Branch + "`; other agents may work in sibling worktrees of the same repo.\n")
	}
	return strings.TrimSpace(sb.String())
}

// galaxiaCLIProbe caches whether `galaxia` is on PATH per target (a remote exec per probe).
type galaxiaCLIProbe struct {
	mu    sync.Mutex
	cache map[string]galaxiaProbeEntry
}

type galaxiaProbeEntry struct {
	ok bool
	at time.Time
}

const galaxiaProbeTTL = 10 * time.Minute

func (p *galaxiaCLIProbe) available(ctx context.Context, targetID string, execTarget target.ExecutionTarget) bool {
	p.mu.Lock()
	if p.cache == nil {
		p.cache = make(map[string]galaxiaProbeEntry)
	}
	if e, ok := p.cache[targetID]; ok && time.Since(e.at) < galaxiaProbeTTL {
		p.mu.Unlock()
		return e.ok
	}
	p.mu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(probeCtx, target.ExecRequest{
		Command: "command -v galaxia >/dev/null 2>&1",
		Shell:   true,
		Timeout: 4 * time.Second,
	})
	ok := err == nil && res != nil && res.ExitCode == 0

	p.mu.Lock()
	p.cache[targetID] = galaxiaProbeEntry{ok: ok, at: time.Now()}
	p.mu.Unlock()
	return ok
}

// invalidate forgets the cached answer for targetID (the CLI there was just (re)installed).
func (p *galaxiaCLIProbe) invalidate(targetID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.cache, targetID)
}
