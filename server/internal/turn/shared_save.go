package turn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// SharedSaves is what the API server decides about the work of a thread on a shared disk (TON-430). A command in such a
// sandbox gets a credential only for a thread that still may work there. The server's own save must also work for one that no
// longer may, and for one that left. So the server pushes itself, and the credential never gets into the sandbox.
type SharedSaves interface {
	// BindWork notes where the work of a thread belongs, when it shares its sandbox and nothing is noted yet.
	BindWork(ctx context.Context, sandboxID string, thread protocol.Thread) error
	// MoveWork notes that the thread goes on with its work on another branch of the same repository than from: it is really checked
	// out in the sandbox, and was made there.
	MoveWork(ctx context.Context, sandboxID string, thread protocol.Thread, from string) error
	// OpenSave checks what holds now, and gives what a push to that place needs. An *UnprovenWorkError says that nobody can
	// tell where the work belongs. after is an earlier answer whose credential the Git host refused.
	OpenSave(ctx context.Context, sandboxID string, thread protocol.Thread, after SharedSave) (SharedSave, error)
}

// SharedSave is where the work of a thread goes, and with whose credential.
type SharedSave struct {
	Host            cloudsync.Host
	AccountID       int64
	Branch, Default string
	// MayWrite checks everything once more right before the write, and keeps read-only side threads out until done.
	MayWrite func(ctx context.Context) (done func(), err error)
}

// UnprovenWorkError: the work stays where it is, because nobody can tell where it belongs now.
type UnprovenWorkError struct{ Why string }

func (e *UnprovenWorkError) Error() string { return e.Why }

// publishWait is how long a side chat waits at most until the work of its sandbox is published.
const publishWait = 4 * time.Minute

// SetSharedSaves wires the API server's checks.
func (c *Coordinator) SetSharedSaves(s SharedSaves) {
	c.cfgMu.Lock()
	c.sharedSaves = s
	c.cfgMu.Unlock()
}

func (c *Coordinator) sharedSaver() SharedSaves {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.sharedSaves
}

// saveSharedCheckout is saveCheckout for a thread on a shared disk: the server pushes.
func (w cloudWorkSaver) saveSharedCheckout(ctx context.Context, st *sandbox.Started, thread protocol.Thread, tgt target.ExecutionTarget, cwd string) (sandbox.SavedWork, error) {
	saves := w.c.sharedSaver()
	if saves == nil {
		return sandbox.SavedWork{Doubt: "this server can't save the work of threads that share a sandbox"}, nil
	}
	var save SharedSave
	for try := 1; ; try++ {
		next, err := saves.OpenSave(ctx, st.Row.ID, thread, save)
		var unproven *UnprovenWorkError
		if errors.As(err, &unproven) {
			return sandbox.SavedWork{Branch: strings.TrimSpace(thread.Branch), Doubt: unproven.Why}, nil
		}
		if err != nil {
			return sandbox.SavedWork{Branch: strings.TrimSpace(thread.Branch)}, err
		}
		save = next
		saved, err := w.pushShared(ctx, thread, tgt, cwd, save)
		if errors.As(err, &unproven) {
			return sandbox.SavedWork{Branch: save.Branch, NotSaved: saved.NotSaved, Doubt: unproven.Why}, nil
		}
		if err != nil && try == 1 && ctx.Err() == nil && signInRefusedRe.MatchString(err.Error()) {
			continue // with a new credential
		}
		return saved, err
	}
}

func (w cloudWorkSaver) pushShared(ctx context.Context, thread protocol.Thread, tgt target.ExecutionTarget, cwd string, save SharedSave) (sandbox.SavedWork, error) {
	c := w.c
	saved := sandbox.SavedWork{Branch: save.Branch}
	remote, err := cloudsync.OpenServerPush(ctx, save.Host, cloudsync.ServerPush{Branch: save.Branch, Default: save.Default, MayWrite: save.MayWrite,
		Stream: func(ctx context.Context, script string, stdin []byte, out io.Writer) error {
			return streamScript(ctx, tgt, cwd, thread.ID, script, stdin, out)
		}})
	if err != nil {
		return saved, c.sharedPushProblem(ctx, thread, cloudsync.PushResult{}, err)
	}
	defer remote.Close()
	push := branchPush(tgt, cwd, thread.ID, save.Branch, save.Default, GitSettings{})
	push.Remote = remote
	push.AuthorName, push.AuthorEmail = c.savedWorkAuthor(ctx, thread)
	res, err := push.SaveAndPush(ctx, "WIP: saved before the cloud sandbox ended\n\n"+CommitCoAuthorTrailer)
	saved.Commit, saved.NotSaved = res.Commit, append(res.LeftOut, res.Refused...)
	if err = c.sharedPushProblem(ctx, thread, res, err); err != nil {
		return saved, err
	}
	proof, err := c.proofOf(ctx, tgt, thread, push)
	if err != nil {
		return saved, fmt.Errorf("can't check that everything is saved: %w", err)
	}
	saved.NotSaved = slices.Compact(slices.Sorted(slices.Values(append(saved.NotSaved, proof.Left...))))
	saved.Complete, saved.Doubt = proof.Doubt == "", proof.Doubt
	return saved, nil
}

// sharedPushProblem is pushProblem, which also knows what a push by the server can end with. A refused sign-in stays as it is
// for the second try.
func (c *Coordinator) sharedPushProblem(ctx context.Context, thread protocol.Thread, res cloudsync.PushResult, err error) error {
	for _, later := range []error{cloudsync.ErrRemoteMoved, cloudsync.ErrNotOnTop, cloudsync.ErrPublishUnknown} {
		if errors.Is(err, later) {
			return fmt.Errorf("%w: %w", sandbox.ErrNotPushed, later)
		}
	}
	if errors.Is(err, cloudsync.ErrWrongBranch) {
		return sandbox.ErrProtectedBranch
	}
	var unproven *UnprovenWorkError
	if err != nil && (errors.Is(err, sandbox.ErrNotPushed) || errors.As(err, &unproven) || signInRefusedRe.MatchString(err.Error())) {
		return err
	}
	return c.pushProblem(ctx, thread, res, err)
}

// streamScript runs a script in the sandbox and copies what it prints to out, whatever bytes that are.
func streamScript(ctx context.Context, tgt target.ExecutionTarget, cwd, threadID, script string, stdin []byte, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 80*time.Second)
	defer cancel()
	proc, err := tgt.ExecStream(ctx, target.ExecRequest{Command: script, Shell: true, Cwd: cwd, Env: map[string]string{"GIT_TERMINAL_PROMPT": "0", "TON618_THREAD_ID": threadID}})
	if err != nil {
		return err
	}
	defer func() { _ = proc.Cancel() }()
	problem := make(chan string, 1)
	go func() {
		text, _ := io.ReadAll(io.LimitReader(proc.Stderr, 4096))
		_, _ = io.Copy(io.Discard, proc.Stderr)
		problem <- strings.TrimSpace(string(text))
	}()
	go func() {
		_, _ = proc.Stdin.Write(stdin)
		_ = proc.Stdin.Close()
	}()
	if _, err := io.Copy(out, proc.Stdout); err != nil {
		return err
	}
	err = proc.Wait()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %s", err, <-problem)
	}
	return nil
}
