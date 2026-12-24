package savestore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A folder that is away for a moment decides nothing. When an operator says that it is lost, the saves without a file are
// forgotten (TH-2784: a server that was built again has its rows and no files).
func TestAFolderThatIsAway(t *testing.T) {
	ctx := context.Background()
	r := &rows{}
	k, _ := newKeeper(t, r)
	if err := k.Ready(ctx); err != nil {
		t.Fatalf("a new server: %v", err)
	}
	r.kept = []string{"sav_00000000000000aa", "sav_00000000000000bb"}
	if err := os.WriteFile(filepath.Join(k.Files.Dir, "sav_00000000000000aa.save"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	away := k.Files.Dir + ".away"
	if err := os.Rename(k.Files.Dir, away); err != nil {
		t.Fatal(err)
	}
	if err := k.Ready(ctx); !errors.Is(err, ErrFolderGone) {
		t.Errorf("without the folder: %v", err)
	}
	if err := os.MkdirAll(k.Files.Dir, 0o700); err != nil { // an empty one in its place, like a missing mount
		t.Fatal(err)
	}
	if _, err := k.Sweep(ctx); err != nil || len(r.forgot) != 0 || !errors.Is(k.Ready(ctx), ErrFolderGone) {
		t.Errorf("an empty folder: forgot %q, %v", r.forgot, err)
	}
	if err := errors.Join(os.Remove(k.Files.Dir), os.Rename(away, k.Files.Dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Sweep(ctx); err != nil || !slices.Equal(r.forgot, []string{"sav_00000000000000bb"}) || k.Ready(ctx) != nil {
		t.Errorf("it is back, one file is lost: forgot %q, %v", r.forgot, err)
	}
}
