package target

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseGitProgress(t *testing.T) {
	pct := func(p CloneProgress) int {
		if p.Percent == nil {
			return -1
		}
		return *p.Percent
	}
	for _, tc := range []struct {
		line string
		ok   bool
		step string
		want int
	}{
		{"Receiving objects:  42% (420/1000), 1.20 MiB | 2.00 MiB/s", true, "Receiving objects", 33},
		{"Receiving objects: 100% (1000/1000), 3.10 MiB | 4.00 MiB/s, done.", true, "Receiving objects", 80},
		{"Resolving deltas:  50% (10/20)", true, "Resolving deltas", 87},
		{"Resolving deltas: 100% (20/20), done.", true, "Resolving deltas", 95},
		{"Updating files: 100% (300/300), done.", true, "Updating files", 100},
		{"remote: Counting objects:  10% (1/10)", true, "Counting objects", -1},
		{"remote: Compressing objects: 100% (5/5), done.", true, "Compressing objects", -1},
		{"Cloning into '/home/u/.ton618/workbench/acme/web'...", false, "", 0},
		{"fatal: repository 'https://github.com/acme/nope.git/' not found", false, "", 0},
		{"warning: redirecting to https://github.com/acme/web.git/", false, "", 0},
	} {
		p, ok := ParseGitProgress(tc.line)
		if ok != tc.ok {
			t.Errorf("%q: ok = %v, want %v", tc.line, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if p.Step != tc.step || pct(p) != tc.want {
			t.Errorf("%q: got (%q, %d), want (%q, %d)", tc.line, p.Step, pct(p), tc.step, tc.want)
		}
	}
}

func TestSplitCRLFReadsCarriageReturnRedraws(t *testing.T) {
	sc := bufio.NewScanner(strings.NewReader("Receiving objects:  10% (1/10)\rReceiving objects:  60% (6/10)\rReceiving objects: 100% (10/10), done.\nResolving deltas: 100% (3/3), done.\n"))
	sc.Split(splitCRLF)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if len(lines) != 4 || !strings.HasPrefix(lines[1], "Receiving objects:  60%") {
		t.Fatalf("lines = %q", lines)
	}
}

// streamTarget runs commands locally with real pipes, like a device target.
type streamTarget struct {
	ExecutionTarget
	home string
}

func (s streamTarget) env() []string {
	return []string{"HOME=" + s.home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
}

func (s streamTarget) ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error) {
	cmd := exec.Command("sh", "-c", req.Command)
	cmd.Dir, cmd.Env = s.home, s.env()
	return startStreamingCmd(ctx, cmd)
}

func (s streamTarget) ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
	cmd.Dir, cmd.Env = s.home, s.env()
	out, err := cmd.Output()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}
	return &ExecResult{Stdout: string(out), ExitCode: code}, nil
}

var _ io.Reader = (*strings.Reader)(nil)

func TestCloneRepoWithProgressStreamsAndExpandsHomeOnTarget(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	seed := filepath.Join(root, "seed")
	run := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(root, "init", "--bare", "--initial-branch=main", remote)
	run(root, "clone", remote, seed)
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(seed, "add", ".")
	run(seed, "commit", "-m", "init")
	run(seed, "push", "origin", "HEAD:main")

	home := t.TempDir()
	tgt := streamTarget{home: home}
	var steps []CloneProgress
	path, err := CloneRepoWithProgress(context.Background(), tgt, CloneRequest{
		RepoURL: "file://" + remote, Dest: "~/.ton618/workbench/acme/web", Branch: "main",
	}, func(p CloneProgress) { steps = append(steps, p) })
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(home, ".ton618/workbench/acme/web"))
	if path != want {
		t.Fatalf("path = %q, want %q (~ expanded on the target)", path, want)
	}
	if len(steps) == 0 {
		t.Fatal("no progress reported for a file:// clone")
	}
	// A second call reuses the clone.
	again, err := CloneRepoWithProgress(context.Background(), tgt, CloneRequest{RepoURL: "file://" + remote, Dest: "~/.ton618/workbench/acme/web"}, nil)
	if err != nil || again != want {
		t.Fatalf("reuse = %q, %v", again, err)
	}
	// A failing clone returns git's own message, not just an exit code.
	_, err = CloneRepoWithProgress(context.Background(), tgt, CloneRequest{RepoURL: "file://" + filepath.Join(root, "missing.git"), Dest: "~/x/y"}, nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "does not appear to be a git repository") {
		t.Fatalf("missing repo error = %v", err)
	}
}
