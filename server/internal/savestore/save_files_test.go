package savestore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

const id = "sav_0123456789abcdef"

func plenty(string) (int64, error) { return 1 << 50, nil }

func names(t *testing.T, dir string) (out []string) {
	t.Helper()
	found, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, d := range found {
		out = append(out, d.Name())
	}
	return out
}

func TestStoringASaveFile(t *testing.T) {
	ctx := context.Background()
	f := Files{Dir: filepath.Join(t.TempDir(), "saves"), Free: plenty}
	size, sum, err := f.Store(ctx, id, strings.NewReader("12345"), 5)
	if err != nil || size != 5 || !slices.Equal(names(t, f.Dir), []string{id + ".save"}) {
		t.Fatalf("%d, %v, %q", size, err, names(t, f.Dir))
	}
	st, _ := os.Stat(filepath.Join(f.Dir, id+".save"))
	folder, _ := os.Stat(f.Dir)
	if st.Mode().Perm() != 0o600 || folder.Mode().Perm() != 0o700 {
		t.Errorf("others can read it: %v in %v", st.Mode(), folder.Mode())
	}
	read := func(size int64, sum string) (string, error) {
		in, err := f.Open(id, size, sum)
		if err != nil {
			return "", err
		}
		defer in.Close()
		b, err := io.ReadAll(in)
		return string(b), err
	}
	if got, err := read(size, sum); err != nil || got != "12345" {
		t.Errorf("%q, %v", got, err)
	}
	for what, change := range map[string]string{"another byte": "12346", "a shorter one": "1234", "a longer one": "123456"} {
		if err := os.WriteFile(filepath.Join(f.Dir, id+".save"), []byte(change), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := read(size, sum); !errors.Is(err, errChanged) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, bad := range []string{"", "../x", "sav_../../etc", "sav_ABC", id + "/x"} {
		if _, _, err := f.Store(ctx, bad, strings.NewReader("x"), 5); err == nil {
			t.Errorf("a file named %q", bad)
		}
	}
	if err := errors.Join(f.Remove(id), f.Remove(id)); err != nil || len(names(t, f.Dir)) != 0 {
		t.Errorf("removed twice: %v, %q", err, names(t, f.Dir))
	}
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// After any failure nothing is left, and nothing looks like a save.
func TestASaveFileThatCannotBeStored(t *testing.T) {
	lost := errors.New("connection lost")
	looks := 0
	for name, tc := range map[string]struct {
		in   io.Reader
		free func(string) (int64, error)
		want error
	}{
		"larger than it may be":          {strings.NewReader("123456"), plenty, savedwork.ErrSaveTooLarge},
		"cut on its way":                 {io.MultiReader(strings.NewReader("12"), failing{lost}), plenty, lost},
		"too little room":                {strings.NewReader("1"), func(string) (int64, error) { return 104, nil }, ErrNoSpace},
		"nobody knows the free space":    {strings.NewReader("1"), func(string) (int64, error) { return 0, lost }, lost},
		"somebody else fills the disk":   {strings.NewReader("12"), func(string) (int64, error) { looks++; return int64(200 / looks), nil }, nil},
		"the disk is full in the middle": {strings.NewReader("12"), func(string) (int64, error) { looks++; return map[bool]int64{true: 200, false: 99}[looks%2 == 1], nil }, ErrNoSpace},
	} {
		looks = 0
		f := Files{Dir: t.TempDir(), MinFree: 100, Free: tc.free}
		_, _, err := f.Store(context.Background(), id, tc.in, 5)
		if tc.want == nil {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if !errors.Is(err, tc.want) || len(names(t, f.Dir)) != 0 {
			t.Errorf("%s: %v, left %q", name, err, names(t, f.Dir))
		}
	}
	f := Files{Dir: t.TempDir(), MinFree: 100, Free: func(string) (int64, error) { return 105, nil }}
	if _, _, err := f.Store(context.Background(), id, bytes.NewReader(nil), 5); err != nil {
		t.Errorf("exactly enough room: %v", err)
	}
	if n, err := freeSpace(t.TempDir()); err != nil || n <= 0 {
		t.Errorf("the real disk: %d, %v", n, err)
	}
}

func TestTheSweepOfSaveFiles(t *testing.T) {
	f, old := Files{Dir: t.TempDir()}, time.Now().Add(-2*leftFor)
	other := "sav_ffffffffffffffff"
	for name, at := range map[string]time.Time{id + ".save": old, other + ".save": time.Now(), other + ".save.part": time.Now(), id + ".save.part": old, "notes.txt": old, "sav_x.txt": old} {
		p := filepath.Join(f.Dir, name)
		if err := errors.Join(os.WriteFile(p, []byte("x"), 0o600), os.Chtimes(p, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	for name, at := range map[string]time.Time{"check-1": old, "check-2": time.Now()} {
		p := filepath.Join(f.Dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Join(p, "locked"), 0o700), os.WriteFile(filepath.Join(p, "locked/a"), nil, 0o600), os.Chmod(filepath.Join(p, "locked"), 0o500), os.Chtimes(p, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(f.Dir, "check-2/locked"), 0o700) })
	if _, err := f.Sweep(time.Now(), func() (map[string]bool, error) { return nil, errors.New("the database is away") }); err == nil || len(names(t, f.Dir)) != 8 {
		t.Errorf("without an answer it deleted: %v, %q", err, names(t, f.Dir))
	}
	n, err := f.Sweep(time.Now(), func() (map[string]bool, error) { return map[string]bool{id: true}, nil })
	if want := []string{"check-2", "notes.txt", id + ".save", id + ".save.part", "sav_x.txt"}; err != nil || n != 3 || !slices.Equal(names(t, f.Dir), want) {
		t.Errorf("%d, %v, left %q, want %q", n, err, names(t, f.Dir), want)
	}
	if n, err := (Files{Dir: filepath.Join(f.Dir, "none")}).Sweep(time.Now(), nil); n != 0 || err != nil {
		t.Errorf("no folder yet: %d, %v", n, err)
	}
}
