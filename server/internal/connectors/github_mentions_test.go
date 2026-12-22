package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A mention acts as the member who wrote it. It goes to the thread that owns the pull request's
// branch when that member may message it, else to the captain, and otherwise nowhere.
func TestGitHubMentionGoesToItsAuthorsThread(t *testing.T) {
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	at := start.Add(time.Minute).Format(time.RFC3339)
	pull := func(ref, from string) string {
		return fmt.Sprintf(`{"head": {"ref": %q, "repo": {"full_name": %q}}}`, ref, from)
	}
	for _, c := range []struct {
		name, login, pull string
		id                int64
		allowed           []string
		thread, user      string // "" = ignored
		why               string
	}{
		{"the branch's thread", "octo", pull("feat/x", "acme/app"), 1, nil, "thread-pr", "octo-user", ""},
		{"a fork with the same branch name", "octo", pull("feat/x", "mallory/app"), 1, nil, "bot-1", "octo-user", ""},
		{"no thread on that branch", "octo", pull("other", "acme/app"), 1, nil, "bot-1", "octo-user", ""},
		{"a member who can't message the captain", "bob", pull("feat/x", "acme/app"), 2, nil, "", "", "can't message this captain"},
		{"that member, named by the connection", "bob", pull("feat/x", "acme/app"), 2, []string{"bob"}, "bot-1", "bob", ""},
		{"an account nobody connected", "octo", pull("feat/x", "acme/app"), 99, nil, "", "", "connected that GitHub account"},
		{"named, but not connected", "eve", pull("feat/x", "acme/app"), 99, []string{"eve"}, "", "", "connected that GitHub account"},
		{"a member the connection leaves out", "octo", pull("feat/x", "acme/app"), 1, []string{"bob"}, "", "", "allowed logins"},
	} {
		t.Run(c.name, func(t *testing.T) {
			gh := &fakeGH{login: "host", routes: map[string]string{}}
			r, _, sender := newGitHubRunner(t, gh, protocol.GitHubConnectorConfig{Repos: []string{"acme/app"}, AllowedLogins: c.allowed}, start)
			gh.setRoute("repos/acme/app/issues", `[]`)
			gh.setRoute("repos/acme/app/issues/8", `{"id": 5, "number": 8, "title": "T", "html_url": "u", "pull_request": {"url": "x"}}`)
			gh.setRoute("repos/acme/app/pulls/8", c.pull)
			gh.setRoute("repos/acme/app/issues/comments", fmt.Sprintf(`[{"id": 11, "body": "@ton618 fix it", "html_url": "u", "issue_url": "https://api.github.com/repos/acme/app/issues/8", "user": {"login": %q, "id": %d}, "created_at": %q, "updated_at": %q}]`, c.login, c.id, at, at))
			if err := r.pollRepo(context.Background(), "acme/app"); err != nil {
				t.Fatal(err)
			}
			if c.thread == "" {
				if sender.count() != 0 || !strings.Contains(r.notice(), c.why) {
					t.Fatalf("delivered %d, notice %q", sender.count(), r.notice())
				}
				return
			}
			if sender.count() != 1 {
				t.Fatalf("delivered %d, notice %q", sender.count(), r.notice())
			}
			got := sender.sends[0]
			if got.threadID != c.thread || got.userID != c.user {
				t.Errorf("went to %s as %s, want %s as %s", got.threadID, got.userID, c.thread, c.user)
			}
			if tells := strings.Contains(got.message, "ton connectors reply"); tells != (c.thread == "thread-pr") {
				t.Errorf("how to answer is told: %v\n%s", tells, got.message)
			}
		})
	}
}

// When it can't be told who wrote a mention, it waits for the next poll instead of being lost.
func TestGitHubMentionWaitsWhenTheAuthorCantBeRead(t *testing.T) {
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	gh := &fakeGH{login: "host", routes: map[string]string{}}
	r, _, sender := newGitHubRunner(t, gh, protocol.GitHubConnectorConfig{Repos: []string{"acme/app"}}, start)
	rules := &fakeMentions{members: map[int64]string{1: "octo-user"}, captain: map[string]bool{"octo-user": true}, err: errors.New("database is away")}
	r.m.SetGitHubMentions(rules)
	at := start.Add(time.Minute).Format(time.RFC3339)
	gh.setRoute("repos/acme/app/issues", fmt.Sprintf(`[{"id": 5, "number": 7, "title": "@ton618 look", "html_url": "u", "user": {"login": "octo", "id": 1}, "created_at": %q, "updated_at": %q}]`, at, at))
	gh.setRoute("repos/acme/app/issues/comments", `[]`)
	for i, want := range []int{0, 1} {
		if err := r.pollRepo(context.Background(), "acme/app"); err != nil {
			t.Fatal(err)
		}
		if sender.count() != want {
			t.Fatalf("poll %d delivered %d, want %d", i, sender.count(), want)
		}
		rules.err = nil
	}
}
