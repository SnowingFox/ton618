package savestore

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

// rows is the database for one thread.
type rows struct {
	begun, kept []db.CloudSave
	beginErr    error
	keep        func(s db.CloudSave) error
	replaces    []string
	dropped     []string
	isKept      bool // the drop finds a kept one
}

func (r *rows) BeginCloudSaveCopy(_ context.Context, id string, _ db.CloudSandboxRow, bytes, _ int64, _ time.Duration) (db.CloudSave, error) {
	s := db.CloudSave{ID: id, Bytes: bytes}
	if r.beginErr == nil {
		r.begun = append(r.begun, s)
	}
	return s, r.beginErr
}

func (r *rows) KeepCloudSave(_ context.Context, s db.CloudSave) ([]string, error) {
	if r.keep != nil {
		if err := r.keep(s); err != nil {
			return nil, err
		}
	}
	r.kept = append(r.kept, s)
	return r.replaces, nil
}

func (r *rows) DropCloudSaveCopy(_ context.Context, id string) (bool, error) {
	r.dropped = append(r.dropped, id)
	return !r.isKept, nil
}

func (r *rows) CloudSaveIDs(context.Context) (map[string]bool, error) { return nil, nil }

func newKeeper(t *testing.T, r *rows) (*Keeper, string) {
	t.Helper()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "report.csv"), []byte("a,b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewKeeper(r, Files{Dir: filepath.Join(t.TempDir(), "saves"), Free: plenty}, savedwork.Limits{Bytes: 1 << 20, FileBytes: 1 << 19}, 1<<30, time.Minute), work
}

func from(work string) func(context.Context, io.Writer) error {
	return func(ctx context.Context, w io.Writer) error {
		inv, err := savedwork.TakeInventory(ctx, work)
		if err != nil {
			return err
		}
		return savedwork.WriteSave(ctx, work, inv, savedwork.Limits{Bytes: 1 << 20, FileBytes: 1 << 19}, w)
	}
}

func TestKeepingASave(t *testing.T) {
	r := &rows{replaces: []string{"sav_00000000000000aa"}}
	k, work := newKeeper(t, r)
	if err := errors.Join(os.MkdirAll(k.Files.Dir, 0o700), os.WriteFile(filepath.Join(k.Files.Dir, "sav_00000000000000aa.save"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	r.keep = func(s db.CloudSave) error { // only now, after the check, it may count
		if _, err := os.Stat(filepath.Join(k.Files.Dir, s.ID+".save")); err != nil {
			t.Error("the row before the file")
		}
		return nil
	}
	s, err := k.Keep(context.Background(), db.CloudSandboxRow{}, from(work))
	if err != nil || !s.Kept || !s.Complete || len(r.kept) != 1 || r.kept[0].SHA256 != s.SHA256 || s.Bytes >= r.begun[0].Bytes {
		t.Fatalf("%+v, %v", s, err)
	}
	if got := names(t, k.Files.Dir); !slices.Equal(got, []string{s.ID + ".save"}) {
		t.Errorf("files %q", got)
	}
	if err := os.WriteFile(filepath.Join(work, ".env"), []byte("A=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = k.Keep(context.Background(), db.CloudSandboxRow{}, from(work)); err != nil || s.Complete || !slices.Equal(s.Report.NotSaved, []string{".env"}) {
		t.Errorf("with a secret file: %+v, %v", s, err)
	}
}

func TestASaveThatIsNotKept(t *testing.T) {
	lost := errors.New("connection lost")
	for name, tc := range map[string]struct {
		spoil func(k *Keeper, r *rows)
		write func(ctx context.Context, w io.Writer) error
		want  error
		files int
	}{
		"no room for it":            {spoil: func(_ *Keeper, r *rows) { r.beginErr = db.ErrCloudSavesFull }, want: db.ErrCloudSavesFull},
		"the sandbox stops sending": {write: func(_ context.Context, w io.Writer) error { _, _ = io.WriteString(w, "half"); return lost }, want: lost},
		"it sends something else": {write: func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, strings.Repeat("no save", 100))
			return err
		}},
		"it sends too much": {spoil: func(k *Keeper, _ *rows) { k.Limit.Bytes = 3 }, want: savedwork.ErrSaveTooLarge},
		"too little free space to check it": {spoil: func(k *Keeper, _ *rows) {
			n := 0
			k.Files.MinFree = 1
			k.Files.Free = func(string) (int64, error) { n++; return map[bool]int64{true: 1 << 40, false: 1000}[n < 3], nil }
		}, want: ErrNoSpace},
		"the sandbox was used meanwhile":      {spoil: func(_ *Keeper, r *rows) { r.keep = func(db.CloudSave) error { return db.ErrCloudSaveLate } }, want: db.ErrCloudSaveLate},
		"the answer was lost, and it is kept": {spoil: func(_ *Keeper, r *rows) { r.isKept, r.keep = true, func(db.CloudSave) error { return lost } }, want: lost, files: 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := &rows{}
			k, work := newKeeper(t, r)
			if tc.spoil != nil {
				tc.spoil(k, r)
			}
			if tc.write == nil {
				tc.write = from(work)
			}
			s, err := k.Keep(context.Background(), db.CloudSandboxRow{}, tc.write)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || s.ID != "" || len(r.kept) != 0 || len(r.dropped) != len(r.begun) {
				t.Errorf("%+v, %v, %d dropped of %d", s, err, len(r.dropped), len(r.begun))
			}
			if got := names(t, k.Files.Dir); len(got) != tc.files {
				t.Errorf("files %q", got)
			}
		})
	}
}

// The check needs room on the disk and in the memory, so a second one waits, and its caller can give up.
func TestOneSaveAtATime(t *testing.T) {
	r := &rows{}
	k, work := newKeeper(t, r)
	inside, goOn, ended := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := k.Keep(context.Background(), db.CloudSandboxRow{}, func(ctx context.Context, w io.Writer) error {
			close(inside)
			<-goOn
			return from(work)(ctx, w)
		})
		ended <- err
	}()
	<-inside
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := k.Keep(ctx, db.CloudSandboxRow{}, from(work)); !errors.Is(err, context.DeadlineExceeded) || len(r.begun) != 1 {
		t.Errorf("a second one: %v, %d begun", err, len(r.begun))
	}
	close(goOn)
	if err := <-ended; err != nil || len(r.kept) != 1 {
		t.Errorf("the first one: %v", err)
	}
}
