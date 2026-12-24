package githubstub

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
)

var askedPull = regexp.MustCompile(`(p[0-9]+): pullRequest\(number: ([0-9]+)\)`)

// SetWatched sets what GraphQL answers about a pull request (nil = there is none).
func (g *GitHub) SetWatched(repo string, number int, pull map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.watched == nil {
		g.watched = map[string]map[string]any{}
	}
	g.watched[key(repo)+"#"+strconv.Itoa(number)] = pull
}

// graphQL answers the one query the server sends, under the access rule of the REST API. GitHub answers an
// account that can't see a repository with status 200 and null.
func (g *GitHub) graphQL(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query     string
		Variables struct{ Owner, Name string }
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	name := in.Variables.Owner + "/" + in.Variables.Name
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := g.tokens[bearerOf(r)]; t == nil {
		refuse(w, http.StatusUnauthorized)
		return
	}
	switch st := g.allowedLocked(bearerOf(r), name, Read, "pull_requests"); st {
	case http.StatusOK:
	case http.StatusUnauthorized:
		refuse(w, st)
		return
	default:
		reply(w, http.StatusOK, map[string]any{"data": map[string]any{"repository": nil}, "errors": []any{map[string]string{"type": "NOT_FOUND"}}})
		return
	}
	pulls := map[string]any{}
	for _, m := range askedPull.FindAllStringSubmatch(in.Query, -1) {
		pulls[m[1]] = nil
		if p := g.watched[key(name)+"#"+m[2]]; p != nil {
			pulls[m[1]] = p
		}
	}
	reply(w, http.StatusOK, map[string]any{"data": map[string]any{"repository": pulls}})
}
