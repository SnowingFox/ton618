package bothome

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// program puts a program in front of all others on the target.
func (f *fakeTarget) program(t *testing.T, name, script string) {
	t.Helper()
	if f.bin == "" {
		f.bin = t.TempDir()
	}
	if err := os.WriteFile(filepath.Join(f.bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // it has to run
		t.Fatal(err)
	}
}

// pairedTarget answers like a paired computer: its output comes as JSON.
type pairedTarget struct{ *fakeTarget }

func (p pairedTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	res, err := p.fakeTarget.ExecOnce(ctx, req)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	var out target.ExecResult
	return &out, json.Unmarshal(raw, &out)
}

// A long file is cut between two characters, and the files behind it are still there (TON-566).
func TestLongFilesOfAPairedComputer(t *testing.T) {
	ctx := context.Background()
	for _, char := range []string{"字", "🔥"} {
		for shift := range len(char) {
			t.Run(fmt.Sprintf("%s shifted by %d", char, shift), func(t *testing.T) {
				t.Parallel()
				tgt := pairedTarget{newFakeTarget(t)}
				home, err := Ensure(ctx, tgt, Spec{ID: "long1234", Name: "Long"})
				if err != nil {
					t.Fatal(err)
				}
				text := strings.Repeat("a", shift) + strings.Repeat(char, MaxWorkspaceFileBytes/len(char)+10)
				for name, content := range map[string]string{SoulFile: text, MemoryFile: "m", CrewRulesFile: text, NotesFile: "n\n", MemoryDir + "/a.md": text, MemoryDir + "/b.md": "last\n"} {
					if err := os.WriteFile(filepath.Join(home.Dir, name), []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				cut := func(size int) string { return text[:size-(size-shift)%len(char)] }

				got, err := Ensure(ctx, tgt, Spec{ID: "long1234", Name: "Long", Dir: home.Dir})
				if whole := cut(MaxWorkspaceFileBytes); err != nil || got.Soul != whole || got.CrewRules != whole || got.Memory != "m" || got.Notes != "n\n" {
					t.Errorf("home: soul %d, memory %q, crew %d, notes %q, %v", len(got.Soul), got.Memory, len(got.CrewRules), got.Notes, err)
				}
				if soul, ok, err := ReadFile(ctx, tgt, home.Dir, SoulFile); err != nil || !ok || soul != cut(MaxWorkspaceFileBytes) {
					t.Errorf("read %d bytes, %v, %v", len(soul), ok, err)
				}
				if soul, size, truncated, ok, err := ReadWorkspaceFile(ctx, tgt, home.Dir, SoulFile); err != nil || !ok || !truncated || size != len(text) || soul != cut(MaxWorkspaceFileBytes) {
					t.Errorf("file of %d bytes, size %d, truncated %v, %v, %v", len(soul), size, truncated, ok, err)
				}
				notes, err := ListNotes(ctx, tgt, home.Dir)
				if err != nil || len(notes) != 2 || !notes[0].Truncated || notes[0].Content != cut(maxNoteBytes) || notes[1].Content != "last\n" || notes[1].Truncated {
					t.Errorf("%d notes, %v", len(notes), err)
				}
				files, err := ListWorkspaceFiles(ctx, tgt, home.Dir)
				byPath := map[string]WorkspaceFile{}
				for _, f := range files {
					byPath[f.Path] = f
				}
				if soul := byPath[SoulFile]; err != nil || len(files) != 8 || soul.Excerpt != cut(maxWorkspaceExcerptBytes) || soul.Size != len(text) || byPath[MemoryDir+"/b.md"].Excerpt != "last" {
					t.Errorf("%d files, excerpt %q, %v", len(files), soul.Excerpt, err)
				}
			})
		}
	}
}

// A file that can't be read is an error, never an empty text: what a captain remembers is imported, saved and written back by
// what these functions return.
func TestFailedReadIsNoEmptyFile(t *testing.T) {
	ctx := context.Background()
	for name, breakIt := range map[string]func(t *testing.T, tgt *fakeTarget, file string){
		"nobody may open it": func(t *testing.T, _ *fakeTarget, file string) {
			if os.Getuid() == 0 {
				t.Skip("root reads every file")
			}
			if err := os.Chmod(file, 0); err != nil {
				t.Fatal(err)
			}
		},
		"base64 fails at once": func(t *testing.T, tgt *fakeTarget, _ string) { tgt.program(t, "base64", "exit 1") },
		"base64 fails at the end": func(t *testing.T, tgt *fakeTarget, _ string) {
			tgt.program(t, "base64", "cat >/dev/null; echo UmVtZW1iZXI=; exit 1")
		},
		"reading fails": func(t *testing.T, tgt *fakeTarget, _ string) {
			tgt.program(t, "head", `[ "$1" = -c ] || exec /usr/bin/head "$@"; printf Remember; exit 1`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			tgt := newFakeTarget(t)
			spec := Spec{ID: "shut1234", Name: "Shut"}
			home, err := Ensure(ctx, tgt, spec)
			if err != nil {
				t.Fatal(err)
			}
			spec.Dir = home.Dir
			const text = "- Remember the launch date.\n"
			for _, f := range []string{MemoryFile, MemoryDir + "/a.md"} {
				if err := os.WriteFile(filepath.Join(home.Dir, f), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				breakIt(t, tgt, filepath.Join(home.Dir, f))
			}
			if got, err := Ensure(ctx, tgt, spec); err == nil || got != (Files{}) {
				t.Errorf("home: memory %q, %v", got.Memory, err)
			}
			if got, found, err := ReadFile(ctx, tgt, home.Dir, MemoryFile); err == nil || found || got != "" {
				t.Errorf("read: %q, %v, %v", got, found, err)
			}
			if got, _, _, found, err := ReadWorkspaceFile(ctx, tgt, home.Dir, MemoryFile); err == nil || found || got != "" {
				t.Errorf("workspace file: %q, %v, %v", got, found, err)
			}
			if got, err := ListNotes(ctx, tgt, home.Dir); err == nil {
				t.Errorf("notes: %+v", got)
			}
			if got, err := ListWorkspaceFiles(ctx, tgt, home.Dir); err == nil {
				t.Errorf("files: %+v", got)
			}
		})
	}
}

// Without a file there is nothing to read. Without the home nobody knows.
func TestMissingFileAndMissingHome(t *testing.T) {
	ctx, tgt := context.Background(), newFakeTarget(t)
	dir := t.TempDir()
	if got, found, err := ReadFile(ctx, tgt, dir, MemoryFile); got != "" || found || err != nil {
		t.Errorf("no file: %q, %v, %v", got, found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, MemoryFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, found, err := ReadFile(ctx, tgt, dir, MemoryFile); got != "" || !found || err != nil {
		t.Errorf("an empty file: %q, %v, %v", got, found, err)
	}
	if got, found, err := ReadFile(ctx, tgt, dir+"/gone", MemoryFile); err == nil {
		t.Errorf("no home: %q, %v", got, found)
	}
	if os.Getuid() == 0 {
		return
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // so that it can be removed
	if got, found, err := ReadFile(ctx, tgt, dir, MemoryFile); err == nil {
		t.Errorf("a closed home: %q, %v", got, found)
	}
}
