package savestore

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

// Rows are the saves in the database (db.DB).
type Rows interface {
	BeginCloudSaveCopy(ctx context.Context, id string, r db.CloudSandboxRow, bytes, all int64, takes time.Duration) (db.CloudSave, error)
	StageCloudSave(ctx context.Context, s db.CloudSave) error
	DropCloudSaveCopy(ctx context.Context, id string) (gone bool, err error)
	CloudSavesTaken(ctx context.Context) (int64, error)
	KeptCloudSaves(ctx context.Context) ([]string, error)
	CloudSaves(ctx context.Context, sandboxID string) ([]db.CloudSave, error)
	ForgetCloudSaves(ctx context.Context, ids []string) error
	CloudSaveIDs(ctx context.Context) (map[string]bool, error)
}

// Keeper stores saves. One Keeper checks one save at a time: a check needs room on the disk and in the memory.
type Keeper struct {
	Rows  Rows
	Files Files
	Limit savedwork.Limits // of one save
	All   int64            // of all saves together
	Takes time.Duration    // how long an attempt may take

	one   chan struct{}
	reads chan struct{} // WriteZip
}

// NewKeeper returns a Keeper.
func NewKeeper(rows Rows, files Files, limit savedwork.Limits, all int64, takes time.Duration) *Keeper {
	return &Keeper{Rows: rows, Files: files, Limit: limit, All: all, Takes: takes, one: make(chan struct{}, 1), reads: make(chan struct{}, 2)}
}

// Ready says why no save can be stored now, before a sandbox is started for one.
func (k *Keeper) Ready(ctx context.Context) (problem string, err error) {
	err = k.ready(ctx)
	for _, known := range []error{ErrFolderGone, ErrNoSpace, db.ErrCloudSavesFull} { // texts of ours, with nothing of a person in them
		if errors.Is(err, known) {
			return known.Error(), nil
		}
	}
	return "", err
}

func (k *Keeper) ready(ctx context.Context) error {
	if err := k.takeFolder(ctx); err != nil {
		return err
	}
	if err := k.Files.room(k.Limit.Packed() + k.Limit.Bytes); err != nil { // the file, and beside it what the check unpacks
		return err
	}
	taken, err := k.Rows.CloudSavesTaken(ctx)
	if err == nil && taken+k.Limit.Packed() > k.All {
		err = db.ErrCloudSavesFull
	}
	return err
}

// Work is a sandbox's workspace as the server reaches it.
type Work interface {
	Look(ctx context.Context) (savedwork.Inventory, error)
	Send(ctx context.Context, w io.Writer) error
}

// ErrChanged: the save doesn't have what the server saw before and after it.
var ErrChanged = errors.New("the work changed while it was being saved")

// look returns only the digest: a list can be large, and there are two of them.
func look(ctx context.Context, work Work) (string, error) {
	inv, err := work.Look(ctx)
	if err != nil {
		return "", err
	}
	return inv.Digest()
}

// Stage stores the work of the sandbox r, whose operation the caller holds, reads it back from the disk and brings it back
// once. It looks at the work itself before and after: a save can bring back all that it lists, and still list too little. Only
// when all three are the same it is staged. It becomes the thread's save with the pause that the caller confirms next
// (db.PauseWithCloudSave), and until then the former one stays. After any error there is nothing new. When the first look finds
// what the newest kept save has, that one is returned (Unchanged), and nothing is sent.
func (k *Keeper) Stage(ctx context.Context, r db.CloudSandboxRow, work Work) (out db.CloudSave, err error) {
	select {
	case k.one <- struct{}{}:
		defer func() { <-k.one }()
	case <-ctx.Done():
		return out, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, k.Takes)
	defer cancel()
	out, err = k.Rows.BeginCloudSaveCopy(ctx, "sav_"+randomName(), r, k.Limit.Packed(), k.All, k.Takes+3*time.Minute) // with the pause that makes it count
	if err != nil {
		return db.CloudSave{}, err
	}
	id := out.ID
	defer func() {
		if err == nil {
			return
		}
		out = db.CloudSave{}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		// A lost answer can hide that it is staged: its file stays then. What nobody knows any more, the sweep finds.
		if gone, _ := k.Rows.DropCloudSaveCopy(cctx, id); gone {
			_ = k.Files.Remove(id)
		}
	}()
	before, err := look(ctx, work)
	if err != nil {
		return out, err
	}
	if same, ok := k.unchanged(ctx, r, out, before); ok {
		if gone, derr := k.Rows.DropCloudSaveCopy(ctx, id); derr != nil || !gone {
			return out, errors.Join(errors.New("give the room for a save back"), derr)
		}
		return same, nil
	}
	in, pw := io.Pipe()
	go func() { pw.CloseWithError(work.Send(ctx, pw)) }()
	out.Bytes, out.SHA256, err = k.Files.Store(ctx, id, in, k.Limit.Packed())
	_ = in.CloseWithError(errors.New("nobody reads it any more"))
	if err != nil {
		return out, err
	}
	after, err := look(ctx, work)
	if err != nil {
		return out, err
	}
	if before != after {
		return out, ErrChanged
	}
	proof, err := k.Files.Check(ctx, id, out.Bytes, out.SHA256, k.Limit)
	if err != nil {
		return out, err
	}
	if proof.Digest != before {
		return out, ErrChanged
	}
	out.Digest, out.Complete, out.Report = before, proof.Complete, db.CloudSaveReport{NotSaved: proof.NotSaved, Emptied: proof.Emptied, Doubts: proof.Doubts, Installed: proof.Installed}
	return out, k.Rows.StageCloudSave(ctx, out)
}

// unchanged returns the newest kept save of the sandbox r when it still has all that a look has found: the same list without a
// doubt, the same threads, and its file as it was stored. now is the attempt that isn't needed then.
func (k *Keeper) unchanged(ctx context.Context, r db.CloudSandboxRow, now db.CloudSave, digest string) (db.CloudSave, bool) {
	kept, err := k.Rows.CloudSaves(ctx, r.ID)
	if err != nil || len(kept) == 0 || kept[0].Digest != digest || digest == "" || len(kept[0].Report.Doubts) > 0 || !slices.Equal(kept[0].Threads, now.Threads) {
		return db.CloudSave{}, false
	}
	same := kept[0]
	file, err := k.Files.Open(same.ID, same.Bytes, same.SHA256)
	if err != nil {
		return db.CloudSave{}, false
	}
	defer file.Close()
	if _, err := io.Copy(io.Discard, file); err != nil {
		return db.CloudSave{}, false
	}
	same.Use, same.Op, same.Unchanged = now.Use, now.Op, true
	return same, true
}

// Forget deletes the files of saves that a newer one has replaced. What it misses, the sweep finds.
func (k *Keeper) Forget(ids []string) {
	for _, id := range ids {
		_ = k.Files.Remove(id)
	}
}

// Sweep deletes files that belong to no save any more, and forgets saves whose files are lost. Without its mark the folder is
// another one, and nothing is decided.
func (k *Keeper) Sweep(ctx context.Context) (int, error) {
	if there, err := k.Files.marked(); err != nil || !there {
		return 0, err
	}
	if err := k.forgetLost(ctx); err != nil {
		return 0, err
	}
	return k.Files.Sweep(time.Now(), func() (map[string]bool, error) { return k.Rows.CloudSaveIDs(ctx) })
}

func randomName() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", b)
}
