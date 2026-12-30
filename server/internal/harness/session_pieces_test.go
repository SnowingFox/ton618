package harness

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A session file arrives byte for byte, also one that is larger than what a computer may answer at once, and never over another.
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
			f, err := ReadSessionFile(ctx, tgt, protocol.HarnessClaudeCode, sid, from)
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
			if err := os.WriteFile(path, []byte("newer"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := WriteSessionFile(ctx, tgt, back, "/new/place", to); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(path); string(got) != "newer" {
				t.Fatal("it wrote over a file that was there")
			}
		})
	}
}
