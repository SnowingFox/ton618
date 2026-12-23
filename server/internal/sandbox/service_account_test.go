package sandbox_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// Two service entries for one provider account (TON-421): the sweep of the second one sees the disk of a running turn.
// Its label names a live sandbox, so nobody touches it, and it has one row.
func TestASecondEntryLeavesALiveSandboxAlone(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st := e.work()
	first := e.get(st.Row.ID)
	second := first.ServiceID + "second"
	if _, err := e.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: second, Name: second, Provider: "fake", Enabled: true, Priority: 5, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, second)
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, second)
	})
	e.drivers[second] = e.drivers[first.ServiceID]
	sweep, hook := e.sweeper(e.store)
	passes(sweep, 4)
	e.assertWorking(sweep, hook, first.ID)
	rows, err := e.store.ListLiveCloudSandboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ProviderRef == first.ProviderRef && r.ID != first.ID && strings.HasPrefix(r.ServiceID, first.ServiceID) {
			t.Errorf("the disk has a second row %s: %s, spare %v", r.ID, r.State, r.Spare)
		}
	}
}

// The label decides only for the disk that its sandbox lives in, or still waits for.
func TestWhoseDiskTheLabelNames(t *testing.T) {
	ctx, store := context.Background(), openStore(t)
	for name, tc := range map[string]struct {
		service, ref, state string // of the row that the label names
		taken               bool
	}{
		"it lives in it, other entry":        {"svc_one", "disk", "running", false},
		"it is paused in it, other entry":    {"svc_one", "disk", "paused", false},
		"it waits for its disk, other entry": {"svc_one", "", "creating", false},
		"it lives in another disk":           {"svc_one", "other", "running", true},
		"it failed, other entry":             {"svc_one", "", "failed", true},
		"it lives in it, same entry":         {"svc_two", "disk", "running", false},
		"it waits for its disk, same entry":  {"svc_two", "", "creating", true}, // it gets the disk
	} {
		t.Run(name, func(t *testing.T) {
			suffix := uuid.NewString()[:8]
			id, ref, scoped := "sbx_label_"+suffix, tc.ref, func(s string) string { return s + suffix }
			if ref != "" {
				ref = scoped(ref)
			}
			t.Cleanup(func() {
				_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = ANY($1)`, []string{scoped("svc_one"), scoped("svc_two")})
			})
			if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, service_id, provider_ref, state, use_count) VALUES ($1, $1, $2, $3, $4, $5, 0)`,
				id, db.DefaultWorkspaceID, scoped(tc.service), ref, tc.state); err != nil {
				t.Fatal(err)
			}
			r, err := store.KeepCloudDisk(ctx, db.CloudDisk{ServiceID: scoped("svc_two"), Provider: "fake", Ref: scoped("disk"), Running: true, SandboxID: id,
				WorkspaceID: db.DefaultWorkspaceID, NewID: sandbox.NewSandboxID(), NewRequestID: sandbox.NewRequestID()})
			if (err == nil) != tc.taken {
				t.Fatalf("taken in as %q, %v, want %v", r.ID, err, tc.taken)
			}
		})
	}
}

func TestOneEntryPerAccount(t *testing.T) {
	ctx, store := context.Background(), openStore(t)
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Billing: NoopBillingForTest{}, Scope: "test-account",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderE2B: func(db.CloudServiceRow) (sandbox.Driver, error) { return fake.New(fake.Options{Record: true}), nil }}})
	suffix := uuid.NewString()[:8]
	key := "key-" + suffix
	var ids []string
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = ANY($1)`, ids)
	})
	save := func(id, name, key string, c *protocol.CloudServiceE2BConfig) (protocol.CloudService, error) {
		in := protocol.CloudServiceInput{Provider: "e2b", APIKey: key, E2B: c}
		if name != "" {
			name += suffix
			in.Name = &name
		}
		out, err := svc.SaveService(ctx, id, in)
		if err == nil {
			ids = append(ids, out.ID)
		}
		return out, err
	}
	at := func(url string) *protocol.CloudServiceE2BConfig { return &protocol.CloudServiceE2BConfig{APIURL: url} }
	refused := func(what string, err error, by string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), `"`+by+suffix+`" already uses this address and API key`) || strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := save("", "cloud", key, nil); err != nil { // the default address
		t.Fatal(err)
	}
	own, err := save("", "own", key, at("https://sandbox.example.test"))
	if err != nil {
		t.Fatalf("the same key at another address: %v", err)
	}
	for _, url := range []string{"https://sandbox.example.test", " https://sandbox.example.test/ ", "https://Sandbox.Example.test", "https://sandbox.example.test:443"} {
		_, err := save("", "again", key, at(url))
		refused("a second entry at "+url, err, "own")
	}
	_, err = save("", "again", key, at("https://api.e2b.app"))
	refused("the default address, written out", err, "cloud")
	_, err = save("", "again", key, &protocol.CloudServiceE2BConfig{Domain: "e2b.app"})
	refused("the default address by its domain", err, "cloud")

	other, err := save("", "other", key+"-2", at("https://sandbox.example.test"))
	if err != nil {
		t.Fatalf("another key at the same address: %v", err)
	}
	_, err = save(other.ID, "", key, nil)
	refused("a change of the key", err, "own")
	_, err = save(own.ID, "", "", at(""))
	refused("a change of the address", err, "cloud")
	if _, err := save(own.ID, "renamed", "", nil); err != nil {
		t.Errorf("an entry can't keep its account: %v", err)
	}

	// Two entries from before: each can still be changed, so an operator can turn one off.
	twice := "svc_twice_" + suffix
	ids = append(ids, twice)
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{ID: twice, Name: twice, Provider: "e2b", Enabled: true, Source: "admin", Config: json.RawMessage(`{"apiUrl":"https://sandbox.example.test"}`), APIKey: key}, false); err != nil {
		t.Fatal(err)
	}
	off := false
	for _, id := range []string{twice, own.ID} {
		if out, err := svc.SaveService(ctx, id, protocol.CloudServiceInput{Enabled: &off}); err != nil || out.Enabled {
			t.Errorf("turn off %s: %v", id, err)
		}
	}
}

// Several operators save the same account at the same moment, on different servers (TON-444): one entry comes out of it,
// and the others hear why not.
func TestOneEntryPerAccountWhenSavedAtOnce(t *testing.T) {
	ctx, store := context.Background(), openStore(t)
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.Provider = "e2b"
	suffix := uuid.NewString()[:8]
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE name LIKE '%' || $1`, suffix)
	})
	const servers = 6
	start, errs := make(chan struct{}), make(chan error, servers)
	for i := range servers {
		svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Billing: NoopBillingForTest{}, Scope: "test-account",
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderE2B: func(db.CloudServiceRow) (sandbox.Driver, error) { return fake.New(fake.Options{Record: true}), nil }}})
		name := string(rune('a'+i)) + "-" + suffix
		go func() {
			<-start
			_, err := svc.SaveService(ctx, "", protocol.CloudServiceInput{Provider: "e2b", Name: &name, APIKey: "key-" + suffix})
			errs <- err
		}()
	}
	close(start)
	saved := 0
	for range servers {
		if err := <-errs; err == nil {
			saved++
		} else if !strings.Contains(err.Error(), "already uses this address and API key") {
			t.Errorf("refused with %v", err)
		}
	}
	var entries int
	if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM cloud_services WHERE name LIKE '%' || $1`, suffix).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if saved != 1 || entries != 1 {
		t.Errorf("%d saves worked, %d entries, want one", saved, entries)
	}
}
