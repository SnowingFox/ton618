package githost

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// AuthContext names the person an operation is for. Every provider uses that person's own
// account and nobody else's (TON-371).
type AuthContext struct {
	WorkspaceID  string
	ActingUserID string
	// Confirmed: this person is known to have caused what happens now. False also means "not known". GitHub
	// doesn't ask; a host may insist on it.
	Confirmed bool
	// SignIn is how they were signed in when they asked for this themself. "" = not known, or not their own request: a turn,
	// and an agent whatever sign-in it uses. The server takes it from the credential.
	SignIn protocol.SignIn
	// TurnID is the turn it is for, "" = none.
	TurnID string
	// BuildID is the sandbox in which a project's cloud snapshot is being built, "" = it is for no build. db.GetCloudSnapshotBuiltIn
	// says which one, and who caused it, for as long as the build goes on. It only reads, and everybody who may read
	// the repository gets what it reads. TurnHost.TurnEnded comes with this id once the build is over.
	BuildID string
	// Write requests write-scoped credentials (push, PR/MR create, merge, update).
	Write bool
	// ForSandbox: the credential goes to a computer that isn't the person's own.
	ForSandbox bool
	// AllowAnonymous permits unauthenticated reads of public repositories.
	AllowAnonymous bool
	// as is the access that was found already (As).
	as *Access
}

// As goes on with the access that a was found to have, so that the host isn't asked twice, and never as another account.
func (c AuthContext) As(a Access) AuthContext {
	c.as = &a
	return c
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
	// ListChangeRequests lists pull or merge requests.
	ListChangeRequests(ctx context.Context, ref RepoRef, auth AuthContext, opts ListCROptions) ([]ChangeRequest, error)
	// CreateChangeRequest opens a pull request or merge request.
	CreateChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, in CreateCRInput) (ChangeRequest, error)
	// MergeChangeRequest merges an existing pull request or merge request, returning the merge SHA when available.
	MergeChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int, method string) (string, error)
	// UpdateChangeRequestBase retargets the base/target branch of an open PR/MR (restack).
	UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error)
}
