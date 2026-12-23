package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// The docker machine provider is retired (TON-207). A server that still has docker machine rows
// reaps them once at startup: it removes this server's ton618-managed containers and volumes on
// the nodes that hosted them (best effort, scoped by the same label the provider used) and marks
// the rows deleted. Nothing else ever touched them again.

// retiredDockerScope is the label scope the docker provider used for this database.
func retiredDockerScope(cfg config.Config) string {
	if explicit := strings.TrimSpace(os.Getenv("TON618_DOCKER_SCOPE")); explicit != "" {
		return explicit
	}
	key := strings.TrimSpace(cfg.DatabaseURL)
	if u, err := url.Parse(key); err == nil && u.Host != "" {
		key = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.Path
	} else if key == "" {
		key = strings.TrimSpace(cfg.BlobDir)
	}
	sum := sha256.Sum256([]byte(key))
	return "srv-" + hex.EncodeToString(sum[:6])
}

// reapRetiredDockerMachines runs in the background a minute after startup (pool nodes reconnect
// first). It never fails the server.
func reapRetiredDockerMachines(cfg config.Config, store *db.DB, hub *node.NodeHub, logger *log.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	rows, err := store.ListRetiredDockerMachines(ctx)
	if err != nil || len(rows) == 0 {
		return
	}
	select {
	case <-time.After(time.Minute):
	case <-ctx.Done():
		return
	}
	scope := retiredDockerScope(cfg)
	pools := map[string]bool{}
	for _, m := range rows {
		pools[strings.TrimSpace(m.PoolNodeID)] = true
	}
	script := `set -u
command -v docker >/dev/null 2>&1 || exit 0
f="--filter label=ton618.managed=true --filter label=ton618.scope=` + scope + `"
ids=$(docker ps -aq $f 2>/dev/null); [ -n "$ids" ] && docker rm -f $ids >/dev/null 2>&1
vols=$(docker volume ls -q $f 2>/dev/null); [ -n "$vols" ] && docker volume rm -f $vols >/dev/null 2>&1
echo done`
	for pool := range pools {
		rt, err := node.ResolveNode(hub, pool)
		if err != nil {
			logger.Printf("retired docker machines: node %q is not connected; its containers stay until it is", pool)
			continue
		}
		tgt, err := rt.Target(protocol.ExecutionTarget{NodeID: pool, Kind: protocol.TargetKindLocal})
		if err != nil {
			continue
		}
		if res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Timeout: 5 * time.Minute}); err != nil || res.ExitCode != 0 {
			logger.Printf("retired docker machines: cleanup on node %q failed: %s", pool, errkind.Of(err))
			continue
		}
	}
	n := 0
	for _, m := range rows {
		if _, err := store.SoftDeleteMachine(ctx, m.ID); err == nil {
			n++
		}
	}
	logger.Printf("retired docker machines: removed %d machine(s) (containers and volumes of scope %s)", n, scope)
}
