package githost

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// GenericGitProvider serves plain HTTPS git hosts whose REST API is not GitHub or GitLab-compatible:
// native git clone/fetch/push authenticates using the acting person's sealed token,
// while host-specific change-request APIs return ErrHostUnsupported.
type GenericGitProvider struct {
	store TokenStore
}

var _ Provider = (*GenericGitProvider)(nil)

func NewGenericGitProvider(store TokenStore) *GenericGitProvider {
	return &GenericGitProvider{store: store}
}

func (p *GenericGitProvider) Kind() HostKind { return HostGeneric }

func (p *GenericGitProvider) GitCredentials(ctx context.Context, ref RepoRef, auth AuthContext) (GitCredential, error) {
	if p.store == nil {
		return GitCredential{}, fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, ref.Host)
	}
	if uid := auth.ActingUserID; uid != "" {
		row, err := p.store.GetUserGitHostToken(ctx, uid, ref.Host)
		if errors.Is(err, db.ErrNotFound) {
			return GitCredential{}, fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, ref.Host)
		}
		if err != nil {
			return GitCredential{}, err
		}
		if strings.TrimSpace(row.AccessToken) == "" {
			return GitCredential{}, fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, ref.Host)
		}
		if row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt) {
			return GitCredential{}, fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, ref.Host)
		}
		if auth.ForSandbox && !row.AllowSandbox {
			return GitCredential{}, fmt.Errorf("%w: token for %s", ErrSandboxTokenNotAllowed, ref.Host)
		}
		username := GitUsernameFor(TokenKind(row.TokenKind), row.GitUsername)
		return GitCredential{
			Username:     username,
			Secret:       row.AccessToken,
			ExpiresAt:    row.ExpiresAt,
			Source:       fmt.Sprintf("user_git_token:%s:%s", row.UserID, row.TokenKind),
			HostKind:     HostGeneric,
			UserID:       row.UserID,
			TokenVersion: fmt.Sprintf("%s:%d", row.ID, row.UpdatedAt.UnixNano()),
		}, nil
	}
	return GitCredential{}, fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, ref.Host)
}

func (p *GenericGitProvider) RepoInfo(context.Context, RepoRef, AuthContext) (RepoInfo, error) {
	return RepoInfo{}, fmt.Errorf("%w: generic git hosts do not expose a metadata API", ErrHostUnsupported)
}

func (p *GenericGitProvider) ListChangeRequests(context.Context, RepoRef, AuthContext, ListCROptions) ([]ChangeRequest, error) {
	return nil, fmt.Errorf("%w: generic git hosts do not expose a pull/merge request API", ErrHostUnsupported)
}

func (p *GenericGitProvider) CreateChangeRequest(context.Context, RepoRef, AuthContext, CreateCRInput) (ChangeRequest, error) {
	return ChangeRequest{}, fmt.Errorf("%w: generic git hosts do not expose a pull/merge request API", ErrHostUnsupported)
}

func (p *GenericGitProvider) MergeChangeRequest(context.Context, RepoRef, AuthContext, int, string) (string, error) {
	return "", fmt.Errorf("%w: generic git hosts do not expose a pull/merge request API", ErrHostUnsupported)
}

func (p *GenericGitProvider) UpdateChangeRequestBase(context.Context, RepoRef, AuthContext, int, string) (ChangeRequest, error) {
	return ChangeRequest{}, fmt.Errorf("%w: generic git hosts do not expose a pull/merge request API", ErrHostUnsupported)
}
