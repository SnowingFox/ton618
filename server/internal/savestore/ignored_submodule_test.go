package savestore

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// The way of a download, for a clone of a project whose .gitmodules says "ignore = all". Synthetic data only.
func TestACopyOfACloneWithAnIgnoredSubmodule(t *testing.T) {
	for _, ignore := range []string{"none", "all"} {
		t.Run(ignore, func(t *testing.T) {
			rows := &rows{}
			k, work := newKeeper(t, rows)
			k.Takes = 3 * time.Minute
			run := func(dir string, args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "advice.addEmbeddedRepo=false"}, args...)...)
				cmd.Dir = dir
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("git %v: %v", args, err)
				}
				return string(out)
			}
			src := t.TempDir()
			run(src, "init", "-q", "-b", "main")
			run(src, "init", "-q", "-b", "main", "lib")
			run(filepath.Join(src, "lib"), "commit", "-q", "--allow-empty", "-m", "lib")
			modules := "[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n\tignore = " + ignore + "\n"
			if err := os.WriteFile(filepath.Join(src, ".gitmodules"), []byte(modules), 0o644); err != nil {
				t.Fatal(err)
			}
			run(src, "add", ".gitmodules", "lib")
			run(src, "commit", "-q", "-m", "one")
			run(work, "clone", "-q", src, "app")
			was := run(filepath.Join(work, "app"), "ls-files", "--stage")
			s, err := k.Stage(t.Context(), db.CloudSandboxRow{}, from(work))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := k.WriteZip(t.Context(), s, &out); err != nil {
				t.Fatal(err)
			}
			t.Logf("complete=%v report=%+v", s.Complete, s.Report)
			if !s.Complete {
				if len(s.Report.NotSaved) == 0 {
					t.Error("not complete, and nothing is named")
				}
				return
			}
			z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for _, e := range z.File {
				rel, ok := strings.CutPrefix(e.Name, "workspace/app/")
				if !ok || rel == "" || !filepath.IsLocal(rel) {
					continue
				}
				if e.Mode().IsDir() {
					if err := os.MkdirAll(filepath.Join(dir, rel), 0o700); err != nil {
						t.Fatal(err)
					}
					continue
				}
				f, err := e.Open()
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(f)
				_ = f.Close()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, rel), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if is := run(dir, "ls-files", "--stage"); is != was {
				t.Errorf("complete=true, but what is staged is\n%sand was\n%s", is, was)
			}
			t.Logf("git status in the ZIP: %q", run(dir, "status", "--porcelain"))
			run(dir, "commit", "-q", "--allow-empty", "-m", "next")
			if gone := run(dir, "diff-tree", "-r", "--ignore-submodules=none", "--name-status", "HEAD~1", "HEAD"); gone != "" {
				t.Errorf("the next commit in the copy changes %q", gone)
			}
		})
	}
}
