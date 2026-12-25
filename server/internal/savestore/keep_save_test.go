package savestore

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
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
	begun, staged []db.CloudSave
	beginErr      error
	stage         func(s db.CloudSave) error
	dropped       []string
	isStaged      bool // the drop finds a staged one
	kept, forgot  []string
	has           []db.CloudSave // the kept ones of the sandbox
}

func (r *rows) BeginCloudSaveCopy(_ context.Context, id string, _ db.CloudSandboxRow, bytes, _ int64, _ time.Duration) (db.CloudSave, error) {
	s := db.CloudSave{ID: id, Bytes: bytes}
	if r.beginErr == nil {
		r.begun = append(r.begun, s)
	}
	return s, r.beginErr
}

func (r *rows) StageCloudSave(_ context.Context, s db.CloudSave) error {
	if r.stage != nil {
		if err := r.stage(s); err != nil {
			return err
		}
	}
	r.staged = append(r.staged, s)
	return nil
}

func (r *rows) DropCloudSaveCopy(_ context.Context, id string) (bool, error) {
	r.dropped = append(r.dropped, id)
	return !r.isStaged, nil
}

func (r *rows) KeptCloudSaves(context.Context) ([]string, error) { return r.kept, nil }
func (r *rows) CloudSaves(context.Context, string) ([]db.CloudSave, error) {
	return r.has, nil
}
func (r *rows) ForgetCloudSaves(_ context.Context, ids []string) error {
	r.forgot = append(r.forgot, ids...)
	return nil
}

func (r *rows) CloudSavesTaken(context.Context) (int64, error) { return 0, nil }

func (r *rows) CloudSaveIDs(context.Context) (map[string]bool, error) { return nil, nil }

func newKeeper(t *testing.T, r *rows) (*Keeper, string) {
	t.Helper()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "report.csv"), []byte("a,b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewKeeper(r, Files{Dir: filepath.Join(t.TempDir(), "saves"), Free: plenty}, savedwork.Limits{Bytes: 1 << 20, FileBytes: 1 << 19}, 1<<30, time.Minute), work
}

// box is a sandbox with its workspace at dir. send takes the place of a normal save.
type box struct {
	dir   string
	looks int
	look  func(n int) error // before the n-th look
	send  func(ctx context.Context, w io.Writer) error
}

func (b *box) Look(ctx context.Context) (savedwork.Inventory, error) {
	if b.looks++; b.look != nil {
		if err := b.look(b.looks); err != nil {
			return savedwork.Inventory{}, err
		}
	}
	return savedwork.TakeInventory(ctx, b.dir)
}

func (b *box) Send(ctx context.Context, w io.Writer) error {
	if b.send != nil {
		return b.send(ctx, w)
	}
	inv, err := savedwork.TakeInventory(ctx, b.dir)
	if err != nil {
		return err
	}
	return savedwork.WriteSave(ctx, b.dir, inv, savedwork.Limits{Bytes: 1 << 20, FileBytes: 1 << 19}, w)
}

func from(work string) *box { return &box{dir: work} }

func TestKeepingASave(t *testing.T) {
	r := &rows{}
	k, work := newKeeper(t, r)
	if err := errors.Join(os.MkdirAll(k.Files.Dir, 0o700), os.WriteFile(filepath.Join(k.Files.Dir, "sav_00000000000000aa.save"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	r.stage = func(s db.CloudSave) error { // only now, after the check, it may count
		if _, err := os.Stat(filepath.Join(k.Files.Dir, s.ID+".save")); err != nil {
			t.Error("the row before the file")
		}
		return nil
	}
	s, err := k.Stage(context.Background(), db.CloudSandboxRow{}, from(work))
	if err != nil || s.Kept || !s.Complete || len(r.staged) != 1 || r.staged[0].SHA256 != s.SHA256 || s.Bytes >= r.begun[0].Bytes {
		t.Fatalf("%+v, %v", s, err)
	}
	if got := names(t, k.Files.Dir); !slices.Equal(got, []string{"sav_00000000000000aa.save", s.ID + ".save"}) {
		t.Errorf("before the pause: files %q", got)
	}
	if k.Forget([]string{"sav_00000000000000aa"}); !slices.Equal(names(t, k.Files.Dir), []string{s.ID + ".save"}) {
		t.Errorf("after it: files %q", names(t, k.Files.Dir))
	}
	if err := os.WriteFile(filepath.Join(work, ".env"), []byte("A=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = k.Stage(context.Background(), db.CloudSandboxRow{}, from(work)); err != nil || s.Complete || !slices.Equal(s.Report.NotSaved, []string{".env"}) {
		t.Errorf("with a secret file: %+v, %v", s, err)
	}
	for _, args := range [][]string{{"init", "-q", "app"}, {"-C", "app", "commit", "-q", "--allow-empty", "-m", "one"}, {"-C", "app", "add", "-f", ".env"}, {"-C", "app", "commit", "-q", "-m", "two"}} {
		if args[len(args)-1] == ".env" {
			if err := os.WriteFile(filepath.Join(work, "app/.env"), []byte("B=2"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Dir = work
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if s, err = k.Stage(context.Background(), db.CloudSandboxRow{}, from(work)); err != nil || s.Complete || !slices.Equal(s.Report.Emptied, []string{".env in app"}) || !slices.Equal(s.Report.NotSaved, []string{".env", "app/.env"}) {
		t.Errorf("with one in the commits: %+v, %v", s, err)
	}
}

// The kept save still has everything: nothing is sent, and its room is given back. Anything that could be new makes a new one.
func TestAnUnchangedDiskNeedsNoNewSave(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(t *testing.T, k *Keeper, r *rows, work string)
		same   bool
	}{
		"nothing": {func(*testing.T, *Keeper, *rows, string) {}, true},
		"a file": {func(t *testing.T, _ *Keeper, _ *rows, work string) {
			if err := os.WriteFile(filepath.Join(work, "report.csv"), []byte("a,c\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, false},
		"the stored file is damaged": {func(t *testing.T, k *Keeper, r *rows, _ string) {
			p := filepath.Join(k.Files.Dir, r.has[0].ID+".save")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			b[len(b)/2] ^= 1
			if err := errors.Join(os.Chmod(p, 0o600), os.WriteFile(p, b, 0o600)); err != nil {
				t.Fatal(err)
			}
		}, false},
		"the stored file is gone":           {func(_ *testing.T, k *Keeper, r *rows, _ string) { _ = k.Files.Remove(r.has[0].ID) }, false},
		"somebody else worked on it":        {func(_ *testing.T, _ *Keeper, r *rows, _ string) { r.has[0].Threads = []string{"another"} }, false},
		"the list was in doubt":             {func(_ *testing.T, _ *Keeper, r *rows, _ string) { r.has[0].Report.Doubts = []string{"x"} }, false},
		"a save from before the list's sum": {func(_ *testing.T, _ *Keeper, r *rows, _ string) { r.has[0].Digest = "" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := &rows{}
			k, work := newKeeper(t, r)
			first, err := k.Stage(ctx, db.CloudSandboxRow{}, from(work))
			if err != nil || first.Unchanged || first.Digest == "" {
				t.Fatal(first, err)
			}
			first.Kept = true
			r.has, r.staged, r.dropped = []db.CloudSave{first}, nil, nil
			tc.change(t, k, r, work)
			b, sent := from(work), 0
			b.send = func(ctx context.Context, w io.Writer) error {
				sent++
				return from(work).Send(ctx, w)
			}
			got, err := k.Stage(ctx, db.CloudSandboxRow{}, b)
			if err != nil || got.Unchanged != tc.same || (got.ID == first.ID) != tc.same || (sent == 0) != tc.same || (len(r.staged) == 0) != tc.same || (len(r.dropped) == 1) != tc.same {
				t.Errorf("unchanged %v, the same save %v, sent %d times, %d staged, %d dropped: %v", got.Unchanged, got.ID == first.ID, sent, len(r.staged), len(r.dropped), err)
			}
		})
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
		"the sandbox was used meanwhile":        {spoil: func(_ *Keeper, r *rows) { r.stage = func(db.CloudSave) error { return db.ErrCloudSaveLate } }, want: db.ErrCloudSaveLate},
		"the answer was lost, and it is staged": {spoil: func(_ *Keeper, r *rows) { r.isStaged, r.stage = true, func(db.CloudSave) error { return lost } }, want: lost, files: 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := &rows{}
			k, work := newKeeper(t, r)
			if tc.spoil != nil {
				tc.spoil(k, r)
			}
			b := from(work)
			b.send = tc.write
			s, err := k.Stage(context.Background(), db.CloudSandboxRow{}, b)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || s.ID != "" || len(r.staged) != 0 || len(r.dropped) != len(r.begun) {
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
		b := from(work)
		b.send = func(ctx context.Context, w io.Writer) error {
			close(inside)
			<-goOn
			return from(work).Send(ctx, w)
		}
		_, err := k.Stage(context.Background(), db.CloudSandboxRow{}, b)
		ended <- err
	}()
	<-inside
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := k.Stage(ctx, db.CloudSandboxRow{}, from(work)); !errors.Is(err, context.DeadlineExceeded) || len(r.begun) != 1 {
		t.Errorf("a second one: %v, %d begun", err, len(r.begun))
	}
	close(goOn)
	if err := <-ended; err != nil || len(r.staged) != 1 {
		t.Errorf("the first one: %v", err)
	}
}

// A save brings back all that it lists. Whether it lists everything, only a look of the server's own can tell (TH-2784).
func TestASaveIsBoundToWhatTheServerSaw(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, b *box){
		"a file is away only while the save is made": func(t *testing.T, b *box) {
			here, away := filepath.Join(b.dir, "report.csv"), filepath.Join(t.TempDir(), "r")
			b.send = func(ctx context.Context, w io.Writer) error {
				if err := os.Rename(here, away); err != nil {
					return err
				}
				err := from(b.dir).Send(ctx, w)
				return errors.Join(err, os.Rename(away, here))
			}
		},
		"the save is of another folder": func(t *testing.T, b *box) { b.send = from(t.TempDir()).Send },
		"it changed after the save": func(t *testing.T, b *box) {
			b.look = func(n int) error {
				if n == 2 {
					return os.Rename(filepath.Join(b.dir, "report.csv"), filepath.Join(b.dir, "other.csv"))
				}
				return nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := &rows{}
			k, work := newKeeper(t, r)
			if err := errors.Join(os.MkdirAll(k.Files.Dir, 0o700), os.WriteFile(filepath.Join(k.Files.Dir, "sav_00000000000000aa.save"), nil, 0o600)); err != nil {
				t.Fatal(err)
			}
			b := from(work)
			change(t, b)
			if s, err := k.Stage(context.Background(), db.CloudSandboxRow{}, b); !errors.Is(err, ErrChanged) || len(r.staged) != 0 {
				t.Errorf("%+v, %v", s, err)
			}
			if got := names(t, k.Files.Dir); !slices.Equal(got, []string{"sav_00000000000000aa.save"}) {
				t.Errorf("files %q, want only the former save", got)
			}
		})
	}
	gone := errors.New("the agent is away")
	for n := 1; n <= 2; n++ {
		r := &rows{}
		k, work := newKeeper(t, r)
		b := from(work)
		b.look = func(i int) error {
			if i == n {
				return gone
			}
			return nil
		}
		if _, err := k.Stage(context.Background(), db.CloudSandboxRow{}, b); !errors.Is(err, gone) || len(r.staged) != 0 {
			t.Errorf("without look %d: %v", n, err)
		}
	}
}
