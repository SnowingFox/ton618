package main

import (
	"context"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/keepawake"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// keepThisMacAwake holds the server's own Mac awake while turns run on it (TON-473). A server that hands over to a
// new one goes on until its last turn has ended, so ctx is the life of the process.
func keepThisMacAwake(ctx context.Context, store *db.DB, coordinator *turn.Coordinator, logger *log.Logger) {
	if !keepawake.Supported() {
		return
	}
	go keepawake.New(localAwake(coordinator.ActiveNodeIDs, func() (bool, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		n, err := store.GetNode(ctx, db.DefaultLocalNodeID)
		return n.KeepAwakeOn, err
	}), logger.Printf).Run(ctx)
}

// localAwake: a turn runs on this computer and its switch is on. While the database can't be read, the switch stays
// as it was last seen.
func localAwake(busy func() map[string]bool, stored func() (bool, error)) func() bool {
	on := false
	return func() bool {
		if !busy()[db.DefaultLocalNodeID] {
			return false
		}
		if now, err := stored(); err == nil {
			on = now
		}
		return on
	}
}
