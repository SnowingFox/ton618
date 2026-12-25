package target

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivatePlaces(t *testing.T) {
	const home = "/srv/people/ann"
	for p, want := range map[string]bool{
		"/workspace/app/main.go":                                          false,
		"/workspace/.drive/plan.md":                                       false,
		"/tmp/shot.png":                                                   false,
		"/tmp/ton618-attachments/t/s/a.txt":                               false,
		"/run/media/ann/disk/app":                                         false,
		"/home/node/.ton618/worktrees/app/x/a":                            false,
		"/home/node/.ton618/workbench/a/b":                                false,
		"/home/node/.ton618/bots/b/SOUL.md":                               false,
		"/home/node/.ton618":                                              false,
		"/home/node/.claude/skills/a/SKILL.md":                            false,
		"/home/node/.codex/worktrees/1/app/a.go":                          false,
		"/home/node/.ton618/codex-subscriptions/c/generated_images/a.png": false,
		"/home/node/app/.npmrc":                                           false, // a project's own
		"/home/node/app/.github/ci.yml":                                   false,
		"relative":                                                        true,
		"/proc/1/status":                                                  true,
		"/PROC/1/status":                                                  true,
		"/sys/kernel":                                                     true,
		"/dev/shm/a":                                                      true,
		"/run/a":                                                          true,
		"/var/run/a":                                                      true,
		"/private/var/run/a":                                              true,
		"/tmp/ton618-mcp.abc123":                                          true,
		"/tmp/ton618-mcp.abc123/a.json":                                   true,
		"/workspace/.ton618/claude/a":                                     true,
		"/workspace/app/.git/config":                                      true,
		"/home/node/.ton618/env":                                          true,
		"/home/node/.ton618/env.tmp":                                      true,
		"/home/node/.ton618/codex-subscriptions/c/auth.json":              true,
		"/home/node/.ssh":                                                 true,
		"/home/node/.SSH/id":                                              true,
		"/home/node/.\u017fsh/id":                                         true,
		"/Users/ann/.\u00dfh/id":                                          true,
		"/System/Volumes/Data/Users/ann/.ssh/id":                          true,
		"/Users/ann/Library/Keychains/a":                                  true,
		"/home/node/.claude/a.json":                                       true,
		"/home/node/.claude.json":                                         true,
		"/home/node/.claude.json.backup":                                  true,
		"/home/node/.codex/auth.json":                                     true,
		"/home/node/.config/gh/hosts":                                     true,
		"/home/node/.config/magpie/auth.json":                             true,
		"/home/node/.config/magpie":                                       true,
		"/home/node/.cargo/registry/src/a.rs":                             false,
		"/home/node/.cargo/credentials.toml":                              true,
		"/home/node/.cursor/worktrees/app/a.go":                           false,
		"/home/node/.cursor/mcp.json":                                     true,
		"/home/node/.gemini/oauth.json":                                   true,
		"/home/node/.m2/repository/a.jar":                                 false,
		"/home/node/.m2/settings.xml":                                     true,
		"/home/node/.config/glab-cli/config.yml":                          true,
		"/home/node/.config/rclone/rclone.conf":                           true,
		"/home/node/.vault-token":                                         true,
		"/home/node/.terraform.d/credentials.tfrc.json":                   true,
		"/home/node/.python_history":                                      true,
		"/Users/ann/Library/Application Support/Google/Chrome/Default/Cookies": true,
		"/Users/ann/Library/Application Support/Notes/a.txt":                   false,
		"/root/.netrc":          true,
		home + "/.ton618/env":   true,
		home + "/.config/app/a": false,
	} {
		if got := privatePlace(p, home); got != want {
			t.Errorf("%s: private %v, want %v", p, got, want)
		}
	}
}

func TestFindPlaces(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	write := func(p string) string {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("text"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(to, p string) {
		if err := os.Symlink(to, filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	write("app/it's a file.txt")
	write("app/sub/deep.txt")
	write("app-other/a.txt")
	write("other/a.txt")
	write("home/.ton618/env")
	write("home/.ton618/worktrees/app/x/a.txt")
	link("sub/deep.txt", "app/inner")
	link("inner", "app/inner2")
	link(filepath.Join(root, "other/a.txt"), "app/out")
	link("out", "app/out2")
	link("../other", "app/outdir")
	link("loop", "app/loop")
	link(filepath.Join(root, "app"), "alias")
	link(home, "app/home")

	exec := NewLocalTarget("", t.TempDir(), nil).ExecOnce
	app := AllowedFolders{Folders: []string{"", "/nonexistent/folder", filepath.Join(root, "app")}}
	anywhere := AllowedFolders{Anywhere: true}
	for _, tc := range []struct {
		folder, file string
		allowed      AllowedFolders
		want         string
	}{
		{"app", "", app, "app"},
		{"app/sub/", "", app, "app/sub"},
		{"alias", "", app, "app"},
		{"app-other", "", app, ""},
		{"app/../other", "", app, ""},
		{"app/outdir", "", app, ""},
		{"app/home/.ton618", "", app, ""},
		{"missing", "", app, ""},
		{"app", "", AllowedFolders{}, ""},
		{"other", "", anywhere, "other"},
		{"home/.ton618/worktrees/app/x", "", anywhere, "home/.ton618/worktrees/app/x"},
		{"home/.ton618/env", "", anywhere, ""},
		{"app", "it's a file.txt", app, "app/it's a file.txt"},
		{"app", "inner2", app, "app/sub/deep.txt"},
		{"app", "out", anywhere, ""},
		{"app", "out2", anywhere, ""},
		{"app", "outdir/a.txt", anywhere, ""},
		{"app", "loop", app, ""},
		{"app", "sub", app, "app/sub"}, // a folder: the reader refuses it
		{"home", ".ton618/env", anywhere, ""},
	} {
		var got Place
		var err error
		if folder := root + "/" + tc.folder; tc.file == "" {
			got, err = FindFolder(context.Background(), exec, folder, tc.allowed)
		} else {
			got, err = FindFile(context.Background(), exec, folder, tc.file, tc.allowed)
		}
		if tc.want == "" {
			if !errors.Is(err, ErrNoSuchPlace) {
				t.Errorf("%s %s: %q, %v, want no such place", tc.folder, tc.file, got.Path, err)
			}
		} else if err != nil || got.Path != filepath.Join(root, tc.want) {
			t.Errorf("%s %s: %q, %v, want %s", tc.folder, tc.file, got.Path, err, tc.want)
		}
	}
	for _, folder := range []string{"", "relative", "-x", "/a\nb"} {
		if _, err := FindFolder(context.Background(), exec, folder, anywhere); !errors.Is(err, ErrNoSuchPlace) {
			t.Errorf("%q: %v, want no such place", folder, err)
		}
	}
	if got, err := FindAnyFile(context.Background(), exec, ShellQuote(root+"/app/out2")); err != nil || got.Path != filepath.Join(root, "other/a.txt") {
		t.Errorf("a link to a file elsewhere: %q, %v", got.Path, err)
	}
	for _, p := range []string{"home/.ton618/env", "app/home/.ton618/env", "app", "missing"} {
		if got, err := FindAnyFile(context.Background(), exec, ShellQuote(root+"/"+p)); p != "app" && !errors.Is(err, ErrNoSuchPlace) || strings.Contains(got.Path, ".ton618") {
			t.Errorf("%s: %q, %v", p, got.Path, err)
		}
	}
	offline := errors.New("offline")
	if _, err := FindFolder(context.Background(), func(context.Context, ExecRequest) (*ExecResult, error) { return nil, offline }, root, anywhere); !errors.Is(err, offline) {
		t.Errorf("a device that can't be asked: %v", err)
	}
}
