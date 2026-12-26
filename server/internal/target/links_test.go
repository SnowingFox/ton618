package target

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// linkedDisk is a folder with links to files outside of it. All values are made up.
func linkedDisk(t *testing.T) (root string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"repo/ok.txt": "fine", "repo/.claude/skills/ours/SKILL.md": "---\nname: ours\ndescription: x\n---\n",
		"repo/shared/SKILL.md":                "---\nname: inside\ndescription: x\n---\n",
		"outside/SKILL.md":                    "---\nname: outside\ndescription: made-up\n---\n",
		"home/.ton618/env":                    "---\nname: private\ndescription: made-up\n---\n",
		"home/.claude/skills/mine/SKILL.md":   "---\nname: mine\ndescription: x\n---\n",
		"dotfiles/skills/elsewhere/SKILL.md":  "---\nname: elsewhere\ndescription: x\n---\n",
		"repo/.claude/commands/ours-cmd.md":   "---\nname: ours-cmd\ndescription: x\n---\n",
		"repo/.claude/skills/hidden/note.txt": "x",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{
		"repo/README.md":                       root + "/outside/SKILL.md",
		"repo/README.txt":                      "ok.txt",
		"repo/.claude/skills/inside":           "../../shared",
		"repo/.claude/skills/outside":          root + "/outside",
		"repo/.claude/skills/hidden/SKILL.md":  root + "/home/.ton618/env",
		"repo/.claude/commands/outside-cmd.md": root + "/outside/SKILL.md",
		"home/.claude/skills/elsewhere":        root + "/dotfiles/skills/elsewhere",
		"home/.claude/skills/private":          root + "/home/.ton618",
	} {
		if err := os.Symlink(to, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("env", root+"/home/.ton618/SKILL.md"); err != nil {
		t.Fatal(err)
	}
	return root
}

// A skill of the project has to lie in it. The person's own ones may be links to anywhere but private places.
func TestSkillsFollowNoLinkOutOfTheProject(t *testing.T) {
	root := linkedDisk(t)
	exec := NewLocalTarget("", t.TempDir(), map[string]string{"HOME": root + "/home"}).ExecOnce
	for _, linksAnywhere := range []bool{false, true} {
		want := "ours-cmd ours inside mine elsewhere"
		if linksAnywhere {
			want += " outside"
		}
		viaExec, err := DiscoverSkillsViaExec(context.Background(), exec, root+"/repo", protocol.HarnessClaudeCode, linksAnywhere)
		if err != nil {
			t.Fatal(err)
		}
		for how, skills := range map[string][]protocol.SkillEntry{
			"exec": viaExec, "local": discoverSkillsLocal(root+"/repo", root+"/home", protocol.HarnessClaudeCode, linksAnywhere),
		} {
			got := map[string]bool{}
			for _, sk := range skills {
				got[sk.Name] = true
			}
			if len(got) != len(strings.Fields(want)) {
				t.Errorf("%s, links anywhere %v: %v, want %s", how, linksAnywhere, got, want)
			}
			for _, name := range strings.Fields(want) {
				if !got[name] {
					t.Errorf("%s, links anywhere %v: %s is missing in %v", how, linksAnywhere, name, got)
				}
			}
		}
	}
}

func TestFindFirstFile(t *testing.T) {
	root := linkedDisk(t)
	exec := NewLocalTarget("", t.TempDir(), nil).ExecOnce
	folder, name, file, err := FindFirstFile(context.Background(), exec, root+"/repo", []string{"none", "README.md", "README.txt"})
	if err != nil || folder.Path != root+"/repo" || name != "README.txt" || file.Path != root+"/repo/ok.txt" {
		t.Errorf("%q %q %q, %v", folder.Path, name, file.Path, err)
	}
	if _, name, _, err := FindFirstFile(context.Background(), exec, root+"/repo", []string{"README.md"}); err != nil || name != "" {
		t.Errorf("a link out of the folder: %q, %v", name, err)
	}
	if _, _, _, err := FindFirstFile(context.Background(), exec, root+"/missing", []string{"a"}); err != ErrNoSuchPlace {
		t.Errorf("a missing folder: %v", err)
	}
}

// A line break or a space in a name never makes one path look like another.
func TestNamesThatLookLikeAnotherPlace(t *testing.T) {
	root := linkedDisk(t)
	local := NewLocalTarget("", t.TempDir(), map[string]string{"HOME": root + "/home"})
	repo := root + "/repo"
	mkdir := func(p string) {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p+"/env", []byte("fine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, p string) {
		t.Helper()
		if err := os.Symlink(to, p); err != nil {
			t.Fatal(err)
		}
	}
	link(root+"/home/.ton618", repo+"/a")
	allowed := AllowedFolders{Folders: []string{repo}}
	for name, dir := range map[string]string{
		"end": "a\n", "ends": "a\n\n", "return": "a\r", "space": "a ", "wide-space": "a\u00a0",
		"lines": "a\n" + repo + "\n" + placesEnd, // the lines of an answer for one folder
		"more":  "a\n" + repo + "/a/env\n" + repo + "\n" + placesEnd,
	} {
		mkdir(repo + "/" + dir)
		link(dir, repo+"/"+name)
		if got, err := FindFolder(context.Background(), local.ExecOnce, repo+"/"+name, allowed); err != ErrNoSuchPlace {
			t.Errorf("folder %s: %q, %v", name, got.Path, err)
		}
		for _, in := range [][2]string{{repo + "/" + name, "env"}, {repo, name + "/env"}, {repo, dir + "/env"}} {
			got, err := FindFile(context.Background(), local.ExecOnce, in[0], in[1], allowed)
			if err != ErrNoSuchPlace && got.Path != repo+"/"+dir+"/env" { // the file itself, or none
				t.Errorf("%s, file %q: %q, %v", name, in[1], got.Path, err)
			}
			if got, err := FindAnyFile(context.Background(), local.ExecOnce, ShellQuote(in[0]+"/"+in[1])); err != ErrNoSuchPlace && got.Path != repo+"/"+dir+"/env" {
				t.Errorf("%s, any file %q: %q, %v", name, in[1], got.Path, err)
			}
		}
	}
	// The file that a link names, not the one without the line breaks.
	for _, end := range []string{"\n", "\n\n"} {
		if err := os.WriteFile(repo+"/f"+end, []byte("fine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(repo+"/f", []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	link("f\n", repo+"/to-one")
	link("f\n\n", repo+"/to-two")
	for _, name := range []string{"to-one", "to-two"} {
		if got, err := FindFile(context.Background(), local.ExecOnce, repo, name, allowed); err != ErrNoSuchPlace {
			t.Errorf("%s: %q, %v", name, got.Path, err)
		}
	}
	// A skill's folder with the beginning of another record in its name.
	dir := repo + "/.claude/skills/x\ty\tz\n" + skillRecordMarker + "project\tclaude"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link(root+"/home/.ton618/env", dir+"/SKILL.md")
	skills, err := DiscoverSkillsViaExec(context.Background(), local.ExecOnce, repo, protocol.HarnessClaudeCode, false)
	if err != nil || len(skills) != 5 {
		t.Errorf("skills: %+v, %v", skills, err)
	}
}

// What is read is the file that was looked up, also when somebody puts a link in its place in between.
func TestOpenFileRefusesAnotherFile(t *testing.T) {
	root := linkedDisk(t)
	exec := NewLocalTarget("", t.TempDir(), nil).ExecOnce
	read := func(p, before string) string {
		t.Helper()
		// "before" runs between entering the folder and opening the file.
		script := strings.Replace(OpenFileShellFn, "  exec 3<", "  "+before+"\n  exec 3<", 1)
		res, err := exec(context.Background(), ExecRequest{Shell: true, Command: script + "(open_file " + ShellQuote(p) + " && open_again && cat <&3 && cat <&4) || echo refused"})
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(res.Stdout)
	}
	if got := read(root+"/repo/ok.txt", ":"); got != "finefine" {
		t.Errorf("the file: %q", got)
	}
	for _, p := range []string{"/repo/README.txt", "/repo/README.md", "/repo/.claude/skills/outside/SKILL.md", "/repo/missing", "/repo"} {
		if got := read(root+p, ":"); got != "refused" {
			t.Errorf("%s: %q", p, got)
		}
	}
	if got := read(root+"/repo/ok.txt", "mv ok.txt old.txt; ln -s ../outside/SKILL.md ok.txt"); got != "refused" {
		t.Errorf("a link instead of the file: %q", got)
	}
	// The second time the file is opened counts too.
	if err := os.WriteFile(root+"/repo/twice.txt", []byte("fine"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := exec(context.Background(), ExecRequest{Shell: true, Command: OpenFileShellFn + "(open_file " + ShellQuote(root+"/repo/twice.txt") +
		" && rm twice.txt && ln -s ../outside/SKILL.md twice.txt && open_again && cat <&4) || echo refused"})
	if err != nil || strings.TrimSpace(res.Stdout) != "refused" {
		t.Errorf("a link before the file is opened again: %+v, %v", res, err)
	}
	if err := os.WriteFile(root+"/repo/again.txt", []byte("fine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := read(root+"/repo/again.txt", "mv ../repo ../moved; ln -s outside ../repo"); got != "finefine" {
		t.Errorf("a link instead of the folder: %q", got)
	}
}

// Everybody's own files of a captain's Drive stay out, also those that were moved out of it.
func TestPlaceWithoutAFolder(t *testing.T) {
	in := Place{Path: "/workspace", without: ".drive"}
	for p, want := range map[string]bool{
		"app/a.txt": true, ".drive/a.txt": false, "x/.drive": false, ".drive-unsaved-20261226T080000Z-ab12/a.txt": false, "/workspace/.drives/a.txt": true, "my.drive-x": true,
	} {
		if got := in.Shows(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

// Somebody looks at the changes while an agent works there.
func TestLookingAtChangesTakesNoLock(t *testing.T) {
	asked := 0
	_, err := GitStatusAndDiffViaExec(context.Background(), func(_ context.Context, r ExecRequest) (*ExecResult, error) {
		if asked++; r.Env["GIT_OPTIONAL_LOCKS"] != "0" {
			t.Errorf("%s %v may take a lock", r.Command, r.Args)
		}
		return &ExecResult{Stdout: "/repo\n"}, nil
	}, "/repo")
	if err != nil || asked < 4 {
		t.Errorf("%d commands, %v", asked, err)
	}
}
