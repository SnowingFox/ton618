package target

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Names with other letters, spaces, quotes and arrows come out as they are (TON-507).
func TestGitStatusKeepsNames(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	changed := []string{"说明.md", "two words.txt", `a "quote".txt`, "x -> y.txt", "in b/dir b/f.txt", "tab\there.txt"}
	for _, n := range changed {
		write(n, "one\n")
	}
	write("旧 name.txt", "a\nb\nc\nd\ne\nf\n")
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "one")
	for _, n := range changed {
		write(n, "one\ntwo\n")
	}
	git("mv", "旧 name.txt", "新 name.txt")
	write("新 name.txt", "a\nb\nc\nd\ne\nf\ng\n")
	write("dev/文件.txt", "new\n")

	// Settings of the computer don't change how names are read.
	for _, set := range []string{"diff.mnemonicPrefix", "diff.noprefix", "diff.relative"} {
		git("config", set, "true")
	}
	git("config", "diff.external", "false")
	st, err := NewLocalTarget("", t.TempDir(), nil).GitStatusAndDiff(context.Background(), dir)
	if err != nil || !st.IsRepo || st.Branch != "main" {
		t.Fatalf("status: %+v, %v", st, err)
	}
	for _, n := range changed {
		i := slices.IndexFunc(st.Files, func(f protocol.GitFileChange) bool { return f.Path == n })
		if i < 0 || st.Files[i].Additions == nil || *st.Files[i].Additions != 1 {
			t.Errorf("%q is not in the list with one new line: %+v", n, st.Files)
		}
		if !slices.ContainsFunc(st.Diffs, func(d protocol.DiffFileSummary) bool { return d.Path == n && d.OldPath == "" && d.Additions == 1 }) {
			t.Errorf("%q has no diff", n)
		}
	}
	if !slices.ContainsFunc(st.Files, func(f protocol.GitFileChange) bool {
		return f.Path == "新 name.txt" && f.OldPath == "旧 name.txt" && f.Status == protocol.GitFileRenamed
	}) || !slices.ContainsFunc(st.Diffs, func(d protocol.DiffFileSummary) bool { return d.Path == "新 name.txt" && d.OldPath == "旧 name.txt" }) {
		t.Errorf("the renamed file: %+v", st.Files)
	}
	if !slices.ContainsFunc(st.Files, func(f protocol.GitFileChange) bool { return f.Path == "dev/" && f.Status == protocol.GitFileUntracked }) {
		t.Errorf("the new folder: %+v", st.Files)
	}

	// The list of files without rg.
	noRipgrep := func(ctx context.Context, req ExecRequest) (*ExecResult, error) {
		req.Command = strings.Replace(req.Command, "command -v rg", "false", 1)
		return NewLocalTarget("", t.TempDir(), nil).ExecOnce(ctx, req)
	}
	files, err := ListFilesViaExec(context.Background(), noRipgrep, dir, "", 100)
	for _, n := range []string{"说明.md", `a "quote".txt`, "dev/文件.txt"} {
		if err != nil || !slices.Contains(files, n) {
			t.Errorf("files without rg: %q, %v, want %q", files, err, n)
		}
	}
}

func TestDiffNames(t *testing.T) {
	for header, want := range map[string][2]string{
		"a/x b/x":                     {"x", "x"},
		"a/two words b/two words":     {"two words", "two words"},
		"a/x b/x b/x b/x":             {"x b/x", "x b/x"},
		`"a/q\"1" "b/q\"1"`:           {`q"1`, `q"1`},
		`a/plain "b/q\"1"`:            {"plain", `q"1`},
		`"a/\346\226\207" b/x`:        {"文", "x"},
		`"a/broken b/x`:               {"", "x"},
		"nothing":                     {"", ""},
		"a/.ssh/config b/.ssh/config": {".ssh/config", ".ssh/config"},
	} {
		if o, n := diffHeaderNames(header); o != want[0] || n != want[1] {
			t.Errorf("%s: %q %q, want %q", header, o, n, want)
		}
	}
	files := SplitUnifiedDiff("diff --git a/a b/a\n+one\ndiff --cc secret\n++two\ndiff --git a/b b/b\n+three\n")
	if len(files) != 2 || files[0].Path != "a" || strings.Contains(files[0].Patch, "two") || files[1].Path != "b" {
		t.Errorf("a file of another kind belongs to nobody else: %+v", files)
	}
}
