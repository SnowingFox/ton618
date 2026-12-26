package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// needsPersonsTurn is why a host that lets this server push nothing has to wait, also for a Save.
const needsPersonsTurn = "This server can't push there by itself. The next message of the person whose work it is pushes it"

// pushLeave is the coordinator's PushLeaveSource: it asks the Git host whether ton618 may push now.
func (s *Server) pushLeave(ctx context.Context, in turn.PushLeaveInput) (turn.PushLeave, error) {
	ref, err := githost.ParseURL(in.Project.RepoURL)
	if err != nil {
		return turn.PushLeave{}, nil // the push says what is wrong
	}
	reg := s.gitHostRegistry()
	person := s.gitPersonIn(ctx, in.Thread.WorkspaceID, in.PersonID)
	auth := githost.AuthContext{WorkspaceID: in.Thread.WorkspaceID, ActingUserID: person, TurnID: in.TurnID, Write: true, ForSandbox: true,
		Confirmed: person != "" && (in.By == githost.PushByOwnTurn || in.By == githost.PushByRequest)}
	err = reg.MayPush(ctx, githost.PushQuestion{AuthContext: auth, Ref: ref, ThreadID: in.Thread.ID, By: in.By})
	if err == nil && in.Shared && !reg.Can(ref).ServerPush {
		err = &githost.WaitsForPerson{Reason: needsPersonsTurn}
	}
	var waits *githost.WaitsForPerson
	switch {
	case errors.As(err, &waits):
		return turn.PushLeave{}, fmt.Errorf("%w: %w", sandbox.ErrWaitsForPerson, waits)
	case err != nil:
		return turn.PushLeave{}, notNow(gitHostProblem(ref.Host, err))
	case in.OnlyAsk || in.TurnID != "": // the turn has its settings already
		return turn.PushLeave{}, nil
	}
	auth.TurnID = "save-" + uuid.NewString()
	ended := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		reg.TurnEnded(ctx, auth.TurnID)
	}
	git, err := reg.TurnGit(ctx, githost.TurnRequest{AuthContext: auth, Ref: ref, ThreadID: in.Thread.ID, Cloud: true})
	if err != nil {
		ended()
		return turn.PushLeave{}, notNow(gitHostProblem(ref.Host, err))
	}
	return turn.PushLeave{Git: git, Done: ended}, nil
}
