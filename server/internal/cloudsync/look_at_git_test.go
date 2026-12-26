package cloudsync

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// deviceRepo is a checkout on branch feature, one commit ahead of origin/main.
func deviceRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	run(t, d, "init", "-q", "-b", "main")
	put(t, d, "a.txt", "base\n")
	run(t, d, "add", ".")
	run(t, d, "commit", "-qm", "base")
	run(t, d, "update-ref", "refs/remotes/origin/main", "HEAD")
	run(t, d, "switch", "-qc", "feature")
	put(t, d, "a.txt", "feature\n")
	run(t, d, "commit", "-qam", "unpushed")
	return d
}

func TestLookAtGitSaysWhatAHandoffWouldCarry(t *testing.T) {
	d, ep := deviceRepo(t), &Endpoint{}
	put(t, d, "staged.txt", "s\n")
	run(t, d, "add", "staged.txt")
	put(t, d, "a.txt", "unstaged\n")
	put(t, d, "new.txt", "n\n")
	put(t, d, ".env", "KEY=1\n")
	put(t, d, "huge.bin", strings.Repeat("x", DefaultGitUntrackedMaxBytes+1))
	index, refs := read(t, d, ".git/index"), run(t, d, "show-ref")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	var actions []string
	call := func(ctx context.Context, q Request) (Response, error) {
		actions = append(actions, q.Action)
		return ep.Handle(ctx, q, false)
	}
	s, err := LookAtGit(t.Context(), call, Request{Dir: d, Default: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Commits != 1 || s.Files != 3 || s.Secrets != 1 || strings.Join(s.Skipped, ",") != "huge.bin" || s.Empty {
		t.Errorf("it would carry %+v", s)
	}
	if got := strings.Join(actions, ","); got != "pack,close" {
		t.Errorf("asked the device for %s: nothing may be read", got)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("left on the device: %v", left)
	}
	if index != read(t, d, ".git/index") || refs != run(t, d, "show-ref") {
		t.Error("the look changed the repository")
	}

	clean := deviceRepo(t)
	run(t, clean, "update-ref", "refs/remotes/origin/feature", "HEAD")
	if s, err := LookAtGit(t.Context(), call, Request{Dir: clean, Default: "main"}); err != nil || !s.Empty {
		t.Errorf("nothing local: %+v, %v", s, err)
	}
}

func TestRefusalNamesTheReason(t *testing.T) {
	ep := &Endpoint{}
	for name, tc := range map[string]struct {
		make func(t *testing.T, d string)
		want string
	}{
		"in the middle of a merge": {want: "isn't finished", make: func(t *testing.T, d string) {
			run(t, d, "switch", "-q", "main")
			put(t, d, "b.txt", "b\n")
			run(t, d, "add", ".")
			run(t, d, "commit", "-qm", "other")
			run(t, d, "merge", "-q", "--no-commit", "--no-ff", "feature")
		}},
		"in the middle of a rebase": {want: "isn't finished", make: func(t *testing.T, d string) {
			run(t, d, "switch", "-q", "main")
			put(t, d, "a.txt", "other\n")
			run(t, d, "commit", "-qam", "other")
			cmd := exec.Command("git", "rebase", "feature")
			cmd.Dir = d
			if err := cmd.Run(); err == nil {
				t.Fatal("the rebase had no conflict")
			}
		}},
		"a secret in an unpushed commit": {want: "secret file", make: func(t *testing.T, d string) {
			put(t, d, ".env", "KEY=1\n")
			run(t, d, "add", "-f", ".env")
			run(t, d, "commit", "-qm", "oops")
		}},
		"never fetched": {want: "git fetch", make: func(t *testing.T, d string) {
			run(t, d, "update-ref", "-d", "refs/remotes/origin/main")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			d := deviceRepo(t)
			tc.make(t, d)
			_, err := LookAtGit(t.Context(), func(ctx context.Context, q Request) (Response, error) { return ep.Handle(ctx, q, false) }, Request{Dir: d, Default: "main"})
			if got := Refusal(err); err == nil || !strings.Contains(got, tc.want) {
				t.Errorf("refused with %v, for the person %q, want %q", err, got, tc.want)
			}
		})
	}
	if got := Refusal(context.DeadlineExceeded); got != "" {
		t.Errorf("a device that doesn't answer refuses nothing: %q", got)
	}
}
