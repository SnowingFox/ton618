package harness

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A session file arrives byte for byte, also one that is larger than what a computer may answer at once. It replaces an older copy
// of itself and nothing else.
func TestASessionFileMovesInPieces(t *testing.T) {
	const sid = "3b1f6c52-0d7a-4e19-9c84-5a2e7d10b6f3"
	for name, size := range map[string]int{"small": 1000, "just one piece": sessionPieceBytes, "several pieces": 2*sessionPieceBytes + 12345} {
		t.Run(name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			data := make([]byte, size)
			rand.New(rand.NewSource(int64(size))).Read(data)
			folder := filepath.Join(from, "projects", "-old")
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, sid+".jsonl"), data, 0o600); err != nil {
				t.Fatal(err)
			}
			tgt, ctx := target.NewLocalTarget(from, "", nil), context.Background()
			f, err := ReadSessionFile(ctx, tgt, protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: sid, ConfigDir: from}, MaxSessionFileBytes)
			if err != nil || !bytes.Equal(f.Data, data) {
				t.Fatalf("read %d of %d bytes: %v", len(f.Data), size, err)
			}
			back := &SessionFile{Harness: f.Harness, ID: f.ID}
			if err := UnpackSession(back, PackSession(f)); err != nil || back.Rel != f.Rel || !bytes.Equal(back.Data, data) {
				t.Fatalf("the copy differs: %v", err)
			}
			if err := WriteSessionFile(ctx, tgt, back, "/new/place", to); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(to, "projects", "-new-place", sid+".jsonl")
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
				t.Fatalf("wrote %d of %d bytes: %v", len(got), size, err)
			}
			// The agent goes on here, and then the thread comes back to where it was: there it has the older copy.
			longer := append(bytes.Clone(data), "the turns since"...)
			back.Data = longer
			if err := WriteSessionFile(ctx, tgt, back, "/new/place", to); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(path); !bytes.Equal(got, longer) {
				t.Fatal("the older copy is still there")
			}
			// These hold something that the file doesn't: one that is longer, and one that differs in one byte.
			other := bytes.Clone(longer)
			other[len(other)/2] ^= 1
			for what, there := range map[string][]byte{"longer": append(bytes.Clone(longer), '\n'), "different": other} {
				if err := os.WriteFile(path, there, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := WriteSessionFile(ctx, tgt, back, "/new/place", to); !errors.Is(err, ErrOtherSessionFile) {
					t.Fatalf("a %s file: %v", what, err)
				}
				if got, _ := os.ReadFile(path); !bytes.Equal(got, there) {
					t.Fatalf("it wrote over a %s file", what)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*tmp")); len(left) > 0 {
				t.Fatalf("left behind: %q", left)
			}
		})
	}
}

// A computer can have a session once per folder. Only the file of the folder it was last used in is the newest.
func TestTheSessionFileOfTheFolderItWasLastUsedIn(t *testing.T) {
	const sid = "3b1f6c52-0d7a-4e19-9c84-5a2e7d10b6f3"
	dir, ctx := t.TempDir(), context.Background()
	put := func(folder, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "projects", folder), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "projects", folder, sid+".jsonl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(cwd string) (string, error) {
		f, err := ReadSessionFile(ctx, target.NewLocalTarget(dir, "", nil), protocol.SessionOrigin{Harness: protocol.HarnessClaudeCode, SessionID: sid, ConfigDir: dir, Cwd: cwd}, MaxSessionFileBytes)
		if err != nil {
			return "", err
		}
		return string(f.Data), nil
	}
	put("-a", "of a")
	// Claude Code finds a session of another folder, and writes there.
	if got, err := read("/z"); got != "of a" {
		t.Fatalf("%q, %v", got, err)
	}
	put("-z", "of z")
	for cwd, want := range map[string]string{"/a": "of a", "/z": "of z"} {
		if got, err := read(cwd); got != want {
			t.Fatalf("%s: %q, %v", cwd, got, err)
		}
	}
	if got, err := read("/other"); err == nil {
		t.Fatalf("it took %q, one of two", got)
	}
}

// Older copies in other folders go when the newest file comes. It takes the place of one, where the files of its subagents are.
func TestASessionHasOneFileOnAComputer(t *testing.T) {
	const sid = "3b1f6c52-0d7a-4e19-9c84-5a2e7d10b6f3"
	ctx := context.Background()
	for name, tc := range map[string]struct {
		there map[string]string // folder -> what its file holds
		want  string            // the folder that has the file afterwards, "" = nothing changes
	}{
		"none":                          {nil, "-w"},
		"an older one elsewhere":        {map[string]string{"-a": "one\n"}, "-a"},
		"older ones, one of them here":  {map[string]string{"-a": "one\n", "-w": "one\ntwo\n"}, "-w"},
		"one that holds something else": {map[string]string{"-a": "one\n", "-z": "one\nby hand\n"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for folder, text := range tc.there {
				if err := os.MkdirAll(filepath.Join(dir, "projects", folder), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "projects", folder, sid+".jsonl"), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f := &SessionFile{Harness: protocol.HarnessClaudeCode, ID: sid, Data: []byte("one\ntwo\nthree\n")}
			err := WriteSessionFile(ctx, target.NewLocalTarget(dir, "", nil), f, "/w", dir)
			got := map[string]string{}
			found, _ := filepath.Glob(filepath.Join(dir, "projects", "*", sid+".jsonl"))
			for _, p := range found {
				raw, _ := os.ReadFile(p)
				got[filepath.Base(filepath.Dir(p))] = string(raw)
			}
			if tc.want == "" {
				if !errors.Is(err, ErrOtherSessionFile) || !maps.Equal(got, tc.there) {
					t.Fatalf("%q, %v", got, err)
				}
				return
			}
			if err != nil || len(got) != 1 || got[tc.want] != string(f.Data) {
				t.Fatalf("%q, %v", got, err)
			}
		})
	}
}
