package api

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// deviceProbeStale is how old a device target's harness probe may be before a reconnect probes
// it again. A reconnect within this window (a network blip) doesn't re-run the CLIs.
const deviceProbeStale = 10 * time.Minute

// deviceProbes tracks device targets with an automatic probe in flight.
var deviceProbes sync.Map

// ProbeDeviceOnConnect probes the harnesses of a device that just came online (TON-130 F5):
// right after pairing a device showed every harness as "Not installed" until someone pressed
// Probe. It only touches that device's own target (tgt-<nodeId>), never another node, runs in
// the background, and skips targets probed within deviceProbeStale.
func (s *Server) ProbeDeviceOnConnect(info protocol.NodeInfo) {
	if s == nil || s.db == nil || info.Status != protocol.NodeStatusOnline || info.Embedded {
		return
	}
	if k := strings.TrimSpace(info.Kind); k != "" && k != "device" {
		return
	}
	targetID := db.DeviceTargetID(info.ID)
	if _, busy := deviceProbes.LoadOrStore(targetID, struct{}{}); busy {
		return
	}
	go func() {
		defer deviceProbes.Delete(targetID)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		tgt, err := s.db.GetTarget(ctx, targetID)
		if err != nil || tgt.NodeID != info.ID {
			return // not a paired device with a target (pool node, machine, unknown)
		}
		if !deviceProbeDue(tgt, time.Now()) {
			return
		}
		if _, err := s.probeAndPersistTarget(ctx, targetID); err != nil {
			log.Printf("device %s: harness probe after connect: %s", info.ID, errkind.Of(err))
			return
		}
		// Harness auth (Codex/Claude signed in or out) feeds the model catalog.
		s.invalidateDiscoveryCache()
	}()
}

// deviceProbeDue: never probed, probed with no harness result, or the last probe is stale.
func deviceProbeDue(tgt protocol.ExecutionTarget, now time.Time) bool {
	if strings.TrimSpace(tgt.LastProbedAt) == "" || len(tgt.Harnesses) == 0 {
		return true
	}
	at, err := time.Parse(time.RFC3339Nano, tgt.LastProbedAt)
	if err != nil {
		return true
	}
	return now.Sub(at) > deviceProbeStale
}
