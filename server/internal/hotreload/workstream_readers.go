package hotreload

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (h *PeerHub) readPeerStatus(ctx context.Context, client *http.Client, dialTimeout time.Duration) (peerStatusResponse, error) {
	var st peerStatusResponse
	probe, cancel := context.WithTimeout(ctx, peerProbeBudget(dialTimeout, h.probeTimeout))
	defer cancel()
	req, err := http.NewRequestWithContext(probe, http.MethodGet, "http://peer/status", nil)
	if err != nil {
		return st, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, fmt.Errorf("draining peer status: %s", resp.Status)
	}
	err = json.NewDecoder(resp.Body).Decode(&st)
	return st, err
}

// WaitForWorkstreamIssueReaders holds tracker publication through the first
// upgrade from a binary without scoped mention and import reads. Later reloads
// can keep serving writes while compatible peers drain. Rollbacks must retain
// those readers once live trackers have been published.
func (h *PeerHub) WaitForWorkstreamIssueReaders(ctx context.Context) error {
	for ctx.Err() == nil && !h.workstreamIssueReadersReady(ctx) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func (h *PeerHub) workstreamIssueReadersReady(ctx context.Context) bool {
	// A stream can disconnect or the boot probe can time out while the old
	// server still runs. Check unknown sockets as well as attached peers.
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return false
	}
	h.mu.RLock()
	known := make(map[string]bool, len(h.peers))
	for path, pc := range h.peers {
		if !pc.workstreamIssueVisibility {
			h.mu.RUnlock()
			return false
		}
		known[path] = true
	}
	h.mu.RUnlock()

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "p-") || !strings.HasSuffix(name, ".sock") {
			continue
		}
		path := filepath.Join(h.dir, name)
		if path == PeerSocketPath(h.dir, h.selfPID) || known[path] {
			continue
		}
		client := newUnixHTTPClient(path, 0, peerDialTimeout)
		st, err := h.readPeerStatus(ctx, client, peerDialTimeout)
		client.CloseIdleConnections()
		if peerSocketGone(err) {
			continue
		}
		if err != nil || !st.WorkstreamIssueVisibility {
			return false
		}
	}
	return true
}
