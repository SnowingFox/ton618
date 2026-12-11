// Package agent37 is the machines.Provider backed by agent37 sandboxes
// (https://www.agent37.com/docs/agents-api/), the default cloud sandbox pool in production.
//
// An agent37 instance is a persistent sandbox with its own disk (mounted at /workspace via
// mount_path) that survives stop, start, sleep and restart. It boots from a workspace template:
// the ton618 machine image registered with `make machine-template-agent37`, or a project
// snapshot (a template revision taken with /snapshot). Mapping:
//
//   - ProviderRef and VolumeRef are both "agent37/<instanceId>": agent37 has no detached
//     volumes, the disk belongs to the instance. A new generation that keeps its disk (the
//     controller's recreate with CreateRequest.VolumeRef) therefore reuses the same instance:
//     its env (new node token and generation) is PATCHed and the container is rebuilt with
//     start/restart, so the new generation's ProviderRef equals the old one.
//   - Stop is /sleep (memory and processes kept, not guaranteed), falling back to /stop.
//     Destroy(keepVolume) is /stop (disk kept), otherwise DELETE. DeleteVolume deletes the
//     instance.
//   - auto_sleep is always false: agent37 counts only inbound traffic and exec as activity,
//     never the daemon's outbound WebSocket to ton618, so ton618 sleeps instances itself.
//   - Snapshot publishes a template named after the snapshot (one template per snapshot, since
//     deleting a template deletes every revision) and returns "name@revision".
//   - Instances carry metadata {ton618_machine, ton618_gen, ton618_ws, ton618_scope}; List
//     keeps only this server's scope and MachineRef answers from what List/Create/Inspect saw.
package agent37

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

const (
	// DefaultBaseURL is the agent37 Sandbox API.
	DefaultBaseURL = "https://api.agent37.com/v1"
	// DefaultTemplate is the workspace template `make machine-template-agent37` publishes.
	DefaultTemplate = "ton618-machine"
	// WorkspaceMount is where the instance's disk is mounted. The image keeps its binaries in
	// /opt/ton618 and its user home outside the disk, so the mount hides nothing it ships.
	WorkspaceMount = "/workspace"
	// RefPrefix starts every ProviderRef/VolumeRef.
	RefPrefix = "agent37/"

	// Metadata keys stamped on every instance.
	MetaMachine    = "ton618_machine"
	MetaGeneration = "ton618_gen"
	MetaWorkspace  = "ton618_ws"
	MetaScope      = "ton618_scope"
	MetaSize       = "ton618_size"

	// MaxVCPU, MaxMemoryGB and MaxDiskGB are the limits of agent37's default-type shapes as
	// ton618 uses them (64 GB is ton618's disk tier; agent37's 4/32 shape allows 80).
	MaxVCPU     = 4
	MaxMemoryGB = 32
	MaxDiskGB   = 64

	// requestTimeout bounds one attempt of a quick call; createTimeout one create attempt
	// (POST /instances answers once the instance is running).
	requestTimeout = 30 * time.Second
	createTimeout  = 5 * time.Minute
	logsTimeout    = 10 * time.Second
	// startTimeout bounds start/restart until running (a start may move hosts and copy the
	// disk); snapshotTimeout bounds a snapshot until its template is ready.
	startTimeout    = 10 * time.Minute
	snapshotTimeout = 30 * time.Minute
	// availableTTL caches a healthy wallet so every wake does not read /billing.
	availableTTL = 30 * time.Second
)

// Shape is an agent37 default-type instance shape.
type Shape struct {
	CPU       int
	MemoryGB  int
	MaxDiskGB int
}

// sizeShapes maps ton618 sizes onto agent37's four default-type shapes. The 8 vCPU / 64 GB
// shape needs type "vm" (2.5x the rate) and is not offered this round, so hyper and bigguy
// are not available on agent37.
var sizeShapes = map[string]Shape{
	"small":  {CPU: 2, MemoryGB: 4, MaxDiskGB: 12},
	"medium": {CPU: 4, MemoryGB: 8, MaxDiskGB: 20},
	"large":  {CPU: 4, MemoryGB: 16, MaxDiskGB: 40},
	"ultra":  {CPU: 4, MemoryGB: 32, MaxDiskGB: 80},
}

// SupportedSizes lists the size ids agent37 runs, small to large.
var SupportedSizes = []string{"small", "medium", "large", "ultra"}

// Resources is an instance shape on the wire (memory and disk in GB).
type Resources struct {
	CPU    int `json:"cpu,omitempty"`
	Memory int `json:"memory,omitempty"`
	Disk   int `json:"disk,omitempty"`
}

// ResourcesForSize returns the agent37 resources for a ton618 size: its shape, with the size's
// disk capped at what the shape allows (small 12, medium 20, large 40, ultra 64 GB).
func ResourcesForSize(size machines.Size) (Resources, error) {
	sh, ok := sizeShapes[size.ID]
	if !ok {
		return Resources{}, fmt.Errorf("%w: %q needs more than agent37's %d vCPU / %d GB default shapes (available: %s)",
			ErrUnsupportedSize, size.ID, MaxVCPU, MaxMemoryGB, strings.Join(SupportedSizes, ", "))
	}
	disk := size.DiskGB
	if disk <= 0 || disk > sh.MaxDiskGB {
		disk = sh.MaxDiskGB
	}
	if disk > MaxDiskGB {
		disk = MaxDiskGB
	}
	if disk < 2 {
		disk = 2
	}
	return Resources{CPU: sh.CPU, Memory: sh.MemoryGB, Disk: disk}, nil
}

// Options configures a Provider.
type Options struct {
	BaseURL  string // default DefaultBaseURL
	APIKey   string // required (sk_live_…)
	Template string // base template for new instances (default DefaultTemplate)
	Region   string // "us" | "eu" | "ap-south"; empty = agent37's default (us)
	Type     string // "default" | "vm" | "performance"; empty = agent37's default
	// Scope is stamped as metadata.ton618_scope and limits List to it, so servers sharing an
	// agent37 workspace never see each other's instances as orphans.
	Scope      string
	HTTPClient *http.Client // default: a client without a global timeout (calls set their own)
	Retry      RetryPolicy  // default DefaultRetryPolicy
	// PollInterval spaces status polls after start, restart and snapshot (default 3s).
	PollInterval time.Duration
	// Now and Sleep are test hooks (Sleep also paces retries and polls).
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
}

// Provider implements machines.Provider and machines.RefInspector for agent37.
type Provider struct {
	c        *client
	template string
	region   string
	typ      string
	scope    string
	poll     time.Duration
	now      func() time.Time

	mu      sync.Mutex
	refs    map[string]refInfo // instance id → owning machine and generation
	availAt time.Time          // last healthy /billing answer
}

type refInfo struct {
	machineID  string
	generation int64
}

var (
	_ machines.Provider     = (*Provider)(nil)
	_ machines.RefInspector = (*Provider)(nil)
	_ machines.Restarter    = (*Provider)(nil)
)

// New returns a Provider for the agent37 API at opts.BaseURL.
func New(opts Options) (*Provider, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("agent37 provider: API URL %q must be an absolute http(s) URL (TON618_AGENT37_URL)", opts.BaseURL)
	}
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return nil, errors.New("agent37 provider: API key is required (TON618_AGENT37_API_KEY)")
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	retry := opts.Retry
	if retry == (RetryPolicy{}) {
		retry = DefaultRetryPolicy
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = 3 * time.Second
	}
	tmpl := strings.TrimSpace(opts.Template)
	if tmpl == "" {
		tmpl = DefaultTemplate
	}
	return &Provider{
		c:        &client{baseURL: base, key: key, http: hc, retry: retry, sleep: sleep, jitter: halfJitter},
		template: tmpl,
		region:   strings.TrimSpace(opts.Region),
		typ:      strings.TrimSpace(opts.Type),
		scope:    strings.TrimSpace(opts.Scope),
		poll:     poll,
		now:      now,
		refs:     map[string]refInfo{},
	}, nil
}

// DisabledReason returns why the agent37 provider stays off ("" when it can register): it
// needs an API key and a public URL agent37 sandboxes can reach (they dial
// wss://<TON618_PUBLIC_URL>/ws/nodes; agent37 blocks private address ranges).
func DisabledReason(cfg config.Config) string {
	if !cfg.Agent37.Enabled() {
		return "TON618_AGENT37_API_KEY is not set"
	}
	pub := strings.TrimSpace(cfg.PublicURL)
	if pub == "" {
		return "TON618_PUBLIC_URL is not set (agent37 sandboxes dial wss://<public URL>/ws/nodes)"
	}
	u, err := url.Parse(pub)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Sprintf("TON618_PUBLIC_URL %q is not an absolute http(s) URL", pub)
	}
	if !publicHost(u.Hostname()) {
		return fmt.Sprintf("TON618_PUBLIC_URL host %q is not reachable from agent37 (loopback or private address)", u.Hostname())
	}
	return ""
}

func publicHost(host string) bool {
	h := strings.ToLower(strings.Trim(host, "[]"))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "host.docker.internal" {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast())
	}
	return true
}

// RegisterIfEnabled registers the agent37 provider on reg when DisabledReason(cfg) is empty;
// otherwise it does nothing (the caller logs the reason). scope separates servers sharing an
// agent37 workspace (main.go passes the same per-database scope as the docker provider).
func RegisterIfEnabled(reg *machines.Registry, cfg config.Config, scope string) error {
	if DisabledReason(cfg) != "" {
		return nil
	}
	if reg == nil {
		return errors.New("agent37 provider: machine registry is nil")
	}
	a := cfg.Agent37
	p, err := New(Options{BaseURL: a.BaseURL, APIKey: a.APIKey, Template: a.Template, Region: a.Region, Type: a.Type, Scope: scope})
	if err != nil {
		return err
	}
	reg.Register(p)
	return nil
}

// ID implements machines.Provider.
func (p *Provider) ID() machines.ProviderID { return machines.ProviderAgent37 }

// Capabilities implements machines.Provider.
func (p *Provider) Capabilities() machines.Capabilities {
	return machines.Capabilities{
		PersistentDisk:   true,
		StopStart:        true,
		NativeSnapshot:   true,
		SnapshotTTL:      "",
		MemorySnapshot:   false, // /sleep keeps memory, but agent37 does not guarantee it
		PortForward:      false,
		MaxVCPU:          MaxVCPU,
		MaxMemoryGB:      MaxMemoryGB,
		MaxDiskGB:        MaxDiskGB,
		Sizes:            append([]string(nil), SupportedSizes...),
		ManagedLifecycle: false, // auto_sleep is off; agent37 never stops an instance on its own
		Local:            false,
	}
}

// --- wire types ---

type statusReason struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Detail    string `json:"detail"`
	Operation string `json:"operation"`
	At        int64  `json:"at"`
}

type instance struct {
	ID           string         `json:"id"`
	Name         *string        `json:"name"`
	Status       string         `json:"status"`
	StatusReason *statusReason  `json:"status_reason"`
	Template     string         `json:"template"`
	Type         string         `json:"type"`
	Region       string         `json:"region"`
	MountPath    string         `json:"mount_path"`
	Resources    Resources      `json:"resources"`
	Metadata     map[string]any `json:"metadata"`
	AutoSleep    bool           `json:"auto_sleep"`
	PastDue      bool           `json:"past_due"`
	Created      int64          `json:"created"`
}

type createRequest struct {
	Template  string            `json:"template,omitempty"`
	Resources *Resources        `json:"resources,omitempty"`
	Type      string            `json:"type,omitempty"`
	Region    string            `json:"region,omitempty"`
	Name      string            `json:"name,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	AutoSleep bool              `json:"auto_sleep"` // always sent: false
	MountPath string            `json:"mount_path,omitempty"`
}

type patchRequest struct {
	Name     string            `json:"name,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

type health struct {
	Running         bool              `json:"running"`
	RestartCount    int               `json:"restart_count"`
	ExitCode        *int              `json:"exit_code"`
	OOMSuspected    bool              `json:"oom_suspected"`
	ResourceVerdict map[string]string `json:"resource_verdict"`
}

type logsReply struct {
	Health *health `json:"health"`
}

type billing struct {
	BalanceUSD    float64 `json:"balance_usd"`
	Tier          int     `json:"tier"`
	MemoryLimitGB int     `json:"memory_limit_gb"`
	PastDue       bool    `json:"past_due"`
}

type templateRevision struct {
	Revision   int64   `json:"revision"`
	SnapshotID *string `json:"snapshot_id"`
	SizeBytes  *int64  `json:"size_bytes"`
}

type template struct {
	Name      string             `json:"name"`
	Status    string             `json:"status"`
	Revision  *int64             `json:"revision"`
	Revisions []templateRevision `json:"revisions"`
}

// --- availability ---

// Available implements machines.Provider: the wallet (GET /billing) is funded and not past
// due. agent37 refuses a create unless the wallet holds a day of the instance's running rate.
func (p *Provider) Available(ctx context.Context) error {
	p.mu.Lock()
	fresh := !p.availAt.IsZero() && p.now().Sub(p.availAt) < availableTTL
	p.mu.Unlock()
	if fresh {
		return nil
	}
	var b billing
	if err := p.c.do(ctx, request{method: http.MethodGet, path: "/billing", out: &b}); err != nil {
		return err
	}
	switch {
	case b.PastDue:
		return errors.New("agent37 workspace is past due: top up the agent37 wallet")
	case b.BalanceUSD <= 0:
		return fmt.Errorf("agent37 wallet is empty (balance $%.2f): top up the agent37 wallet", b.BalanceUSD)
	}
	p.mu.Lock()
	p.availAt = p.now()
	p.mu.Unlock()
	return nil
}

// --- create ---

// Create implements machines.Provider.
//
// Without req.VolumeRef it creates a new instance (POST /instances) from req.NativeSnapshot
// when set (a project snapshot template, "name@rev"), else the configured base template.
// req.Image names a docker image and is ignored: agent37 boots only registered templates. The
// Idempotency-Key derived from req.IdempotencyKey makes retries return the same instance. A
// snapshot that cannot boot this size (agent37 only grows a snapshot's disk, so a Large
// snapshot cannot become a Small sandbox) or no longer exists falls back to the base template:
// a project snapshot never gates boot, the boot hooks clone what is missing.
//
// With req.VolumeRef (the controller keeps the disk across generations) it reuses that
// instance, since an agent37 disk cannot outlive or move between instances: the new
// generation's env is PATCHed (env applies on the next container build) and the container is
// rebuilt (start when stopped, restart when running, start+restart when asleep, because a wake
// restores the old environment). The returned ProviderRef is the same instance. When that
// instance is gone (deleted by agent37 or by hand) a fresh one is created, like docker
// creating an empty volume, and Detail says the disk was lost; Inspect reported the old one
// InstanceMissing with no VolumeRef, which is how the controller can tell beforehand.
func (p *Provider) Create(ctx context.Context, req machines.CreateRequest) (machines.InstanceStatus, error) {
	if strings.TrimSpace(req.MachineID) == "" {
		return machines.InstanceStatus{}, errors.New("agent37 create: machine id is required")
	}
	if req.Generation < 1 {
		return machines.InstanceStatus{}, fmt.Errorf("agent37 create: generation must be >= 1, got %d", req.Generation)
	}
	res, err := ResourcesForSize(req.Size)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if vol := strings.TrimSpace(req.VolumeRef); vol != "" {
		id, ok := ParseRef(vol)
		if !ok {
			return machines.InstanceStatus{}, fmt.Errorf("agent37 create: volume ref %q is not an agent37 instance", vol)
		}
		st, err := p.reuse(ctx, req, id, res)
		if !errors.Is(err, errInstanceGone) {
			return st, err
		}
		st, err = p.createNew(ctx, req, res)
		if err == nil {
			st.Detail += fmt.Sprintf(" (disk lost: instance %s is gone, started on a fresh disk)", id)
		}
		return st, err
	}
	return p.createNew(ctx, req, res)
}

// errInstanceGone means the instance a VolumeRef named no longer exists.
var errInstanceGone = errors.New("agent37 instance is gone")

// resizeBody returns the /resize body moving cur to want, or nil when the shape and disk
// already fit. Disk only grows on agent37, so a smaller wanted disk is left out.
func resizeBody(cur, want Resources) map[string]int {
	body := map[string]int{}
	if want.CPU > 0 && cur.CPU != want.CPU {
		body["cpu"] = want.CPU
	}
	if want.Memory > 0 && cur.Memory != want.Memory {
		body["memory"] = want.Memory
	}
	if len(body) > 0 {
		// Resize takes a valid shape, not half of one.
		body["cpu"], body["memory"] = want.CPU, want.Memory
	}
	if want.Disk > cur.Disk && cur.Disk > 0 {
		body["disk"] = want.Disk
	}
	if len(body) == 0 {
		return nil
	}
	return body
}

func (p *Provider) createNew(ctx context.Context, req machines.CreateRequest, res Resources) (machines.InstanceStatus, error) {
	body := createRequest{
		Template:  p.template,
		Resources: &res,
		Type:      p.typ,
		Region:    p.region,
		Name:      instanceName(req.MachineID, req.Generation),
		Metadata:  p.metadata(req),
		Env:       instanceEnv(req),
		AutoSleep: false,
		MountPath: WorkspaceMount,
	}
	key := idempotencyKey(req)
	snap := strings.TrimSpace(req.NativeSnapshot)
	if snap == "" {
		return p.createAttempt(ctx, body, key)
	}
	// A snapshot fixes type and region (left out, they come from the saved instance). Its disk
	// only grows, so a snapshot serves sizes whose disk is at least the one it was taken on;
	// agent37 answers anything else (and an unknown or unpublished template) with 400
	// invalid_request. The base template is the fallback. The bodies differ, so do the keys.
	fromSnap := body
	fromSnap.Template, fromSnap.Type, fromSnap.Region = snap, "", ""
	st, err := p.createAttempt(ctx, fromSnap, key+"-s")
	if !isCode(err, "invalid_request") {
		return st, err
	}
	st, err2 := p.createAttempt(ctx, body, key)
	if err2 != nil {
		return st, err2
	}
	st.Detail += fmt.Sprintf(" (snapshot %s could not boot this size, started from %s: %v)", snap, p.template, err)
	return st, nil
}

// createAttempt POSTs one create and waits until the instance runs. On failure after the
// instance exists, the returned status carries its ProviderRef so the caller can clean up.
func (p *Provider) createAttempt(ctx context.Context, body createRequest, key string) (machines.InstanceStatus, error) {
	var in instance
	err := p.c.do(ctx, request{method: http.MethodPost, path: "/instances", timeout: createTimeout, body: body, out: &in, idemKey: key, retry: retryCreate})
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if in.ID == "" {
		return machines.InstanceStatus{}, errors.New("agent37 create: response carries no instance id")
	}
	p.remember(in)
	if in.Status != "running" {
		// An idempotent replay of a create still in flight answers with its current state.
		in, err = p.waitRunning(ctx, in.ID, createTimeout, false)
		if err != nil {
			if in.Status == "failed" {
				// A failed create holds nothing worth keeping; the key becomes free again.
				p.deleteBestEffort(ctx, in.ID)
				return machines.InstanceStatus{ProviderRef: FormatRef(in.ID), State: machines.InstanceFailed, Detail: detailOf(in, nil)}, err
			}
			return machines.InstanceStatus{ProviderRef: FormatRef(in.ID), VolumeRef: FormatRef(in.ID), State: mapState(in.Status), Detail: detailOf(in, nil)}, err
		}
	}
	return p.statusOf(in, nil), nil
}

// reuse turns an existing instance into generation req.Generation (see Create). The new env
// reaches the container on its next build: restart (running), start (stopped or failed),
// start then restart (asleep: a wake restores the old environment), or resize when the size
// changed (a resize rebuilds the container like a restart).
func (p *Provider) reuse(ctx context.Context, req machines.CreateRequest, id string, res Resources) (machines.InstanceStatus, error) {
	in, err := p.waitSettled(ctx, id)
	if errors.Is(err, ErrNotFound) || in.Status == "deleted" || in.Status == "deleting" {
		return machines.InstanceStatus{}, errInstanceGone
	}
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if owner := metaString(in.Metadata, MetaMachine); owner != "" && owner != req.MachineID {
		return machines.InstanceStatus{}, fmt.Errorf("agent37 create: instance %s belongs to machine %s, not %s", id, owner, req.MachineID)
	}
	if metaInt(in.Metadata, MetaGeneration) == req.Generation && in.Status == "running" {
		p.remember(in)
		return p.statusOf(in, nil), nil // this generation already runs (a retried Create)
	}

	meta := p.metadata(req)
	delete(meta, MetaGeneration) // recorded only once the container runs the new env
	patch := patchRequest{Name: instanceName(req.MachineID, req.Generation), Metadata: meta, Env: instanceEnv(req)}
	if err := p.c.do(ctx, request{method: http.MethodPatch, path: instancePath(id, ""), body: patch}); err != nil {
		if errors.Is(err, ErrNotFound) {
			return machines.InstanceStatus{}, errInstanceGone
		}
		return machines.InstanceStatus{}, fmt.Errorf("agent37 update env of %s: %w", id, err)
	}
	resize := resizeBody(in.Resources, res)
	note := ""
	rebuild := func() error {
		if resize != nil {
			err := p.c.do(ctx, request{method: http.MethodPost, path: instancePath(id, "resize"), timeout: startTimeout, body: resize})
			if !isCode(err, "invalid_request") {
				return err
			}
			// Disk never shrinks, so a shape whose disk range ends below the current disk
			// (large → small) is refused. Keep the disk and the old shape rather than fail.
			note = fmt.Sprintf(" (kept %d vCPU / %d GB: %v)", in.Resources.CPU, in.Resources.Memory, err)
		}
		return p.action(ctx, id, "restart")
	}
	switch in.Status {
	case "running":
		err = rebuild()
	case "stopped", "failed":
		if err = p.action(ctx, id, "start"); isCode(err, "invalid_request") && in.Status == "failed" {
			err = p.action(ctx, id, "restart") // agent37 may only restart a failed instance
		}
		if err == nil && resize != nil {
			if _, err = p.waitRunning(ctx, id, startTimeout, true); err == nil {
				err = rebuild()
			}
		}
	default: // sleeping: a wake restores the sandbox as it slept, old environment included
		if err = p.action(ctx, id, "start"); err == nil {
			if _, err = p.waitRunning(ctx, id, startTimeout, true); err == nil {
				err = rebuild()
			}
		}
	}
	if errors.Is(err, ErrNotFound) {
		return machines.InstanceStatus{}, errInstanceGone
	}
	if err != nil {
		return machines.InstanceStatus{ProviderRef: FormatRef(id), VolumeRef: FormatRef(id)}, err
	}
	in, err = p.waitRunning(ctx, id, startTimeout, true)
	if err != nil {
		return machines.InstanceStatus{ProviderRef: FormatRef(id), VolumeRef: FormatRef(id), State: mapState(in.Status), Detail: detailOf(in, nil)}, err
	}
	gen := strconv.FormatInt(req.Generation, 10)
	if err := p.c.do(ctx, request{method: http.MethodPatch, path: instancePath(id, ""), body: patchRequest{Metadata: map[string]string{MetaGeneration: gen}}}); err == nil {
		if in.Metadata == nil {
			in.Metadata = map[string]any{}
		}
		in.Metadata[MetaGeneration] = gen
	}
	// Even when the generation could not be recorded, this server knows it: the reconciler
	// keeps an instance that is the machine's current one regardless of its metadata.
	p.rememberRef(id, req.MachineID, req.Generation)
	st := p.statusOf(in, nil)
	st.Detail += note
	return st, nil
}

// --- lifecycle actions ---

// Start implements machines.Provider: POST /start (wakes a sleeper, boots a stopped instance;
// 202 while it moves hosts) and waits until it runs. An instance agent37 no longer knows is
// reported InstanceMissing together with the error.
func (p *Provider) Start(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	id, ok := ParseRef(inst.ProviderRef)
	if !ok {
		return missing(inst), fmt.Errorf("agent37 start: instance ref %q: %w", inst.ProviderRef, ErrNotFound)
	}
	if err := p.action(ctx, id, "start"); err != nil {
		if errors.Is(err, ErrNotFound) {
			return missing(inst), err
		}
		return machines.InstanceStatus{}, err
	}
	in, err := p.waitRunning(ctx, id, startTimeout, true)
	if errors.Is(err, ErrNotFound) {
		return missing(inst), err
	}
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	p.remember(in)
	return p.statusOf(in, nil), nil
}

// Restart implements machines.Restarter: POST /restart rebuilds the running container from its
// image and disk with every process restarted (Stop is a sleep, which keeps them). An instance
// that is not running is started instead.
func (p *Provider) Restart(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	id, ok := ParseRef(inst.ProviderRef)
	if !ok {
		return missing(inst), fmt.Errorf("agent37 restart: instance ref %q: %w", inst.ProviderRef, ErrNotFound)
	}
	err := p.action(ctx, id, "restart")
	if isCode(err, "invalid_request") {
		return p.Start(ctx, inst) // not running: agent37 restarts only running instances
	}
	if errors.Is(err, ErrNotFound) {
		return missing(inst), err
	}
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	in, err := p.waitRunning(ctx, id, startTimeout, true)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	p.remember(in)
	return p.statusOf(in, nil), nil
}

// Stop implements machines.Provider with POST /sleep: compute is released, the disk kept and
// memory and processes saved (best effort, so a wake is fast). When the sleep is refused
// (wrong state, a checkpoint that could not be written) it falls back to /stop, which drops
// memory. A sleep that lost only the memory (memory_not_saved) still counts as asleep. An
// instance that is gone is stopped.
func (p *Provider) Stop(ctx context.Context, inst machines.Instance) error {
	id, ok := ParseRef(inst.ProviderRef)
	if !ok {
		return nil
	}
	err := p.action(ctx, id, "sleep")
	var apiErr *APIError
	switch {
	case err == nil, errors.Is(err, ErrNotFound), isCode(err, "memory_not_saved"):
		return nil
	case !errors.As(err, &apiErr):
		// No answer (the sleep may have happened): asleep already counts.
		if in, gerr := p.get(ctx, id); gerr == nil && (in.Status == "sleeping" || in.Status == "stopped") {
			return nil
		} else if gerr != nil && !errors.Is(gerr, ErrNotFound) {
			return err
		}
	}
	return p.stop(ctx, id)
}

// stop POSTs /stop. Gone, or already down (a sleeper parked in cold storage cannot be
// stopped, a failed instance runs nothing; neither holds compute), counts as stopped.
func (p *Provider) stop(ctx context.Context, id string) error {
	err := p.action(ctx, id, "stop")
	if err == nil || errors.Is(err, ErrNotFound) {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode < 500 {
		if in, gerr := p.get(ctx, id); gerr == nil {
			switch in.Status {
			case "stopped", "sleeping", "failed", "deleted":
				return nil
			}
		} else if errors.Is(gerr, ErrNotFound) {
			return nil
		}
	}
	return err
}

// Destroy implements machines.Provider. keepVolume (retire a generation, hibernate) stops the
// instance: its disk is the machine's volume and a later Create with VolumeRef reuses it.
// Otherwise the instance and its disk are deleted. Gone counts as destroyed.
func (p *Provider) Destroy(ctx context.Context, inst machines.Instance, keepVolume bool) error {
	id, ok := ParseRef(inst.ProviderRef)
	if !ok {
		return nil
	}
	if keepVolume {
		return p.stop(ctx, id)
	}
	return p.delete(ctx, id)
}

// DeleteVolume implements machines.Provider: the volume is the instance, so this deletes it.
func (p *Provider) DeleteVolume(ctx context.Context, volumeRef string, _ string) error {
	id, ok := ParseRef(volumeRef)
	if !ok {
		return nil
	}
	return p.delete(ctx, id)
}

func (p *Provider) delete(ctx context.Context, id string) error {
	err := p.c.do(ctx, request{method: http.MethodDelete, path: instancePath(id, "")})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	p.mu.Lock()
	delete(p.refs, id)
	p.mu.Unlock()
	return nil
}

func (p *Provider) deleteBestEffort(ctx context.Context, id string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	_ = p.delete(dctx, id)
}

// action POSTs a body-less lifecycle action (start, stop, sleep, restart).
func (p *Provider) action(ctx context.Context, id, name string) error {
	r := request{method: http.MethodPost, path: instancePath(id, name), timeout: requestTimeout}
	switch name {
	case "start", "restart":
		r.timeout = startTimeout // a start may move hosts and copy the disk
	case "sleep":
		// A sleep writes the memory checkpoint (slow on a large instance); a failed one has the
		// /stop fallback, so only a definite "try again" is repeated.
		r.timeout, r.retry = startTimeout, retrySafe
	}
	return p.c.do(ctx, r)
}

// KeepAlive implements machines.Provider. auto_sleep is off, so agent37 never sleeps an
// instance on its own and there is nothing to re-arm.
func (p *Provider) KeepAlive(context.Context, machines.Instance, time.Time) error { return nil }

// --- inspect and list ---

// Inspect implements machines.Provider. agent37 statuses map onto instance states: provisioning
// → creating; running, starting, restarting, updating, waking → running; sleeping, stopped,
// stopping → stopped; failed → failed; deleting, deleted → destroyed; unknown (404) → missing.
// For a running or failed instance the health readout (/logs) is read too, so Detail names
// "out of memory" when agent37 suspects an OOM kill.
func (p *Provider) Inspect(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	id, ok := ParseRef(inst.ProviderRef)
	if !ok {
		return missing(inst), nil
	}
	in, err := p.get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		p.mu.Lock()
		delete(p.refs, id)
		p.mu.Unlock()
		return machines.InstanceStatus{ProviderRef: FormatRef(id), State: machines.InstanceMissing, Detail: "unknown to agent37 (deleted)"}, nil
	}
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	p.remember(in)
	var h *health
	if in.Status == "running" || in.Status == "failed" {
		h = p.health(ctx, id)
	}
	return p.statusOf(in, h), nil
}

// health reads the instance's health readout, best effort (nil on any failure).
func (p *Provider) health(ctx context.Context, id string) *health {
	var out logsReply
	if err := p.c.do(ctx, request{method: http.MethodGet, path: instancePath(id, "logs") + "?tail=1", timeout: logsTimeout, out: &out, retry: retrySafe}); err != nil {
		return nil
	}
	return out.Health
}

// List implements machines.Provider: every instance carrying this server's scope (and a
// ton618 machine id) in its metadata.
func (p *Provider) List(ctx context.Context) ([]machines.InstanceStatus, error) {
	var out struct {
		Data []instance `json:"data"`
	}
	if err := p.c.do(ctx, request{method: http.MethodGet, path: "/instances", out: &out}); err != nil {
		return nil, err
	}
	res := make([]machines.InstanceStatus, 0, len(out.Data))
	for _, in := range out.Data {
		if metaString(in.Metadata, MetaMachine) == "" || metaString(in.Metadata, MetaScope) != p.scope {
			continue
		}
		p.remember(in)
		st := p.statusOf(in, nil)
		if g := metaInt(in.Metadata, MetaGeneration); g > 0 {
			st.Detail += fmt.Sprintf(" [generation %d]", g)
		}
		res = append(res, st)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].ProviderRef < res[j].ProviderRef })
	return res, nil
}

// --- snapshots ---

// Snapshot implements machines.Provider: POST /instances/{id}/snapshot publishes the disk as a
// workspace template named name (sanitized to agent37's template name rules), then waits until
// the template is ready, because the build machine is deleted right after and a snapshot whose
// source disappears while saving fails. The ref is "name@revision". It is not retried after an
// answer was lost (a repeat would publish a second revision); a template that already exists
// under the name is adopted instead.
func (p *Provider) Snapshot(ctx context.Context, inst machines.Instance, name string) (machines.NativeSnapshotRef, error) {
	id, ok := ParseRef(inst.ProviderRef)
	if !ok {
		return machines.NativeSnapshotRef{}, fmt.Errorf("agent37 snapshot: instance ref %q: %w", inst.ProviderRef, ErrNotFound)
	}
	tname := TemplateName(name)
	if tname == "" {
		tname = TemplateName(fmt.Sprintf("ton618-snap-%s-g%d-%d", shortID(inst.MachineID), inst.Generation, p.now().Unix()))
	}
	if err := p.guardTemplate(tname); err != nil {
		return machines.NativeSnapshotRef{}, err
	}
	body := map[string]string{"name": tname, "description": fmt.Sprintf("ton618 snapshot of machine %s generation %d", inst.MachineID, inst.Generation)}
	var t template
	err := p.c.do(ctx, request{method: http.MethodPost, path: instancePath(id, "snapshot"), timeout: createTimeout, body: body, out: &t, retry: retrySafe})
	if err != nil {
		var tErr *transportError
		if !errors.As(err, &tErr) {
			return machines.NativeSnapshotRef{}, err
		}
		if gerr := p.getTemplate(ctx, tname, &t); gerr != nil {
			return machines.NativeSnapshotRef{}, err
		}
	}
	if t.Name == "" {
		t.Name = tname
	}
	// The revision this snapshot published; the template's latest may move on later.
	published := t.Revision
	deadline := p.now().Add(snapshotTimeout)
	for t.Status != "ready" {
		if t.Status == "failed" {
			return machines.NativeSnapshotRef{}, fmt.Errorf("agent37 snapshot %s of %s failed", t.Name, id)
		}
		if !p.now().Before(deadline) {
			return machines.NativeSnapshotRef{}, fmt.Errorf("agent37 snapshot %s of %s still %q after %s", t.Name, id, t.Status, snapshotTimeout)
		}
		if err := p.c.sleep(ctx, p.poll); err != nil {
			return machines.NativeSnapshotRef{}, err
		}
		if err := p.getTemplate(ctx, t.Name, &t); err != nil {
			return machines.NativeSnapshotRef{}, err
		}
		if published == nil {
			published = t.Revision
		}
	}
	if len(t.Revisions) == 0 {
		// The snapshot answer lists no revisions; the template detail has the size (best effort).
		var detail template
		if err := p.getTemplate(ctx, t.Name, &detail); err == nil {
			t.Revisions = detail.Revisions
			if published == nil {
				published = detail.Revision
			}
		}
	}
	ref := machines.NativeSnapshotRef{Ref: t.Name}
	if published != nil && *published > 0 {
		ref.Ref = fmt.Sprintf("%s@%d", t.Name, *published)
		for _, r := range t.Revisions {
			if r.Revision == *published && r.SizeBytes != nil {
				ref.SizeBytes = *r.SizeBytes
			}
		}
	}
	return ref, nil
}

func (p *Provider) getTemplate(ctx context.Context, name string, out *template) error {
	*out = template{}
	err := p.c.do(ctx, request{method: http.MethodGet, path: "/templates/" + url.PathEscape(name), out: out})
	return err
}

// DeleteSnapshot implements machines.Provider: DELETE /templates/{name} (every revision of the
// snapshot's template; ton618 uses one template per snapshot). Gone counts as deleted. The base
// template and agent37's system templates are never deleted.
func (p *Provider) DeleteSnapshot(ctx context.Context, ref string) error {
	name, _, _ := strings.Cut(strings.TrimSpace(ref), "@")
	if name == "" {
		return nil
	}
	if err := p.guardTemplate(name); err != nil {
		return err
	}
	err := p.c.do(ctx, request{method: http.MethodDelete, path: "/templates/" + url.PathEscape(name)})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (p *Provider) guardTemplate(name string) error {
	base, _, _ := strings.Cut(p.template, "@")
	if name == base || strings.HasPrefix(name, "agent37-") {
		return fmt.Errorf("agent37: refusing to use %q as a snapshot template (base or system template)", name)
	}
	return nil
}

// --- polling ---

// get reads one instance.
func (p *Provider) get(ctx context.Context, id string) (instance, error) {
	var in instance
	err := p.c.do(ctx, request{method: http.MethodGet, path: instancePath(id, ""), out: &in})
	return in, err
}

// transitional statuses settle on their own.
func transitional(status string) bool {
	switch status {
	case "provisioning", "starting", "stopping", "restarting", "updating", "waking", "deleting":
		return true
	}
	return false
}

// waitSettled polls until the instance leaves a transitional status.
func (p *Provider) waitSettled(ctx context.Context, id string) (instance, error) {
	return p.waitFor(ctx, id, startTimeout, func(in instance) (bool, error) { return !transitional(in.Status), nil })
}

// waitRunning polls until the instance runs. failed is an error at once; deleted is
// ErrNotFound. After an action we started (acted), a stopped or sleeping status is the API
// trailing the change for a few seconds; it becomes an error only after stillDownGrace.
func (p *Provider) waitRunning(ctx context.Context, id string, timeout time.Duration, acted bool) (instance, error) {
	downSince := time.Time{}
	return p.waitFor(ctx, id, timeout, func(in instance) (bool, error) {
		switch in.Status {
		case "running":
			return true, nil
		case "failed":
			return true, fmt.Errorf("agent37 instance %s failed: %s", id, reasonText(in.StatusReason))
		case "deleted", "deleting":
			return true, fmt.Errorf("agent37 instance %s was deleted: %w", id, ErrNotFound)
		case "stopped", "sleeping":
			if !acted {
				return true, fmt.Errorf("agent37 instance %s is %s, not running", id, in.Status)
			}
			if downSince.IsZero() {
				downSince = p.now()
			} else if p.now().Sub(downSince) >= stillDownGrace {
				return true, fmt.Errorf("agent37 instance %s is still %s: %s", id, in.Status, reasonText(in.StatusReason))
			}
		}
		return false, nil
	})
}

// stillDownGrace is how long a status may trail a start before it counts.
const stillDownGrace = 45 * time.Second

func (p *Provider) waitFor(ctx context.Context, id string, timeout time.Duration, done func(instance) (bool, error)) (instance, error) {
	deadline := p.now().Add(timeout)
	for {
		in, err := p.get(ctx, id)
		if err != nil {
			return in, err
		}
		if ok, derr := done(in); ok || derr != nil {
			return in, derr
		}
		if !p.now().Before(deadline) {
			return in, fmt.Errorf("agent37 instance %s still %q after %s", id, in.Status, timeout)
		}
		if err := p.c.sleep(ctx, p.poll); err != nil {
			return in, err
		}
	}
}

// --- mapping helpers ---

// statusOf builds the InstanceStatus of an instance (h: its health readout, may be nil).
func (p *Provider) statusOf(in instance, h *health) machines.InstanceStatus {
	st := machines.InstanceStatus{ProviderRef: FormatRef(in.ID), State: mapState(in.Status), Detail: detailOf(in, h)}
	if st.State != machines.InstanceDestroyed {
		st.VolumeRef = st.ProviderRef
	}
	return st
}

// mapState maps an agent37 instance status onto an InstanceState.
func mapState(status string) machines.InstanceState {
	switch status {
	case "provisioning":
		return machines.InstanceCreating
	case "running", "starting", "restarting", "updating", "waking":
		return machines.InstanceRunning
	case "sleeping", "stopped", "stopping":
		return machines.InstanceStopped
	case "deleting", "deleted":
		return machines.InstanceDestroyed
	case "failed":
		return machines.InstanceFailed
	}
	return machines.InstanceFailed
}

// detailOf describes an instance for humans and the crash-cause classifier: the status, the
// failure reason, and from the health readout the exit code, restarts and "out of memory".
func detailOf(in instance, h *health) string {
	d := in.Status
	if d == "" {
		d = "unknown"
	}
	if r := in.StatusReason; r != nil && (r.Code != "" || r.Message != "") {
		d += ": " + reasonText(r)
	}
	if in.PastDue {
		d += " (agent37 workspace past due)"
	}
	if h != nil {
		var parts []string
		if h.ExitCode != nil {
			parts = append(parts, fmt.Sprintf("exit %d", *h.ExitCode))
		}
		if h.RestartCount > 0 {
			parts = append(parts, fmt.Sprintf("restarted %d times", h.RestartCount))
		}
		if h.OOMSuspected || strings.EqualFold(h.ResourceVerdict["memory"], "critical") {
			parts = append(parts, "out of memory")
		}
		if len(parts) > 0 {
			d += " (" + strings.Join(parts, ", ") + ")"
		}
	}
	return d
}

func reasonText(r *statusReason) string {
	if r == nil {
		return "no reason given"
	}
	switch {
	case r.Code != "" && r.Message != "":
		return r.Code + ": " + r.Message
	case r.Code != "":
		return r.Code
	case r.Message != "":
		return r.Message
	}
	return "no reason given"
}

func missing(inst machines.Instance) machines.InstanceStatus {
	return machines.InstanceStatus{ProviderRef: inst.ProviderRef, State: machines.InstanceMissing, Detail: "unknown to agent37"}
}

// metadata is the identity metadata of an instance of req (≤ 4 KB on agent37).
func (p *Provider) metadata(req machines.CreateRequest) map[string]string {
	m := map[string]string{
		MetaMachine:    req.MachineID,
		MetaGeneration: strconv.FormatInt(req.Generation, 10),
	}
	if req.WorkspaceID != "" {
		m[MetaWorkspace] = req.WorkspaceID
	}
	if p.scope != "" {
		m[MetaScope] = p.scope
	}
	if req.Size.ID != "" {
		m[MetaSize] = req.Size.ID
	}
	budget := 3 << 10
	for _, k := range sortedKeys(req.Labels) {
		if _, taken := m[k]; taken || strings.HasPrefix(k, "ton618_") {
			continue
		}
		v := req.Labels[k]
		if budget -= len(k) + len(v) + 6; budget < 0 {
			break
		}
		m[k] = v
	}
	return m
}

// envKeyRe is agent37's env key rule; reservedEnv are names agent37 sets itself and refuses.
var (
	envKeyRe    = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	reservedEnv = map[string]bool{
		"AGENT37_INSTANCE_ID": true, "AGENT37_RUNTIME_IMAGE_REF": true, "AGENT37_AGENT_TYPE": true,
		"AGENT37_GATEWAY_PORT": true, "OPENCLAW_GATEWAY_PORT": true, "OPENCLAW_CONTROL_UI_INSTANCE_ORIGIN": true,
	}
)

// instanceEnv is the daemon env of req plus the machine identity (like the docker provider).
// Keys agent37 refuses (lowercase, leading underscore, its reserved names) are left out rather
// than failing the whole boot.
func instanceEnv(req machines.CreateRequest) map[string]string {
	env := map[string]string{}
	for k, v := range req.Env {
		if envKeyRe.MatchString(k) && !reservedEnv[k] {
			env[k] = v
		}
	}
	setDefault(env, "TON618_MACHINE_ID", req.MachineID)
	setDefault(env, "TON618_MACHINE_GENERATION", strconv.FormatInt(req.Generation, 10))
	setDefault(env, "TON618_NODE_ID", machines.NodeIDFor(req.MachineID))
	if req.WorkspaceID != "" {
		setDefault(env, "TON618_WORKSPACE_ID", req.WorkspaceID)
	}
	return env
}

var idemKeyRe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// idempotencyKey is req.IdempotencyKey ("machine/generation") in agent37's alphabet (letters,
// digits, hyphens, underscores; ≤ 255).
func idempotencyKey(req machines.CreateRequest) string {
	k := strings.TrimSpace(req.IdempotencyKey)
	if k == "" {
		k = fmt.Sprintf("%s-g%d", req.MachineID, req.Generation)
	}
	k = strings.Trim(idemKeyRe.ReplaceAllString(k, "-"), "-")
	if len(k) > 240 {
		k = k[:240]
	}
	return "ton618-" + k
}

// instanceName is the instance's label (≤ 60 characters): ton618-<machine8>-g<gen>.
func instanceName(machineID string, gen int64) string {
	return fmt.Sprintf("ton618-%s-g%d", shortID(machineID), gen)
}

func shortID(id string) string {
	if len(id) <= 24 {
		return id
	}
	return id[:8]
}

var templateInvalid = regexp.MustCompile(`[^a-z0-9-]+`)

// TemplateName fits name to agent37's template name rule ^[a-z][a-z0-9-]{1,62}$, keeping
// names under the reserved agent37- prefix out. It returns "" for a name with nothing usable.
func TemplateName(name string) string {
	n := templateInvalid.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	n = strings.Trim(n, "-")
	for strings.Contains(n, "--") {
		n = strings.ReplaceAll(n, "--", "-")
	}
	if n == "" {
		return ""
	}
	if n[0] < 'a' || n[0] > 'z' || strings.HasPrefix(n, "agent37-") {
		n = "t-" + n
	}
	if len(n) > 63 {
		n = strings.TrimRight(n[:63], "-")
	}
	if len(n) < 2 {
		return ""
	}
	return n
}

func instancePath(id, action string) string {
	p := "/instances/" + url.PathEscape(id)
	if action != "" {
		p += "/" + action
	}
	return p
}

func metaString(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	}
	return ""
}

func metaInt(m map[string]any, k string) int64 {
	n, err := strconv.ParseInt(metaString(m, k), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func setDefault(m map[string]string, k, v string) {
	if _, ok := m[k]; !ok {
		m[k] = v
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
