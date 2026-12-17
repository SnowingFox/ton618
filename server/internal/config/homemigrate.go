package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The config/data directory was renamed from ~/.ton618 to ~/.galaxia in TON-187.
const (
	HomeDirName       = ".galaxia"
	LegacyHomeDirName = ".ton618"
)

// HomeDir returns the galaxia data directory under home (~/.galaxia).
func HomeDir(home string) string {
	return filepath.Join(strings.TrimSpace(home), HomeDirName)
}

// LegacyHomeDir returns the pre-rename data directory under home (~/.ton618).
func LegacyHomeDir(home string) string {
	return filepath.Join(strings.TrimSpace(home), LegacyHomeDirName)
}

// MigrateLegacyHome moves an existing ~/.ton618 to ~/.galaxia on first start and leaves a
// permanent symlink ~/.ton618 -> ~/.galaxia. The database stores absolute paths under the old
// directory (bot homes ~/.ton618/bots/…, worktrees, workbench, the local secret), so the
// symlink is what keeps every stored path resolving after the move.
//
// It does nothing when ~/.galaxia already exists (the new directory wins; an old one is left
// alone), when ~/.ton618 does not exist, or when ~/.ton618 is already a symlink. Returns
// migrated=true when this call moved the directory.
func MigrateLegacyHome(home string) (migrated bool, err error) {
	home = strings.TrimSpace(home)
	if home == "" {
		return false, nil
	}
	return migrateLegacyHome(home, os.Rename)
}

// migrateLegacyHome is MigrateLegacyHome with an injectable rename (tests simulate EXDEV).
func migrateLegacyHome(home string, rename func(oldpath, newpath string) error) (bool, error) {
	oldDir, newDir := LegacyHomeDir(home), HomeDir(home)

	if fi, err := os.Lstat(oldDir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	} else if fi.Mode()&os.ModeSymlink != 0 {
		// Already migrated (or deliberately linked elsewhere): never touch it.
		return false, nil
	} else if !fi.IsDir() {
		return false, fmt.Errorf("config dir %s is not a directory", oldDir)
	}
	if _, err := os.Lstat(newDir); err == nil {
		return false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}

	if err := rename(oldDir, newDir); err != nil {
		// Different filesystems (or a bind mount): copy the tree, then remove the old one.
		if cerr := copyTree(oldDir, newDir); cerr != nil {
			_ = os.RemoveAll(newDir)
			return false, fmt.Errorf("move %s to %s: %w (copy fallback: %v)", oldDir, newDir, err, cerr)
		}
		if rerr := os.RemoveAll(oldDir); rerr != nil {
			return false, fmt.Errorf("remove %s after copy: %w", oldDir, rerr)
		}
	}

	// Permanent symlink ~/.ton618 -> ~/.galaxia (absolute, so it resolves from anywhere).
	if err := os.Symlink(newDir, oldDir); err != nil {
		if errors.Is(err, fs.ErrExist) {
			if target, rerr := os.Readlink(oldDir); rerr == nil && target == newDir {
				return true, nil
			}
		}
		return true, fmt.Errorf("config dir moved to %s but the %s symlink could not be created: %w", newDir, oldDir, err)
	}
	return true, nil
}

// copyTree copies src to dst preserving file modes and symlinks (EXDEV fallback).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				_ = out.Close()
				return err
			}
			return out.Close()
		default:
			return nil // sockets, fifos: nothing to copy
		}
	})
}
