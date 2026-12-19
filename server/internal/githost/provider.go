package githost

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// AuthContext names who is performing an operation so each provider can resolve the right
// credential:
//   - GitHub uses the workspace's GitHub App installation (read/push) and ActingUserID (PR writes).
//   - GitLab / self-hosted GitLab-compatible hosts resolve a sealed per-user token from
//     ProjectCreatorUserID and/or ActingUserID (see TokenResolutionOrder).
type AuthContext struct {
	WorkspaceID          string
	ActingUserID         string
	ProjectCreatorUserID string
	// Write requests write-scoped credentials (push, MR create/merge/update).
	Write bool
	// AllowAnonymous permits unauthenticated reads for public repositories (e.g. gitlab.com public repos).
	AllowAnonymous bool
}

// CandidateUserIDs returns the ordered list of user IDs to check for a per-user git host token.
//   - Writes (MR create/merge/update, user push): prefer ActingUserID so changes are attributed
//     to the person acting when they connected their own token, then fall back to ProjectCreatorUserID.
//   - Project reads / clones / fetches: prefer ProjectCreatorUserID (so workspace members and
//     cloud sandboxes can operate on the project seamlessly), then ActingUserID.
func (a AuthContext) CandidateUserIDs() []string {
	var order []string
	add := func(id string) {
		if id == "" {
			return
		}
		for _, prev := range order {
			if prev == id {
				return
			}
		}
		order = append(order, id)
	}
	if a.Write {
		add(a.ActingUserID)
		add(a.ProjectCreatorUserID)
	} else {
		add(a.ProjectCreatorUserID)
		add(a.ActingUserID)
	}
	return order
}

// ListCROptions filters ListChangeRequests.
type ListCROptions struct {
	State string // open | closed | merged | all (default "all")
	Limit int    // default 40, max 100
}

// Provider implements repository and change-request operations for one git host family.
type Provider interface {
	Kind() HostKind
	// GitCredentials returns HTTPS git credentials (username + token) for native git clone/fetch/push.
	GitCredentials(ctx context.Context, ref RepoRef, auth AuthContext) (GitCredential, error)
	// RepoInfo fetches repository metadata (default branch, clone URL, visibility).
	RepoInfo(ctx context.Context, ref RepoRef, auth AuthContext) (RepoInfo, error)
	// ListChangeRequests lists pull requests (GitHub) or merge requests (GitLab).
	ListChangeRequests(ctx context.Context, ref RepoRef, auth AuthContext, opts ListCROptions) ([]ChangeRequest, error)
	// CreateChangeRequest opens a pull request or merge request.
	CreateChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, in CreateCRInput) (ChangeRequest, error)
	// MergeChangeRequest merges an existing pull request or merge request, returning the merge SHA when available.
	MergeChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int, method string) (string, error)
	// UpdateChangeRequestBase retargets the base/target branch of an open PR/MR (restack).
	UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error)
}

// TokenStore abstracts the database operations githost needs for sealed per-user host tokens.
// *db.DB satisfies this interface.
type TokenStore interface {
	GetUserGitHostToken(ctx context.Context, userID, host string) (db.GitHostTokenRow, error)
	ListUserGitHostTokens(ctx context.Context, userID string) ([]db.GitHostTokenRow, error)
}
