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
	ready := func(want error) {
		t.Helper()
		text := ""
		if want != nil {
			text = want.Error()
		}
		if problem, err := k.Ready(ctx); err != nil || problem != text {
			t.Errorf("ready: %q, %v, want %q", problem, err, text)
		}
	}
	if ready(nil); t.Failed() {
		t.Fatal("a new server")
	}
	r.kept = []string{"sav_00000000000000aa", "sav_00000000000000bb"}
	if err := os.WriteFile(filepath.Join(k.Files.Dir, "sav_00000000000000aa.save"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	away := k.Files.Dir + ".away"
	if err := os.Rename(k.Files.Dir, away); err != nil {
		t.Fatal(err)
	}
	ready(ErrFolderGone)
	if err := os.MkdirAll(k.Files.Dir, 0o700); err != nil { // an empty one in its place, like a missing mount
		t.Fatal(err)
	}
	if _, err := k.Sweep(ctx); err != nil || len(r.forgot) != 0 {
		t.Errorf("an empty folder: forgot %q, %v", r.forgot, err)
	}
	ready(ErrFolderGone)
	if err := errors.Join(os.Remove(k.Files.Dir), os.Rename(away, k.Files.Dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Sweep(ctx); err != nil || !slices.Equal(r.forgot, []string{"sav_00000000000000bb"}) {
		t.Errorf("it is back, one file is lost: forgot %q, %v", r.forgot, err)
	}
	ready(nil)
}
