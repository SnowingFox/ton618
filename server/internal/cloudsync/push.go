package cloudsync

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

// PushToNode streams primaryKey (and optional secondaryKey with Original=true) from blobs
// to a connected node and runs finish (restore, overlay, or apply).
func PushToNode(ctx context.Context, call Call, blobs blobstore.Store, primaryKey, secondaryKey string, req Request) (Response, error) {
	open := func(key string) func() (io.ReadCloser, error) {
		if key == "" {
			return nil
		}
		return func() (io.ReadCloser, error) { return blobs.Get(ctx, key) }
	}
	return pushToNode(ctx, call, open(primaryKey), open(secondaryKey), req)
}

// PushWorkspaceToNode unpacks saved workspace files (a change set against nothing) into req.Dir, a
// new directory, on a connected sandbox.
func PushWorkspaceToNode(ctx context.Context, call Call, blobs blobstore.Store, key string, req Request) (Response, error) {
	req.Kind = Folder
	empty := func() (io.ReadCloser, error) {
		b, err := EmptyArchive()
		return io.NopCloser(bytes.NewReader(b)), err
	}
	return pushToNode(ctx, call, empty, func() (io.ReadCloser, error) { return blobs.Get(ctx, key) }, req)
}

func pushToNode(ctx context.Context, call Call, primary, secondary func() (io.ReadCloser, error), req Request) (Response, error) {
	req.Action = "receive"
	req.Limits = req.Limits.Normalized()
	start, err := call(ctx, req)
	if err != nil {
		return Response{}, err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = call(cctx, Request{Action: "close", ID: start.ID})
		cancel()
	}()
	streamBlob := func(open func() (io.ReadCloser, error), secondary bool) error {
		if open == nil {
			return errors.New("no archive to send")
		}
		rc, err := open()
		if err != nil {
			return err
		}
		defer rc.Close()
		buf := make([]byte, FrameSize)
		var off int64
		for {
			n, rerr := rc.Read(buf)
			if n > 0 {
				if _, werr := call(ctx, Request{
					Action:   "write",
					ID:       start.ID,
					Offset:   off,
					Original: secondary,
					Data:     append([]byte(nil), buf[:n]...),
				}); werr != nil {
					return werr
				}
				off += int64(n)
			}
			if rerr == io.EOF {
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
	}
	if err := streamBlob(primary, false); err != nil {
		return Response{}, err
	}
	if secondary != nil {
		if err := streamBlob(secondary, true); err != nil {
			return Response{}, err
		}
	}
	return call(ctx, Request{Action: "finish", ID: start.ID})
}
