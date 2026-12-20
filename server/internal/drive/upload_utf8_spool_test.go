package drive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-303: SanitizeFilename and OwnerUploadCandidatePaths must always truncate on valid UTF-8
// rune boundaries within maxDriveSegmentBytes (255 bytes), never producing invalid UTF-8 that
// triggers Postgres SQLSTATE 22021.
func TestSanitizeFilenameAndOwnerCandidatesValidUTF8(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"cjk misaligned 3-byte boundary", "a" + strings.Repeat("中", 90)},
		{"cjk with extension", "报告_" + strings.Repeat("中", 90) + ".png"},
		{"emoji 4-byte boundary", strings.Repeat("🔥", 70)},
		{"emoji with prefix and ext", "x" + strings.Repeat("🔥", 70) + ".pdf"},
		{"huge emoji extension", "a." + strings.Repeat("🔥", 70)},
		{"reserved tmp prefix over limit", ".ton618-tmp-" + strings.Repeat("中", 90)},
		{"dot plus spaces over limit", "." + strings.Repeat(" ", 260) + "a"},
		{"raw invalid utf8 bytes", string([]byte{'a', 0xff, 0xfe}) + strings.Repeat("中", 90)},
	}

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	sha := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeFilename(tc.raw)
			if !utf8.ValidString(got) {
				t.Fatalf("SanitizeFilename(%q) produced invalid UTF-8: %x", tc.name, []byte(got))
			}
			if len(got) == 0 || len(got) > maxDriveSegmentBytes {
				t.Fatalf("SanitizeFilename(%q) byte len = %d, want 1..%d", tc.name, len(got), maxDriveSegmentBytes)
			}
			if _, err := NormalizePath(got, false); err != nil {
				t.Fatalf("NormalizePath(SanitizeFilename(%q)) failed: %v (got=%q)", tc.name, err, got)
			}

			cands := OwnerUploadCandidatePaths(now, tc.raw, sha)
			if len(cands) == 0 {
				t.Fatal("expected non-empty OwnerUploadCandidatePaths")
			}
			for i, cand := range cands {
				if !utf8.ValidString(cand) {
					t.Fatalf("candidate[%d] invalid UTF-8: %x", i, []byte(cand))
				}
				if _, err := NormalizePath(cand, false); err != nil {
					t.Fatalf("NormalizePath(candidate[%d]=%q) failed: %v", i, cand, err)
				}
			}
		})
	}
}

// TON-303: SpoolUpload hashes + sniffs in a single pass, enforces maxBytes, and PutFile accepts
// PutFileInput.Spooled with Body == nil without creating a second spool file.
func TestSpoolUploadAndPutFilePreSpooled(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	// Over-limit payload fails immediately and cleans up its temp file.
	if sp, err := SpoolUpload(bytes.NewReader(make([]byte, 17)), 16); !errors.Is(err, ErrTooLarge) || sp != nil {
		t.Fatalf("SpoolUpload over limit = (%v, %v), want (nil, ErrTooLarge)", sp, err)
	}
	if left, err := os.ReadDir(tmpDir); err != nil || len(left) != 0 {
		t.Fatalf("over-limit SpoolUpload leaked temp files: %d err=%v", len(left), err)
	}

	// Single-spool PutFile with Body == nil reuses the pre-spooled file directly.
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "PreSpool WS", Slug: "prespool-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "PreSpool Bot", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("# Pre-spooled markdown\nhello world\n")
	wantSum := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(wantSum[:])

	sp, err := SpoolUpload(bytes.NewReader(payload), MaxFileBytes)
	if err != nil {
		t.Fatalf("SpoolUpload: %v", err)
	}
	defer sp.Cleanup()
	if sp.Size() != int64(len(payload)) || sp.SHA256() != wantHex || sp.Path() == "" {
		t.Fatalf("unexpected SpooledUpload: size=%d sha=%q path=%q", sp.Size(), sp.SHA256(), sp.Path())
	}

	entry, unchanged, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   bot.ID,
		Path:        "notes/readme.md",
		Author:      db.DriveAuthor{Kind: "user", Name: "tester"},
		Spooled:     sp,
	})
	if err != nil || unchanged {
		t.Fatalf("PutFile(Spooled): entry=%+v unchanged=%v err=%v", entry, unchanged, err)
	}
	if entry.SHA256 != wantHex || entry.SizeBytes != int64(len(payload)) || entry.MimeType != "text/markdown" {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	// Only the caller's single spool file should exist before Cleanup, and zero after Cleanup.
	entries, err := os.ReadDir(tmpDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 spool file before Cleanup, got %d err=%v", len(entries), err)
	}
	sp.Cleanup()
	entries, err = os.ReadDir(tmpDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected 0 spool files after Cleanup, got %d err=%v", len(entries), err)
	}
}
