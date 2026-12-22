package githubapp

import "context"

// UserAccessToken is a person's current token, for tests that look at the stored pair.
func (p *Platform) UserAccessToken(ctx context.Context, workspaceID, userID string) (Token, GitHubUser, error) {
	return p.userAccessToken(ctx, workspaceID, userID, "")
}

// ScopedUserToken is the credential git gets for one repository, and whose it is.
func (p *Platform) ScopedUserToken(ctx context.Context, workspaceID, userID, ownerRepo string, write bool) (Token, GitHubUser, error) {
	who, err := p.Person(ctx, workspaceID, userID)
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	t, err := who.Only(ownerRepo, write).Credential(ctx, "")
	return t, who.Account(), err
}
