package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The lists of pull requests and merge requests, from every Git host in one way (TON-505). A list is one person's: what
// was read with somebody's account is never shown to anybody else.

const (
	// pullListTime is for all hosts of one answer together: they are asked side by side, and a slow one is left out.
	pullListTime = 12 * time.Second
	// pullListsAtOnce is how many repositories are asked at the same time.
	pullListsAtOnce = 6
)

// pullList is the list of one project's repository. Missing: the host gave no answer, so nobody knows what is there.
type pullList struct {
	Repo    string
	Pulls   []protocol.PullRequestInfo
	Missing bool
}

func (l pullList) missing() []string {
	if l.Missing {
		return []string{l.Repo}
	}
	return nil
}

func nonNilPulls(pulls []protocol.PullRequestInfo) []protocol.PullRequestInfo {
	if pulls == nil {
		return []protocol.PullRequestInfo{}
	}
	return pulls
}

func crewProjectIDs(crew []protocol.Thread) []string {
	out := make([]string, 0, len(crew))
	for _, th := range crew {
		out = append(out, th.ProjectID)
	}
	return out
}

// projectPulls lists the pull requests of a project's repository as the person of auth. ok is false when its host doesn't
// tell: then the host's own program on the project's computer may know them.
func (s *Server) projectPulls(ctx context.Context, proj protocol.Project, auth githost.AuthContext, refresh bool) (list pullList, ok bool) {
	reg := s.gitHostRegistry()
	auth.WorkspaceID = proj.WorkspaceID
	ref, host, err := reg.Resolve(ctx, strings.TrimSpace(proj.RepoURL), auth)
	if err != nil {
		return pullList{Repo: ref.RepoPath, Missing: gitHostAway(err)}, false
	}
	list.Repo = ref.RepoPath
	// Whose list it is, before the cache is read.
	account, err := reg.Account(ctx, auth, ref)
	if err != nil {
		return list, false
	}
	key := pullListKey(auth, account, ref)
	if !refresh {
		s.prCacheMu.RLock()
		entry, found := s.prCache[key]
		s.prCacheMu.RUnlock()
		if found && time.Now().Before(entry.expiresAt) {
			list.Pulls = append([]protocol.PullRequestInfo(nil), entry.prs...)
			return list, true
		}
	}
	ctx, cancel := context.WithTimeout(ctx, pullListTime)
	defer cancel()
	read := s.startPullRead(key)
	defer s.endPullRead(read)
	found, err := host.ListChangeRequests(ctx, ref, auth, githost.ListCROptions{State: "all", Limit: 40})
	if err == nil {
		list.Pulls = pullRequestInfos(ref, found)
		if s.keepPulls(read, list) {
			return list, true
		}
	} else if list.Missing = !pullsRefused(err); !list.Missing { // What they saw of it before isn't shown again.
		s.dropPullLists(func(k string) bool { return k == key }, true)
	}
	list.Pulls = []protocol.PullRequestInfo{}
	return list, !reg.Can(ref).LocalCLI && !errors.Is(err, githost.ErrHostUnsupported)
}

// oncePerRepository leaves out projects without a repository, and all but the first of each repository.
func oncePerRepository(projects []protocol.Project) (out []protocol.Project) {
	seen := map[string]bool{}
	for _, p := range projects {
		repo := strings.ToLower(protocol.NormalizeRepoRemote(p.RepoURL))
		if key := p.WorkspaceID + "\x00" + repo; repo != "" && !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

// pullsOfProjects lists the pull requests of several projects, each repository once and in their order. missing names the
// repositories whose host gave no answer in time.
func (s *Server) pullsOfProjects(ctx context.Context, projects []protocol.Project, auth githost.AuthContext, refresh bool) (pulls []protocol.PullRequestInfo, missing []string) {
	ctx, cancel := context.WithTimeout(ctx, pullListTime)
	defer cancel()
	asked := oncePerRepository(projects)
	type answer struct {
		at   int
		list pullList
	}
	answers, places := make(chan answer, len(asked)), make(chan struct{}, pullListsAtOnce)
	for i, p := range asked {
		go func() {
			select {
			case places <- struct{}{}:
				defer func() { <-places }()
			case <-ctx.Done():
				return
			}
			list, _ := s.projectPulls(ctx, p, auth, refresh)
			answers <- answer{i, list}
		}()
	}
	lists := make([]*pullList, len(asked))
	for left := len(asked); left > 0; left-- {
		var a answer
		select {
		case a = <-answers:
		case <-ctx.Done():
			select {
			case a = <-answers: // it is there already
			default:
				left = 0 // whoever has no answer by now is left out
				continue
			}
		}
		lists[a.at] = &a.list
	}
	for i, list := range lists {
		if list == nil || list.Missing {
			missing = append(missing, repoPathFromRemoteURL(asked[i].RepoURL))
			continue
		}
		pulls = append(pulls, list.Pulls...)
	}
	return pulls, missing
}

// listAuth names the person whose lists a request reads.
func (s *Server) listAuth(r *http.Request) githost.AuthContext {
	return s.hostAuth(r, s.callerWorkspaceID(r), s.requestGitPerson(r), false)
}

// pullRequestInfos is the form in which the apps show them (stacks computed).
func pullRequestInfos(ref githost.RepoRef, crs []githost.ChangeRequest) []protocol.PullRequestInfo {
	out := make([]protocol.PullRequestInfo, 0, len(crs))
	for _, cr := range crs {
		state := "OPEN"
		switch {
		case cr.Merged || cr.State == "merged":
			state = "MERGED"
		case cr.State == "closed":
			state = "CLOSED"
		}
		out = append(out, protocol.PullRequestInfo{
			Number:      cr.Number,
			Repo:        ref.Name,
			FullRepo:    ref.RepoPath,
			HostKind:    string(cr.HostKind),
			Host:        cr.Host,
			Kind:        cr.Kind,
			Title:       strings.TrimSpace(cr.Title),
			URL:         cr.HTMLURL,
			State:       normalizePullRequestState(state, cr.Draft),
			IsDraft:     cr.Draft,
			HeadBranch:  cr.HeadRef,
			BaseBranch:  cr.BaseRef,
			UpdatedAt:   cr.UpdatedAt,
			ChecksState: firstNonEmpty(cr.ChecksState, "none"),
			MergedAt:    cr.MergedAt,
			ClosedAt:    cr.ClosedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := prStateRank(out[i].State), prStateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].Number > out[j].Number
	})
	computePRStacks(out)
	return out
}

// pullListKey keeps one person's list apart from everybody else's, and what an earlier account or token of theirs saw. A host
// may answer only what the person asks themself, so that is kept apart too.
func pullListKey(auth githost.AuthContext, account githost.Account, ref githost.RepoRef) string {
	owner := "user:" + auth.ActingUserID
	if account.Version != "" {
		owner += ":" + account.Version
	}
	asked := "for them"
	if auth.Confirmed {
		asked = "themself " + string(auth.SignIn)
	}
	return "host\x00" + auth.WorkspaceID + "\x00" + owner + "\x00" + asked + "\x00" + strings.ToLower(ref.NormalizedRemote())
}

// forgetPullLists forgets what everybody in a workspace saw of a repository.
func (s *Server) forgetPullLists(workspaceID string, ref githost.RepoRef) {
	prefix, suffix := "host\x00"+workspaceID+"\x00", "\x00"+strings.ToLower(ref.NormalizedRemote())
	s.dropPullLists(func(key string) bool { return strings.HasPrefix(key, prefix) && strings.HasSuffix(key, suffix) }, false)
}

// forgetPullListsOf forgets what one person saw, in every workspace.
func (s *Server) forgetPullListsOf(userID string) {
	if strings.TrimSpace(userID) == "" {
		return
	}
	exact, versioned := "\x00user:"+userID+"\x00", "\x00user:"+userID+":"
	s.dropPullLists(func(key string) bool {
		return strings.HasPrefix(key, "host\x00") && (strings.Contains(key, exact) || strings.Contains(key, versioned))
	}, false)
}

// dropPullLists forgets lists, and keeps those that are being read right now out of the cache. refused: the host said that
// the person may not see them, so whoever still waits for one doesn't get it either.
func (s *Server) dropPullLists(old func(key string) bool, refused bool) {
	s.prCacheMu.Lock()
	defer s.prCacheMu.Unlock()
	for read := range s.prReads {
		if old(read.key) {
			read.dropped, read.refused = true, read.refused || refused
		}
	}
	for k := range s.prCache {
		if old(k) {
			delete(s.prCache, k)
		}
	}
}
