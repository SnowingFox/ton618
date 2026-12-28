package sandbox_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// imageDriver is the fake provider, as one that can start images or not.
type imageDriver struct {
	*fake.Driver
	images bool
	mu     sync.Mutex
	specs  []sandbox.CreateSpec
}

func (d *imageDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Images = d.images
	return c
}

func (d *imageDriver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.mu.Lock()
	d.specs = append(d.specs, spec)
	d.mu.Unlock()
	return d.Driver.Create(ctx, meta, spec)
}

func (d *imageDriver) last() sandbox.CreateSpec {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.specs) == 0 {
		return sandbox.CreateSpec{}
	}
	return d.specs[len(d.specs)-1]
}

// A project's own base image goes to a service that can start it, also when another one comes first, and a snapshot of another
// image is not used (TON-610).
func TestAProjectsOwnImage(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "plain", "images")
	drivers := map[string]*imageDriver{}
	byName := map[string]*imageDriver{}
	ids := map[string]string{}
	for id, d := range e.drivers {
		name := "plain"
		if strings.HasSuffix(id, "images") {
			name = "images"
		}
		drivers[id] = &imageDriver{Driver: d, images: name == "images"}
		byName[name], ids[name] = drivers[id], id
	}
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: "test-" + e.ws, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d, ok := drivers[row.ID]; ok {
				return d, nil
			}
			return nil, context.Canceled
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	repo := "github.com/acme/image-" + uuid.NewString()[:8]
	proj, err := e.store.CreateProject(ctx, protocol.Project{WorkspaceID: e.ws, Name: "image", RepoURL: "https://" + repo, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	env, err := e.store.CreateEnvironment(ctx, machines.Environment{WorkspaceID: e.ws, ProjectID: proj.ID, Name: "image", Source: "app",
		Spec: machines.EnvironmentSpec{FormatVersion: 1, Image: "team/base:2", Repositories: []machines.EnvironmentRepo{{URL: proj.RepoURL}}}}, "t", "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := e.store.EnsureProjectCloudSnapshot(ctx, "snp_"+uuid.NewString()[:8], e.ws, proj.ID, repo, "main", true)
	if err != nil {
		t.Fatal(err)
	}
	ready := func(image string) {
		t.Helper()
		if _, err := e.store.FinishCloudSnapshotBuild(ctx, snap.ID, db.CloudSnapshotResult{OK: true, Provider: "fake", ServiceID: ids["images"], SnapshotRef: "none", Image: image, SnapshotAt: time.Now(), FinishedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	start := func() *sandbox.Started {
		t.Helper()
		th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, ProjectID: proj.ID, Title: "image", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, ProjectID: proj.ID, TurnID: "trn_" + uuid.NewString()[:6], Repo: repo, Branch: "main", DefaultBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	ready("team/base:1") // of the image that the project had before
	if st := start(); st.Row.ServiceID != ids["images"] || st.Image != "team/base:2" || st.ImageLeftOut || st.Row.StartedFrom != "template" || byName["images"].last().Image != "team/base:2" {
		t.Fatalf("service %s, image %q, left out %v, from %s", st.Row.ServiceID, st.Image, st.ImageLeftOut, st.Row.StartedFrom)
	}
	ready("team/base:2")
	start()
	if got := byName["images"].specs[1].FromSnapshot; got != "none" {
		t.Fatalf("the snapshot of the same image was not tried: %q", got)
	}

	// The service that can start it is full or down: the sandbox starts all the same, and says so.
	byName["images"].FailNext("create", &sandbox.ProviderError{Op: "create", Kind: sandbox.ErrNoRoom})
	ready("")
	if st := start(); st.Row.ServiceID != ids["plain"] || !st.ImageLeftOut || st.Image != "" || byName["plain"].last().Image != "" {
		t.Fatalf("service %s, image %q, left out %v", st.Row.ServiceID, st.Image, st.ImageLeftOut)
	}

	// No service can start images: the project's image changes nothing, and the snapshot of the default image counts.
	byName["images"].images = false
	if got := svc.ImageHere("team/base:2"); got != "" {
		t.Fatalf("no service can start it, and yet: %q", got)
	}
	if _, err := e.store.AddEnvironmentVersion(ctx, env.ID, env.CurrentVersion, machines.EnvironmentSpec{FormatVersion: 1, Image: "--privileged"}, "app", "t", ""); err != nil {
		t.Fatal(err)
	}
	byName["images"].images = true
	if st := start(); st.Image != "" {
		t.Fatalf("something that is no name of an image went to the provider: %q", st.Image)
	}
}

func TestSavingAServiceWithTheOpenProtocol(t *testing.T) {
	ctx, store := context.Background(), openStore(t)
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	checked := ""
	svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Scope: "t", CheckProviderURL: func(raw string) (string, error) { checked = raw; return strings.TrimSpace(raw), nil }})
	name := "open " + uuid.NewString()[:8]
	in := protocol.CloudServiceInput{Name: &name, Provider: "open", APIKey: "key-" + uuid.NewString()}
	if _, err := svc.SaveService(ctx, "", in); err == nil {
		t.Fatal("saved without an address")
	}
	in.Open = &protocol.CloudServiceOpenConfig{URL: " https://sandboxes.example.com/" + name[5:], Image: "--privileged"}
	if _, err := svc.SaveService(ctx, "", in); err == nil {
		t.Fatal("saved with something that is no name of an image")
	}
	in.Open.Image = "team/base:1"
	got, err := svc.SaveService(ctx, "", in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, got.ID)
	})
	if checked == "" || got.Open == nil || got.Open.URL != "https://sandboxes.example.com/"+name[5:] || got.Open.Image != "team/base:1" || got.E2B != nil {
		t.Fatalf("saved: %+v", got)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), in.APIKey) {
		t.Fatal("the answer has the API key in it")
	}
	other := name + " again"
	in.Name = &other
	if _, err := svc.SaveService(ctx, "", in); err == nil || !strings.Contains(err.Error(), "already uses this address") {
		t.Fatalf("a second entry for the same account: %v", err)
	}
	if _, err := sandbox.New(sandbox.Options{Store: store, Config: cfg}).SaveService(ctx, got.ID, protocol.CloudServiceInput{Open: in.Open}); err == nil {
		t.Fatal("a server that checks no addresses took one")
	}
}
