package githubstub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

const (
	userTokenTTL    = 8 * time.Hour
	refreshTokenTTL = 15897600 // seconds, GitHub's documented six months
)

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int) {
	reply(w, status, map[string]string{"message": http.StatusText(status)})
}

func bearerOf(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

type fixedAnswer struct {
	status int
	body   string
}

// Answer makes call ("POST /path") always answer this (status 0 = normally again).
func (g *GitHub) Answer(call string, status int, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.answers == nil {
		g.answers = map[string]fixedAnswer{}
	}
	if g.answers[call] = (fixedAnswer{status, body}); status == 0 {
		delete(g.answers, call)
	}
}

// Handler serves both api.github.com and github.com's OAuth endpoint.
func (g *GitHub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", g.oauthToken)
	mux.HandleFunc("GET /app", g.app)
	mux.HandleFunc("GET /app/installation-requests", g.installRequests)
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", g.installationToken)
	mux.HandleFunc("GET /user", g.user)
	mux.HandleFunc("GET /user/installations", g.userInstallations)
	mux.HandleFunc("GET /user/installations/{id}/repositories", g.userInstallationRepos)
	mux.HandleFunc("POST /applications/{client}/token/scoped", g.scopedToken)
	mux.HandleFunc("DELETE /applications/{client}/grant", g.deleteGrant)
	mux.HandleFunc("POST /graphql", g.graphQL)
	g.contentRoutes(mux)
	g.pullDiffRoutes(mux)
	mux.HandleFunc("GET /{owner}/{name}/info/refs", g.gitRefs)
	mux.HandleFunc("GET /repos/{owner}/{name}", g.repo)
	mux.HandleFunc("GET /repos/{owner}/{name}/pulls", g.listPulls)
	mux.HandleFunc("POST /repos/{owner}/{name}/pulls", g.createPull)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		call := r.Method + " " + r.URL.Path
		g.calls = append(g.calls, call)
		fixed, ok := g.answers[call]
		g.mu.Unlock()
		if ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(fixed.status)
			_, _ = w.Write([]byte(fixed.body))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (g *GitHub) appJWT(r *http.Request) bool {
	_, err := githubapp.VerifyAppJWT(g.pub, bearerOf(r))
	return err == nil
}

// oauthToken exchanges a code, or refreshes. A refresh token works once: using it ends it and
// the access token it came with. GitHub answers OAuth errors with status 200.
func (g *GitHub) oauthToken(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.Form.Get("client_id") != g.ClientID || r.Form.Get("client_secret") != g.ClientSecret {
		reply(w, http.StatusOK, map[string]string{"error": "incorrect_client_credentials"})
		return
	}
	login := ""
	if r.Form.Get("grant_type") == "refresh_token" {
		g.waitForRefreshes()
		g.mu.Lock()
		defer g.mu.Unlock()
		g.refreshes++
		old, ok := g.refresh[r.Form.Get("refresh_token")]
		if !ok || (g.tokens[old.access] == nil && !g.Kinder.RefreshOutlivesToken) {
			reply(w, http.StatusOK, map[string]string{"error": "bad_refresh_token"})
			return
		}
		login = old.login
		delete(g.refresh, r.Form.Get("refresh_token"))
		g.endLocked(old.access)
	} else {
		g.mu.Lock()
		defer g.mu.Unlock()
		login = g.codes[r.Form.Get("code")]
		delete(g.codes, r.Form.Get("code"))
		if login == "" {
			reply(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
			return
		}
	}
	access, refresh := g.issueLocked(login, userTokenTTL)
	reply(w, http.StatusOK, map[string]any{"access_token": access, "refresh_token": refresh,
		"expires_in": int(userTokenTTL.Seconds()), "refresh_token_expires_in": refreshTokenTTL})
}

func (g *GitHub) waitForRefreshes() {
	g.mu.Lock()
	if g.released == nil {
		g.mu.Unlock()
		return
	}
	g.inFlight++
	released, d := g.released, g.holdFor
	if g.inFlight == g.holdN {
		close(released)
	}
	g.mu.Unlock()
	select {
	case <-released:
	case <-time.After(d):
	}
}

func (g *GitHub) app(w http.ResponseWriter, r *http.Request) {
	if !g.appJWT(r) {
		refuse(w, http.StatusUnauthorized)
		return
	}
	reply(w, http.StatusOK, map[string]any{"permissions": g.Permissions})
}

// installRequests lists every open request, whoever made it: only the App itself may ask.
func (g *GitHub) installRequests(w http.ResponseWriter, r *http.Request) {
	if !g.appJWT(r) {
		refuse(w, http.StatusUnauthorized)
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	list := []map[string]any{}
	for i, q := range g.requests {
		list = append(list, map[string]any{"id": i + 1, "created_at": "2026-12-20T10:00:00Z",
			"account":   map[string]any{"login": q.Account, "id": g.accountID(q.Account), "type": "Organization"},
			"requester": map[string]any{"login": q.Requester, "id": g.users[q.Requester], "type": "User"}})
	}
	from, to := page(r, len(list))
	reply(w, http.StatusOK, list[from:to])
}

func repoSet(names []string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		out[key(n)] = true
	}
	return out
}

func (g *GitHub) installationToken(w http.ResponseWriter, r *http.Request) {
	if !g.appJWT(r) {
		refuse(w, http.StatusUnauthorized)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Repositories []string          `json:"repositories"`
		Permissions  map[string]string `json:"permissions"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, inst := range g.installs {
		if inst.ID != id || inst.Suspended {
			continue
		}
		t := &token{installation: id, perms: in.Permissions, expires: time.Now().Add(time.Hour)}
		if len(in.Repositories) > 0 {
			full := make([]string, 0, len(in.Repositories))
			for _, n := range in.Repositories {
				full = append(full, inst.Account+"/"+n)
			}
			t.repos = repoSet(full)
		}
		v := "ghs_" + random()
		g.tokens[v] = t
		reply(w, http.StatusCreated, map[string]any{"token": v, "expires_at": t.expires.UTC().Format(time.RFC3339)})
		return
	}
	refuse(w, http.StatusNotFound)
}

// caller is the live user token behind a request; it answers 401 itself.
func (g *GitHub) callerLocked(w http.ResponseWriter, r *http.Request) (*token, bool) {
	t := g.tokens[bearerOf(r)]
	if t == nil || t.login == "" || !time.Now().Before(t.expires) {
		refuse(w, http.StatusUnauthorized)
		return nil, false
	}
	return t, true
}

func (g *GitHub) user(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t, ok := g.callerLocked(w, r); ok {
		reply(w, http.StatusOK, map[string]any{"id": g.users[t.login], "login": t.login, "name": t.login})
	}
}

// reposLocked are the repositories in inst that login reaches, sorted.
func (g *GitHub) reposLocked(inst Installation, login string) []Repo {
	out := []Repo{}
	for _, r := range g.repos {
		in := g.installationFor(r.FullName)
		if in != nil && in.ID == inst.ID && r.Access[login] != "" {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i].FullName) < key(out[j].FullName) })
	return out
}

func (g *GitHub) accountID(login string) int64 {
	if id := g.users[login]; id != 0 {
		return id
	}
	return 9000 + int64(len(login))
}

// userInstallations lists the installations the person has explicit access to: their own
// account's, and any with a repository they reach.
func (g *GitHub) userInstallations(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.callerLocked(w, r)
	if !ok {
		return
	}
	list := []map[string]any{}
	for _, in := range g.installs {
		if !strings.EqualFold(in.Account, t.login) && len(g.reposLocked(in, t.login)) == 0 && !in.Suspended {
			continue
		}
		selection := in.Selection
		if selection == "" {
			selection = "all"
		}
		row := map[string]any{"id": in.ID, "repository_selection": selection, "permissions": g.Permissions, "suspended_at": nil,
			"account": map[string]any{"login": in.Account, "id": g.accountID(in.Account), "type": in.AccountType}}
		if in.Suspended {
			row["suspended_at"] = "2026-01-01T00:00:00Z"
		}
		list = append(list, row)
	}
	from, to := page(r, len(list))
	reply(w, http.StatusOK, map[string]any{"total_count": len(list), "installations": list[from:to]})
}

// page is GitHub's paging: 30 per page unless per_page says otherwise, 100 at most.
func page(r *http.Request, n int) (int, int) {
	size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if size <= 0 {
		size = 30
	}
	size = min(size, 100)
	p, _ := strconv.Atoi(r.URL.Query().Get("page"))
	from := min(max(p-1, 0)*size, n)
	return from, min(from+size, n)
}

func (g *GitHub) repoJSON(r Repo, login string) map[string]any {
	owner, name, _ := strings.Cut(r.FullName, "/")
	own := r.Access[login]
	return map[string]any{"full_name": r.FullName, "name": name, "owner": map[string]any{"login": owner}, "private": r.Private,
		"default_branch": r.DefaultBranch, "html_url": "https://github.com/" + r.FullName, "clone_url": "https://github.com/" + r.FullName + ".git",
		"permissions": map[string]bool{"pull": own != "" || !r.Private, "push": own == Write, "admin": false}}
}

func (g *GitHub) userInstallationRepos(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.callerLocked(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	for _, in := range g.installs {
		if in.ID != id || in.Suspended {
			continue
		}
		list := g.reposLocked(in, t.login)
		from, to := page(r, len(list))
		out := []map[string]any{}
		for _, repo := range list[from:to] {
			out = append(out, g.repoJSON(repo, t.login))
		}
		reply(w, http.StatusOK, map[string]any{"total_count": len(list), "repositories": out})
		return
	}
	refuse(w, http.StatusNotFound)
}

func (g *GitHub) clientAuth(w http.ResponseWriter, r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	if !ok || id != g.ClientID || secret != g.ClientSecret || r.PathValue("client") != g.ClientID {
		refuse(w, http.StatusUnauthorized)
		return false
	}
	return true
}

// scopedToken narrows a user token to named repositories of one account. GitHub documents 404
// for a dead token and 422 for repositories the token can't reach.
func (g *GitHub) scopedToken(w http.ResponseWriter, r *http.Request) {
	if !g.clientAuth(w, r) {
		return
	}
	var in struct {
		AccessToken  string            `json:"access_token"`
		Target       string            `json:"target"`
		Repositories []string          `json:"repositories"`
		Permissions  map[string]string `json:"permissions"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.scoped = append(g.scoped, map[string]any{"target": in.Target, "repositories": in.Repositories, "permissions": in.Permissions})
	parent := g.tokens[in.AccessToken]
	if parent == nil || parent.login == "" || parent.parent != "" || !time.Now().Before(parent.expires) {
		refuse(w, http.StatusNotFound)
		return
	}
	g.useLocked(parent)
	if in.Target == "" || len(in.Repositories) == 0 {
		refuse(w, http.StatusUnprocessableEntity)
		return
	}
	full := make([]string, 0, len(in.Repositories))
	for _, n := range in.Repositories {
		name := in.Target + "/" + n
		repo, ok := g.repos[key(name)]
		withoutApp := !repo.Private && g.Kinder.PublicWithoutApp
		if !ok || (g.installationFor(name) == nil && !withoutApp) || repo.Access[parent.login] == "" {
			refuse(w, http.StatusUnprocessableEntity)
			return
		}
		full = append(full, name)
	}
	v := "ghu_" + random()
	if g.narrowed == nil {
		g.narrowed = map[string]bool{}
	}
	g.narrowed[v] = true
	g.addLocked(v, &token{login: parent.login, parent: in.AccessToken, repos: repoSet(full), perms: in.Permissions, expires: parent.expires})
	reply(w, http.StatusOK, map[string]any{"token": v, "expires_at": parent.expires.UTC().Format(time.RFC3339)})
}

func (g *GitHub) deleteGrant(w http.ResponseWriter, r *http.Request) {
	if !g.clientAuth(w, r) {
		return
	}
	var in struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	login := g.Owner(in.AccessToken)
	if login == "" || login == "app" {
		refuse(w, http.StatusNotFound)
		return
	}
	g.Revoke(login)
	w.WriteHeader(http.StatusNoContent)
}

// gitRefs is the first request of a git fetch or push. git sends the token as the password; without
// credentials GitHub asks for them (401), whether or not the repository exists.
func (g *GitHub) gitRefs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner") + "/" + strings.TrimSuffix(r.PathValue("name"), ".git")
	_, value, _ := r.BasicAuth()
	need := Read
	if r.URL.Query().Get("service") == "git-receive-pack" {
		need = Write
	}
	st := g.Allowed(value, name, need, "contents")
	if value == "" && st != http.StatusOK {
		st = http.StatusUnauthorized
	}
	if st != http.StatusOK {
		refuse(w, st)
		return
	}
	w.Header().Set("Content-Type", "application/x-"+r.URL.Query().Get("service")+"-advertisement")
	line := "# service=" + r.URL.Query().Get("service") + "\n"
	_, _ = fmt.Fprintf(w, "%04x%s0000000eversion 2\n0000", len(line)+4, line)
}

func (g *GitHub) repo(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner") + "/" + r.PathValue("name")
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.allowedLocked(bearerOf(r), name, Read, "metadata"); st != http.StatusOK {
		refuse(w, st)
		return
	}
	login := ""
	if t := g.tokens[bearerOf(r)]; t != nil {
		login = t.login
	}
	reply(w, http.StatusOK, g.repoJSON(g.repos[key(name)], login))
}

func pullJSON(p Pull) map[string]any {
	return map[string]any{"number": p.Number, "title": p.Title, "state": "open", "html_url": "https://github.com/" + p.Repo + "/pull/" + strconv.Itoa(p.Number),
		"head": map[string]any{"ref": p.Head}, "base": map[string]any{"ref": p.Base}, "user": map[string]any{"login": p.Author}}
}

func (g *GitHub) listPulls(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner") + "/" + r.PathValue("name")
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.allowedLocked(bearerOf(r), name, Read, "pull_requests"); st != http.StatusOK {
		refuse(w, st)
		return
	}
	out := []map[string]any{}
	for _, p := range g.pulls {
		if key(p.Repo) == key(name) {
			out = append(out, pullJSON(p))
		}
	}
	reply(w, http.StatusOK, out)
}

func (g *GitHub) createPull(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner") + "/" + r.PathValue("name")
	var in struct{ Head, Base, Title, Body string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.allowedLocked(bearerOf(r), name, Write, "pull_requests"); st != http.StatusOK {
		refuse(w, st)
		return
	}
	author := "app[bot]"
	if t := g.tokens[bearerOf(r)]; t.login != "" {
		author = t.login
	}
	p := Pull{Repo: g.repos[key(name)].FullName, Head: in.Head, Base: in.Base, Title: in.Title, Body: in.Body, Author: author, Number: len(g.pulls) + 1}
	g.pulls = append(g.pulls, p)
	reply(w, http.StatusCreated, pullJSON(p))
}
