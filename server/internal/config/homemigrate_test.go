package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateLegacyHomeMovesAndSymlinks(t *testing.T) {
	home := t.TempDir()
	oldDir := filepath.Join(home, ".ton618")
	newDir := filepath.Join(home, ".galaxia")
	writeFile(t, filepath.Join(oldDir, "bots", "ops-cap1", "SOUL.md"), "soul\n")
	writeFile(t, filepath.Join(oldDir, "local-secret"), "ton_ls_"+strings.Repeat("a", 43)+"\n")
	writeFile(t, filepath.Join(oldDir, "config.json"), "{}\n")
	if err := os.MkdirAll(filepath.Join(oldDir, "worktrees", "repo", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(oldDir, "config.json"), filepath.Join(oldDir, "link.json")); err != nil {
		t.Fatal(err)
	}

	migrated, err := MigrateLegacyHome(home)
	if err != nil || !migrated {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	// The new directory has the tree.
	if got, err := os.ReadFile(filepath.Join(newDir, "bots", "ops-cap1", "SOUL.md")); err != nil || string(got) != "soul\n" {
		t.Fatalf("new dir content: %q %v", got, err)
	}
	if fi, err := os.Stat(filepath.Join(newDir, "local-secret")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("local-secret: %v %v", fi, err)
	}
	// ~/.ton618 is now a permanent symlink to ~/.galaxia.
	fi, err := os.Lstat(oldDir)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("~/.ton618 is not a symlink: %v %v", fi, err)
	}
	if target, _ := os.Readlink(oldDir); target != newDir {
		t.Fatalf("symlink target = %q, want %q", target, newDir)
	}
	// Absolute paths stored in the database (old prefix) still resolve through the symlink.
	if got, err := os.ReadFile(filepath.Join(oldDir, "bots", "ops-cap1", "SOUL.md")); err != nil || string(got) != "soul\n" {
		t.Fatalf("old path no longer resolves: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(oldDir, "worktrees", "repo", "wt")); err == nil {
		t.Fatalf("unexpected dir read: %q", got)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "worktrees", "repo", "wt")); err != nil {
		t.Fatalf("old worktree path: %v", err)
	}
	// Symlinks inside the tree keep working (absolute target rewritten to the new root? no: the
	// target was an old absolute path, which still resolves through ~/.ton618 -> ~/.galaxia).
	if got, err := os.ReadFile(filepath.Join(oldDir, "link.json")); err != nil || string(got) != "{}\n" {
		t.Fatalf("inner symlink: %q %v", got, err)
	}

	// Second call is a no-op (old is a symlink now).
	if migrated, err := MigrateLegacyHome(home); err != nil || migrated {
		t.Fatalf("second run: migrated=%v err=%v", migrated, err)
	}
}

func TestMigrateLegacyHomeLeavesNewDirAlone(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".galaxia", "config.json"), "new\n")
	writeFile(t, filepath.Join(home, ".ton618", "config.json"), "old\n")
	migrated, err := MigrateLegacyHome(home)
	if err != nil || migrated {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	if fi, _ := os.Lstat(filepath.Join(home, ".ton618")); fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("old dir must be left alone when ~/.galaxia already exists")
	}
	if got, _ := os.ReadFile(filepath.Join(home, ".galaxia", "config.json")); string(got) != "new\n" {
		t.Fatalf("new dir overwritten: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(home, ".ton618", "config.json")); string(got) != "old\n" {
		t.Fatalf("old dir changed: %q", got)
	}
}

func TestMigrateLegacyHomeNothingToDo(t *testing.T) {
	home := t.TempDir()
	if migrated, err := MigrateLegacyHome(home); err != nil || migrated {
		t.Fatalf("empty home: migrated=%v err=%v", migrated, err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".galaxia")); !os.IsNotExist(err) {
		t.Fatalf("nothing should be created: %v", err)
	}
	// An existing symlink is never followed or replaced.
	if err := os.MkdirAll(filepath.Join(home, ".ton618"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(home, ".ton618"))
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(home, ".ton618")); err != nil {
		t.Fatal(err)
	}
	if migrated, err := MigrateLegacyHome(home); err != nil || migrated {
		t.Fatalf("symlinked old dir: migrated=%v err=%v", migrated, err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".galaxia")); !os.IsNotExist(err) {
		t.Fatalf("nothing should be created for a symlinked old dir: %v", err)
	}
}

func TestMigrateLegacyHomeCopyFallbackOnEXDEV(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".ton618", "local-secret"), "secret\n")
	writeFile(t, filepath.Join(home, ".ton618", "worktrees", "a", "b.txt"), "b\n")
	migrated, err := migrateLegacyHome(home, func(string, string) error { return syscall.EXDEV })
	if err != nil || !migrated {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	if got, err := os.ReadFile(filepath.Join(home, ".galaxia", "worktrees", "a", "b.txt")); err != nil || string(got) != "b\n" {
		t.Fatalf("copied file: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(home, ".ton618", "local-secret")); err != nil || string(got) != "secret\n" {
		t.Fatalf("old path via symlink: %q %v", got, err)
	}
}
