package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// errNoRepository is what a person reads about the files of a thread that no push can save.
var errNoRepository = sandbox.RefusedForTheWork(errors.New("this thread has no repository, so its files exist only in this sandbox. Download them or connect one"))

// saveWithoutRepository is the save of a thread without a repository: nothing can take its files. When there are none,
// there is nothing to lose.
func saveWithoutRepository(ctx context.Context, tgt target.ExecutionTarget, cwd string) (sandbox.SavedWork, error) {
	root := sandboxWorkspaceRoot(ctx, tgt)
	if root == "" {
		return sandbox.SavedWork{}, errors.New("the sandbox's workspace is unknown")
	}
	empty, err := workspaceIsEmpty(ctx, tgt, root, cwd)
	if err != nil {
		return sandbox.SavedWork{}, fmt.Errorf("can't check whether there are files: %w", err)
	}
	if !empty {
		return sandbox.SavedWork{}, errNoRepository
	}
	return sandbox.SavedWork{Complete: true}, nil
}

// workspaceIsEmpty looks for anything but folders under root, except ton618's own (the Drive folder has its own check).
// What it can't read counts as a file, and so does a thread that works in cwd outside of root.
func workspaceIsEmpty(ctx context.Context, tgt target.ExecutionTarget, root, cwd string) (bool, error) {
	outside := ""
	if cwd != "" {
		outside = "at=$(cd " + target.ShellQuote(cwd) + " 2>/dev/null && pwd -P) || at=; case \"$at/\" in \"$(pwd -P)\"/*) ;; *) echo files; exit 0 ;; esac; "
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Shell: true, Timeout: 30 * time.Second, Command: "cd " + target.ShellQuote(root) +
		" || exit 1; " + outside + "if [ -z \"$(find . -path ./.drive -prune -o -path ./.ton618 -prune -o ! -type d -print 2>&1 || echo unknown)\" ]; then echo empty; else echo files; fi"})
	switch {
	case err != nil:
		return false, err
	case res.ExitCode != 0:
		return false, fmt.Errorf("exit %d", res.ExitCode)
	}
	return strings.TrimSpace(res.Stdout) == "empty", nil
}
