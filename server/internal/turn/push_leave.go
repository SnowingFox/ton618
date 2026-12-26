package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Before ton618 pushes work from a sandbox it asks whether it may, because some Git hosts let only the person themself push
// (TON-505).

// PushLeaveInput asks whether ton618 may push the work of a thread now.
type PushLeaveInput struct {
	Thread   protocol.Thread
	Project  protocol.Project
	PersonID string // GitPerson: whose account the push uses
	By       githost.PushBy
	TurnID   string // the turn that ends with this push, "" = a save
	Shared   bool   // the server itself would push (TON-430)
	OnlyAsk  bool   // nothing is pushed after it
}

// PushLeave is the permission, with what the host hands to git for this push. Done ends that.
type PushLeave struct {
	Git  GitSettings
	Done func()
}

// PushLeaveSource answers it. sandbox.ErrWaitsForPerson is in the error when only the person can push.
type PushLeaveSource func(ctx context.Context, in PushLeaveInput) (PushLeave, error)

// SetPushLeaveSource wires the API server's answer (nil = always yes).
func (c *Coordinator) SetPushLeaveSource(fn PushLeaveSource) {
	c.cfgMu.Lock()
	c.pushLeave = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) askPushLeave(ctx context.Context, in PushLeaveInput) (PushLeave, error) {
	c.cfgMu.RLock()
	fn := c.pushLeave
	c.cfgMu.RUnlock()
	out := PushLeave{}
	if fn != nil && strings.TrimSpace(in.Project.RepoURL) != "" {
		var err error
		if out, err = fn(ctx, in); err != nil {
			return PushLeave{}, err
		}
	}
	if out.Done == nil {
		out.Done = func() {}
	}
	return out, nil
}

// leaveToSave is askPushLeave for a save of a thread's work, which the person of its last turn or nobody asked for.
func (c *Coordinator) leaveToSave(ctx context.Context, thread protocol.Thread, onlyAsk bool) (PushLeave, error) {
	proj, err := protocol.Project{}, error(nil)
	if thread.ProjectID != "" {
		if proj, err = c.store.GetProject(ctx, thread.ProjectID); err != nil && !errors.Is(err, db.ErrNotFound) {
			return PushLeave{}, fmt.Errorf("can't look up the project: %w", err)
		}
	}
	last := protocol.TurnRecord{}
	if thread.LastTurnID != "" {
		if last, err = c.store.GetTurn(ctx, thread.LastTurnID); err != nil && !errors.Is(err, db.ErrNotFound) {
			return PushLeave{}, fmt.Errorf("can't look up whose work it is: %w", err)
		}
	}
	in := PushLeaveInput{Thread: thread, Project: proj, PersonID: GitPerson(ctx, c.store, thread, last.UserID, last.Source), By: githost.PushByNobody,
		Shared: sandbox.OnSharedDisk(ctx), OnlyAsk: onlyAsk}
	switch by := sandbox.SaveBy(ctx); {
	case by != "" && by == in.PersonID:
		in.By = githost.PushByRequest
	case by != "", sandbox.SaveByAgent(ctx):
		in.By = githost.PushBySomebody
	}
	return c.askPushLeave(ctx, in)
}

// WaitsForPerson is sandbox.PushAsker.
func (w cloudWorkSaver) WaitsForPerson(ctx context.Context, threadIDs []string) error {
	var waits error
	for _, id := range threadIDs {
		th, err := w.c.store.GetThread(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			return nil // the save knows what to say
		}
		if err != nil {
			return err
		}
		if th.ProjectID == "" || strings.TrimSpace(th.Branch) == "" || strings.TrimSpace(th.ParentThreadID) != "" {
			return nil // no push decides about it
		}
		leave, err := w.c.leaveToSave(ctx, th, true)
		if err == nil {
			leave.Done()
			return nil
		}
		var why *githost.WaitsForPerson
		if !errors.As(err, &why) {
			return err
		}
		waits = sandbox.WaitsForPerson(why.Reason, sandbox.PushedUnknown, nil)
	}
	return waits
}

// waitsWith is why, a host's "only the person can push", with what the checkout knows about the work.
func (c *Coordinator) waitsWith(ctx context.Context, tgt target.ExecutionTarget, cwd string, thread protocol.Thread, def string, why error) (err error, pushed bool) {
	var waits *githost.WaitsForPerson
	if !errors.As(why, &waits) {
		return why, false
	}
	known, lerr := branchPush(tgt, cwd, thread.ID, strings.TrimSpace(thread.Branch), def, GitSettings{}).KnownPushed(ctx, sandboxWorkspaceRoot(ctx, tgt))
	state := sandbox.PushedAll
	switch {
	case lerr != nil:
		state = sandbox.PushedUnknown
	case known.Doubt != "":
		state = sandbox.PushedNot
	}
	return sandbox.WaitsForPerson(waits.Reason, state, known.Left), state == sandbox.PushedAll && len(known.Left) == 0
}
