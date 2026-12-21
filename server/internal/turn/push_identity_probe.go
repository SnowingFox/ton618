package turn

import (
	"context"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// gitCredentialProbe caches, per target, whether the `ton` CLI there can serve as the git
// credential helper (TON-348). A runtime whose CLI predates `ton git-credential` would turn an
// Automatic-mode push that works with the computer's own login into a failing one, so Automatic
// only switches a turn to the App helper once the CLI answers `ton git-credential probe`.
type gitCredentialProbe struct {
	mu    sync.Mutex
	cache map[string]tonProbeEntry
}

const gitCredentialProbeTTL = 10 * time.Minute

func (p *gitCredentialProbe) available(ctx context.Context, targetID string, execTarget target.ExecutionTarget, env map[string]string) bool {
	if execTarget == nil {
		return false
	}
	p.mu.Lock()
	if p.cache == nil {
		p.cache = map[string]tonProbeEntry{}
	}
	if e, ok := p.cache[targetID]; ok && time.Since(e.at) < gitCredentialProbeTTL {
		p.mu.Unlock()
		return e.ok
	}
	p.mu.Unlock()
	pctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	probeEnv := map[string]string{}
	if v := env["PATH"]; v != "" {
		probeEnv["PATH"] = v
	}
	res, err := execTarget.ExecOnce(pctx, target.ExecRequest{
		Command: "ton git-credential probe >/dev/null 2>&1",
		Shell:   true,
		Env:     probeEnv,
		Timeout: 6 * time.Second,
	})
	ok := err == nil && res != nil && res.ExitCode == 0
	p.mu.Lock()
	p.cache[targetID] = tonProbeEntry{ok: ok, at: time.Now()}
	p.mu.Unlock()
	return ok
}

// invalidate forgets a target's answer (its CLI was just synced or updated).
func (p *gitCredentialProbe) invalidate(targetID string) {
	p.mu.Lock()
	delete(p.cache, targetID)
	p.mu.Unlock()
}
