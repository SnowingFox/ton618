package harness

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// The run of an answer leaves a session in the person's list. It is deleted, but only when it is certain that this run made
// it: a session holds a conversation, and one that stays in the list does no harm. So in doubt nothing is deleted.

// maxOpenCodeSessions is how many sessions a list may have. One that is full can be cut off, so it proves nothing.
const maxOpenCodeSessions = 100_000

// openCodeSessions looks at the sessions of the folder in which an answer runs.
type openCodeSessions struct {
	exec       target.ExecutionTarget
	cwd        string
	env        map[string]string
	standalone []string        // the flag for a private server, where this version knows it
	before     map[string]bool // nil = not known
}

// lookBefore reads which sessions there are before the run. own is the session that the run forks, if it does: a list
// without it is not the whole list.
func (s *openCodeSessions) lookBefore(ctx context.Context, own string) {
	// Without --standalone newer versions leave a background service behind. Older ones refuse the flag.
	s.standalone = []string{"--standalone"}
	res := s.run(ctx, "list", listArgs...)
	if res != nil && res.ExitCode != 0 {
		if said := res.Stdout + res.Stderr; !strings.Contains(said, "--help") || strings.Contains(said, "--standalone") {
			return
		}
		s.standalone = nil
		res = s.run(ctx, "list", listArgs...)
	}
	if before := readOpenCodeSessions(res); own == "" || before[own] {
		s.before = before
	}
}

// deleteNew deletes session if the run made it: it was not in the list before, and now it is.
func (s *openCodeSessions) deleteNew(ctx context.Context, session, own string) {
	if s.before == nil || s.before[session] || session == own || !sessionIDPattern.MatchString(session) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if readOpenCodeSessions(s.run(ctx, "list", listArgs...))[session] {
		s.run(ctx, "delete", session)
	}
}

var listArgs = []string{"--format", "json", "--max-count", strconv.Itoa(maxOpenCodeSessions)}

// run runs `opencode session <what>`; nil = no result.
func (s *openCodeSessions) run(ctx context.Context, what string, args ...string) *target.ExecResult {
	res, err := s.exec.ExecOnce(ctx, target.ExecRequest{
		Command: "opencode",
		Args:    slices.Concat([]string{"session", what}, s.standalone, args),
		Cwd:     s.cwd,
		Env:     s.env,
		Timeout: 5 * time.Second,
	})
	if err != nil {
		return nil
	}
	return res
}

// readOpenCodeSessions reads the ids of a session list; nil = it can't be read or may not be whole.
func readOpenCodeSessions(res *target.ExecResult) map[string]bool {
	if res == nil || res.ExitCode != 0 {
		return nil
	}
	ids := map[string]bool{}
	if strings.TrimSpace(res.Stdout+res.Stderr) == "" { // older versions print nothing for an empty list
		return ids
	}
	var list []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(res.Stdout), &list) != nil || list == nil || len(list) >= maxOpenCodeSessions {
		return nil
	}
	for _, s := range list {
		if s.ID == "" {
			return nil
		}
		ids[s.ID] = true
	}
	return ids
}
