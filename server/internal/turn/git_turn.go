package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

// What a Git host hands out for one turn (TON-505): settings for git, and access that ends with the turn.

// GitTurn says for which turn a Git host is asked. The zero value is no turn: a prebuild, or a question after a turn ended.
// Nothing would end what is handed out then.
type GitTurn struct {
	ID string
	// CausedBy is the person who is confirmed to have caused the turn, "" = not known (TurnRecord.CausedBy).
	CausedBy string
	// ReadOnly: a side thread, which gets nothing that can push.
	ReadOnly bool
	// BuildID: it is no turn, but the build of a snapshot (githost.AuthContext.BuildID).
	BuildID string
}

// GitSettings are what a Git host hands to git for one turn. They never reach the person's own computer.
type GitSettings = githost.GitSettings

// SetOnGitTurnEnded registers what runs once after each turn that a Git host may have been asked for, also when it never
// started: tickets of that turn end there.
func (c *Coordinator) SetOnGitTurnEnded(fn func(ctx context.Context, turnID string)) {
	c.cfgMu.Lock()
	c.gitTurnEnded = fn
	c.cfgMu.Unlock()
}

type gitTurnKey struct{}

// withGitTurn names the turn to every question for a Git host while l is launched. It comes before the first one, so that
// the end is announced whatever happens.
func (c *Coordinator) withGitTurn(ctx context.Context, l turnLaunch, res *turnResources) context.Context {
	t := GitTurn{ID: l.turnRecord.ID, CausedBy: strings.TrimSpace(l.turnRecord.CausedBy), ReadOnly: strings.TrimSpace(l.thread.ParentThreadID) != ""}
	c.cfgMu.RLock()
	ended := c.gitTurnEnded
	c.cfgMu.RUnlock()
	if ended != nil {
		res.addCleanup(func(ctx context.Context) { ended(ctx, t.ID) })
	}
	return context.WithValue(ctx, gitTurnKey{}, t)
}

func gitTurnFrom(ctx context.Context) GitTurn {
	t, _ := ctx.Value(gitTurnKey{}).(GitTurn)
	return t
}

// addGitSettings puts what a host hands to git into the environment of a turn. Settings that are there already stay, and come first.
func addGitSettings(env map[string]string, s GitSettings, existing string) {
	for k, v := range s.Env {
		if _, ours := env[k]; !ours {
			env[k] = v
		}
	}
	if len(s.Config) == 0 {
		return
	}
	params := []string{}
	if e := strings.TrimSpace(existing); e != "" {
		params = append(params, e)
	}
	for _, kv := range s.Config {
		if strings.Contains(kv[0], "=") { // an address with "=" in it: git 2.31 and later
			params = append(params, gitConfigParam(kv[0])+"="+gitConfigParam(kv[1]))
			continue
		}
		params = append(params, gitConfigParam(kv[0]+"="+kv[1]))
	}
	env["GIT_CONFIG_PARAMETERS"] = strings.Join(params, " ")
}
