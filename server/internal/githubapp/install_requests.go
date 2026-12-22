package githubapp

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// InstallRequest is an organization a person asked to install the App on, waiting for its owner.
type InstallRequest struct {
	Account     string    `json:"account"`
	AccountType string    `json:"accountType"`
	AccountID   int64     `json:"accountId"`
	RequestedAt time.Time `json:"requestedAt"`
}

// InstallRequests lists the requests one GitHub account made. GitHub only lists them for the whole
// App, so everyone else's are dropped here and never leave this function.
func (p *Platform) InstallRequests(ctx context.Context, githubID int64) ([]InstallRequest, error) {
	out := []InstallRequest{}
	if githubID <= 0 {
		return out, nil
	}
	jwt, err := p.AppJWT(ctx)
	if err != nil {
		return nil, err
	}
	for page := 1; page <= 10; page++ {
		var list []struct {
			Account struct {
				ID    int64  `json:"id"`
				Login string `json:"login"`
				Type  string `json:"type"`
			} `json:"account"`
			Requester struct {
				ID int64 `json:"id"`
			} `json:"requester"`
			CreatedAt time.Time `json:"created_at"`
		}
		if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/app/installation-requests?per_page=100&page=%d", p.api, page), appBearer(jwt), nil, &list); err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.Requester.ID == githubID {
				out = append(out, InstallRequest{Account: r.Account.Login, AccountType: r.Account.Type, AccountID: r.Account.ID, RequestedAt: r.CreatedAt})
			}
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// installRequested reports whether the person already asked for the App on owner. An answer that
// can't be had is "no": the App is missing either way.
func (p *Platform) installRequested(ctx context.Context, githubID int64, owner string) bool {
	list, err := p.InstallRequests(ctx, githubID)
	if err != nil {
		return false
	}
	for _, r := range list {
		if strings.EqualFold(r.Account, owner) {
			return true
		}
	}
	return false
}
