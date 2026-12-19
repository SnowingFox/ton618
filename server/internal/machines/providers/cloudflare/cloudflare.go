// Package cloudflare is the machines.Provider backed by Cloudflare Containers. Each machine
// is a `MachineSandbox` Durable Object in the galaxia machines worker
// (deploy/cloudflare/machines-worker), addressed by the machine id; the provider drives it
// over the worker's authenticated /v1 HTTP API.
//
// Cloudflare containers have no persistent disk and cannot be stopped and restarted: the
// root filesystem survives only as a native snapshot (snapshotContainer), which Cloudflare
// keeps for 30 days after it was taken or last restored. So Stop = snapshot + destroy, Start
// = a new container restored from that snapshot, and the snapshot id is the instance's
// VolumeRef. Containers stop on their own when their Durable Object goes idle, so the worker
// re-arms the inactivity timeout until the lease the controller renews through KeepAlive
// runs out (ManagedLifecycle).
package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

const (
	// DefaultImage is the image name the worker registers (wrangler `containers[].images`).
	DefaultImage = "machine"
	// SnapshotTTL is Cloudflare's container snapshot retention, refreshed on every restore.
	SnapshotTTL = 30 * 24 * time.Hour
	// MaxVCPU, MaxMemoryGB and MaxDiskGB are Cloudflare's per-instance limits.
	MaxVCPU     = 4
	MaxMemoryGB = 12
	MaxDiskGB   = 20

	// Label keys stamped on every container (Cloudflare allows 10 labels: names <= 16 bytes,
	// values <= 64 bytes). The worker adds ton618.machine and ton618.gen itself.
	LabelWorkspace = "ton618.ws"
	LabelSize      = "ton618.size"
)

// Instance is a Cloudflare custom instance type for `ctx.container.start({instance})`.
type Instance struct {
	VCPU      float64 `json:"vcpu"`
	MemoryMiB int     `json:"memoryMib"`
	DiskMB    int     `json:"diskMb"`
}

// sizeInstances maps galaxia sizes onto Cloudflare custom instance types. galaxia sizes promise
// 64 GB of disk; Cloudflare caps a container at 20 GB (disk and snapshot), so Cloudflare
// machines get 20 GB. "large" (4 vCPU / 16 GiB) and up exceed the 12 GiB memory limit and are
// not offered here.
var sizeInstances = map[string]Instance{
	"small":  {VCPU: 1, MemoryMiB: 4096, DiskMB: 20_000},
	"medium": {VCPU: 2, MemoryMiB: 8192, DiskMB: 20_000},
}

// SupportedSizes lists the size ids Cloudflare can run, small to large.
var SupportedSizes = []string{"small", "medium"}

// InstanceForSize returns the Cloudflare instance for a galaxia size id.
func InstanceForSize(sizeID string) (Instance, error) {
	inst, ok := sizeInstances[sizeID]
	if !ok {
		return Instance{}, fmt.Errorf("%w: %q needs more than Cloudflare's %d vCPU / %d GiB per container (available: %s)",
			ErrUnsupportedSize, sizeID, MaxVCPU, MaxMemoryGB, strings.Join(SupportedSizes, ", "))
	}
	return inst, nil
}

// Options configures a Provider.
type Options struct {
	WorkerURL  string
	Token      string
	Image      string       // image name in the worker (default DefaultImage)
	HTTPClient *http.Client // default: a client without a global timeout (calls set their own)
	Retry      RetryPolicy  // default DefaultRetryPolicy
	// KeepAliveWindow is the lease Create/Start ask for before the controller's first
	// KeepAlive (default 15m, enough to cover boot). Zero keeps the default.
	KeepAliveWindow time.Duration
	// Now and Sleep are test hooks.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
}

// DefaultKeepAliveWindow covers boot (BootTimeout is 10m) until the controller's first lease.
const DefaultKeepAliveWindow = 15 * time.Minute

// Provider implements machines.Provider for Cloudflare Containers.
type Provider struct {
	c      *client
	image  string
	window time.Duration
	now    func() time.Time
}

var _ machines.Provider = (*Provider)(nil)

// New returns a Provider for the worker at opts.WorkerURL.
func New(opts Options) (*Provider, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.WorkerURL), "/")
	if base == "" {
		return nil, errors.New("cloudflare provider: worker URL is required (GALAXIA_CF_WORKER_URL)")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("cloudflare provider: worker URL %q must be an absolute http(s) URL", opts.WorkerURL)
	}
	token := strings.TrimSpace(opts.Token)
	if token == "" {
		return nil, errors.New("cloudflare provider: token is required (GALAXIA_CF_TOKEN)")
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
	image := strings.TrimSpace(opts.Image)
	if image == "" {
		image = DefaultImage
	}
	window := opts.KeepAliveWindow
	if window <= 0 {
		window = DefaultKeepAliveWindow
	}
	return &Provider{
		c:      &client{baseURL: base, token: token, http: hc, retry: retry, sleep: sleep},
		image:  image,
		window: window,
		now:    now,
	}, nil
}

// RegisterIfEnabled registers the Cloudflare provider on reg when cfg.Cloudflare is
// configured (GALAXIA_CF_WORKER_URL and GALAXIA_CF_TOKEN); otherwise it does nothing.
func RegisterIfEnabled(reg *machines.Registry, cfg config.Config) error {
	if !cfg.Cloudflare.Enabled() {
		return nil
	}
	if reg == nil {
		return errors.New("cloudflare provider: machine registry is nil")
	}
	p, err := New(Options{WorkerURL: cfg.Cloudflare.WorkerURL, Token: cfg.Cloudflare.Token, Image: cfg.Cloudflare.Image})
	if err != nil {
		return err
	}
	reg.Register(p)
	return nil
}

// ID implements machines.Provider.
func (p *Provider) ID() machines.ProviderID { return machines.ProviderCloudflare }

// Capabilities implements machines.Provider.
func (p *Provider) Capabilities() machines.Capabilities {
	return machines.Capabilities{
		PersistentDisk:   false,
		StopStart:        false,
		NativeSnapshot:   true,
		SnapshotTTL:      "720h",
		MemorySnapshot:   false,
		PortForward:      false,
		MaxVCPU:          MaxVCPU,
		MaxMemoryGB:      MaxMemoryGB,
		MaxDiskGB:        MaxDiskGB,
		Sizes:            append([]string(nil), SupportedSizes...),
		ManagedLifecycle: true,
		Local:            false,
	}
}

// Available implements machines.Provider: the worker answers /v1/health with our token.
func (p *Provider) Available(ctx context.Context) error {
	var out struct {
		OK bool `json:"ok"`
	}
	if err := p.c.do(ctx, http.MethodGet, "/v1/health", requestTimeout, nil, &out); err != nil {
		return err
	}
	if !out.OK {
		return errors.New("cloudflare machines worker reported unhealthy")
	}
	return nil
}

// startRequest is the worker's POST /v1/machines/:id/start body.
type startRequest struct {
	Generation     int64             `json:"generation"`
	Resume         bool              `json:"resume,omitempty"`
	Image          string            `json:"image,omitempty"`
	SnapshotID     string            `json:"snapshotId,omitempty"`
	Instance       *Instance         `json:"instance,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
	KeepAliveUntil string            `json:"keepAliveUntil,omitempty"`
}

type machineStatus struct {
	MachineID     string            `json:"machineId"`
	Running       bool              `json:"running"`
	State         string            `json:"state"` // running | stopped | failed
	Generation    int64             `json:"generation"`
	Image         string            `json:"image"`
	SnapshotID    string            `json:"snapshotId"`
	SnapshotOwned bool              `json:"snapshotOwned"`
	Labels        map[string]string `json:"labels"`
	StopReason    string            `json:"stopReason"`
	ExitCode      *int              `json:"exitCode"`
}

type startReply struct {
	Started bool          `json:"started"`
	Machine machineStatus `json:"machine"`
}

// Create implements machines.Provider: starts the machine's generation from
// req.NativeSnapshot when set, otherwise from req.Image (an image name registered in the
// worker, or a Cloudflare registry reference), otherwise the configured image. A retry for a
// generation that is already running returns its status without starting another container.
func (p *Provider) Create(ctx context.Context, req machines.CreateRequest) (machines.InstanceStatus, error) {
	if strings.TrimSpace(req.MachineID) == "" {
		return machines.InstanceStatus{}, errors.New("cloudflare create: machine id is required")
	}
	if req.Generation < 1 {
		return machines.InstanceStatus{}, fmt.Errorf("cloudflare create: generation must be >= 1, got %d", req.Generation)
	}
	inst, err := InstanceForSize(req.Size.ID)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	body := startRequest{
		Generation:     req.Generation,
		Instance:       &inst,
		Env:            req.Env,
		Labels:         containerLabels(req),
		KeepAliveUntil: p.now().Add(p.window).UTC().Format(time.RFC3339),
	}
	if snap := strings.TrimSpace(req.NativeSnapshot); snap != "" {
		body.SnapshotID = snap
	} else if img := strings.TrimSpace(req.Image); img != "" {
		body.Image = img
	} else {
		body.Image = p.image
	}
	return p.start(ctx, req.MachineID, body)
}

// Start implements machines.Provider. Cloudflare cannot restart a stopped container, so this
// starts a new container for inst.Generation restored from the instance's snapshot
// (inst.VolumeRef) — or, without one, from whatever the worker stored for the machine
// (its last snapshot, else its image) with the stored env, labels and size.
func (p *Provider) Start(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	if inst.Generation < 1 {
		return machines.InstanceStatus{}, fmt.Errorf("cloudflare start: generation must be >= 1, got %d", inst.Generation)
	}
	body := startRequest{
		Generation:     inst.Generation,
		Resume:         true,
		SnapshotID:     strings.TrimSpace(inst.VolumeRef),
		KeepAliveUntil: p.now().Add(p.window).UTC().Format(time.RFC3339),
	}
	return p.start(ctx, inst.MachineID, body)
}

func (p *Provider) start(ctx context.Context, machineID string, body startRequest) (machines.InstanceStatus, error) {
	var out startReply
	if err := p.c.do(ctx, http.MethodPost, machinePath(machineID, "start"), requestTimeout, body, &out); err != nil {
		return machines.InstanceStatus{}, err
	}
	return toInstanceStatus(out.Machine), nil
}

type stopRequest struct {
	Generation            int64  `json:"generation,omitempty"`
	Snapshot              bool   `json:"snapshot"`
	SnapshotName          string `json:"snapshotName,omitempty"`
	ReuseSnapshotWithinMs int64  `json:"reuseSnapshotWithinMs,omitempty"`
}

// StopSnapshotReuse lets Stop reuse a snapshot of the same generation taken this recently
// instead of taking another: the controller's checkpoint flow calls Snapshot and then Stop
// back to back, and each Cloudflare snapshot can be up to 20 GB.
const StopSnapshotReuse = time.Minute

// Stop implements machines.Provider: snapshots the root filesystem (or reuses a snapshot of
// this generation from the last StopSnapshotReuse), then destroys the container. A failed
// snapshot leaves the container running and returns the error, so no work is lost. Stopping a
// machine that is not running is a no-op. The snapshot id shows up as VolumeRef in Inspect.
func (p *Provider) Stop(ctx context.Context, inst machines.Instance) error {
	body := stopRequest{
		Generation:            inst.Generation,
		Snapshot:              true,
		SnapshotName:          snapshotName(inst, "stop"),
		ReuseSnapshotWithinMs: StopSnapshotReuse.Milliseconds(),
	}
	err := p.c.do(ctx, http.MethodPost, machinePath(inst.MachineID, "stop"), longRequestTimeout, body, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

type snapshotRequest struct {
	Generation int64  `json:"generation,omitempty"`
	Name       string `json:"name,omitempty"`
}

type snapshotReply struct {
	SnapshotID string `json:"snapshotId"`
	SizeBytes  int64  `json:"sizeBytes"`
	ExpiresAt  string `json:"expiresAt"`
}

// Snapshot implements machines.Provider with snapshotContainer (root filesystem only; tied to
// the image it was taken from; expires 30 days after creation or the last restore).
func (p *Provider) Snapshot(ctx context.Context, inst machines.Instance, name string) (machines.NativeSnapshotRef, error) {
	if strings.TrimSpace(name) == "" {
		name = snapshotName(inst, "snapshot")
	}
	var out snapshotReply
	body := snapshotRequest{Generation: inst.Generation, Name: name}
	if err := p.c.do(ctx, http.MethodPost, machinePath(inst.MachineID, "snapshot"), longRequestTimeout, body, &out); err != nil {
		return machines.NativeSnapshotRef{}, err
	}
	if out.SnapshotID == "" {
		return machines.NativeSnapshotRef{}, errors.New("cloudflare snapshot: worker returned no snapshot id")
	}
	ref := machines.NativeSnapshotRef{Ref: out.SnapshotID, SizeBytes: out.SizeBytes}
	if t, err := time.Parse(time.RFC3339, out.ExpiresAt); err == nil {
		ref.ExpiresAt = &t
	} else {
		t := p.now().Add(SnapshotTTL).UTC()
		ref.ExpiresAt = &t
	}
	return ref, nil
}

// DeleteSnapshot implements machines.Provider through the worker, which calls the Cloudflare
// API with its CF_API_TOKEN. Without that token it returns ErrSnapshotDeletionUnavailable and
// the snapshot simply expires. A snapshot that is already gone counts as deleted.
func (p *Provider) DeleteSnapshot(ctx context.Context, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	return p.c.do(ctx, http.MethodDelete, "/v1/snapshots/"+url.PathEscape(ref), requestTimeout, nil, nil)
}

// Destroy implements machines.Provider. keepVolume (hibernate) destroys the container but keeps
// the worker's record and the machine's snapshot so Start can restore it; without it the worker
// forgets the machine. Snapshots are never deleted here: reclaim calls DeleteVolume.
func (p *Provider) Destroy(ctx context.Context, inst machines.Instance, keepVolume bool) error {
	if keepVolume {
		body := stopRequest{Generation: inst.Generation, Snapshot: false}
		err := p.c.do(ctx, http.MethodPost, machinePath(inst.MachineID, "stop"), requestTimeout, body, nil)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	path := "/v1/machines/" + url.PathEscape(inst.MachineID)
	if inst.Generation > 0 {
		path += "?generation=" + strconv.FormatInt(inst.Generation, 10)
	}
	return p.c.do(ctx, http.MethodDelete, path, requestTimeout, nil, nil)
}

// DeleteVolume implements machines.Provider: a Cloudflare machine's "volume" is its native
// snapshot, so reclaiming it deletes the snapshot.
func (p *Provider) DeleteVolume(ctx context.Context, volumeRef string, _ string) error {
	return p.DeleteSnapshot(ctx, volumeRef)
}

// Inspect implements machines.Provider. A machine the worker does not know is InstanceMissing.
// An instance of an older generation than the worker's current one is reported destroyed.
func (p *Provider) Inspect(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	var out machineStatus
	err := p.c.do(ctx, http.MethodGet, "/v1/machines/"+url.PathEscape(inst.MachineID), requestTimeout, nil, &out)
	if errors.Is(err, ErrNotFound) {
		return machines.InstanceStatus{ProviderRef: inst.MachineID, VolumeRef: inst.VolumeRef, State: machines.InstanceMissing, Detail: "unknown to the machines worker"}, nil
	}
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	st := toInstanceStatus(out)
	switch {
	case inst.Generation > 0 && out.Generation > inst.Generation:
		st.State = machines.InstanceDestroyed
		st.Detail = fmt.Sprintf("superseded by generation %d", out.Generation)
		st.VolumeRef = inst.VolumeRef
	case inst.Generation > out.Generation:
		st.State = machines.InstanceMissing
		st.Detail = fmt.Sprintf("generation %d was never started (worker is at generation %d)", inst.Generation, out.Generation)
	}
	if st.VolumeRef == "" {
		st.VolumeRef = inst.VolumeRef
	}
	return st, nil
}

type listReply struct {
	Machines []struct {
		MachineID  string `json:"machineId"`
		Generation int64  `json:"generation"`
		State      string `json:"state"`
		SnapshotID string `json:"snapshotId"`
	} `json:"machines"`
}

// List implements machines.Provider: every machine the worker knows. ProviderRef is the
// machine id (one Durable Object per machine); Detail carries the generation.
func (p *Provider) List(ctx context.Context) ([]machines.InstanceStatus, error) {
	var out listReply
	if err := p.c.do(ctx, http.MethodGet, "/v1/machines", requestTimeout, nil, &out); err != nil {
		return nil, err
	}
	res := make([]machines.InstanceStatus, 0, len(out.Machines))
	for _, m := range out.Machines {
		res = append(res, machines.InstanceStatus{
			ProviderRef: m.MachineID,
			VolumeRef:   m.SnapshotID,
			State:       mapState(m.State, m.State == "running"),
			Detail:      fmt.Sprintf("generation %d", m.Generation),
		})
	}
	return res, nil
}

type keepAliveRequest struct {
	Generation int64  `json:"generation,omitempty"`
	Until      string `json:"until"`
}

// KeepAlive implements machines.Provider: extends the worker's lease so it keeps re-arming the
// container's inactivity timeout until `until`. After the lease (plus a 2 minute grace) the
// worker snapshots and stops the container on its own.
func (p *Provider) KeepAlive(ctx context.Context, inst machines.Instance, until time.Time) error {
	body := keepAliveRequest{Generation: inst.Generation, Until: until.UTC().Format(time.RFC3339Nano)}
	return p.c.do(ctx, http.MethodPost, machinePath(inst.MachineID, "keepalive"), requestTimeout, body, nil)
}

// ExecResult is the worker's answer to an exec (debug and health checks only; galaxia runs
// commands through the daemon tunnel).
type ExecResult struct {
	ExitCode  int    `json:"exitCode"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	TimedOut  bool   `json:"timedOut"`
	Truncated bool   `json:"truncated"`
}

// Exec runs argv in the machine's running container. It is not retried: a command whose
// answer was lost may already have run.
func (p *Provider) Exec(ctx context.Context, inst machines.Instance, argv []string, timeout time.Duration) (ExecResult, error) {
	if len(argv) == 0 {
		return ExecResult{}, errors.New("cloudflare exec: argv is required")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	body := map[string]any{"argv": argv, "timeoutMs": timeout.Milliseconds()}
	if inst.Generation > 0 {
		body["generation"] = inst.Generation
	}
	var out ExecResult
	once := *p.c
	once.retry = RetryPolicy{MaxAttempts: 1}
	if err := once.do(ctx, http.MethodPost, machinePath(inst.MachineID, "exec"), timeout+requestTimeout, body, &out); err != nil {
		return ExecResult{}, err
	}
	return out, nil
}

func machinePath(machineID, action string) string {
	return "/v1/machines/" + url.PathEscape(machineID) + "/" + action
}

func toInstanceStatus(m machineStatus) machines.InstanceStatus {
	detail := m.State
	if m.StopReason != "" {
		detail += ": " + m.StopReason
	}
	if m.ExitCode != nil {
		detail += fmt.Sprintf(" (exit %d)", *m.ExitCode)
	}
	if m.Generation > 0 {
		detail += fmt.Sprintf(" [generation %d]", m.Generation)
	}
	st := machines.InstanceStatus{
		ProviderRef: m.MachineID,
		State:       mapState(m.State, m.Running),
		Detail:      detail,
	}
	if m.SnapshotOwned {
		st.VolumeRef = m.SnapshotID
	}
	return st
}

func mapState(state string, running bool) machines.InstanceState {
	switch {
	case running:
		return machines.InstanceRunning
	case state == "failed":
		return machines.InstanceFailed
	case state == "stopped":
		return machines.InstanceStopped
	case state == "running":
		// Recorded as running but the container is gone and the stop is not yet recorded.
		return machines.InstanceStopped
	}
	return machines.InstanceMissing
}

// Cloudflare label limits (`start({labels})`). maxCallerLabels leaves room for the two
// identity labels (ton618.machine, ton618.gen) the worker adds.
const (
	maxCallerLabels    = 8
	maxLabelNameBytes  = 16
	maxLabelValueBytes = 64
)

// containerLabels are the caller's labels plus workspace and size, fitted to Cloudflare's
// limits: labels whose names are too long or contain control characters are dropped, values are
// cut to 64 bytes on a rune boundary, and control characters are removed.
func containerLabels(req machines.CreateRequest) map[string]string {
	out := map[string]string{}
	add := func(k, v string) {
		if k == "" || len(k) > maxLabelNameBytes || hasControl(k) || len(out) >= maxCallerLabels {
			return
		}
		out[k] = truncateBytes(stripControl(v), maxLabelValueBytes)
	}
	if req.WorkspaceID != "" {
		add(LabelWorkspace, req.WorkspaceID)
	}
	if req.Size.ID != "" {
		add(LabelSize, req.Size.ID)
	}
	keys := make([]string, 0, len(req.Labels))
	for k := range req.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, taken := out[k]; !taken && k != "ton618.machine" && k != "ton618.gen" {
			add(k, req.Labels[k])
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, isControl) >= 0
}

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// truncateBytes cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func snapshotName(inst machines.Instance, reason string) string {
	return fmt.Sprintf("galaxia-%s-g%d-%s", inst.MachineID, inst.Generation, reason)
}
