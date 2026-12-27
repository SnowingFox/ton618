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

// A file that nobody may read is empty, and the home is still there.
func TestUnreadableFileOfAHome(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	ctx := context.Background()
	tgt := newFakeTarget(t)
	home, err := Ensure(ctx, tgt, Spec{ID: "shut1234", Name: "Shut"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(home.Dir, MemoryFile), 0); err != nil {
		t.Fatal(err)
	}
	got, err := Ensure(ctx, tgt, Spec{ID: "shut1234", Name: "Shut", Dir: home.Dir})
	if err != nil || got.Memory != "" || got.Soul != home.Soul || got.Notes != home.Notes {
		t.Errorf("home: memory %q, soul %d, notes %d, %v", got.Memory, len(got.Soul), len(got.Notes), err)
	}
}
