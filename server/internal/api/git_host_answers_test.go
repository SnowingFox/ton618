package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

// loud is a host of a build whose answers contain what they must not: the login, another repository, a branch that is an option.
type loud struct {
	*forge
	info githost.RepoInfo
}

func (h *loud) Login(context.Context, githost.AuthContext, githost.RepoRef) (githost.Login, error) {
	return githost.Login{Username: "oauth2", Secret: forgeToken}, nil
}
func (h *loud) Provider(_ context.Context, _ githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	return ref, loudProvider{h: h}, nil
}

type loudProvider struct {
	madeUpProvider
	h *loud
}

func (p loudProvider) RepoInfo(context.Context, githost.RepoRef, githost.AuthContext) (githost.RepoInfo, error) {
	return p.h.info, nil
}

// What a host answers about a new repository is not trusted: neither its login nor another address or an option gets into the project.
func TestNothingOfAHostsAnswerGoesIntoAProject(t *testing.T) {
	for name, info := range map[string]githost.RepoInfo{
		"the token in both":  {CloneURL: "https://forge.example.com/team/" + forgeToken + ".git", DefaultBranch: forgeToken},
		"it, encoded":        {CloneURL: forgePrivate, DefaultBranch: "x-" + url.QueryEscape(forgeToken)},
		"another repository": {CloneURL: "https://evil.example.com/team/app.git", DefaultBranch: "main"},
		"a login in it":      {CloneURL: "https://oauth2:" + forgeToken + "@forge.example.com/team/app.git", DefaultBranch: "--upload-pack=x"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGitPeople(t)
			h := &loud{forge: f.onForgeAt("http://127.0.0.1:1"), info: info}
			f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: "forge", Hosts: []githost.Host{h}, Policy: githost.DialPolicy{AllowAllForTests: true}}))
			rec := f.call(http.MethodPost, "/api/projects", f.session(f.ada), `{"name":"p","targetId":"","repoUrl":"`+forgePrivate+`","clone":true}`)
			body := rec.Body.String()
			if rec.Code != http.StatusCreated || strings.Contains(body, forgeToken) || strings.Contains(body, "evil") || strings.Contains(body, "upload-pack") || !strings.Contains(body, forgePrivate) {
				t.Errorf("%d %s", rec.Code, body)
			}
		})
	}
}

// A server with its real rules never talks to a private address, and says that it has no access, not that the host is away.
func TestAPrivateAddressIsNotAsked(t *testing.T) {
	f := newGitPeople(t)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{GitHub: f.srv.github}))
	for _, repo := range []string{"https://127.0.0.1/team/app.git", "https://10.0.0.7/team/app.git", "https://169.254.169.254/team/app.git"} {
		a, err := f.preflight(repo, inTheCloud)
		if err != nil || a.Usable || a.Token != "" || !strings.Contains(a.Message, "no access to") {
			t.Errorf("%s: usable %v, %q, %v", repo, a.Usable, a.Message, err)
		}
	}
}
