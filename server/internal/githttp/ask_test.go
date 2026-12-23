package githttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

const (
	gitRefsType = "application/x-git-upload-pack-advertisement"
	gitV2       = "000eversion 2\n0015agent=git/github-x\n0013ls-refs=unborn\n0000"
	gitService  = "001e# service=git-upload-pack\n0000"
)

type asking struct {
	answer Answer
	err    error
	times  int
	took   time.Duration
}

// askHost asks a host that answers with h for one repository.
func askHost(t *testing.T, limit time.Duration, h http.HandlerFunc) asking {
	t.Helper()
	var times atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		times.Add(1)
		if got := r.Header.Get("Git-Protocol"); got != "version=2" {
			t.Errorf("Git-Protocol = %q", got)
		}
		h(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	started := time.Now()
	a, err := Ask(ctx, srv.Client(), srv.URL+"/team/app.git/info/refs?service=git-upload-pack", "", "")
	return asking{a, err, int(times.Load()), time.Since(started)}
}

func packetLine(line string) string { return fmt.Sprintf("%04x%s", len(line)+4, line) }

func gitAnswer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", gitRefsType)
		_, _ = io.WriteString(w, body)
	}
}

// startsThenHangs sends the start of an answer and then nothing until the caller hangs up.
func startsThenHangs(contentType, start string, hungUp chan<- struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, start)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(hungUp)
	}
}

// drop ends the connection without an answer.
func drop(w http.ResponseWriter) {
	if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = c.Close()
	}
}

const hash = "0123456789abcdef0123456789abcdef01234567"

// The question is yes or no (TON-411). A host's own answer is never asked for twice.
func TestAskReadsTheAnswer(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	v1 := gitService + packetLine(hash+" HEAD\x00multi_ack symref=HEAD:refs/heads/main\n") + packetLine(hash+" refs/heads/main\n") + "0000"
	for name, c := range map[string]struct {
		host   http.HandlerFunc
		status int
		git    bool
	}{
		"v2, as github.com and gitlab.com send it": {gitAnswer(gitService + gitV2), 200, true},
		"v2, as git's own server sends it":         {gitAnswer(gitV2), 200, true},
		"v1, from a host that doesn't know v2":     {gitAnswer(v1), 200, true},
		"v1, an empty repository":                  {gitAnswer(gitService + "0000"), 200, true},
		"dumb http":                                {gitAnswer(hash + "\trefs/heads/main\n"), 200, true},
		"401":                                      {status(401), 401, false},
		"403":                                      {status(403), 403, false},
		"404":                                      {status(404), 404, false},
		"503":                                      {status(503), 503, false},
		"a sign-in page": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, gitService+gitV2)
		}, 200, false},
		"a sign-in page under Git's type": {gitAnswer("<!DOCTYPE html><html>" + gitV2 + "</html>"), 200, false},
		"nothing":                         {gitAnswer(""), 200, false},
		"another protocol version":        {gitAnswer(gitService + "000eversion 9\n0000"), 200, false},
		"text that names version 2":       {gitAnswer("version 2\n"), 200, false},
		"a packet that isn't one":         {gitAnswer("0002\n"), 200, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := askHost(t, 5*time.Second, c.host)
			if got.err != nil || got.answer.Status != c.status || got.answer.Git != c.git || got.times != 1 {
				t.Errorf("status %d, git %v, %v, asked %d times", got.answer.Status, got.answer.Git, got.err, got.times)
			}
		})
	}
}

// A long answer isn't waited for: the start is enough, and then ton618 hangs up.
func TestAskStopsAtTheProof(t *testing.T) {
	first := packetLine(hash + " refs/pull/1/head\n")
	for name, c := range map[string]struct {
		contentType, start string
		git                bool
	}{
		"v1, the first of very many refs": {gitRefsType, gitService + first, true},
		"v1, cut inside the second ref":   {gitRefsType, gitService + first + "003d0123", true},
		"v2":                              {gitRefsType, gitService + "000eversion 2\n", true},
		"a sign-in page that never ends":  {"text/html", "<html>", false},
		"a sign-in page, nothing yet":     {"text/html", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			hungUp := make(chan struct{})
			got := askHost(t, 5*time.Second, startsThenHangs(c.contentType, c.start, hungUp))
			if got.err != nil || got.answer.Git != c.git || got.times != 1 || got.took > 3*time.Second {
				t.Errorf("git %v, %v, asked %d times, took %s", got.answer.Git, got.err, got.times, got.took)
			}
			select {
			case <-hungUp:
			case <-time.After(3 * time.Second):
				t.Error("the rest of the answer is still being read")
			}
		})
	}
}

// No answer is an error, never a no. A request that got lost is sent once more while there is time.
func TestAskWithoutAnAnswer(t *testing.T) {
	defer func(f, l time.Duration) { firstTry, leastTry = f, l }(firstTry, leastTry)
	firstTry, leastTry = 400*time.Millisecond, 200*time.Millisecond
	cutInside := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", gitRefsType)
		w.Header().Set("Content-Length", "500")
		_, _ = io.WriteString(w, "001e# serv")
	}
	endsInside := func(w http.ResponseWriter, _ *http.Request) { // a clean end, but not of the answer
		w.Header().Set("Content-Type", gitRefsType)
		_, _ = io.WriteString(w, gitService)
	}
	silent := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	lost := func(w http.ResponseWriter, _ *http.Request) { drop(w) }
	thenAnswers := func(first http.HandlerFunc) http.HandlerFunc {
		var n atomic.Int32
		return func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) == 1 {
				first(w, r)
				return
			}
			gitAnswer(gitService+gitV2)(w, r)
		}
	}
	for name, c := range map[string]struct {
		host  http.HandlerFunc
		limit time.Duration
		times int
		git   bool
	}{
		"lost, then answered":         {thenAnswers(lost), 5 * time.Second, 2, true},
		"cut inside, then answered":   {thenAnswers(cutInside), 5 * time.Second, 2, true},
		"silent, then answered":       {thenAnswers(silent), 5 * time.Second, 2, true},
		"lost twice":                  {lost, 5 * time.Second, 2, false},
		"cut inside twice":            {cutInside, 5 * time.Second, 2, false},
		"ends inside, then answered":  {thenAnswers(endsInside), 5 * time.Second, 2, true},
		"ends inside twice":           {endsInside, 5 * time.Second, 2, false},
		"silent twice":                {silent, time.Second, 2, false},
		"silent, no room for another": {silent, 150 * time.Millisecond, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := askHost(t, c.limit, c.host)
			if (got.err == nil) != c.git || got.answer.Git != c.git || got.times != c.times || got.took > 3*time.Second {
				t.Errorf("git %v, %v, asked %d times (want %d), took %s", got.answer.Git, got.err, got.times, c.times, got.took)
			}
		})
	}
}

// What arrived counts, even when the connection breaks right behind it.
func TestAskKeepsAProofBeforeTheCut(t *testing.T) {
	for start, want := range map[string]bool{gitV2: true, "000ev": false} {
		got, err := readsAsGit(gitRefsType, iotest.DataErrReader(io.MultiReader(strings.NewReader(start), iotest.ErrReader(io.ErrUnexpectedEOF))))
		if got != want || (err == nil) != want {
			t.Errorf("%q: git %v, %v", start, got, err)
		}
	}
}

// The limits hold together: two tries fit into one question.
func TestAskHasRoomForTwoTries(t *testing.T) {
	if firstConnect >= firstTry || firstTry+leastTry > timeout {
		t.Errorf("%s, %s and %s don't fit into %s", firstConnect, firstTry, leastTry, timeout)
	}
}

// A connection that doesn't open is given up early and tried once more. One that is open keeps its time.
func TestAskGivesUpAConnectionThatDoesNotOpen(t *testing.T) {
	defer func(c time.Duration) { firstConnect = c }(firstConnect)
	firstConnect = 300 * time.Millisecond
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * firstConnect)
		gitAnswer(gitService+gitV2)(w, r)
	}))
	defer slow.Close()
	for name, c := range map[string]struct {
		closed, dials int // connections that never open, and all that are tried
		git           bool
	}{
		"open, a slow answer":     {0, 1, true},
		"closed, then open":       {1, 2, true},
		"closed twice, no answer": {2, 2, false},
	} {
		t.Run(name, func(t *testing.T) {
			var dials atomic.Int32
			tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if int(dials.Add(1)) <= c.closed {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			}}
			defer tr.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			a, err := Ask(ctx, &http.Client{Transport: tr}, slow.URL, "", "")
			if a.Git != c.git || (err == nil) != c.git || int(dials.Load()) != c.dials {
				t.Errorf("git %v, %v, %d connections", a.Git, err, dials.Load())
			}
		})
	}
}

// A host that was asked too often says nothing about access, whichever way it says so.
func TestAskKnowsARequestLimit(t *testing.T) {
	for name, c := range map[string]struct {
		status       int
		header, text string
		limited      bool
	}{
		"429":                   {429, "", "", true},
		"403 with Retry-After":  {403, "Retry-After", "", true},
		"403 with only a text":  {403, "", `{"message":"API rate limit exceeded for 192.0.2.1."}`, true},
		"403 without any of it": {403, "", "Repository access blocked", false},
		"404":                   {404, "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got := askHost(t, 5*time.Second, func(w http.ResponseWriter, _ *http.Request) {
				if c.header != "" {
					w.Header().Set(c.header, "60")
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.text)
			})
			if got.err != nil || got.answer.Status != c.status || got.answer.Limited != c.limited || got.times != 1 {
				t.Errorf("%+v, %v, asked %d times", got.answer, got.err, got.times)
			}
		})
	}
}

// A redirect that the client refuses is an answer: it isn't asked for again, and stays recognisable.
func TestAskKeepsARefusedRedirect(t *testing.T) {
	refused := errors.New("not there")
	times := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		times++
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return refused }}
	if _, err := Ask(context.Background(), client, srv.URL, "", ""); !errors.Is(err, refused) || times != 1 {
		t.Errorf("err = %v after %d requests", err, times)
	}
}

// The same questions to Git's own server, as a self-hosted one runs it.
func TestAskGitsOwnServer(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(cmd.Environ(), "HOME="+root, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	bare := filepath.Join(root, "team", "app.git")
	run("init", "-q", "--bare", "-b", "main", bare)
	backend := &cgi.Handler{Path: filepath.Join(run("--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	for _, filled := range []bool{false, true} {
		if filled {
			work := filepath.Join(root, "work")
			run("init", "-q", "-b", "main", work)
			run("-C", work, "commit", "-q", "--allow-empty", "-m", "one")
			run("-C", work, "push", "-q", bare, "main")
		}
		for _, knowsV2 := range []bool{true, false} {
			t.Run(fmt.Sprintf("commits %v, v2 %v", filled, knowsV2), func(t *testing.T) {
				got := askHost(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
					if !knowsV2 {
						r.Header.Del("Git-Protocol")
					}
					backend.ServeHTTP(w, r)
				})
				if got.err != nil || !got.answer.Git || got.times != 1 {
					t.Errorf("git %v, %v, asked %d times", got.answer.Git, got.err, got.times)
				}
			})
		}
	}
}
