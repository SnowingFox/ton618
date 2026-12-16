package target

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSanitizeRemoteURL(t *testing.T) {
	cases := map[string]string{
		"":                                   "",
		"  https://github.com/acme/web.git ": "https://github.com/acme/web.git",
		"https://bob:ghp_secret@github.com/a/b.git": "https://github.com/a/b.git",
		"https://x-access-token@github.com/a/b":     "https://github.com/a/b",
		"ssh://git@github.com/acme/web.git":         "ssh://git@github.com/acme/web.git",
		"ssh://git:pw@host/acme/web.git":            "ssh://git@host/acme/web.git",
		"git@github.com:acme/web.git":               "git@github.com:acme/web.git",
		"https://a\nb":                              "",
	}
	for in, want := range cases {
		if got := SanitizeRemoteURL(in); got != want {
			t.Errorf("SanitizeRemoteURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseDirEntriesRemoteColumn(t *testing.T) {
	out := "/h/dev/web\t1\tmain\thttps://u:t@github.com/acme/web.git\n" +
		"/h/dev/old\t1\tdev\n" + // older daemons print three columns
		"/h/dev/plain\t0\t\t\n" +
		"/h/dev/odd\t0\t\thttps://example.com/not-a-repo\n"
	got := parseDirEntries(out, "", true)
	if len(got) != 4 {
		t.Fatalf("entries = %d, want 4: %+v", len(got), got)
	}
	if got[0].RemoteURL != "https://github.com/acme/web.git" || got[0].Branch != "main" || !got[0].IsGitRepo {
		t.Fatalf("web = %+v", got[0])
	}
	if got[1].RemoteURL != "" || got[1].Branch != "dev" {
		t.Fatalf("old = %+v", got[1])
	}
	if got[2].IsGitRepo || got[2].RemoteURL != "" {
		t.Fatalf("plain = %+v", got[2])
	}
	if got[3].RemoteURL != "" {
		t.Fatalf("a non-repo never reports a remote: %+v", got[3])
	}
}

// TestListDirsPathQueryReadsOrigin runs the real script: a path query lists the children of the
// folder (dirs only, no hidden ones), with each repository's origin URL.
func TestListDirsPathQueryReadsOrigin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	mk := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk("web/.git")
	mk("plain/sub")
	mk(".hidden")
	if err := os.WriteFile(filepath.Join(root, "web/.git/HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "[core]\n\tbare = false\n[remote \"upstream\"]\n\turl = https://example.com/up.git\n[remote \"origin\"]\n\turl = https://bob:tok@github.com/acme/web.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n"
	if err := os.WriteFile(filepath.Join(root, "web/.git/config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "linked")
	mk("linked")
	if err := exec.Command("git", "-C", wt, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", wt, "remote", "add", "origin", "git@github.com:acme/api.git").Run(); err != nil {
		t.Fatal(err)
	}

	lt := &LocalTarget{}
	entries, err := ListDirsViaExec(context.Background(), lt.ExecOnce, root+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]string{}
	for _, e := range entries {
		byName[e.Name] = e.RemoteURL
		if filepath.Dir(e.Path) != filepath.Clean(root) {
			t.Fatalf("a path query lists only children of %s, got %s", root, e.Path)
		}
	}
	if _, ok := byName[".hidden"]; ok {
		t.Fatalf("hidden folders are left out: %v", byName)
	}
	if _, ok := byName["file.txt"]; ok {
		t.Fatalf("files are left out: %v", byName)
	}
	if len(byName) != 3 {
		t.Fatalf("children = %v, want web, linked, plain", byName)
	}
	if byName["web"] != "https://github.com/acme/web.git" {
		t.Fatalf("web origin = %q", byName["web"])
	}
	if byName["linked"] != "git@github.com:acme/api.git" {
		t.Fatalf("linked origin = %q", byName["linked"])
	}
	if byName["plain"] != "" {
		t.Fatalf("plain = %q", byName["plain"])
	}
}
