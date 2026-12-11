// Package docker is the local-first machines.Provider: each machine generation is a Docker
// container (`ton618-m-<machineId>-g<generation>`) running the ton618 machine image, with a
// named volume (`ton618-m-<machineId>`) mounted at /workspace that survives stop and
// hibernate. The docker CLI runs on a pool node (the embedded node by default, or a paired
// `ton618-daemon pair --pool` host) through that node's local execution target, so the same
// code drives this computer's Docker and a remote VPS.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	// DefaultImage is the machine base image built by `make machine-image`.
	DefaultImage = "ton618/machine:latest"
	// DefaultPoolNodeID is the embedded node (db.DefaultLocalNodeID).
	DefaultPoolNodeID = "local-node"
	// WorkspaceMount is where the machine volume is mounted.
	WorkspaceMount = "/workspace"
	// SnapshotRepository is the image repository native snapshots are committed to.
	SnapshotRepository = "ton618/prebuild"
	// WorkspaceSeedDir holds a copy of /workspace inside a committed snapshot image. Docker
	// commit never includes volume contents, so Snapshot stages the workspace here and the
	// image entrypoint copies it into a fresh, empty volume on first boot.
	WorkspaceSeedDir = "/opt/ton618/workspace-seed"

	LabelManaged    = "ton618.managed"
	LabelMachine    = "ton618.machine"
	LabelGeneration = "ton618.generation"
	LabelWorkspace  = "ton618.workspace"
	// LabelScope separates servers sharing one Docker daemon (see WithScope).
	LabelScope = "ton618.scope"

	runTimeout      = 2 * time.Minute
	pullTimeout     = 10 * time.Minute
	commitTimeout   = 15 * time.Minute
	stopGraceSecs   = 10
	quickTimeout    = 30 * time.Second
	hostInfoTTL     = 5 * time.Minute
	containerPrefix = "ton618-m-"
)

// ErrContainerMissing means the instance's container no longer exists on its pool node.
var ErrContainerMissing = errors.New("docker container not found")

// Option customises a Provider.
type Option func(*Provider)

// WithScope labels every container and volume with ton618.scope=<scope> and limits List to
// that scope, so servers (or tests) sharing a Docker daemon never see each other's instances
// as orphans.
func WithScope(scope string) Option {
	return func(p *Provider) { p.scope = strings.TrimSpace(scope) }
}

// WithDefaultImage overrides the image used when a CreateRequest names none.
func WithDefaultImage(image string) Option {
	return func(p *Provider) {
		if s := strings.TrimSpace(image); s != "" {
			p.image = s
		}
	}
}

// Provider implements machines.Provider on Docker.
type Provider struct {
	nodes     node.NodeLookup
	cfg       config.MachinesConfig
	poolNodes []string
	image     string
	scope     string

	hostMu    sync.Mutex
	hostCache map[string]hostInfo
}

type hostInfo struct {
	cpus  int
	memMB int
	at    time.Time
}

var _ machines.Provider = (*Provider)(nil)

// New returns a docker provider that runs the docker CLI on pool nodes looked up in nodes.
// Pool nodes come from cfg.DockerPoolNodes (comma separated); the first one is the default
// for CreateRequests without PoolNodeID. Empty means the embedded node.
func New(nodes node.NodeLookup, cfg config.MachinesConfig, opts ...Option) *Provider {
	p := &Provider{
		nodes:     nodes,
		cfg:       cfg,
		image:     DefaultImage,
		hostCache: map[string]hostInfo{},
	}
	if img := strings.TrimSpace(cfg.Image); img != "" {
		p.image = img
	}
	for _, id := range strings.Split(cfg.DockerPoolNodes, ",") {
		if id = strings.TrimSpace(id); id != "" {
			p.poolNodes = append(p.poolNodes, id)
		}
	}
	if len(p.poolNodes) == 0 {
		p.poolNodes = []string{DefaultPoolNodeID}
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

// ID implements machines.Provider.
func (p *Provider) ID() machines.ProviderID { return machines.ProviderDocker }

// Capabilities implements machines.Provider. There are no size maxima: local hosts clamp
// resources instead (ClampResources).
func (p *Provider) Capabilities() machines.Capabilities {
	return machines.Capabilities{
		PersistentDisk: true,
		StopStart:      true,
		NativeSnapshot: true,
		SnapshotTTL:    "",
		Local:          true,
	}
}

// DefaultPoolNode returns the pool node used when a request names none.
func (p *Provider) DefaultPoolNode() string { return p.poolNodes[0] }

// ContainerName is the container of one machine generation.
func ContainerName(machineID string, generation int64) string {
	return fmt.Sprintf("%s%s-g%d", containerPrefix, machineID, generation)
}

// VolumeName is the default /workspace volume of a machine.
func VolumeName(machineID string) string { return containerPrefix + machineID }

// FormatRef encodes an instance's ProviderRef as `<poolNodeID>/<containerName>`, because
// Instance carries no pool node and every call must reach the same Docker daemon.
func FormatRef(poolNodeID, container string) string { return poolNodeID + "/" + container }

// ParseRef splits a ProviderRef from FormatRef. A bare container name means the default
// pool node (returned as "").
func ParseRef(ref string) (poolNodeID, container string) {
	ref = strings.TrimSpace(ref)
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[:i], ref[i+1:]
	}
	return "", ref
}

// ParseContainerName extracts the machine id and generation from a container name.
func ParseContainerName(name string) (machineID string, generation int64, ok bool) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if !strings.HasPrefix(name, containerPrefix) {
		return "", 0, false
	}
	rest := strings.TrimPrefix(name, containerPrefix)
	i := strings.LastIndex(rest, "-g")
	if i <= 0 {
		return "", 0, false
	}
	g, err := strconv.ParseInt(rest[i+2:], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return rest[:i], g, true
}

// ClampResources computes the docker --cpus and --memory (MiB) for size on a Docker host.
// It honors the requested size verbatim unless an explicit operator cap (cfg.MaxLocalCPU /
// cfg.MaxLocalMemoryMB > 0) is set, or the host Docker daemon itself has fewer CPUs / MiB
// (Docker rejects --cpus above NCPU). Unknown host values (<= 0) skip host-derived caps.
func ClampResources(size machines.Size, cfg config.MachinesConfig, hostCPUs int, hostMemMB int) (cpu float64, memMB int) {
	cpu = float64(size.VCPU)
	if cpu <= 0 {
		cpu = 1
	}
	if cfg.MaxLocalCPU > 0 && cpu > cfg.MaxLocalCPU {
		cpu = cfg.MaxLocalCPU
	}
	if hostCPUs > 0 && cpu > float64(hostCPUs) {
		cpu = float64(hostCPUs)
	}
	cpu = math.Round(cpu*100) / 100

	memMB = size.MemoryGB * 1024
	if memMB <= 0 {
		memMB = 1024
	}
	if cfg.MaxLocalMemoryMB > 0 && memMB > cfg.MaxLocalMemoryMB {
		memMB = cfg.MaxLocalMemoryMB
	}
	if hostMemMB > 0 && memMB > hostMemMB {
		memMB = hostMemMB
	}
	return cpu, memMB
}

// HostResources reports the CPUs and memory (MiB) of a pool node's Docker host (cached).
func (p *Provider) HostResources(ctx context.Context, poolNodeID string) (cpus int, memMB int, err error) {
	poolNodeID = p.pool(poolNodeID)
	p.hostMu.Lock()
	if hi, ok := p.hostCache[poolNodeID]; ok && time.Since(hi.at) < hostInfoTTL {
		p.hostMu.Unlock()
		return hi.cpus, hi.memMB, nil
	}
	p.hostMu.Unlock()

	out, err := p.dockerOK(ctx, poolNodeID, quickTimeout, nil, "info", "--format", "{{.NCPU}} {{.MemTotal}}")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("unexpected docker info output %q", out)
	}
	cpus, _ = strconv.Atoi(fields[0])
	memBytes, _ := strconv.ParseInt(fields[1], 10, 64)
	memMB = int(memBytes / (1 << 20))
	p.hostMu.Lock()
	p.hostCache[poolNodeID] = hostInfo{cpus: cpus, memMB: memMB, at: time.Now()}
	p.hostMu.Unlock()
	return cpus, memMB, nil
}

// EffectiveResources clamps size for a pool node (host lookup failures fall back to the
// config caps alone).
func (p *Provider) EffectiveResources(ctx context.Context, poolNodeID string, size machines.Size) (float64, int) {
	cpus, mem, err := p.HostResources(ctx, poolNodeID)
	if err != nil {
		cpus, mem = 0, 0
	}
	return ClampResources(size, p.cfg, cpus, mem)
}

// Available implements machines.Provider: the default pool node is connected and its
// Docker daemon answers.
func (p *Provider) Available(ctx context.Context) error {
	_, err := p.dockerOK(ctx, p.DefaultPoolNode(), quickTimeout, nil, "info", "--format", "{{.ServerVersion}}")
	return err
}

// Create implements machines.Provider. It is idempotent per (MachineID, Generation): an
// existing container of that generation is inspected and returned as is.
func (p *Provider) Create(ctx context.Context, req machines.CreateRequest) (machines.InstanceStatus, error) {
	if strings.TrimSpace(req.MachineID) == "" {
		return machines.InstanceStatus{}, errors.New("docker create: machine id is required")
	}
	pool := p.pool(req.PoolNodeID)
	name := ContainerName(req.MachineID, req.Generation)
	volume := strings.TrimSpace(req.VolumeRef)
	if volume == "" {
		volume = VolumeName(req.MachineID)
	}

	if st, err := p.inspect(ctx, pool, name); err != nil {
		return machines.InstanceStatus{}, err
	} else if st.State != machines.InstanceMissing {
		return st, nil
	}

	image := strings.TrimSpace(req.NativeSnapshot)
	if image == "" {
		image = strings.TrimSpace(req.Image)
	}
	if image == "" {
		image = p.image
	}
	if err := p.ensureImage(ctx, pool, image); err != nil {
		return machines.InstanceStatus{}, err
	}

	volArgs := []string{"volume", "create"}
	for _, l := range p.identityLabels(req.MachineID, req.WorkspaceID, -1) {
		volArgs = append(volArgs, "--label", l)
	}
	volArgs = append(volArgs, volume)
	if _, err := p.dockerOK(ctx, pool, quickTimeout, nil, volArgs...); err != nil {
		return machines.InstanceStatus{}, err
	}

	cpu, mem := req.EffectiveCPU, req.EffectiveMemMB
	if cpu <= 0 || mem <= 0 {
		ecpu, emem := p.EffectiveResources(ctx, pool, req.Size)
		if cpu <= 0 {
			cpu = ecpu
		}
		if mem <= 0 {
			mem = emem
		}
	}

	env := map[string]string{}
	for k, v := range req.Env {
		env[k] = v
	}
	setDefault(env, "TON618_MACHINE_ID", req.MachineID)
	setDefault(env, "TON618_MACHINE_GENERATION", strconv.FormatInt(req.Generation, 10))
	setDefault(env, "TON618_NODE_ID", machines.NodeIDFor(req.MachineID))
	if req.WorkspaceID != "" {
		setDefault(env, "TON618_WORKSPACE_ID", req.WorkspaceID)
	}

	args := runArgs(name, volume, image, cpu, mem, p.containerLabels(req), env)
	// Env values travel in the docker CLI's environment (`-e KEY` reads them from there), so
	// tokens never appear on a process command line.
	res, err := p.docker(ctx, pool, runTimeout, env, args...)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if res.ExitCode != 0 {
		if strings.Contains(strings.ToLower(res.Stderr), "already in use") {
			// Lost a race with a concurrent Create of the same generation.
			return p.inspect(ctx, pool, name)
		}
		return machines.InstanceStatus{}, fmt.Errorf("docker run %s on %s: %s", name, pool, firstLine(res.Stderr, res.Stdout))
	}
	return p.inspect(ctx, pool, name)
}

func runArgs(name, volume, image string, cpu float64, memMB int, labels []string, env map[string]string) []string {
	// No --init: the machine image runs tini as PID 1 itself (same on every runtime).
	args := []string{"run", "-d", "--name", name}
	for _, l := range labels {
		args = append(args, "--label", l)
	}
	if cpu > 0 {
		args = append(args, "--cpus", strconv.FormatFloat(cpu, 'f', -1, 64))
	}
	if memMB > 0 {
		args = append(args, "--memory", strconv.Itoa(memMB)+"m")
	}
	args = append(args,
		"--add-host", "host.docker.internal:host-gateway",
		"-v", volume+":"+WorkspaceMount,
	)
	for _, k := range sortedKeys(env) {
		args = append(args, "-e", k)
	}
	return append(args, image)
}

// Start implements machines.Provider.
func (p *Provider) Start(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	pool, name := p.resolve(inst)
	res, err := p.docker(ctx, pool, runTimeout, nil, "start", name)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if res.ExitCode != 0 {
		if isMissing(res) {
			return p.missing(pool, name, inst.VolumeRef), fmt.Errorf("docker start %s: %w", name, ErrContainerMissing)
		}
		return machines.InstanceStatus{}, fmt.Errorf("docker start %s on %s: %s", name, pool, firstLine(res.Stderr, res.Stdout))
	}
	return p.inspect(ctx, pool, name)
}

// Stop implements machines.Provider (`docker stop -t 10`). A missing container is stopped.
func (p *Provider) Stop(ctx context.Context, inst machines.Instance) error {
	pool, name := p.resolve(inst)
	res, err := p.docker(ctx, pool, quickTimeout+stopGraceSecs*time.Second, nil, "stop", "-t", strconv.Itoa(stopGraceSecs), name)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 && !isMissing(res) {
		return fmt.Errorf("docker stop %s on %s: %s", name, pool, firstLine(res.Stderr, res.Stdout))
	}
	return nil
}

// Destroy implements machines.Provider. keepVolume keeps /workspace for a later generation.
func (p *Provider) Destroy(ctx context.Context, inst machines.Instance, keepVolume bool) error {
	pool, name := p.resolve(inst)
	res, err := p.docker(ctx, pool, quickTimeout+stopGraceSecs*time.Second, nil, "rm", "-f", name)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 && !isMissing(res) {
		return fmt.Errorf("docker rm %s on %s: %s", name, pool, firstLine(res.Stderr, res.Stdout))
	}
	if keepVolume {
		return nil
	}
	volume := strings.TrimSpace(inst.VolumeRef)
	if volume == "" {
		volume = VolumeName(inst.MachineID)
	}
	return p.DeleteVolume(ctx, volume, pool)
}

// DeleteVolume implements machines.Provider. A missing volume is already deleted.
func (p *Provider) DeleteVolume(ctx context.Context, volumeRef string, poolNodeID string) error {
	volumeRef = strings.TrimSpace(volumeRef)
	if volumeRef == "" {
		return nil
	}
	pool := p.pool(poolNodeID)
	if _, err := p.dockerOK(ctx, pool, quickTimeout, nil, "volume", "rm", "-f", volumeRef); err != nil {
		return err
	}
	return nil
}

var _ machines.VolumeInspector = (*Provider)(nil)

// VolumeExists implements machines.VolumeInspector (`docker volume inspect`): false when Docker
// no longer knows the volume (removed by hand or lost with its pool node's disk).
func (p *Provider) VolumeExists(ctx context.Context, volumeRef, poolNodeID string) (bool, error) {
	volumeRef = strings.TrimSpace(volumeRef)
	if volumeRef == "" {
		return false, nil
	}
	pool := p.pool(poolNodeID)
	res, err := p.docker(ctx, pool, quickTimeout, nil, "volume", "inspect", "--format", "{{.Name}}", volumeRef)
	if err != nil {
		return false, err
	}
	if res.ExitCode != 0 {
		if isMissing(res) {
			return false, nil
		}
		return false, fmt.Errorf("docker volume inspect %s on %s: %s", volumeRef, pool, firstLine(res.Stderr, res.Stdout))
	}
	return true, nil
}

// Inspect implements machines.Provider. A container Docker doesn't know is InstanceMissing.
func (p *Provider) Inspect(ctx context.Context, inst machines.Instance) (machines.InstanceStatus, error) {
	pool, name := p.resolve(inst)
	st, err := p.inspect(ctx, pool, name)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if st.VolumeRef == "" {
		st.VolumeRef = inst.VolumeRef
	}
	return st, nil
}

const inspectFormat = `{{.State.Status}}|{{.State.ExitCode}}|{{.State.OOMKilled}}|{{range .Mounts}}{{if eq .Destination "/workspace"}}{{.Name}}{{end}}{{end}}|{{.State.Error}}`

func (p *Provider) inspect(ctx context.Context, pool, name string) (machines.InstanceStatus, error) {
	res, err := p.docker(ctx, pool, quickTimeout, nil, "inspect", "--type", "container", "--format", inspectFormat, name)
	if err != nil {
		return machines.InstanceStatus{}, err
	}
	if res.ExitCode != 0 {
		if isMissing(res) {
			return p.missing(pool, name, ""), nil
		}
		return machines.InstanceStatus{}, fmt.Errorf("docker inspect %s on %s: %s", name, pool, firstLine(res.Stderr, res.Stdout))
	}
	parts := strings.SplitN(strings.TrimSpace(res.Stdout), "|", 5)
	for len(parts) < 5 {
		parts = append(parts, "")
	}
	status, exitCode, oom, volume, stateErr := parts[0], parts[1], parts[2] == "true", parts[3], parts[4]
	st := machines.InstanceStatus{
		ProviderRef: FormatRef(pool, name),
		VolumeRef:   volume,
		State:       mapState(status),
		Detail:      status,
	}
	switch {
	case oom:
		st.Detail = fmt.Sprintf("%s (exit %s, out of memory)", status, exitCode)
	case status == "exited" || status == "dead":
		st.Detail = fmt.Sprintf("%s (exit %s)", status, exitCode)
	}
	if stateErr != "" {
		st.Detail += ": " + stateErr
	}
	return st, nil
}

// mapState maps a Docker container state onto an InstanceState.
func mapState(status string) machines.InstanceState {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "restarting":
		return machines.InstanceRunning
	case "created":
		return machines.InstanceCreating
	case "exited", "paused":
		return machines.InstanceStopped
	case "removing":
		return machines.InstanceDestroyed
	case "dead":
		return machines.InstanceFailed
	default:
		return machines.InstanceFailed
	}
}

func (p *Provider) missing(pool, name, volume string) machines.InstanceStatus {
	return machines.InstanceStatus{
		ProviderRef: FormatRef(pool, name),
		VolumeRef:   volume,
		State:       machines.InstanceMissing,
		Detail:      "container not found",
	}
}

const listFormat = `{{.Names}}|{{.State}}|{{.Label "ton618.machine"}}|{{.Mounts}}|{{.Status}}|{{.Label "ton618.scope"}}`

// List implements machines.Provider: every managed container (in this provider's scope) on
// every connected pool node. Pool nodes that are offline are skipped; it errors only when
// none could be listed.
func (p *Provider) List(ctx context.Context) ([]machines.InstanceStatus, error) {
	args := []string{"ps", "-a", "--no-trunc", "--filter", "label=" + LabelManaged + "=true"}
	if p.scope != "" {
		args = append(args, "--filter", "label="+LabelScope+"="+p.scope)
	}
	args = append(args, "--format", listFormat)

	var out []machines.InstanceStatus
	var lastErr error
	listed := 0
	for _, pool := range p.poolNodes {
		stdout, err := p.dockerOK(ctx, pool, quickTimeout, nil, args...)
		if err != nil {
			lastErr = err
			continue
		}
		listed++
		for _, line := range strings.Split(stdout, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "|", 6)
			for len(parts) < 6 {
				parts = append(parts, "")
			}
			// Never let an unscoped provider adopt or orphan-destroy containers owned by a scoped server.
			if p.scope == "" && strings.TrimSpace(parts[5]) != "" {
				continue
			}
			name := strings.Split(parts[0], ",")[0]
			volume := ""
			for _, m := range strings.Split(parts[3], ",") {
				if m = strings.TrimSpace(m); strings.HasPrefix(m, containerPrefix) || (volume == "" && m != "") {
					volume = m
				}
			}
			out = append(out, machines.InstanceStatus{
				ProviderRef: FormatRef(pool, name),
				VolumeRef:   volume,
				State:       mapState(parts[1]),
				Detail:      strings.TrimSpace(parts[4]),
			})
		}
	}
	if listed == 0 && lastErr != nil {
		return nil, lastErr
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProviderRef < out[j].ProviderRef })
	return out, nil
}

// Snapshot implements machines.Provider with `docker commit` to ton618/prebuild:<name>.
// /workspace (a volume, which commit skips) is staged into WorkspaceSeedDir first, minus
// /workspace/.ton618 (sessions, worktrees, markers), so a machine created from the snapshot
// with a fresh volume starts with the same checkout. Runtime env the container was started
// with (node token, ids) is reset so it never leaks into the image.
func (p *Provider) Snapshot(ctx context.Context, inst machines.Instance, name string) (machines.NativeSnapshotRef, error) {
	pool, container := p.resolve(inst)
	tag := SnapshotRepository + ":" + sanitizeTag(name)

	stage := fmt.Sprintf(
		"rm -rf %[1]s && mkdir -p %[1]s && cd %[2]s && tar -cf - --exclude=./.ton618 . | tar -xpf - -C %[1]s",
		WorkspaceSeedDir, WorkspaceMount,
	)
	if _, err := p.dockerOK(ctx, pool, commitTimeout, nil, "exec", "-u", "0", container, "sh", "-c", stage); err != nil {
		return machines.NativeSnapshotRef{}, fmt.Errorf("stage workspace for snapshot: %w", err)
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), quickTimeout)
		defer cancel()
		_, _ = p.docker(cleanCtx, pool, quickTimeout, nil, "exec", "-u", "0", container, "rm", "-rf", WorkspaceSeedDir)
	}()

	changes, err := p.envResets(ctx, pool, container)
	if err != nil {
		return machines.NativeSnapshotRef{}, err
	}
	args := []string{"commit"}
	for _, c := range changes {
		args = append(args, "--change", c)
	}
	args = append(args, container, tag)
	if _, err := p.dockerOK(ctx, pool, commitTimeout, nil, args...); err != nil {
		return machines.NativeSnapshotRef{}, err
	}

	ref := machines.NativeSnapshotRef{Ref: tag}
	if out, err := p.dockerOK(ctx, pool, quickTimeout, nil, "image", "inspect", "--format", "{{.Size}}", tag); err == nil {
		ref.SizeBytes, _ = strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	}
	return ref, nil
}

// envResets returns `ENV KEY=<image value>` changes for every variable the container was
// started with beyond (or different from) its image's own environment.
func (p *Provider) envResets(ctx context.Context, pool, container string) ([]string, error) {
	out, err := p.dockerOK(ctx, pool, quickTimeout, nil, "inspect", "--type", "container", "--format", "{{.Config.Image}}\n{{json .Config.Env}}", container)
	if err != nil {
		return nil, err
	}
	image, rawEnv, _ := strings.Cut(strings.TrimSpace(out), "\n")
	var containerEnv []string
	if err := json.Unmarshal([]byte(rawEnv), &containerEnv); err != nil {
		return nil, fmt.Errorf("decode container env: %w", err)
	}
	imageEnv := map[string]string{}
	if rawImg, err := p.dockerOK(ctx, pool, quickTimeout, nil, "image", "inspect", "--format", "{{json .Config.Env}}", image); err == nil {
		var list []string
		if json.Unmarshal([]byte(strings.TrimSpace(rawImg)), &list) == nil {
			for _, kv := range list {
				k, v, _ := strings.Cut(kv, "=")
				imageEnv[k] = v
			}
		}
	}
	var changes []string
	for _, kv := range containerEnv {
		k, v, _ := strings.Cut(kv, "=")
		if iv, ok := imageEnv[k]; ok && iv == v {
			continue
		}
		changes = append(changes, "ENV "+k+"="+strconv.Quote(imageEnv[k]))
	}
	sort.Strings(changes)
	return changes, nil
}

// DeleteSnapshot implements machines.Provider (`docker rmi` on every connected pool node).
func (p *Provider) DeleteSnapshot(ctx context.Context, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	var errs []error
	for _, pool := range p.poolNodes {
		res, err := p.docker(ctx, pool, quickTimeout, nil, "rmi", ref)
		if err != nil {
			if errors.Is(err, node.ErrNodeUnavailable) {
				continue
			}
			errs = append(errs, err)
			continue
		}
		if res.ExitCode != 0 && !isMissing(res) {
			errs = append(errs, fmt.Errorf("docker rmi %s on %s: %s", ref, pool, firstLine(res.Stderr, res.Stdout)))
		}
	}
	return errors.Join(errs...)
}

// KeepAlive implements machines.Provider; Docker never stops containers on its own.
func (p *Provider) KeepAlive(context.Context, machines.Instance, time.Time) error { return nil }

func (p *Provider) ensureImage(ctx context.Context, pool, image string) error {
	res, err := p.docker(ctx, pool, quickTimeout, nil, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil {
		return err
	}
	if res.ExitCode == 0 {
		return nil
	}
	pull, err := p.docker(ctx, pool, pullTimeout, nil, "pull", image)
	if err != nil {
		return err
	}
	if pull.ExitCode != 0 {
		hint := ""
		if image == DefaultImage {
			hint = " (build it there with `make machine-image`)"
		}
		return fmt.Errorf("image %s is not on pool node %s and could not be pulled%s: %s", image, pool, hint, firstLine(pull.Stderr, pull.Stdout))
	}
	return nil
}

func (p *Provider) identityLabels(machineID, workspaceID string, generation int64) []string {
	labels := []string{LabelManaged + "=true", LabelMachine + "=" + machineID}
	if generation >= 0 {
		labels = append(labels, LabelGeneration+"="+strconv.FormatInt(generation, 10))
	}
	if workspaceID != "" {
		labels = append(labels, LabelWorkspace+"="+workspaceID)
	}
	if p.scope != "" {
		labels = append(labels, LabelScope+"="+p.scope)
	}
	return labels
}

// containerLabels are the identity labels plus req.Labels (identity labels win).
func (p *Provider) containerLabels(req machines.CreateRequest) []string {
	own := p.identityLabels(req.MachineID, req.WorkspaceID, req.Generation)
	reserved := map[string]bool{}
	for _, l := range own {
		k, _, _ := strings.Cut(l, "=")
		reserved[k] = true
	}
	var extra []string
	for _, k := range sortedKeys(req.Labels) {
		if !reserved[k] {
			extra = append(extra, k+"="+req.Labels[k])
		}
	}
	return append(own, extra...)
}

func (p *Provider) pool(id string) string {
	if id = strings.TrimSpace(id); id != "" {
		return id
	}
	return p.DefaultPoolNode()
}

// resolve returns the pool node and container of an instance: from its ProviderRef, or
// derived from (MachineID, Generation) when the ref is empty.
func (p *Provider) resolve(inst machines.Instance) (pool, container string) {
	pool, container = ParseRef(inst.ProviderRef)
	if container == "" {
		container = ContainerName(inst.MachineID, inst.Generation)
	}
	return p.pool(pool), container
}

func (p *Provider) target(poolNodeID string) (target.ExecutionTarget, error) {
	rt, err := node.ResolveNode(p.nodes, poolNodeID)
	if err != nil {
		return nil, fmt.Errorf("docker pool node %s: %w", poolNodeID, err)
	}
	return rt.Target(protocol.ExecutionTarget{
		ID:     "docker-pool:" + poolNodeID,
		NodeID: poolNodeID,
		Kind:   protocol.TargetKindLocal,
	})
}

// docker runs the docker CLI on a pool node. A non-zero exit is not an error here.
func (p *Provider) docker(ctx context.Context, pool string, timeout time.Duration, env map[string]string, args ...string) (*target.ExecResult, error) {
	tgt, err := p.target(pool)
	if err != nil {
		return nil, err
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "docker", Args: args, Env: env, Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("docker %s on %s: %w", args[0], pool, err)
	}
	if res == nil {
		return nil, fmt.Errorf("docker %s on %s: no result", args[0], pool)
	}
	return res, nil
}

// dockerOK runs the docker CLI and turns a non-zero exit into an error; it returns stdout.
func (p *Provider) dockerOK(ctx context.Context, pool string, timeout time.Duration, env map[string]string, args ...string) (string, error) {
	res, err := p.docker(ctx, pool, timeout, env, args...)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return res.Stdout, fmt.Errorf("docker %s on %s: %s", strings.Join(args[:min(2, len(args))], " "), pool, firstLine(res.Stderr, res.Stdout))
	}
	return res.Stdout, nil
}

func isMissing(res *target.ExecResult) bool {
	msg := strings.ToLower(res.Stderr + " " + res.Stdout)
	return strings.Contains(msg, "no such container") || strings.Contains(msg, "no such object") ||
		strings.Contains(msg, "no such image") || strings.Contains(msg, "no such volume")
}

func firstLine(texts ...string) string {
	for _, t := range texts {
		if t = strings.TrimSpace(t); t != "" {
			if i := strings.IndexByte(t, '\n'); i >= 0 {
				return strings.TrimSpace(t[:i])
			}
			return t
		}
	}
	return "exit status non-zero"
}

// sanitizeTag makes name a valid docker tag ([A-Za-z0-9_.-], max 128, not starting with . or -).
func sanitizeTag(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	tag := strings.TrimLeft(b.String(), ".-")
	if len(tag) > 128 {
		tag = tag[:128]
	}
	if tag == "" {
		tag = "snapshot-" + strconv.FormatInt(time.Now().Unix(), 10)
	}
	return tag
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
