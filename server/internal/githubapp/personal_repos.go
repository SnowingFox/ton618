package githubapp

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// maxPersonalRepos bounds how many repositories one listing reads.
const maxPersonalRepos = 1000

// PersonalRepos lists the repositories a person and the App both reach (of one installation when
// installationID isn't 0), most recently pushed first. It is read live with their own token.
func (p *Platform) PersonalRepos(ctx context.Context, workspaceID, userID string, installationID int64) ([]Repo, error) {
	tok, who, err := p.UserAccessToken(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	installs, err := p.userInstallations(ctx, tok.Value)
	if IsStatus(err, http.StatusUnauthorized) {
		p.endUserConnection(ctx, workspaceID, userID, who, tok.Value)
		return nil, ErrReauthorize
	}
	if err != nil {
		return nil, err
	}
	out := []Repo{}
	for _, in := range installs {
		if in.SuspendedAt != nil || (installationID != 0 && in.ID != installationID) {
			continue
		}
		for page := 1; len(out) < maxPersonalRepos; page++ {
			var list struct {
				Repositories []ghRepo `json:"repositories"`
			}
			if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/user/installations/%d/repositories?per_page=100&page=%d", p.api, in.ID, page), bearer(tok.Value), nil, &list); err != nil {
				return nil, err
			}
			for _, g := range list.Repositories {
				out = append(out, repoFrom(g, in.ID))
			}
			if len(list.Repositories) < 100 {
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := out[i].lastPush(), out[j].lastPush(); a != b {
			return a > b
		}
		return strings.ToLower(out[i].FullName) < strings.ToLower(out[j].FullName)
	})
	return out, nil
}

// InstallationsWithRepos is PersonalInstallations in the shape `ton github installations` prints:
// each with the names of the repositories the person reaches there.
func (p *Platform) InstallationsWithRepos(ctx context.Context, workspaceID, userID string) ([]Installation, error) {
	rows, err := p.PersonalInstallations(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	repos, err := p.PersonalRepos(ctx, workspaceID, userID, 0)
	if err != nil {
		return nil, err
	}
	names := map[int64][]string{}
	for _, r := range repos {
		names[r.InstallationID] = append(names[r.InstallationID], r.FullName)
	}
	out := make([]Installation, 0, len(rows))
	for _, row := range rows {
		in := row.Installation
		if in.Repositories = names[in.ID]; in.Repositories == nil {
			in.Repositories = []string{}
		}
		out = append(out, in)
	}
	return out, nil
}

func (r Repo) lastPush() string {
	if r.PushedAt != "" {
		return r.PushedAt
	}
	return r.UpdatedAt
}
