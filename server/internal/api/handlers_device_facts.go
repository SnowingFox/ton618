package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// deviceFacts is what the Add a device "connected" state and the Magpie guide show about one
// device (TON-196): its agent CLIs from the device target's last harness probe, and whether a
// Magpie gateway answers on it. Never credentials, never another person's personal device.
type deviceFacts struct {
	NodeID string `json:"nodeId"`
	Online bool   `json:"online"`
	// Probed: the device's CLIs were checked at least once (false right after pairing, while
	// the probe that runs on connect is still going). A probe that found no CLIs counts.
	Probed bool               `json:"probed"`
	Agents []deviceAgentFacts `json:"agents"`
	// Magpie: a Magpie gateway answers on the device. Always false for SSH hosts (the server
	// can't reach a gateway on them) and offline devices.
	Magpie bool `json:"magpie"`
	// MagpieChecked: the Magpie check ran (the device is online and can run it).
	MagpieChecked bool `json:"magpieChecked"`
	// MagpieCheckable: this server can check Magpie on this device at all (not an SSH host,
	// relay configured). False means the Magpie fact is never coming; don't wait for it.
	MagpieCheckable bool `json:"magpieCheckable"`
}

type deviceAgentFacts struct {
	Harness   protocol.HarnessID      `json:"harness"`
	Installed bool                    `json:"installed"`
	Version   string                  `json:"version,omitempty"`
	AuthState protocol.QuotaAuthState `json:"authState,omitempty"`
}

// GET /api/devices/{nodeId}/facts
func (s *Server) handleDeviceFacts(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok || s.db == nil {
		return
	}
	n, err := s.db.GetPairedDevice(r.Context(), strings.TrimSpace(chi.URLParam(r, "nodeId")))
	if err != nil {
		handleDBError(w, err, "device not found")
		return
	}
	if ws := s.callerWorkspaceID(r); (ws != "" && n.WorkspaceID != ws) || !s.canSeeDevice(r.Context(), caller, n) || n.RevokedAt != nil {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return
	}
	writeJSON(w, http.StatusOK, s.collectDeviceFacts(r.Context(), n))
}

func (s *Server) collectDeviceFacts(ctx context.Context, n db.PairedDeviceRow) deviceFacts {
	view := s.pairedDeviceJSON(n)
	out := deviceFacts{NodeID: n.NodeID, Online: view.Online, Agents: []deviceAgentFacts{}}

	targetID := db.DeviceTargetID(n.NodeID)
	if view.SSH != nil && view.SSH.TargetID != "" {
		targetID = view.SSH.TargetID
	}
	if tgt, err := s.db.GetTarget(ctx, targetID); err == nil && tgt.NodeID == n.NodeID {
		out.Probed = strings.TrimSpace(tgt.LastProbedAt) != ""
		for _, h := range tgt.Harnesses {
			out.Agents = append(out.Agents, deviceAgentFacts{
				Harness:   h.Harness,
				Installed: h.Installed,
				Version:   h.Version,
				AuthState: h.AuthState,
			})
		}
	}

	out.MagpieCheckable = n.Kind != "ssh" && s.gateway != nil
	if view.Online && out.MagpieCheckable {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		out.Magpie = s.gateway.MagpieOnNode(probeCtx, n.NodeID)
		out.MagpieChecked = true
	}
	return out
}
