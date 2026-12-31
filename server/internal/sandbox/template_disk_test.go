package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

// An E2B endpoint takes no disk size: a sandbox gets the disk of its template. So the list of sizes says that one and not its own
// (TON-639). A size with a template of its own, and an endpoint that doesn't say, keep what the list has.
func TestTheListOfSizesSaysTheDiskOfTheTemplate(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	for name, tc := range map[string]struct{ reported, xl, own int }{
		"the endpoint says it": {40960, 40960, 20480},
		"it doesn't":           {0, 81920, 20480},
	} {
		t.Run(name, func(t *testing.T) {
			srv := e2btest.New(e2btest.Options{APIKey: "k", Templates: map[string]e2btest.TemplateMeta{"base": {OS: "debian-12", DiskSizeMB: tc.reported}}})
			t.Cleanup(srv.Close)
			id := "svc_disk_" + uuid.NewString()[:8]
			config, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: srv.URL, SandboxURL: srv.URL, Template: "base"})
			// Only this workspace uses it, so services of other tests don't answer.
			if _, err := e.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: id, Name: id, Provider: "e2b", Enabled: true, Source: "db", Config: config, APIKey: "k", WorkspaceID: e.ws}, false); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = e.store.Pool().Exec(ctx, `DELETE FROM cloud_services WHERE id = $1`, id) })
			cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
			cfg.Provider = "e2b"
			cfg.Sizes = []sandbox.Size{{ID: "large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960}, {ID: "xlarge", VCPU: 8, MemoryMB: 16384, DiskMB: 81920},
				{ID: "own", VCPU: 2, MemoryMB: 4096, DiskMB: 20480, Template: "another"}}
			svc := sandbox.New(sandbox.Options{Store: e.store, Config: cfg, Scope: id, Billing: NoopBillingForTest{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes", NoPrepare: true,
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != id {
						return nil, errNotThisTest
					}
					return e2b.New(e2b.Config{APIKey: "k", APIURL: srv.URL, SandboxURL: srv.URL, Template: "base"})
				}}})
			if err := svc.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			svc.HealthCheckAll(ctx)
			got := map[string]int{}
			for _, s := range svc.ConfigView(ctx, e.ws).Sizes {
				got[s.ID] = s.DiskMB
			}
			if got["large"] != 40960 || got["xlarge"] != tc.xl || got["own"] != tc.own {
				t.Errorf("the list says %v", got)
			}
		})
	}
}

var errNotThisTest = errors.New("not the service of this test")
