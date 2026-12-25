package savedwork

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repo is a workspace with one repository in r: one commit on main.
type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) repo {
	t.Helper()
	r := repo{t, t.TempDir()}
	r.git(".", "init", "-q", "-b", "main", "r")
	put(t, r.dir, "r/a.txt", "one\n")
	r.commit("one")
	return r
}

func (r repo) git(at string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = filepath.Join(r.dir, at)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r repo) commit(message string) string {
	r.t.Helper()
	r.git("r", "add", "-A", "-f")
	r.git("r", "commit", "-q", "-m", message)
	return r.git("r", "rev-parse", "HEAD")
}

func (r repo) read() GitState {
	r.t.Helper()
	g, _, err := readGit(context.Background(), r.dir, list(r.t, r.dir).Repositories, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return g
}

// Two stashes, a version that is only staged, a second worktree and a HEAD without a branch: a bundle or a push loses some
// of them.
func TestGitStateHasWhatOnlyThisCheckoutKnows(t *testing.T) {
	r := newRepo(t)
	for _, text := range []string{"stash one\n", "stash two\n"} {
		put(t, r.dir, "r/a.txt", text)
		r.git("r", "stash", "-q")
	}
	put(t, r.dir, "r/a.txt", "staged\n")
	r.git("r", "add", "a.txt")
	put(t, r.dir, "r/a.txt", "later\n")
	r.git("r", "worktree", "add", "-q", "--detach", "../w")
	r.git("w", "commit", "-q", "--allow-empty", "-m", "nobody's")
	g := r.read()
	if len(g.Doubts) != 0 || len(g.Clones) != 1 || len(g.Clones[0].Worktrees) != 2 {
		t.Fatalf("%+v", g)
	}
	c := g.Clones[0]
	main, w := c.Worktrees[0], c.Worktrees[1]
	if len(c.Stashes) != 2 || c.Stashes[0].Object != r.git("r", "rev-parse", "stash@{0}") || c.Stashes[1].Object != r.git("r", "rev-parse", "stash@{1}") || !strings.HasPrefix(c.Stashes[0].Message, "WIP on main") {
		t.Errorf("stashes: %+v", c.Stashes)
	}
	if main.Path != "r" || main.Branch != "refs/heads/main" || len(main.Index) != 1 || main.Index[0].Object != r.git("r", "rev-parse", ":a.txt") {
		t.Errorf("the first checkout: %+v", main)
	}
	if w.Path != "w" || w.Branch != "" || w.Head != r.git("w", "rev-parse", "HEAD") {
		t.Errorf("the second checkout: %+v", w)
	}
	objects := r.git("r", append([]string{"rev-list", "--objects", "--no-object-names"}, EveryObject...)...)
	for what, object := range map[string]string{"the older stash": c.Stashes[1].Object, "the staged version": main.Index[0].Object, "the commit without a branch": w.Head} {
		if !strings.Contains(objects, object) {
			t.Errorf("the pack would not have %s", what)
		}
	}
	if !g.Same(r.read()) {
		t.Error("two looks at the same state differ")
	}
	r.git("r", "stash", "drop", "-q")
	if g.Same(r.read()) {
		t.Error("a dropped stash is not seen")
	}
}

// Git says only one name for each object. A secret file with the content of a harmless one has to be found all the same.
func TestSecretNamesInTheHistory(t *testing.T) {
	for name, tc := range map[string]struct {
		make func(r repo)
		want []string
	}{
		"none": {func(repo) {}, nil},
		"deleted later": {func(r repo) {
			put(r.t, r.dir, "r/.env", "A=1")
			r.commit("oops")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.env")))
			r.commit("gone")
		}, []string{".env"}},
		"the content of a harmless file": {func(r repo) { put(r.t, r.dir, "r/.aaa", "same"); put(r.t, r.dir, "r/.env", "same"); r.commit("x") }, []string{".aaa", ".env"}},
		"a folder like a harmless one":   {func(r repo) { put(r.t, r.dir, "r/a/id", "key"); put(r.t, r.dir, "r/b/.ssh/id", "key"); r.commit("x") }, []string{".ssh/", "a/", "id"}},
		"only in a stash": {func(r repo) {
			put(r.t, r.dir, "r/.env", "A=1")
			r.git("r", "add", "-f", ".env")
			r.git("r", "stash", "-q")
		}, []string{".env"}},
		"only staged": {func(r repo) { put(r.t, r.dir, "r/k/server.pem", "x"); r.git("r", "add", "-f", ".") }, []string{"server.pem"}},
		"staged in another worktree": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "../w", "-b", "two")
			put(r.t, r.dir, "w/.env", "A=1")
			r.git("w", "add", "-f", ".env")
		}, []string{".env"}},
		"a harmless name that is gone": {func(r repo) {
			put(r.t, r.dir, "r/old.txt", "same")
			put(r.t, r.dir, "r/.env", "same")
			r.commit("x")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/old.txt")))
			r.commit("gone")
		}, []string{".env", "old.txt"}},
		"in a folder of a secret one": {func(r repo) { put(r.t, r.dir, "r/.aws/deep/er/notes", "x"); r.commit("x") }, []string{".aws/"}},
		"with a name that isn't text": {func(r repo) {
			object := r.git("r", "hash-object", "-w", "a.txt")
			r.git("r", "update-index", "--add", "--cacheinfo", "100644,"+object+",k/\xff\xfe.pem")
			r.git("r", "commit", "-q", "-m", "x")
			r.git("r", "rm", "-q", "--cached", "k/\xff\xfe.pem")
		}, []string{"a.txt", "\ufffd.pem"}},
		"without anything in it": {func(r repo) {
			put(r.t, r.dir, "r/.env", "")
			put(r.t, r.dir, "r/.ssh/x", "")
			put(r.t, r.dir, "r/ok", "")
			r.commit("x")
		}, nil},
		"with nothing to hide": {func(r repo) {
			put(r.t, r.dir, "r/.claude/settings.json", "{}\n")
			put(r.t, r.dir, "r/tsconfig.json", "{}\n")
			r.commit("x")
		}, nil},
		"in the first folder before": {func(r repo) {
			r.git("r", "rm", "-q", "a.txt")
			put(r.t, r.dir, "r/config", "key")
			r.commit("this folder")
			r.git("r", "mv", "config", ".aws")
			must(r.t, os.MkdirAll(filepath.Join(r.dir, "r"), 0o755))
			r.git("r", "mv", ".aws", "config")
			must(r.t, os.MkdirAll(filepath.Join(r.dir, "r/.aws"), 0o755))
			r.git("r", "mv", "config", ".aws/config")
			r.commit("is this folder later")
		}, []string{".aws/", "config"}},
		"a template": {func(r repo) { put(r.t, r.dir, "r/.env.example", "A="); r.commit("x") }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			tc.make(r)
			g := r.read()
			if len(g.Doubts) != 0 || len(g.Clones) != 1 || !slices.Equal(g.Clones[0].Secret, tc.want) || (len(g.Clones[0].LeftOut) == 1) != (len(tc.want) > 0) || len(g.Clones[0].LeftOut) > 1 {
				t.Errorf("%+v, want %q and one content", g, tc.want)
			}
		})
	}
}

// What the pack can't bring back, or what this version doesn't know, is a doubt.
func TestGitStateDoubts(t *testing.T) {
	for name, tc := range map[string]struct {
		make func(r repo)
		want string // "" = none
	}{
		"a repository without a commit": {func(r repo) { r.git(".", "init", "-q", "new") }, ""},
		"a repository inside":           {func(r repo) { r.git("r", "init", "-q", "in") }, ""},
		"a file that is only announced": {func(r repo) { put(r.t, r.dir, "r/n.txt", "x"); r.git("r", "add", "-N", "n.txt") }, ""},
		"a shallow clone": {func(r repo) {
			put(r.t, r.dir, "r/b", "x")
			r.commit("two")
			r.git(".", "clone", "-q", "--depth", "1", "file://"+filepath.Join(r.dir, "r"), "c")
		}, `"c" has only a part of its history`},
		"a partial clone": {func(r repo) {
			r.git("r", "config", "uploadpack.allowFilter", "true")
			r.git(".", "clone", "-q", "--filter=blob:none", "file://"+filepath.Join(r.dir, "r"), "c")
		}, `"c" has only a part of its files`},
		"a submodule": {func(r repo) {
			r.git(".", "init", "-q", "s")
			r.git("s", "commit", "-q", "--allow-empty", "-m", "s")
			r.git("r", "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", filepath.Join(r.dir, "s"), "sub")
		}, `"r" has submodules`},
		"a merge conflict": {func(r repo) {
			r.git("r", "checkout", "-q", "-b", "two")
			put(r.t, r.dir, "r/a.txt", "two\n")
			r.commit("two")
			r.git("r", "checkout", "-q", "main")
			put(r.t, r.dir, "r/a.txt", "three\n")
			r.commit("three")
			_ = exec.Command("git", "-C", filepath.Join(r.dir, "r"), "-c", "user.name=t", "-c", "user.email=t@example.com", "merge", "-q", "two").Run()
		}, `"r" has a merge conflict`},
		"a stash whose log is lost": {func(r repo) {
			put(r.t, r.dir, "r/a.txt", "x")
			r.git("r", "stash", "-q")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.git/logs/refs/stash")))
		}, `"r" has stashes whose list is lost`},
		"a name of one worktree": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "../w", "-b", "two")
			r.git("w", "update-ref", "refs/worktree/mine", "HEAD")
		}, `"w" has names that only this worktree knows`},
		"a worktree elsewhere": {func(r repo) { r.git("r", "worktree", "add", "-q", filepath.Join(r.t.TempDir(), "w"), "-b", "two") }, "has a worktree that is not in the workspace"},
		"a worktree that was deleted": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "../w", "-b", "two")
			must(r.t, os.RemoveAll(filepath.Join(r.dir, "w")))
		}, "has a worktree that is not in the workspace"},
		"a history elsewhere":                  {func(r repo) { r.git(".", "init", "-q", "--separate-git-dir", filepath.Join(r.t.TempDir(), "g"), "s") }, `"s" has its history in another place`},
		"a broken name":                        {func(r repo) { put(r.t, r.dir, "r/.git/refs/heads/broken", strings.Repeat("1", 40)+"\n") }, `"r" is a repository that Git can't read completely`},
		"a name that git skips with a warning": {func(r repo) { put(r.t, r.dir, "r/.git/refs/heads/odd", "garbage\n") }, `"r" is a repository that Git can't read completely`},
		"a damaged object": {func(r repo) {
			object := r.git("r", "rev-parse", "HEAD:a.txt")
			p := filepath.Join(r.dir, "r/.git/objects", object[:2], object[2:])
			must(r.t, os.Remove(p))
			must(r.t, os.WriteFile(p, []byte("garbage"), 0o444))
		}, `"r" is a repository that Git can't read completely`},
		"an older stash that is gone": {func(r repo) {
			for _, text := range []string{"x", "y"} {
				put(r.t, r.dir, "r/a.txt", text)
				r.git("r", "stash", "-q")
			}
			object := r.git("r", "rev-parse", "stash@{1}")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.git/objects", object[:2], object[2:])))
		}, `"r" is a repository that Git can't read completely`},
		"branches in a folder that nobody can read": {func(r repo) {
			r.git("r", "branch", "team/x")
			locked := filepath.Join(r.dir, "r/.git/refs/heads/team")
			must(r.t, os.Chmod(locked, 0))
			r.t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		}, `"r" is a repository that Git can't read completely`},
		"a file in Git LFS that was removed later": {func(r repo) {
			put(r.t, r.dir, "r/drawing.bin", "version https://git-lfs.github.com/spec/v1\noid sha256:"+strings.Repeat("ab", 32)+"\nsize 2900\n")
			r.commit("add")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/drawing.bin")))
			r.commit("remove")
		}, `"r" keeps the content of files outside Git (LFS)`},
		"a file that only LFS still has": {func(r repo) { put(r.t, r.dir, "r/.git/lfs/objects/ab/cd/abcd", "x") }, `"r" keeps files in Git LFS`},
		"LFS without a file":             {func(r repo) { put(r.t, r.dir, "r/.git/lfs/cache/locks", "x") }, ""},
		"a split index":                  {func(r repo) { r.git("r", "update-index", "--split-index") }, `"r/.git/sharedindex.`},
		"a removed submodule": {func(r repo) {
			r.git(".", "init", "-q", "s")
			r.git("s", "commit", "-q", "--allow-empty", "-m", "s")
			r.git("r", "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", filepath.Join(r.dir, "s"), "part")
			r.commit("add")
			r.git("r", "rm", "-q", "part")
			r.commit("remove")
		}, `"r/.git/modules" is something that a save doesn't know`},
		"something new in a worktree's part": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "../w", "-b", "two")
			put(r.t, r.dir, "r/.git/worktrees/w/NOTES", "x")
		}, `"r/.git/worktrees/w/NOTES" is something that a save doesn't know`},
		"what git leaves behind": {func(r repo) {
			r.git("r", "worktree", "add", "-q", "../w", "-b", "two")
			put(r.t, r.dir, "w/b.txt", "x")
			r.git("w", "add", ".")
			r.git("w", "commit", "-q", "-m", "b")
			r.git("r", "merge", "-q", "--no-edit", "two")
			r.git("r", "fetch", "-q", ".")
			r.git("r", "reset", "-q", "--hard", "HEAD~1")
			r.git("r", "gc", "-q")
		}, ""},
		"a staged name that is no text": {func(r repo) {
			r.git("r", "update-index", "--add", "--cacheinfo", "100644", r.git("r", "rev-parse", "HEAD:a.txt"), "caf\xe9.txt")
		}, `"r" has a staged name that can't be saved`},
		"a stash whose message is no text": {func(r repo) {
			put(r.t, r.dir, "r/a.txt", "x")
			r.git("r", "stash", "push", "-q", "-m", "caf\xe9")
		}, `"r" has a name that can't be saved`},
		"settings that nobody can read": {func(r repo) {
			put(r.t, r.dir, "r/.git/info/exclude", "x")
			must(r.t, os.Chmod(filepath.Join(r.dir, "r/.git/info/exclude"), 0))
		}, `"r" is a repository that Git can't read completely`},
		"a branch whose name is no text": {func(r repo) {
			put(r.t, r.dir, "r/.git/packed-refs", r.git("r", "rev-parse", "HEAD")+" refs/heads/caf\xe9\n")
		}, `"r" has a name that can't be saved`},
		"a missing object": {func(r repo) {
			object := r.git("r", "rev-parse", "HEAD:a.txt")
			must(r.t, os.Remove(filepath.Join(r.dir, "r/.git/objects", object[:2], object[2:])))
		}, `"r" is a repository that Git can't read completely`},
		"not a repository": {func(r repo) { put(r.t, r.dir, "x/.git/readme", "x") }, `"x" is a repository that Git can't read`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(name, "nobody can read") && os.Geteuid() == 0 {
				t.Skip("root can read everything")
			}
			r := newRepo(t)
			tc.make(r)
			g := r.read()
			if tc.want == "" && len(g.Doubts) != 0 || tc.want != "" && !slices.ContainsFunc(g.Doubts, func(d string) bool { return strings.Contains(d, tc.want) }) {
				t.Errorf("doubts %q, want %q", g.Doubts, tc.want)
			}
		})
	}
}

// Git shows the same object for both, and only one of them would be in the next commit.
func TestAnAnnouncedFileIsNotAStagedOne(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "r/n.txt", "draft\n")
	r.git("r", "add", "-N", "n.txt")
	announced := r.read()
	if e := announced.Clones[0].Worktrees[0].Index; len(e) != 2 || e[0].Flag != "H" || e[1].Flag != "N" {
		t.Errorf("the index: %+v", e)
	}
	put(t, r.dir, "r/n.txt", "")
	r.git("r", "add", "n.txt")
	if announced.Same(r.read()) {
		t.Error("a staged empty file looks the same")
	}
}

func TestEveryObjectHasAnAnswer(t *testing.T) {
	r := newRepo(t)
	at, one := filepath.Join(r.dir, "r"), r.git("r", "rev-parse", "HEAD^{tree}")+"\n"
	n := 0
	count := func(string, int, []byte) error { n++; return nil }
	if err := eachObject(context.Background(), at, one+one, count); err != nil || n != 2 {
		t.Errorf("%d objects, %v", n, err)
	}
	if err := eachObject(context.Background(), at, one+strings.Repeat("0", 39)+"1\n", count); err == nil {
		t.Error("a missing object is not seen")
	}
}
