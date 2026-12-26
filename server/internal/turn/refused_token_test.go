package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// refusingGit is a device whose git gets GitHub's answer for a dead token until it is given good.
type refusingGit struct {
	*fakeMachineTarget
	good string
	used []string
}

func (r *refusingGit) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if !strings.Contains(req.Command, "TON618_CLONE_TOKEN") {
		return r.fakeMachineTarget.ExecOnce(ctx, req)
	}
	token := strings.TrimSpace(string(req.Stdin))
	r.used = append(r.used, token)
	if token != r.good {
		return &target.ExecResult{ExitCode: 128, Stderr: "remote: Invalid username or token.\nfatal: Authentication failed for 'https://github.com/acme/web.git/'"}, nil
	}
	return r.fakeMachineTarget.ExecOnce(ctx, req)
}

// A refused token is replaced and the clone or fetch runs once more, always for the same person.
// Refused again, the turn ends with whose account it was and what to do.
func TestARefusedTokenIsReplacedOnce(t *testing.T) {
	remote := newRemoteRepo(t)
	for name, c := range map[string]struct {
		good     string
		checkout bool // an existing checkout is fetched instead of cloned
		says     string
	}{
		"clone, new token works":    {good: "token-2"},
		"fetch, new token works":    {good: "token-2", checkout: true},
		"clone, refused twice":      {good: "never", says: "GitHub refused Bob's GitHub account (@bob-gh) for acme/web, also with a new token. Reconnect it in Settings → Account → Integrations → GitHub, then retry"},
		"fetch, refused twice":      {good: "never", checkout: true, says: "Reconnect it in Settings"},
		"clone, access is gone":     {good: "never", says: "Bob's account can't use it any more"},
		"fetch, host not answering": {good: "never", checkout: true, says: "GitHub is limiting requests right now"},
	} {
		t.Run(name, func(t *testing.T) {
			store := newCheckoutTestStore()
			dev := &refusingGit{fakeMachineTarget: newFakeMachineTarget(t), good: c.good}
			proj := protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", RepoURL: "https://github.com/acme/web.git", DefaultBranch: "main"}
			if c.checkout {
				dir := dev.home + "/.ton618/workbench/" + protocol.WorkbenchCheckoutRel(proj)
				runGit(t, dev.home, "clone", "-q", remote, dir)
				runGit(t, dir, "remote", "set-url", "origin", proj.RepoURL)
			}
			run := NewCoordinator(store, nil, nil, nil, nil)
			var refused, people []string
			run.SetGitAccessSource(func(_ context.Context, in GitAccessInput) (GitAccess, error) {
				people = append(people, in.PersonID)
				a := GitAccess{Usable: true, Username: "x-access-token", Token: "token-1", CloneURL: "file://" + remote, Account: "Bob's GitHub account (@bob-gh)"}
				if in.After.Token == "" {
					return a, nil
				}
				refused = append(refused, in.After.Token)
				switch {
				case strings.Contains(name, "gone"):
					return GitAccess{Message: "Bob's account can't use it any more", Fix: protocol.CheckoutFixConnectGitHub}, nil
				case strings.Contains(name, "not answering"):
					return GitAccess{}, &GitHostProblem{Message: "GitHub is limiting requests right now. Try again in a few minutes", Err: errors.New("403")}
				}
				a.Token = "token-2"
				return a, nil
			})
			_, err := run.ensureProjectCheckoutWithProgress(gitperson.With(context.Background(), "bob"), dev, protocol.ExecutionTarget{ID: "laptop", Name: "MacBook", Kind: protocol.TargetKindLocal}, proj, "ws", func(string, string, *int) {})
			if c.says == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if line, fix := (&Coordinator{}).describeCheckoutError("acme/web", proj.RepoURL, err, false); err == nil || !strings.Contains(line, c.says) || fix == "" {
				t.Errorf("says %q with fix %q (%v), want %q", line, fix, err, c.says)
			}
			if got := strings.Join(refused, ","); got != "token-1" {
				t.Errorf("a new token was asked for %q, want once, for token-1", got)
			}
			if len(dev.used) > 2 {
				t.Errorf("git ran %d times", len(dev.used))
			}
			for _, p := range people {
				if p != "bob" {
					t.Errorf("asked as %q", p)
				}
			}
			if err != nil && strings.Contains(err.Error(), "token-") {
				t.Errorf("the error shows a token: %v", err)
			}
		})
	}
}

// On the person's own computer their connected account only helps: git's own answer stays.
func TestARefusedTokenOnTheirOwnComputerKeepsGitsAnswer(t *testing.T) {
	own := GitAccess{OwnComputer: true, Usable: true, Token: "token-1"}
	refused := errors.New("authentication failed (permission denied)")
	runs := 0
	err := WithGitToken(context.Background(), "https://github.com/acme/web.git", own,
		func(context.Context, GitAccess) (GitAccess, error) {
			return GitAccess{OwnComputer: true, Usable: true, Token: "token-2"}, nil
		}, func(GitAccess) error { runs++; return refused })
	if !errors.Is(err, refused) || runs != 2 {
		t.Errorf("after %d runs: %v", runs, err)
	}
	// A host whose tokens have no replacement: the same one isn't tried again.
	saved := GitAccess{Usable: true, Token: "token-1", Account: "Bob's Forge account", About: githost.Integration{Name: "Forge", Page: "Settings → Forge"}}
	runs = 0
	err = WithGitToken(context.Background(), "https://forge.example.com/team/app.git", saved,
		func(context.Context, GitAccess) (GitAccess, error) { return saved, nil }, func(GitAccess) error { runs++; return refused })
	if want := "Forge refused Bob's Forge account for team/app. Reconnect it in Settings → Forge, then retry"; runs != 1 || err == nil || err.Error() != want {
		t.Errorf("after %d runs: %v", runs, err)
	}
	// Nothing to replace: a public repository, or a failure that isn't about the token.
	for name, c := range map[string]struct {
		access GitAccess
		err    error
	}{"no token": {GitAccess{Usable: true}, refused}, "network": {own, errors.New("connection timed out")}} {
		runs = 0
		err := WithGitToken(context.Background(), "https://github.com/acme/web.git", c.access,
			func(context.Context, GitAccess) (GitAccess, error) {
				t.Errorf("%s: asked for another token", name)
				return own, nil
			},
			func(GitAccess) error { runs++; return c.err })
		if !errors.Is(err, c.err) || runs != 1 {
			t.Errorf("%s: after %d runs: %v", name, runs, err)
		}
	}
}

// ton618's own push of a cloud thread's work: a refused sign-in is tried once more (the sandbox's git
// asks for a new token), then the sandbox is kept and says what to do.
func TestASavedWorkPushIsTriedOnceMore(t *testing.T) {
	const dead = "remote: Invalid username or token. Password authentication is not supported for Git operations.\nfatal: Authentication failed for 'https://github.com/acme/api.git/'"
	for name, c := range map[string]struct {
		answers []string
		runs    int
		says    string
	}{
		"a new token works":         {[]string{dead, ""}, 2, ""},
		"refused twice":             {[]string{dead, dead}, 2, "has to reconnect their account: Settings → Account → Integrations"},
		"may not write":             {[]string{"remote: Permission to acme/api.git denied to bob.\nfatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 403"}, 1, "can't push to this repository"},
		"GitHub ends the token too": {[]string{"fatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 401", ""}, 2, ""},
	} {
		runs := 0
		res, err := pushOnceMore(context.Background(), func(context.Context) (cloudsync.PushResult, error) {
			said := c.answers[min(runs, len(c.answers)-1)]
			if runs++; said != "" {
				return cloudsync.PushResult{}, fmt.Errorf("exit 128: %s", said)
			}
			return cloudsync.PushResult{Commit: "abc"}, nil
		})
		err = pushRefusal(res, err)
		if runs != c.runs || (c.says == "") != (err == nil) || (err != nil && (!errors.Is(err, sandbox.ErrNotPushed) || !strings.Contains(err.Error(), c.says))) {
			t.Errorf("%s: %d runs, %v", name, runs, err)
		}
	}
}
