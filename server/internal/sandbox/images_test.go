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
	silent bool          // it hasn't said yet what it can do
	slow   time.Duration // a create with an image takes so long
	mu     sync.Mutex
	specs  []sandbox.CreateSpec
}

func (d *imageDriver) Learned() bool { return !d.silent }

func (d *imageDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Images = d.images && !d.silent
	return c
}

func (d *imageDriver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	res := d.Driver.Check(ctx, meta)
	if res.Caps = nil; !d.silent {
		c := d.Capabilities()
		res.Caps = &c
	}
	return res
}

func (d *imageDriver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.mu.Lock()
	d.specs = append(d.specs, spec)
	d.mu.Unlock()
	if spec.Image != "" {
		time.Sleep(d.slow)
	}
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
		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, ProjectID: proj.ID, TurnID: "trn_" + uuid.NewString()[:6], Repo: repo, Branch: "main", DefaultBranch: "main", MayRead: mayRead})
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

// imageEnv is a service of one provider that can start images, and a project with an image of its own.
func imageEnv(t *testing.T, mutate func(*sandbox.Config)) (*env, *imageDriver, protocol.Project, sandbox.RepoInfo) {
	t.Helper()
	ctx, e := context.Background(), newEnv(t, mutate, "images")
	d := &imageDriver{images: true}
	for _, f := range e.drivers {
		d.Driver = f
	}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: "test-" + e.ws, ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[row.ID] == nil {
				return nil, context.Canceled
			}
			return d, nil
		}}})
	t.Cleanup(e.svc.Stop)
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	info := sandbox.RepoInfo{Repo: "github.com/acme/image-" + uuid.NewString()[:8], DefaultBranch: "main", Enabled: true}
	proj := repoProject(t, e, "https://"+info.Repo)
	if _, err := e.store.CreateEnvironment(ctx, machines.Environment{WorkspaceID: e.ws, ProjectID: proj.ID, Name: "image", Source: "app",
		Spec: machines.EnvironmentSpec{FormatVersion: 1, Image: "team/base:2", Repositories: []machines.EnvironmentRepo{{URL: proj.RepoURL}}}}, "t", ""); err != nil {
		t.Fatal(err)
	}
	return e, d, proj, info
}

func (e *env) startIn(proj protocol.Project) (*sandbox.Started, error) {
	e.t.Helper()
	th, err := e.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: e.ws, ProjectID: proj.ID, Title: "image", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.svc.Ensure(context.Background(), sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, ProjectID: proj.ID, TurnID: "trn_" + uuid.NewString()[:6]})
}

// An image that the provider can't start costs a project its image, not its sandbox, and the service doesn't count as broken. An
// unclear answer is no refusal (TON-611).
func TestAnImageThatTheProviderRefuses(t *testing.T) {
	e, d, proj, _ := imageEnv(t, longLived)
	for name, refusal := range map[string]*sandbox.ProviderError{
		"it names the image":   {Op: "create", Status: 422, Message: "no such image", Kind: sandbox.ErrImage},
		"it gives no reason":   {Op: "create", Status: 422, Message: "no such image"},
		"at the end of a pull": {Op: "create", Message: "no such image", Kind: sandbox.ErrImage},
	} {
		before := len(d.specs)
		d.FailNext("create", refusal)
		st, err := e.startIn(proj)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tries := d.specs[before:]; len(tries) != 2 || tries[0].Image != "team/base:2" || tries[1].Image != "" || tries[0].Key == tries[1].Key {
			t.Fatalf("%s: tried %+v", name, tries)
		}
		if !st.ImageLeftOut || !strings.Contains(st.ImageError, "no such image") || st.Image != "" {
			t.Fatalf("%s: the thread doesn't hear of it: %+v", name, st)
		}
	}
	d.FailNext("create", &sandbox.ProviderError{Op: "create", Status: 502, Message: "bad gateway", Kind: sandbox.ErrRetryable})
	before := len(d.specs)
	if _, err := e.startIn(proj); err == nil || len(d.specs) != before+1 {
		t.Fatalf("there may be a sandbox already, and it asked for another: %d tries, %v", len(d.specs)-before, err)
	}
}

// While a provider pulls an image, no sweep takes the create for one that got lost (TON-611).
func TestALongPullIsNoLostCreate(t *testing.T) {
	e, d, proj, _ := imageEnv(t, longLived)
	d.slow = 5 * e.cfg.StuckAfter
	done := make(chan error, 1)
	var st *sandbox.Started
	go func() { var err error; st, err = e.startIn(proj); done <- err }()
	for {
		select {
		case err := <-done:
			if err != nil || st.Image != "team/base:2" {
				t.Fatalf("%+v, %v", st, err)
			}
			if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxRunning || r.Spare {
				t.Fatalf("%s, spare %v", r.State, r.Spare)
			}
			return
		case <-time.After(e.cfg.StuckAfter / 6):
			e.svc.Reconcile(context.Background())
		}
	}
}

// A provider that is away after a start of the server counts as it was, so no project changes its image for that (TON-611).
func TestAProviderThatIsAwayStillStartsImages(t *testing.T) {
	e, d, _, _ := imageEnv(t, longLived)
	d.silent = true
	if got := e.svc.ImageHere("team/base:2"); got != "" {
		t.Fatalf("nobody has ever heard that it can: %q", got)
	}
	d.silent = false
	e.svc.HealthCheckAll(context.Background())
	d.silent = true
	if err := e.svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.svc.ImageHere("team/base:2"); got != "team/base:2" {
		t.Fatalf("its projects would get the default image: %q", got)
	}
	d.silent, d.images = false, false
	if got := e.svc.ImageHere("team/base:2"); got != "" {
		t.Fatalf("it says that it can't: %q", got)
	}
}

// A build that didn't get the project's image makes no snapshot: no sandbox would ever start from it, and nothing would build it
// again (TON-611).
func TestABuildWithoutTheProjectsImageFails(t *testing.T) {
	ctx := context.Background()
	e, d, proj, info := imageEnv(t, longLived)
	e.svc.SetSetupRunner(&scrubRunner{})
	d.FailNext("create", &sandbox.ProviderError{Op: "create", Status: 422, Message: "no such image", Kind: sandbox.ErrImage})
	row, err := e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, info, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitSnapshot(t, e, row.ID, "failed"); got.SnapshotRef != "" || !strings.Contains(got.Error, "base image") || !strings.Contains(got.Error, "no such image") {
		t.Fatalf("%q, snapshot %q", got.Error, got.SnapshotRef)
	}
	if _, err = e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, info, ""); err != nil {
		t.Fatal(err)
	}
	if got := waitSnapshot(t, e, row.ID, "ready"); got.Image != "team/base:2" {
		t.Fatalf("built from %q", got.Image)
	}
	d.images = false // no service can start images any more: a snapshot of the default image is what counts then
	if _, err = e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, info, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := waitSnapshot(t, e, row.ID, "ready"); got.Image != "" {
		t.Fatalf("built from %q", got.Image)
	}
}

// The deployment's sizes name templates of E2B. A provider with the open protocol would take such a name for an image (TON-611).
func TestSizesNameNoImageForTheOpenProtocol(t *testing.T) {
	template := func(provider string) string {
		e := newEnv(t, func(c *sandbox.Config) {
			longLived(c)
			for i := range c.Sizes {
				c.Sizes[i].Template = "e2b-template"
			}
		}, "a")
		d := &imageDriver{images: true}
		var id string
		for i, f := range e.drivers {
			id, d.Driver = i, f
		}
		if _, err := e.store.Pool().Exec(context.Background(), `UPDATE cloud_services SET provider = $2 WHERE id = $1`, id, provider); err != nil {
			t.Fatal(err)
		}
		factory := func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if row.ID != id {
				return nil, context.Canceled
			}
			return d, nil
		}
		e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: "test-" + e.ws, ServerWSURL: "ws://test/ws/nodes",
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderID(provider): factory}})
		t.Cleanup(e.svc.Stop)
		if err := e.svc.LoadServices(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ensure(); err != nil {
			t.Fatal(err)
		}
		return d.last().Template
	}
	if got := template("open"); got != "" {
		t.Errorf("the open protocol got %q as an image", got)
	}
	if got := template("fake"); got != "e2b-template" {
		t.Errorf("another provider lost its template: %q", got)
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
