package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Claude Code never takes anything out of a session's file. After a compaction it goes on behind it, and all that came before is
// read past at every start: 1.1 GB in one thread, of which 41 MB count (TON-635). Its own fork writes only what counts into a new
// file, and the model gets the same conversation. The old file stays as it is: a rewind to an older turn needs it.

const (
	// longSessionBytes is from where on a session goes on in a new file.
	longSessionBytes = 200 << 20
	// compactedWithinBytes: its last compaction is in this much of the end, so the new file is a lot smaller.
	compactedWithinBytes = 64 << 20
	sessionLookTimeout   = 20 * time.Second
)

// GoOnInNewFile looks at the Claude Code session that req resumes. When it is long and was compacted, it returns the id of the
// session to go on in ("" = go on as it is), and has made that one able to reach the subagents of the old one.
func GoOnInNewFile(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest) (string, error) {
	return goOnInNewFile(ctx, execTarget, req, longSessionBytes, compactedWithinBytes)
}

func goOnInNewFile(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, long, within int64) (string, error) {
	sid := strings.TrimSpace(req.ProviderSessionID)
	if execTarget == nil || !sessionIDPattern.MatchString(sid) || req.ForkSession || strings.TrimSpace(req.ResumeSessionAt) != "" {
		return "", nil
	}
	next := uuid.NewString()
	// The subagents of a session lie in a folder beside its file. A fork has none, so Claude Code could not go on with them.
	script := fmt.Sprintf(`f=$(find %[1]s/projects -maxdepth 2 -type f -name %[2]s -size +%[3]dk 2>/dev/null | head -n 1); [ -n "$f" ] || exit 3
tail -c %[4]d "$f" | LC_ALL=C grep -qF '"subtype":"compact_boundary"' || exit 3
old=${f%%.jsonl}; new=$(dirname "$f")/%[5]s
for d in subagents tool-results; do [ ! -d "$old/$d" ] || { mkdir -p "$new" && ln -s "$(cd "$old/$d" && pwd -P)" "$new/$d"; } || exit 4; done`,
		configDirExpr(protocol.HarnessClaudeCode, strings.TrimSpace(req.ExtraEnv["CLAUDE_CONFIG_DIR"])), target.ShellQuote(sid+".jsonl"), long>>10, within, next)
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Timeout: sessionLookTimeout})
	switch {
	case err != nil:
		return "", err
	case res == nil:
		return "", errors.New("look at the session file: no result")
	case res.ExitCode == 3:
		return "", nil
	case res.ExitCode != 0:
		return "", fmt.Errorf("look at the session file: exit %d", res.ExitCode)
	}
	return next, nil
}
