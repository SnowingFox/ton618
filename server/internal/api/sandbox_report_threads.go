package api

import (
	"context"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// threadsForReader is what a report about sandboxes may say about threads to the caller (TON-426). Every such report asks
// it, so there is one rule:
//   - a thread is named only to a person who may open it. Admins are no exception;
//   - its time and cost are only for those who see them on the thread itself (CloudThreadUsage.ShowsCost);
//   - a service, an API key and an agent have no person who reads: nil, so they get sums and nothing by thread.
func (s *Server) threadsForReader(r *http.Request) billing.ThreadsForReader {
	p := writerPrincipal(r)
	person := p.Kind == auth.PrincipalLocalOwner || (p.Kind == auth.PrincipalUser && p.APIKeyID == "")
	if !person || p.ThreadID != "" || s.principalUserID(p) == "" {
		return nil
	}
	c := s.cloudCallerOf(r)
	return func(ctx context.Context, ids []string) (map[string]billing.ReportThread, error) {
		threads, err := s.db.ListThreadsByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		boxes, err := s.db.CloudSandboxOwners(ctx, ids)
		if err != nil {
			return nil, err
		}
		shown := map[string]bool{} // a thread without a sandbox we know of shows none
		for _, b := range boxes {
			// Without its thread, the row says whether they see all of the sandbox, not whether they may open the thread.
			_, full, _ := s.sandboxAccess(ctx, c, db.CloudSandboxRow{WorkspaceID: b.WorkspaceID, OwnerUserID: b.OwnerUserID, ProjectOnlyUserID: b.ProjectOnlyUserID})
			before, more := shown[b.ThreadID]
			shown[b.ThreadID] = full && (before || !more)
		}
		out, member := map[string]billing.ReportThread{}, map[string]bool{}
		for _, th := range threads {
			in := p
			if !s.inCallerWorkspace(p, th.WorkspaceID) { // a person's own sandboxes are in all their workspaces
				ok, asked := member[th.WorkspaceID]
				if !asked {
					if ok, err = s.db.IsWorkspaceMember(ctx, th.WorkspaceID, c.userID); err != nil {
						return nil, err
					}
					member[th.WorkspaceID] = ok
				}
				if !ok {
					continue
				}
				in.WorkspaceID = th.WorkspaceID
			}
			if s.canAccessThread(in, th) {
				out[th.ID] = billing.ReportThread{Code: th.Code, Title: th.Title, ProjectID: th.ProjectID, ShowsCost: shown[th.ID]}
			}
		}
		return out, nil
	}
}
