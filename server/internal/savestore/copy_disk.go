package savestore

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
)

// Copier implements sandbox.DiskCopier: it copies what is in /workspace through the sandbox's own agent.
type Copier struct {
	*Keeper
	// Agent returns the way to the agent of a sandbox. ok is false when it is not connected.
	Agent func(nodeID string) (call cloudsync.Call, ok bool)
	// Folder is what is copied ("" = /workspace).
	Folder string
}

var errNoAgent = errors.New("the sandbox's agent is not connected")

// pointless are the failures that another try finds again, as long as nobody uses the sandbox.
var pointless = []error{savedwork.ErrOldAgent, savedwork.ErrListTooLarge, savedwork.ErrSaveTooLarge, savedwork.ErrNotTheSame, db.ErrCloudSaveNobodys}

// Stage implements sandbox.DiskCopier.
func (c Copier) Stage(ctx context.Context, r db.CloudSandboxRow, nodeID string) (db.CloudSave, error) {
	call, ok := c.Agent(nodeID)
	if !ok {
		return db.CloudSave{}, errNoAgent
	}
	folder := c.Folder
	if folder == "" {
		folder = "/workspace"
	}
	s, err := c.Keeper.Stage(ctx, r, agentWork{call: call, dir: folder, limit: c.Limit})
	if slices.ContainsFunc(pointless, func(p error) bool { return errors.Is(err, p) }) {
		err = errors.Join(sandbox.ErrCopyPointless, err)
	}
	return s, err
}

// agentWork is Work through the agent of a sandbox.
type agentWork struct {
	call  cloudsync.Call
	dir   string
	limit savedwork.Limits
}

func (w agentWork) Look(ctx context.Context) (savedwork.Inventory, error) {
	return savedwork.FetchInventory(ctx, w.call, w.dir)
}

func (w agentWork) Send(ctx context.Context, to io.Writer) error {
	return savedwork.FetchSave(ctx, w.call, w.dir, w.limit, to)
}
