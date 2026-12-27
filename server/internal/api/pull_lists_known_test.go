package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The Overview shows the pull requests it knows at once and asks the Git hosts behind that (TON-540). What is known is one
// person's, and asking for it asks nobody.
func TestKnownPullRequestsComeAtOnceAndOnlyToWhoSawThem(t *testing.T) {
	f := newGitPeople(t)
	dans := f.ownComputer(f.dan)
	mustExecAPI(t, f.store, `UPDATE nodes SET access = 'shared' WHERE id = $1`, dans.NodeID)
	gh := &ghLoginTarget{}
	hub := node.NewNodeHub(f.ws, nil)
	hub.RegisterRuntime(&namedRuntime{fakeNodeRuntime: fakeNodeRuntime{tgt: gh}, info: protocol.NodeInfo{ID: dans.NodeID, WorkspaceID: f.ws, Status: protocol.NodeStatusOnline}})
	f.srv.nodeHub = hub
	bot, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.ws, TargetID: dans.ID, Title: "captain", IsCaptain: true, CreatedByUserID: f.dan, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.ws, TargetID: dans.ID, Title: "crew", CaptainID: bot.ID, Cwd: "/work/api", Branch: "feat/x", CreatedByUserID: f.dan, Harness: protocol.HarnessClaudeCode}); err != nil {
		t.Fatal(err)
	}
	ask := func(who, query string) (got protocol.BotPullRequestsResponse) {
		t.Helper()
		rec := f.call("GET", "/api/bots/"+bot.ID+"/prs"+query, f.session(who), "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	expect := func(step string, got protocol.BotPullRequestsResponse, pulls int, stale bool, calls int) {
		t.Helper()
		if len(got.PullRequests) != pulls || got.Stale != stale || len(gh.used()) != calls {
			t.Errorf("%s: %d pull requests, stale %t, gh used %d times, want %d, %t, %d", step, len(got.PullRequests), got.Stale, len(gh.used()), pulls, stale, calls)
		}
	}
	age := func(by time.Duration) {
		f.srv.prCacheMu.Lock()
		defer f.srv.prCacheMu.Unlock()
		for k, e := range f.srv.prCache {
			e.expiresAt = e.expiresAt.Add(-by)
			f.srv.prCache[k] = e
		}
	}
	expect("nothing known yet", ask(f.dan, "?known=1"), 0, true, 0)
	expect("asked", ask(f.dan, ""), 1, false, 1)
	expect("known", ask(f.dan, "?known=1"), 1, false, 1)
	expect("known to somebody else", ask(f.bob, "?known=1"), 0, false, 1)
	age(time.Hour)
	expect("known, but old", ask(f.dan, "?known=1"), 1, true, 1)
	expect("asked again", ask(f.dan, ""), 1, false, 2)
	age(knownPullsTime + time.Hour)
	expect("too old", ask(f.dan, "?known=1"), 0, true, 2)
}

func onePull() []githost.ChangeRequest {
	return []githost.ChangeRequest{{Number: 4, Title: "One", State: "open", HTMLURL: "https://forge.example.com/team/app/pulls/4", HeadRef: "a", BaseRef: "main"}}
}

// answersGit lets everybody read while status is 0, and answers with it otherwise.
func answersGit(status *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if code := status.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = w.Write([]byte(smartInfoRefsWithHead("main")))
	}
}

// A refusal takes the old list away. No answer doesn't: nobody knows better.
func TestARefusedListIsNotKnownAnyLonger(t *testing.T) {
	for name, c := range map[string]struct{ status, want int }{"no access any more": {http.StatusNotFound, 0}, "no answer": {http.StatusServiceUnavailable, 1}} {
		t.Run(name, func(t *testing.T) {
			f := newGitPeople(t)
			var status atomic.Int32
			f.onForge(answersGit(&status)).pulls = onePull
			proj, err := f.store.GetProject(f.ctx, f.project(forgePrivate))
			if err != nil {
				t.Fatal(err)
			}
			path := "/api/projects/" + proj.ID + "/prs?refresh=1"
			known := func() int {
				n := 0
				f.srv.prCacheMu.RLock()
				defer f.srv.prCacheMu.RUnlock()
				for _, e := range f.srv.prCache {
					n += len(e.prs)
				}
				return n
			}
			if rec := f.call("GET", path, f.session(f.ada), ""); rec.Code != http.StatusOK || known() != 1 {
				t.Fatalf("%d %s, %d known", rec.Code, rec.Body, known())
			}
			status.Store(int32(c.status))
			if rec := f.call("GET", path, f.session(f.ada), ""); rec.Code != http.StatusOK || known() != c.want {
				t.Errorf("%d %s, %d known, want %d", rec.Code, rec.Body, known(), c.want)
			}
		})
	}
}

// A read that began before a refusal or a new token can end after it. It brings nothing back: whoever was refused doesn't
// get its rows either.
func TestAnOlderReadBringsNoDroppedListBack(t *testing.T) {
	for name, c := range map[string]struct {
		status        int // of the second read; 0: a new token instead
		answers, kept bool
	}{"refused": {http.StatusNotFound, false, false}, "no answer": {http.StatusServiceUnavailable, true, true}, "a new token": {0, true, false}} {
		t.Run(name, func(t *testing.T) {
			f := newGitPeople(t)
			reading, goOn := make(chan struct{}), make(chan struct{})
			var status atomic.Int32
			f.onForge(answersGit(&status)).pulls = func() []githost.ChangeRequest {
				close(reading)
				<-goOn
				return onePull()
			}
			path, ada := "/api/projects/"+f.project(forgePrivate)+"/prs?refresh=1", f.session(f.ada)
			first := make(chan string, 1)
			go func() { first <- f.call("GET", path, ada, "").Body.String() }()
			<-reading
			if c.status == 0 {
				f.srv.forgetPullListsOf(f.ada)
			} else {
				status.Store(int32(c.status))
				f.call("GET", path, ada, "")
			}
			close(goOn)
			if got := strings.Contains(<-first, `"One"`); got != c.answers {
				t.Errorf("the older read answers with the list: %t, want %t", got, c.answers)
			}
			if got := len(f.srv.prCache) > 0; got != c.kept {
				t.Errorf("the list is kept: %t, want %t", got, c.kept)
			}
			if len(f.srv.prReads) != 0 {
				t.Errorf("%d reads are still noted", len(f.srv.prReads))
			}
		})
	}
}

// Forty crew threads of one repository need no more lookups than one.
func TestKnownPullRequestsLookUpARepositoryOnce(t *testing.T) {
	f := newGitPeople(t)
	f.onForge(answersGit(new(atomic.Int32)))
	thread := protocol.Thread{WorkspaceID: f.ws, TargetID: f.target, ProjectID: f.project(forgePrivate), Title: "captain", IsCaptain: true, CreatedByUserID: f.ada, Harness: protocol.HarnessClaudeCode}
	bot, err := f.store.CreateThread(f.ctx, thread)
	if err != nil {
		t.Fatal(err)
	}
	thread.IsCaptain, thread.CaptainID, thread.Branch = false, bot.ID, "feat/x"
	ada := f.session(f.ada)
	lookups := func(crew int) int64 {
		for range crew {
			if _, err := f.store.CreateThread(f.ctx, thread); err != nil {
				t.Fatal(err)
			}
		}
		f.call("GET", "/api/bots/"+bot.ID+"/prs?known=1", ada, "")
		before := f.store.Pool().Stat().AcquireCount()
		f.call("GET", "/api/bots/"+bot.ID+"/prs?known=1", ada, "")
		return f.store.Pool().Stat().AcquireCount() - before
	}
	if one, many := lookups(1), lookups(40); many > one+5 {
		t.Errorf("%d database calls with one crew thread, %d with 41", one, many)
	}
}
