package harness

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A thread that comes back to a computer, or to another folder of it, finds the session file from back then. Resumed as it is, the
// agent misses its own turns since, and nobody knows (TON-635). So a session has one file on a computer, and older copies of it go:
// all that they hold is in the newest. Claude Code 2.1.355 goes on in the file of the folder it works in, else in that of another
// folder, but only when there is exactly one, also when several are names of the same file.

// ErrOtherSessionFile: the computer has a file of this session that is no older copy of the newest one. Nobody knows then which
// of them the agent takes, so the conversation comes from the log.
var ErrOtherSessionFile = errors.New("the session has another file there")

const severalSessionFiles = 5

// sessionFiles is the shell command that lists the files of a session below the config dir dir, a shell expression. It follows links:
// what it doesn't list is not compared before it is written over.
func sessionFiles(h protocol.HarnessID, sessionID, dir string) string {
	if h == protocol.HarnessCodex {
		return `find -L ` + dir + `/sessions -maxdepth 4 -type f -name ` + target.ShellQuote(`rollout-*`+sessionID+`.jsonl`) + ` 2>/dev/null`
	}
	return `find -L ` + dir + `/projects -maxdepth 2 -type f -name ` + target.ShellQuote(sessionID+`.jsonl`) + ` 2>/dev/null`
}

// newestSessionFile is shell that sets f to the newest file of the session o. It exits with 3 when there is none. Files from before
// can differ: then it is that of the folder in which the session was last used.
func newestSessionFile(o protocol.SessionOrigin) string {
	dir := configDirExpr(o.Harness, o.ConfigDir)
	files, own := sessionFiles(o.Harness, o.SessionID, dir), `''`
	if o.Harness == protocol.HarnessClaudeCode && strings.TrimSpace(o.Cwd) != "" {
		own = dir + `/projects/` + target.ShellQuote(claudeProjectDirName(o.Cwd)) + `/` + target.ShellQuote(o.SessionID+`.jsonl`)
	}
	return `f=$(` + files + ` | head -n 1); [ -n "$f" ] || exit 3; ` + files + ` | while IFS= read -r o; do [ "$o" -ef "$f" ] || exit 1; done || ` +
		`{ f=` + own + `; [ -f "$f" ] || exit ` + strconv.Itoa(severalSessionFiles) + `; }`
}

// onlyOlder is shell that exits when one of files is no older copy of the file $n. An agent only writes behind what is there, so an
// older copy is the start of the newest file. A link is none: the file that it names could be the newest one.
func onlyOlder(files string) string {
	return files + ` | while IFS= read -r o; do [ ! -L "$o" ] || exit 1; [ "$o" -ef "$n" ] || ` +
		`head -c "$(wc -c < "$o" | tr -d ' ')" "$n" | cmp -s - "$o" || exit 1; done || ` +
		`{ rm -f "$t"; exit ` + strconv.Itoa(severalSessionFiles) + `; }`
}

// dropOlder is shell that removes all of files except $p. onlyOlder comes before it. The file $p can be listed under another path:
// a Mac takes /w/Dev for /w/dev, and a folder can be a link to another one. So the folders are compared, not the paths, and not the
// files either: a second name of the newest file has to go.
func dropOlder(files string) string {
	return files + ` | while IFS= read -r o; do { [ "${o##*/}" = "${p##*/}" ] && [ "$(dirname "$o")" -ef "$(dirname "$p")" ]; } || ` +
		`rm -f "$o" || exit 1; done`
}

// takeName is shell that gives the whole new file $t of f its name, below the config dir dir. That is $p, or that of an older copy
// when there is one: the agent has the files of its subagents beside it.
func takeName(f *SessionFile, dir string) string {
	files := sessionFiles(f.Harness, f.ID, dir)
	return `n="$t"; ` + onlyOlder(files) + `; if [ ! -e "$p" ]; then o=$(` + files + ` | head -n 1); [ -z "$o" ] || p="$o"; fi; ` +
		`mv -f "$t" "$p" || exit 1; ` + dropOlder(files)
}

// OneSessionFile leaves only the newest file of the session o on o's computer, for an agent that goes on in another folder there.
// ErrSessionFileNotFound: there is none.
func OneSessionFile(ctx context.Context, execTarget target.ExecutionTarget, o protocol.SessionOrigin) error {
	if execTarget == nil || !SessionMoveSupported(o.Harness) || !sessionIDPattern.MatchString(o.SessionID) {
		return errors.New("no session to look for")
	}
	files := sessionFiles(o.Harness, o.SessionID, configDirExpr(o.Harness, o.ConfigDir))
	script := `t=; ` + newestSessionFile(o) + `; n="$f"; p="$f"; ` + onlyOlder(files) + `; ` + dropOlder(files)
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Timeout: 30 * time.Second})
	switch {
	case err != nil:
		return err
	case res == nil:
		return errors.New("look at the session files: no result")
	case res.ExitCode == 0:
		return nil
	case res.ExitCode == 3:
		return ErrSessionFileNotFound
	case res.ExitCode == severalSessionFiles:
		return ErrOtherSessionFile
	}
	return fmt.Errorf("look at the session files: exit %d", res.ExitCode)
}
