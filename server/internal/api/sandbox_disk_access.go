package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Several crew threads can work on the disk of one sandbox (TON-430). Whoever gets at the disk gets at the work of all of
// them, so each needs the right for what the caller does. This file is the one place that asks.

// onEverySandboxThread reports whether may holds for every thread that works or ever worked on the disk of r. A deleted
// thread can't be asked, so then it does not hold. A row without a thread has nobody to ask: false.
func (s *Server) onEverySandboxThread(ctx context.Context, r db.CloudSandboxRow, may func(protocol.Thread) bool) (bool, error) {
	if r.ThreadID == "" {
		return false, nil
	}
	members, err := s.db.CloudSandboxMembers(ctx, r.ID)
	if err != nil {
		return false, err
	}
	ids := []string{r.ThreadID}
	for _, m := range members {
		if m.DeletedAt != nil {
			return false, nil
		}
		if m.ThreadID != r.ThreadID {
			ids = append(ids, m.ThreadID)
		}
	}
	threads, err := s.db.ListThreadsByIDs(ctx, ids)
	if err != nil || len(threads) != len(ids) {
		return false, err
	}
	for _, th := range threads {
		if !may(th) {
			return false, nil
		}
	}
	return true, nil
}

// opensAnySandboxThread reports whether p can open a thread that works in r, or left work there that is not proven saved.
// That is enough to learn how the sandbox is doing, and nothing about the disk.
func (s *Server) opensAnySandboxThread(ctx context.Context, p auth.Principal, r db.CloudSandboxRow) bool {
	members, err := s.db.CloudSandboxMembers(ctx, r.ID)
	if err != nil {
		return false
	}
	ids := []string{r.ThreadID}
	for _, m := range members {
		if m.LeftAt == nil || m.SavedAt == nil {
			ids = append(ids, m.ThreadID)
		}
	}
	threads, err := s.db.ListThreadsByIDs(ctx, ids)
	return err == nil && slices.ContainsFunc(threads, func(th protocol.Thread) bool { return s.canAccessThread(p, th) })
}

// readsSandboxDisk reports whether p may read what is on the disk of r. The server's own work has no caller to ask about.
func (s *Server) readsSandboxDisk(ctx context.Context, p auth.Principal, r db.CloudSandboxRow) (bool, error) {
	if p.Kind == auth.PrincipalAnonymous {
		return true, nil
	}
	return s.onEverySandboxThread(ctx, r, func(th protocol.Thread) bool { return s.canAccessThread(p, th) })
}

// diskIsShared reports whether more than one thread ever worked on the disk of a sandbox.
func (s *Server) diskIsShared(ctx context.Context, sandboxID string) (bool, error) {
	members, err := s.db.CloudSandboxMembers(ctx, sandboxID)
	return len(members) > 0, err
}

// threadHoldsSandbox reports whether a turn of th or of one of its side threads holds its sandbox on this server. On a shared
// one the turns of the others don't count: they go on when th leaves. A holder that can't be told counts as th's.
func (s *Server) threadHoldsSandbox(ctx context.Context, th protocol.Thread, sandboxID string) bool {
	holders := s.cloud.Holders(sandboxID)
	if len(holders) == 0 {
		return false
	}
	if shared, err := s.diskIsShared(ctx, sandboxID); err != nil || !shared {
		return true
	}
	for _, turnID := range holders {
		turn, err := s.db.GetTurn(ctx, turnID)
		if err != nil || turn.ThreadID == th.ID {
			return true
		}
		if of, err := s.db.GetThread(ctx, turn.ThreadID); err != nil || of.ParentThreadID == th.ID {
			return true
		}
	}
	return false
}

// othersRunInSandbox reports whether any turn runs in the sandbox of th, also one of another thread that shares it: they may
// work in the same folder.
func (s *Server) othersRunInSandbox(ctx context.Context, th protocol.Thread) bool {
	if s.cloud == nil || s.db == nil || !isCloudTargetID(th.TargetID) {
		return false
	}
	live, err := s.db.GetLiveThreadSandbox(ctx, th.ID)
	return err == nil && live.State == protocol.CloudSandboxRunning && s.cloud.Busy(live.ID)
}

// seesPortPreview lets a request through to a port of r. What runs there can show every file on the disk, so on a shared one
// a link is not enough: the caller has to be able to open every thread. It has answered when it is false.
func (s *Server) seesPortPreview(w http.ResponseWriter, r *http.Request, row db.CloudSandboxRow) bool {
	shared, err := s.diskIsShared(r.Context(), row.ID)
	if err == nil && !shared {
		return true
	}
	ok := false
	if p, perr := s.resolveOptionalPrincipal(r); err == nil && perr == nil && p.Kind != auth.PrincipalAnonymous {
		ok, err = s.opensEveryThreadOf(r.Context(), p, row)
	}
	if err != nil || !ok {
		s.writePreviewNotFound(w, r)
		return false
	}
	return true
}

// leavesSharedSandbox takes a thread that gets another captain out of a sandbox that others work in, instead of clearing the
// Drive folder that they use too. Its work is saved first. false: it has no sandbox, or one of its own.
func (s *Server) leavesSharedSandbox(ctx context.Context, th protocol.Thread) (bool, error) {
	if s.cloud == nil {
		return false, nil
	}
	folder := firstNonEmptyString(strings.TrimSpace(th.WorktreePath), strings.TrimSpace(th.Cwd))
	return s.cloud.LeaveShared(sandbox.WithCheckoutHint(ctx, folder), th.ID)
}

// opensEveryThreadOf is onEverySandboxThread for somebody who opens a link: the request may name no workspace, or another one.
func (s *Server) opensEveryThreadOf(ctx context.Context, p auth.Principal, row db.CloudSandboxRow) (bool, error) {
	if p.WorkspaceID != row.WorkspaceID {
		if p.APIKeyID != "" || p.UserID == "" { // a key is for its own workspace
			return false, nil
		}
		if member, err := s.db.IsWorkspaceMember(ctx, row.WorkspaceID, p.UserID); err != nil || !member {
			return false, err
		}
		p.WorkspaceID = row.WorkspaceID
	}
	return s.onEverySandboxThread(ctx, row, func(th protocol.Thread) bool { return s.canAccessThread(p, th) })
}
