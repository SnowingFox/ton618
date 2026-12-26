package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// slowModels finds one model that the built-in catalog doesn't have. While it is held it answers nobody, like a computer that is
// slow to say what it has.
type slowModels struct {
	mu    sync.Mutex
	price float64
	asked int
	hold  chan struct{}
}

func (*slowModels) ID() string       { return "magpie" }
func (*slowModels) ServerSide() bool { return true }

func (m *slowModels) Discover(ctx context.Context, _ node.NodeRuntime, _ string) (*provider.DiscoveryResult, error) {
	m.mu.Lock()
	m.asked++
	hold, price := m.hold, m.price
	m.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &provider.DiscoveryResult{Provider: protocol.DiscoveredProvider{ID: "magpie"}, Models: []protocol.ModelCatalogEntry{{
		ID: "edge", Key: "studio/edge-9", Name: "Edge 9", RouteID: "magpie", RouteKind: protocol.RouteKindMagpie,
		Pricing: &protocol.ModelPricing{InputPer1M: &price, OutputPer1M: &price},
	}}}, nil
}

// holdNew makes every discovery from now on wait until the returned func is called.
func (m *slowModels) holdNew(price float64) (release func()) {
	hold := make(chan struct{})
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hold, m.price, m.asked = hold, price, 0
	return sync.OnceFunc(func() { close(hold) })
}

func (m *slowModels) times() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.asked
}

// The sums don't wait for the model discovery (TON-441): it only knows names and list prices, and the last known ones will do.
func TestUsageSummaryDoesNotWaitForTheDiscovery(t *testing.T) {
	begin := func(t *testing.T, modelKey string) (*sharingFixture, *slowModels) {
		t.Helper()
		f, m := newSharingFixture(t), &slowModels{price: 1}
		f.srv.ledger = billing.NewLedger(f.store, billing.Options{})
		f.srv.aggregator = provider.NewAggregator(f.teamWS.ID, nil, m)
		th := f.thread("workspace", false)
		for _, sql := range []string{
			`INSERT INTO turns (id, thread_id, user_id, status, route_id, model_key) VALUES ('turn-' || $1::text, $1, $2, 'completed', 'magpie', $3)`,
			`INSERT INTO turn_usage (id, turn_id, thread_id, model_key, input_tokens, total_tokens) SELECT 'turn-' || $1::text, 'turn-' || $1::text, $1, $3, 1000000, 1000000 WHERE $2::text <> ''`,
		} {
			if _, err := f.store.Pool().Exec(f.ctx, sql, th.ID, f.creator.ID, modelKey); err != nil {
				t.Fatal(err)
			}
		}
		return f, m
	}
	// ask fails when the answer waits for a discovery that is held.
	ask := func(t *testing.T, f *sharingFixture, token string) billing.UsageSummary {
		t.Helper()
		got := make(chan billing.UsageSummary, 1)
		go func() {
			var out billing.UsageSummary
			rec := f.do(token, f.teamWS.ID, http.MethodGet, "/api/usage/summary", nil)
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
				t.Errorf("%d %.200s", rec.Code, rec.Body)
			}
			got <- out
		}()
		select {
		case out := <-got:
			return out
		case <-time.After(5 * time.Second):
			t.Fatal("the sums wait for the model discovery")
			return billing.UsageSummary{}
		}
	}
	until := func(t *testing.T, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}

	t.Run("the last known prices answer, and one refresh runs", func(t *testing.T) {
		f, m := begin(t, "studio/edge-9")
		if got := ask(t, f, f.creatorTok); got.Totals.EstAPIMicros != 1_000_000 || got.Totals.UnpricedTokens != 0 || m.times() != 1 {
			t.Fatalf("nothing was known, so the first one waits for the price: %+v, asked %d times", got.Totals, m.times())
		}
		release := m.holdNew(3)
		defer release()
		f.srv.invalidateDiscoveryCache() // somebody connected or removed a provider
		for range 3 {
			if got := ask(t, f, f.creatorTok); got.Totals.EstAPIMicros != 1_000_000 {
				t.Errorf("while it is refreshed: %+v", got.Totals)
			}
		}
		until(t, "no refresh began", func() bool { return m.times() > 0 })
		if n := m.times(); n != 1 {
			t.Errorf("%d refreshes at once", n)
		}
		release()
		until(t, "the new price never came", func() bool { return ask(t, f, f.creatorTok).Totals.EstAPIMicros == 3_000_000 })
		if n := m.times(); n != 1 {
			t.Errorf("asked %d times for one refresh", n)
		}
	})
	t.Run("nothing is known, and every price is built in", func(t *testing.T) {
		f, m := begin(t, "claude-opus-5-5")
		defer m.holdNew(1)()
		if got := ask(t, f, f.creatorTok); got.Totals.EstAPIMicros == 0 || got.Totals.UnpricedTokens != 0 {
			t.Errorf("%+v", got.Totals)
		}
	})
	t.Run("what one person's computer has prices nothing for another", func(t *testing.T) {
		f, m := begin(t, "studio/edge-9")
		ask(t, f, f.creatorTok)
		if known, _ := f.srv.knownModels(f.ctx, f.teamWS.ID, f.editor.ID); known != nil {
			t.Errorf("known for the editor: %+v", known.Models)
		}
		until(t, "no discovery of their own", func() bool { return m.times() == 2 })
	})
	t.Run("what somebody can use is never an old answer", func(t *testing.T) {
		f, m := begin(t, "studio/edge-9")
		old := f.srv.getOrDiscoverForCaller(f.ctx, f.teamWS.ID, f.creator.ID, "", "", false)
		f.srv.invalidateDiscoveryCache()
		if now := f.srv.getOrDiscoverForCaller(f.ctx, f.teamWS.ID, f.creator.ID, "", "", false); now == old || m.times() != 2 {
			t.Errorf("the pickers got the discovery from before, asked %d times", m.times())
		}
	})
}
