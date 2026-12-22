package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// TON-378: with two devices online and Magpie on one, the models and the route come from the one
// that has it, whichever was added first, and the route says which computer that is.
func TestMagpieModelsComeFromTheDeviceThatHasIt(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	const model = "auto/claude-sonnet-5-5"
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"` + model + `","owned_by":"anthropic"}]}`))
	}))
	t.Cleanup(magpie.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	device := func(name, magpieURL string) string {
		t.Helper()
		row, err := f.store.EnrollDesktopDevice(ctx, f.wsVictim.ID, f.victim.ID, "fp-t378-"+randomHex(4), "device-t378"+randomHex(4), name, name+".local", "linux", "amd64")
		if err != nil {
			t.Fatalf("enroll %s: %v", name, err)
		}
		home := t.TempDir()
		dir := filepath.Join(home, ".config", "magpie")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "gateway.json"), []byte(`{"addr":"`+strings.TrimPrefix(magpieURL, "http://")+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		rt := node.NewEmbeddedLocalNode(row.NodeID, f.wsVictim.ID, t.TempDir(), filepath.Join(home, "wt"))
		rt.SetHomeDirOverride(home)
		f.srv.nodeHub.RegisterRuntime(rt)
		return row.NodeID
	}
	f.srv.aggregator = provider.NewAggregator(f.wsVictim.ID, nil, provider.NewMagpieSource(""))
	f.srv.gateway = gateway.NewRelay(gateway.Config{NodeHub: f.srv.nodeHub})
	revoke := func(id string) {
		t.Helper()
		if _, err := f.store.RevokePairedDevice(ctx, id); err != nil {
			t.Fatal(err)
		}
		f.srv.discoveryCache = map[string]cachedDiscoveryEntry{}
	}
	for _, addr := range []string{magpie.URL, magpie.URL + "/v1", magpie.URL + "/v1/"} { // the address may carry the version
		for _, boxFirst := range []bool{true, false} {
			var box, mac string
			if boxFirst {
				box = device("box", closedURL)
			}
			mac = device("mac", addr)
			if !boxFirst {
				box = device("box", closedURL)
			}
			route := f.srv.ResolveModelRouteForUser(ctx, f.wsVictim.ID, f.victim.ID, "magpie", model)
			if route.RouteKind != protocol.RouteKindMagpie || route.Meta.BaseURL != magpie.URL || route.MagpieNodeID != mac {
				t.Fatalf("%s, box first %v: route = %+v, want the Magpie on %s (box is %s)", addr, boxFirst, route, mac, box)
			}
			revoke(box)
			revoke(mac)
		}
	}
	device("mac", magpie.URL)
	// Another person in another workspace sees neither device.
	if other := f.srv.ResolveModelRouteForUser(ctx, f.wsMallory.ID, f.mallory.ID, "magpie", model); other.Meta.BaseURL != "" || other.MagpieNodeID != "" {
		t.Fatalf("another person's route = %+v, want no Magpie", other)
	}
}
