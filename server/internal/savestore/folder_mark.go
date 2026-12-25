package savestore

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// folderMark is a file in the folder for saves. It says that this is the folder that the database speaks of. When the folder is
// gone, for a moment or for good, nobody can tell which: then nothing is stored and no save is given up. An operator who knows
// that the files are lost makes this file by hand, and the saves without a file are forgotten.
const folderMark = "ton618-saves"

// ErrFolderGone: there are saves, and their folder is not here.
var ErrFolderGone = errors.New("the folder for the copies is empty or away, and the database has copies in it. Bring it back, or make the file " + folderMark + " in it when they are lost")

func (f Files) marked() (bool, error) {
	_, err := os.Stat(filepath.Join(f.Dir, folderMark))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// takeFolder makes the folder and its mark, unless the database has saves in one that isn't here.
func (k *Keeper) takeFolder(ctx context.Context) error {
	if there, err := k.Files.marked(); err != nil || there {
		return err
	}
	kept, err := k.Rows.KeptCloudSaves(ctx)
	if err != nil {
		return err
	}
	if len(kept) > 0 {
		return ErrFolderGone
	}
	if err := os.MkdirAll(k.Files.Dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(k.Files.Dir, folderMark), nil, 0o600)
}

// forgetLost forgets saves whose files are not in the folder.
func (k *Keeper) forgetLost(ctx context.Context) error {
	kept, err := k.Rows.KeptCloudSaves(ctx)
	if err != nil {
		return err
	}
	var lost []string
	for _, id := range kept {
		p, err := k.Files.path(id)
		if err != nil {
			return err
		}
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
			lost = append(lost, id)
		}
	}
	if there, err := k.Files.marked(); err != nil || !there || len(lost) == 0 { // again: it can have gone meanwhile
		return err
	}
	return k.Rows.ForgetCloudSaves(ctx, lost)
}
