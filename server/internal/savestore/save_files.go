// Package savestore keeps the checked saves of cloud sandboxes on the server (TON-362). It is apart from savedwork, which also
// runs in the sandboxes and knows no database.
package savestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

// Files is the folder where the server keeps its saves, one file each. It is a folder of its own, because the backup leaves
// it out: every save is there once.
type Files struct {
	Dir     string
	MinFree int64                           // below that much free space nothing new is stored
	Free    func(dir string) (int64, error) // nil: ask the disk
}

// errChanged: the file is not the one that was stored.
var errChanged = errors.New("the stored save has changed")

// ErrNoSpace: the server's disk is too full for another save.
var ErrNoSpace = errors.New("the server has too little free space for another save")

var saveID = regexp.MustCompile(`^sav_[a-z0-9]{8,64}$`)

func freeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil // what is free for this user, not for root
}

func (f Files) path(id string) (string, error) {
	if !saveID.MatchString(id) {
		return "", errors.New("no name of a save")
	}
	return filepath.Join(f.Dir, id+".save"), nil
}

// room fails when less than MinFree would be left after that many more bytes.
func (f Files) room(bytes int64) error {
	free := f.Free
	if free == nil {
		free = freeSpace
	}
	n, err := free(f.Dir)
	if err != nil {
		return fmt.Errorf("look for free space: %w", err) // not known is not enough
	}
	if n-bytes < f.MinFree {
		return ErrNoSpace
	}
	return nil
}

// roomEvery is how much is written between two looks at the free space: others write to the same disk.
const roomEvery = 16 << 20

// Store writes a save of at most limit bytes to the disk as it comes, never into memory, and returns its size and checksum.
// A file is there under its name only when all of it is on the disk.
func (f Files) Store(ctx context.Context, id string, in io.Reader, limit int64) (size int64, sum string, err error) {
	p, err := f.path(id)
	if err != nil {
		return 0, "", err
	}
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return 0, "", err
	}
	if err := f.room(limit); err != nil {
		return 0, "", err
	}
	out, err := os.OpenFile(p+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", err
	}
	defer func() {
		_ = out.Close()
		if err != nil {
			_ = os.Remove(p + ".part")
		}
	}()
	h := sha256.New()
	for {
		if ctx.Err() != nil {
			return 0, "", ctx.Err()
		}
		n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, min(roomEvery, limit+1-size)))
		if size += n; err != nil {
			return 0, "", err
		}
		if size > limit {
			return 0, "", savedwork.ErrSaveTooLarge
		}
		if n == 0 {
			break
		}
		if err := f.room(0); err != nil {
			return 0, "", err
		}
	}
	if err := errors.Join(out.Sync(), out.Close()); err != nil {
		return 0, "", err
	}
	if err := os.Rename(p+".part", p); err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(h.Sum(nil)), syncFolder(f.Dir)
}

func syncFolder(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// Open reads a save. The last read fails when the file isn't the one that was stored.
func (f Files) Open(id string, size int64, sum string) (io.ReadCloser, error) {
	p, err := f.path(id)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return &checkedFile{f: file, h: sha256.New(), left: size, sum: sum}, nil
}

type checkedFile struct {
	f *os.File
	h interface {
		io.Writer
		Sum([]byte) []byte
	}
	left int64
	sum  string
}

func (c *checkedFile) Close() error { return c.f.Close() }

func (c *checkedFile) Read(b []byte) (int, error) {
	n, err := c.f.Read(b)
	_, _ = c.h.Write(b[:n])
	if c.left -= int64(n); err == io.EOF && (c.left != 0 || hex.EncodeToString(c.h.Sum(nil)) != c.sum) {
		return n, errChanged
	}
	return n, err
}

// Check reads the stored file back from the disk, all of it, and brings the save back once (CheckSave).
func (f Files) Check(ctx context.Context, id string, size int64, sum string, limit savedwork.Limits) (savedwork.Proof, error) {
	in, err := f.Open(id, size, sum)
	if err != nil {
		return savedwork.Proof{}, err
	}
	defer in.Close()
	if err := f.room(limit.Bytes); err != nil { // it is unpacked beside the saves, not in the memory
		return savedwork.Proof{}, err
	}
	proof, err := savedwork.CheckSave(ctx, in, f.Dir, limit)
	if err != nil {
		return savedwork.Proof{}, err
	}
	if _, err := io.Copy(io.Discard, in); err != nil {
		return savedwork.Proof{}, err
	}
	return proof, nil
}

func (f Files) Remove(id string) error {
	p, err := f.path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// leftFor is how old a folder of a check has to be before it goes. No check takes that long.
const leftFor = time.Hour

// Sweep deletes what no row knows any more: files of deleted threads, and what a server that died has left. A save has its row
// before its file, so list is asked only after the files were found.
func (f Files) Sweep(now time.Time, list func() (map[string]bool, error)) (int, error) {
	found, err := os.ReadDir(f.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	known, err := list()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range found {
		name := d.Name()
		id, isSave := cutSuffix(name, ".save")
		if !isSave {
			id, isSave = cutSuffix(name, ".save.part")
		}
		isCheck, _ := filepath.Match("check-*", name)
		st, err := d.Info()
		if err != nil || isSave && known[id] || !isSave && (!isCheck || now.Sub(st.ModTime()) < leftFor) {
			continue // what isn't ours stays
		}
		if d.IsDir() {
			savedwork.RemoveRestored(filepath.Join(f.Dir, name))
		} else if err := os.Remove(filepath.Join(f.Dir, name)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func cutSuffix(name, suffix string) (string, bool) {
	if len(name) <= len(suffix) || name[len(name)-len(suffix):] != suffix {
		return "", false
	}
	return name[:len(name)-len(suffix)], saveID.MatchString(name[:len(name)-len(suffix)])
}
