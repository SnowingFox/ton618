package savedwork

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// PrepareSave runs in the sandbox's agent (cloudsync.Endpoint.SaveWork): it looks at the workspace and returns what writes a
// save of exactly that.
func PrepareSave(ctx context.Context, dir string, l cloudsync.Limits) (func(context.Context, io.Writer) error, error) {
	inv, err := TakeInventory(ctx, dir)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, w io.Writer) error {
		return WriteSave(ctx, dir, inv, Limits{Bytes: l.Bytes, FileBytes: l.FileBytes}, w)
	}, nil
}

// FetchSave asks the agent of a sandbox for a save of the workspace at dir and writes it to w as it comes. Its bytes are only
// what the agent sent: CheckSave says whether they are a save.
func FetchSave(ctx context.Context, call cloudsync.Call, dir string, limit Limits, w io.Writer) error {
	resp, err := call(ctx, cloudsync.Request{Action: "pack", Kind: cloudsync.Save, Dir: dir, Limits: cloudsync.Limits{Bytes: limit.Bytes, FileBytes: limit.FileBytes}})
	if err != nil {
		if strings.Contains(err.Error(), cloudsync.UnknownKind) {
			return ErrOldAgent
		}
		return fmt.Errorf("save the work: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = call(cctx, cloudsync.Request{Action: "close", ID: resp.ID})
	}()
	h, got := sha256.New(), int64(0)
	for {
		part, err := call(ctx, cloudsync.Request{Action: "read", ID: resp.ID, Offset: got})
		switch {
		case err != nil:
			return fmt.Errorf("save the work: %w", err)
		case part.ArchiveSHA256 != "":
			if len(part.Data) != 0 || part.Size != got || hex.EncodeToString(h.Sum(nil)) != part.ArchiveSHA256 {
				return errBadSave
			}
			return nil
		}
		if got += int64(len(part.Data)); got > limit.Packed() {
			return ErrSaveTooLarge
		}
		if _, err := io.MultiWriter(w, h).Write(part.Data); err != nil {
			return err
		}
	}
}
