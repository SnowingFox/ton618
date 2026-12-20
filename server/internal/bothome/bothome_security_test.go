package bothome

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBotHomeRejectsSymlinksAcrossEnsureReadWriteAndList(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	files, err := Ensure(ctx, tgt, Spec{ID: "sec12345", Name: "Sec Bot"})
	if err != nil {
		t.Fatalf("initial Ensure: %v", err)
	}

	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.txt")
	const secretBody = "TOP-SECRET-HOST-CONTENTS\n"
	if err := os.WriteFile(secretFile, []byte(secretBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Seeded & generated file symlinks must be rejected by Ensure, ReadFile, and WriteFile (non-empty AND empty).
	for _, name := range []string{SoulFile, MemoryFile, CrewRulesFile, NotesFile, AgentsFile, ClaudeFile} {
		t.Run("symlink_"+name, func(t *testing.T) {
			sub := newFakeTarget(t)
			f, err := Ensure(ctx, sub, Spec{ID: "sym-" + name, Name: "Sym"})
			if err != nil {
				t.Fatalf("Ensure setup: %v", err)
			}
			fp := filepath.Join(f.Dir, name)
			_ = os.Remove(fp)
			if err := os.Symlink(secretFile, fp); err != nil {
				t.Fatal(err)
			}

			if _, err := Ensure(ctx, sub, Spec{ID: "sym-" + name, Name: "Sym Renamed", Dir: f.Dir}); !errors.Is(err, ErrSymlinkRejected) {
				t.Fatalf("Ensure on symlink %s: got %v, want ErrSymlinkRejected", name, err)
			}
			if got, _, err := ReadFile(ctx, sub, f.Dir, name); !errors.Is(err, ErrSymlinkRejected) || strings.Contains(got, "TOP-SECRET") {
				t.Fatalf("ReadFile on symlink %s: got=(%q, %v), want ErrSymlinkRejected", name, got, err)
			}
			if err := WriteFile(ctx, sub, f.Dir, name, "attacker-overwrite"); !errors.Is(err, ErrSymlinkRejected) {
				t.Fatalf("WriteFile non-empty on symlink %s: got %v, want ErrSymlinkRejected", name, err)
			}
			if err := WriteFile(ctx, sub, f.Dir, name, ""); !errors.Is(err, ErrSymlinkRejected) {
				t.Fatalf("WriteFile empty on symlink %s: got %v, want ErrSymlinkRejected", name, err)
			}

			// Host file outside bot home must remain completely intact (never overwritten or truncated).
			after, err := os.ReadFile(secretFile)
			if err != nil || string(after) != secretBody {
				t.Fatalf("secret file mutated! got=%q err=%v", after, err)
			}
		})
	}

	// 2. Dangling symlink at SOUL.md must be rejected by Ensure (writeSeed) and WriteFile without creating outside target.
	t.Run("dangling_symlink", func(t *testing.T) {
		sub := newFakeTarget(t)
		dir := filepath.Join(sub.home, "dangling-bot")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		danglingTarget := filepath.Join(outsideDir, "must-not-be-created.txt")
		if err := os.Symlink(danglingTarget, filepath.Join(dir, SoulFile)); err != nil {
			t.Fatal(err)
		}
		if _, err := Ensure(ctx, sub, Spec{ID: "dang1", Name: "Dang", Dir: dir}); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("Ensure on dangling symlink: got %v, want ErrSymlinkRejected", err)
		}
		if err := WriteFile(ctx, sub, dir, SoulFile, "boom"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("WriteFile on dangling symlink: got %v, want ErrSymlinkRejected", err)
		}
		if _, err := os.Stat(danglingTarget); !os.IsNotExist(err) {
			t.Fatalf("dangling symlink target was created outside bot home!")
		}
	})

	// 3. Pre-planted predictable legacy temp symlinks (.ton618-tmp) must NEVER be followed.
	t.Run("predictable_tmp_symlink_ignored", func(t *testing.T) {
		for _, legacyTmp := range []string{
			filepath.Join(files.Dir, "."+AgentsFile+".ton618-tmp"),
			filepath.Join(files.Dir, "."+ClaudeFile+".ton618-tmp"),
			filepath.Join(files.Dir, SoulFile+".ton618-tmp"),
			filepath.Join(files.Dir, "."+SoulFile+".ton618-tmp"),
		} {
			_ = os.Remove(legacyTmp)
			if err := os.Symlink(secretFile, legacyTmp); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Ensure(ctx, tgt, Spec{ID: "sec12345", Name: "Sec Bot v2", Dir: files.Dir}); err != nil {
			t.Fatalf("Ensure with legacy tmp symlinks: %v", err)
		}
		if err := WriteFile(ctx, tgt, files.Dir, SoulFile, "# Safe write\n"); err != nil {
			t.Fatalf("WriteFile with legacy tmp symlinks: %v", err)
		}
		after, err := os.ReadFile(secretFile)
		if err != nil || string(after) != secretBody {
			t.Fatalf("legacy tmp symlink was followed! secret=%q err=%v", after, err)
		}
	})

	// 4. Symlinked home directory or memory/ directory must be rejected.
	t.Run("symlinked_dirs", func(t *testing.T) {
		sub := newFakeTarget(t)
		linkedHome := filepath.Join(sub.home, "linked-home")
		if err := os.Symlink(outsideDir, linkedHome); err != nil {
			t.Fatal(err)
		}
		if _, err := Ensure(ctx, sub, Spec{ID: "dirsym", Name: "DirSym", Dir: linkedHome}); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("Ensure on symlinked home dir: got %v, want ErrSymlinkRejected", err)
		}
		if _, _, err := ReadFile(ctx, sub, linkedHome, "secret.txt"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("ReadFile on symlinked home dir: got %v, want ErrSymlinkRejected", err)
		}
		if err := WriteFile(ctx, sub, linkedHome, "secret.txt", "overwrite"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("WriteFile on symlinked home dir: got %v, want ErrSymlinkRejected", err)
		}
		if _, err := ListNotes(ctx, sub, linkedHome); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("ListNotes on symlinked home dir: got %v, want ErrSymlinkRejected", err)
		}
		if _, err := ListWorkspaceFiles(ctx, sub, linkedHome); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("ListWorkspaceFiles on symlinked home dir: got %v, want ErrSymlinkRejected", err)
		}

		// Symlinked memory/ subdirectory inside a real bot home.
		f, err := Ensure(ctx, sub, Spec{ID: "memsym01", Name: "MemSym"})
		if err != nil {
			t.Fatal(err)
		}
		_ = os.RemoveAll(filepath.Join(f.Dir, MemoryDir))
		if err := os.Symlink(outsideDir, filepath.Join(f.Dir, MemoryDir)); err != nil {
			t.Fatal(err)
		}
		if _, err := Ensure(ctx, sub, Spec{ID: "memsym01", Name: "MemSym", Dir: f.Dir}); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("Ensure on symlinked memory dir: got %v, want ErrSymlinkRejected", err)
		}
		if _, _, err := ReadFile(ctx, sub, f.Dir, "memory/secret.txt"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("ReadFile through symlinked memory dir: got %v, want ErrSymlinkRejected", err)
		}
		if err := WriteFile(ctx, sub, f.Dir, "memory/secret.txt", "boom"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("WriteFile through symlinked memory dir: got %v, want ErrSymlinkRejected", err)
		}
		if _, err := ListNotes(ctx, sub, f.Dir); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("ListNotes on symlinked memory dir: got %v, want ErrSymlinkRejected", err)
		}
	})
}

func TestBotHomeEnsureAndReadFileEnforceBoundedReadSizeCap(t *testing.T) {
	ctx := context.Background()
	tgt := newFakeTarget(t)
	files, err := Ensure(ctx, tgt, Spec{ID: "cap12345", Name: "Cap Bot"})
	if err != nil {
		t.Fatalf("Ensure setup: %v", err)
	}

	// Write oversized files (> MaxWorkspaceFileBytes = 256 KB) into SOUL.md and MEMORY.md.
	oversizedSoul := bytes.Repeat([]byte("S"), MaxWorkspaceFileBytes+65536)
	oversizedMem := bytes.Repeat([]byte("M"), MaxWorkspaceFileBytes+32768)
	if err := os.WriteFile(filepath.Join(files.Dir, SoulFile), oversizedSoul, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(files.Dir, MemoryFile), oversizedMem, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(files.Dir, CrewRulesFile), []byte("crew-ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(files.Dir, NotesFile), []byte("notes-ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Ensure must cap each emitted file at MaxWorkspaceFileBytes without corrupting framing of later files.
	got, err := Ensure(ctx, tgt, Spec{ID: "cap12345", Name: "Cap Bot", Dir: files.Dir})
	if err != nil {
		t.Fatalf("Ensure on oversized files: %v", err)
	}
	if len(got.Soul) != MaxWorkspaceFileBytes {
		t.Fatalf("Ensure Soul len = %d, want %d", len(got.Soul), MaxWorkspaceFileBytes)
	}
	if len(got.Memory) != MaxWorkspaceFileBytes {
		t.Fatalf("Ensure Memory len = %d, want %d", len(got.Memory), MaxWorkspaceFileBytes)
	}
	if got.CrewRules != "crew-ok" || got.Notes != "notes-ok" {
		t.Fatalf("Ensure framing corrupted after capped files: crew=%q notes=%q", got.CrewRules, got.Notes)
	}

	// ReadFile must also cap output at MaxWorkspaceFileBytes.
	readSoul, ok, err := ReadFile(ctx, tgt, files.Dir, SoulFile)
	if err != nil || !ok {
		t.Fatalf("ReadFile oversized: ok=%v err=%v", ok, err)
	}
	if len(readSoul) != MaxWorkspaceFileBytes {
		t.Fatalf("ReadFile len = %d, want %d", len(readSoul), MaxWorkspaceFileBytes)
	}
}
