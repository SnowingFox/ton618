package savestore

import (
	"context"
	"io"
	"os"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

// Has reports whether the file of a save is there. After a restore of the server from its backup the rows are, and the files
// are not.
func (k *Keeper) Has(s db.CloudSave) bool {
	p, err := k.Files.path(s.ID)
	if err != nil {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Size() == s.Bytes
}

// WriteZip writes a save as a ZIP file while it reads it. After an error what was written is no whole ZIP. Two at a time: the
// list of a large workspace takes memory.
func (k *Keeper) WriteZip(ctx context.Context, s db.CloudSave, w io.Writer) error {
	select {
	case k.reads <- struct{}{}:
		defer func() { <-k.reads }()
	case <-ctx.Done():
		return ctx.Err()
	}
	in, err := k.Files.Open(s.ID, s.Bytes, s.SHA256)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := k.Files.room(k.Limit.Bytes); err != nil { // for Git's own state
		return err
	}
	return savedwork.ZipSave(ctx, in, k.Files.Dir, k.Limit, w)
}
