package api

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/provider"
)

// priceRefreshTime is enough for every source of the discovery (8 s each, side by side) and what is asked around it.
const priceRefreshTime = 45 * time.Second

// knownModels is what the last discovery found for this person, however old, nil when there was none. It is for names and list
// prices of what was used already, never for what somebody can use now. The discovery takes seconds, so nobody waits for it
// (TON-441): when the last one isn't fresh, a new one runs in the background, one at a time for each person. refreshed closes at
// its end, and is nil when none runs.
func (s *Server) knownModels(ctx context.Context, workspaceID, userID string) (known *provider.AggregatedDiscovery, refreshed <-chan struct{}) {
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	var epoch uint64
	if s.nodeHub != nil {
		epoch = s.nodeHub.ConnectionEpoch(workspaceID)
	}
	key := discoveryKey(workspaceID, userID, "", "")
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	entry := s.discoveryCache[key]
	if s.aggregator == nil || entry.fresh(epoch) {
		return entry.disc, nil
	}
	if running := s.priceRefreshes[key]; running != nil {
		return entry.disc, running
	}
	done := make(chan struct{})
	if s.priceRefreshes == nil {
		s.priceRefreshes = map[string]chan struct{}{}
	}
	s.priceRefreshes[key] = done
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), priceRefreshTime) // it goes on when the page is closed
		defer cancel()
		defer func() {
			s.discoveryMu.Lock()
			delete(s.priceRefreshes, key)
			s.discoveryMu.Unlock()
			close(done)
		}()
		s.getOrDiscoverForCaller(ctx, workspaceID, userID, "", "", false)
	}()
	return entry.disc, done
}
