package target

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// git talks to another address for one command, and nothing on the computer keeps it (TON-505).
func TestCloneAndFetchThroughAnotherAddress(t *testing.T) {
	const own = "https://git.example.invalid/acme/api.git" // nobody answers there
	through := newGitHTTPS(t, "ticket-1")
	first := through.commit(t, "one.txt")
	tgt, asked := sharedComputer(t, "owners")
	dest := filepath.Join(t.TempDir(), "api")
	ctx := context.Background()
	req := CloneRequest{RepoURL: own, Dest: dest, Username: "x", Token: "ticket-1", Isolated: true, Through: through.url, NoLFS: true, OnDemand: true, Timeout: time.Minute}
	if _, err := CloneRepoWithProgress(ctx, tgt, req, nil); err != nil {
		t.Fatal(err)
	}
	head := func(ref string) string { return strings.TrimSpace(git(t, dest, "rev-parse", ref)) }
	if got := head("HEAD"); got != first {
		t.Errorf("cloned %s, want %s", got, first)
	}
	second := through.commit(t, "two.txt")
	cred := GitCredential{Username: "x", Token: "ticket-1", Isolated: true, Through: through.url}
	if res, err := FetchWithCredential(ctx, tgt, dest, own, cred, time.Minute); err != nil || res.ExitCode != 0 {
		t.Fatalf("fetch: %+v, %v", res, err)
	}
	if got := head("origin/main"); got != second {
		t.Errorf("fetched %s, want %s", got, second)
	}
	config, err := os.ReadFile(filepath.Join(dest, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(config); !strings.Contains(s, "url = "+own) || strings.Contains(s, "127.0.0.1") || strings.Contains(s, "ticket-1") {
		t.Errorf("the checkout's settings: %s", s)
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("the computer's own login was asked")
	}
	if res, err := FetchWithCredential(ctx, tgt, dest, own, GitCredential{Token: "wrong", Isolated: true, Through: through.url}, time.Minute); err == nil && res.ExitCode == 0 {
		t.Error("a wrong ticket was good enough")
	}
}

func TestThroughNeedsHTTPS(t *testing.T) {
	const own = "https://git.example.com/acme/api.git"
	for through, repo := range map[string]string{
		"http://fetch.example.com/a.git": own, "ssh://git@fetch.example.com/a.git": own, "https://user:pw@fetch.example.com/a.git": own,
		"https://fetch.example.com/a=b.git": own, "https://fetch.example.com/a.git\n": own, "https://fetch.example.com/a.git": "git@git.example.com:acme/api.git",
	} {
		if _, flags, err := (GitCredential{Token: "t", Isolated: true, Through: through}).gitFlags(repo); err == nil {
			t.Errorf("%q for %q: %s", through, repo, flags)
		}
	}
	// Plain http is good enough for this server alone, at exactly the address that sandboxes are given.
	const server = "http://10.0.0.5:8618"
	for through, ok := range map[string]bool{
		server + "/git/acme/api.git":                 true,
		"http://10.0.0.5/git/acme/api.git":           false,
		"http://10.0.0.5:86180/git/acme/api.git":     false,
		"http://10.0.0.50:8618/git/acme/api.git":     false,
		"http://10.0.0.5:8618@evil.example/api.git":  false,
		"http://x:y@10.0.0.5:8618/git/acme/api.git":  false,
		server + "/git/acme/a=b.git":                 false,
		server + "/git/acme/api.git?x":               false,
		"https://fetch.example.com/git/acme/api.git": true,
	} {
		_, flags, err := (GitCredential{Token: "t", Isolated: true, Through: through, ServerURL: server}).gitFlags(own)
		if (err == nil) != ok {
			t.Errorf("%q, the server is at %q: %s, %v", through, server, flags, err)
		}
	}
	if _, _, err := (GitCredential{Token: "t", Isolated: true, Through: "http://a.example/b.git", ServerURL: ""}).gitFlags(own); err == nil {
		t.Error("plain http without a server address")
	}
	script, err := cloneScript(CloneRequest{RepoURL: own, Dest: "/x", Token: "secret-ticket", Isolated: true, Through: "https://fetch.example.com/a.git"}, false)
	if err != nil || strings.Contains(script, "secret-ticket") || !strings.Contains(script, "credential.https://fetch.example.com/a.git.helper=") {
		t.Errorf("%v: %s", err, script)
	}
}

// Without the new fields the commands are the ones from before.
func TestOldCommandsStay(t *testing.T) {
	const own = "https://git.example.com/acme/api.git"
	for _, g := range []GitCredential{{}, {Token: "t"}, {Isolated: true}, {Token: "t", Isolated: true, Username: "oauth2"}} {
		read, flags, err := g.gitFlags(own)
		if err != nil || strings.Contains(read, "LFS") || strings.Contains(flags, "credential.https") {
			t.Errorf("%+v: %q %q %v", g, read, flags, err)
		}
		if g.Isolated != strings.Contains(flags, "url."+own+".insteadOf="+own) || (g.Token != "") != strings.Contains(flags, "-c credential.helper='!f()") {
			t.Errorf("%+v: %q", g, flags)
		}
		if script, err := cloneScript(CloneRequest{RepoURL: own, Dest: "/x", Token: g.Token, Isolated: g.Isolated, Username: g.Username}, true); err != nil || strings.Contains(script, "--filter") {
			t.Errorf("%+v: %v", g, err)
		}
	}
}

// After a clone without file contents, a worktree of another branch needs the network and the access again.
func TestAnotherBranchAfterACloneOnDemand(t *testing.T) {
	const own = "https://git.example.invalid/acme/api.git"
	through := newGitHTTPS(t, "ticket-1")
	git(t, through.remote, "config", "uploadpack.allowFilter", "true")
	through.commit(t, "one.txt")
	side := t.TempDir()
	git(t, side, "clone", "-q", through.remote, "w")
	w := filepath.Join(side, "w")
	git(t, w, "checkout", "-q", "-b", "side")
	if err := os.WriteFile(filepath.Join(w, "side.txt"), []byte("only on the side branch"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, w, "add", ".")
	git(t, w, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "side")
	git(t, w, "push", "-q", through.remote, "side")
	tgt, asked := sharedComputer(t, "owners")
	dest := filepath.Join(t.TempDir(), "api")
	req := CloneRequest{RepoURL: own, Dest: dest, Token: "ticket-1", Isolated: true, Through: through.url, OnDemand: true, Timeout: time.Minute}
	if _, err := CloneRepoWithProgress(context.Background(), tgt, req, nil); err != nil {
		t.Fatal(err)
	}
	missing := git(t, dest, "rev-list", "--objects", "--all", "--missing=print")
	if !strings.Contains(missing, "\n?") {
		t.Fatalf("the clone has every file: %s", missing)
	}
	ctx := context.Background()
	if wt, err := tgt.EnsureWorktree(ctx, dest, "side"); err == nil {
		t.Fatalf("a worktree without the files: %q", wt)
	}
	cred := GitCredential{Token: "ticket-1", Isolated: true, Through: through.url}
	if got, err := FetchMissingFiles(ctx, tgt, dest, own, "refs/heads/side", GitCredential{Token: "wrong", Isolated: true, Through: through.url}, time.Minute); err == nil || got {
		t.Errorf("a wrong ticket: %v, %v", got, err)
	}
	if got, err := FetchMissingFiles(ctx, tgt, dest, own, "refs/heads/side", cred, time.Minute); err != nil || !got {
		t.Fatalf("the missing files: %v, %v", got, err)
	}
	if got, err := FetchMissingFiles(ctx, tgt, dest, own, "refs/heads/side", cred, time.Minute); err != nil || got {
		t.Errorf("nothing is missing any more: %v, %v", got, err)
	}
	wt, err := tgt.EnsureWorktree(ctx, dest, "side")
	if err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(filepath.Join(wt, "side.txt")); err != nil || string(text) != "only on the side branch" {
		t.Errorf("the worktree: %q, %v", text, err)
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("the computer's own login was asked")
	}
}

// Pointers of large files stay, in the clone and in its later worktrees. The server here has none of the files.
func TestNoLargeFiles(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs not installed")
	}
	const pointer = "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 12345\n"
	srv := newGitHTTPS(t, "")
	tgt, _ := sharedComputer(t, "owners")
	src := t.TempDir()
	git(t, src, "init", "-q", "-b", "main", ".")
	for name, text := range map[string]string{".gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n", "a.bin": pointer} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, src, "add", ".")
	git(t, src, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one")
	git(t, src, "push", "-q", srv.remote, "main")
	for key, value := range map[string]string{"smudge": "git-lfs smudge -- %f", "clean": "git-lfs clean -- %f", "process": "git-lfs filter-process", "required": "true"} {
		git(t, src, "config", "--global", "filter.lfs."+key, value)
	}
	for _, noLFS := range []bool{false, true} {
		dest := filepath.Join(t.TempDir(), "api")
		_, err := CloneRepoWithProgress(context.Background(), tgt, CloneRequest{RepoURL: srv.url, Dest: dest, Isolated: true, NoLFS: noLFS, Timeout: time.Minute}, nil)
		if (err == nil) != noLFS {
			t.Fatalf("clone, pointers stay %v: %v", noLFS, err)
		}
		if !noLFS {
			continue
		}
		wt, err := tgt.EnsureWorktree(context.Background(), dest, "topic")
		if err != nil {
			t.Fatalf("a worktree: %v", err)
		}
		if text, err := os.ReadFile(filepath.Join(wt, "a.bin")); err != nil || string(text) != pointer {
			t.Errorf("the large file: %q, %v", text, err)
		}
	}
}
