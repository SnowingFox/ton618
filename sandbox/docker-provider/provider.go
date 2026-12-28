package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	protocolVersion = "ton618.sandbox/1"

	labelOurs     = "ton618.provider"
	labelMetadata = "ton618.provider.meta."
	snapshotRepo  = "ton618-snapshot"
	namePrefix    = "ton618-sbx-"
)

type execRequest struct {
	Command        []string          `json:"command"`
	Env            map[string]string `json:"env"`
	Cwd            string            `json:"cwd"`
	User           string            `json:"user"`
	UserEnv        bool              `json:"userEnv"`
	Background     bool              `json:"background"`
	TimeoutSeconds int64             `json:"timeoutSeconds"`
}

type createRequest struct {
	VCPU           int               `json:"vcpu"`
	MemoryMB       int               `json:"memoryMb"`
	DiskMB         int               `json:"diskMb"`
	Image          string            `json:"image"`
	SnapshotID     string            `json:"snapshotId"`
	Hostname       string            `json:"hostname"`
	TimeoutSeconds int64             `json:"timeoutSeconds"`
	Metadata       map[string]string `json:"metadata"`
	Env            map[string]string `json:"env"`
}

type sandboxView struct {
	ID        string            `json:"id"`
	State     string            `json:"state"`
	Image     string            `json:"image,omitempty"`
	VCPU      int64             `json:"vcpu,omitempty"`
	MemoryMB  int64             `json:"memoryMb,omitempty"`
	StartedAt string            `json:"startedAt,omitempty"`
	ExpiresAt string            `json:"expiresAt,omitempty"`
	PausedAt  string            `json:"pausedAt,omitempty"`
	PauseMode string            `json:"pauseMode,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// refusal is an error of the protocol.
type refusal struct {
	status  int
	code    string
	message string
}

func (r *refusal) Error() string { return r.code + ": " + r.message }

var (
	errNotFound = &refusal{404, "not_found", "no such sandbox"}
	errPaused   = &refusal{409, "conflict", "the sandbox is not running"}
	idRe        = regexp.MustCompile(`^[a-f0-9]{24}$`)
	imageRe     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,254}$`)
	hostnameRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	envNameRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	metaNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	snapshotRe  = regexp.MustCompile(`^` + snapshotRepo + `:[a-f0-9]{24}$`)
)

type provider struct {
	cfg config
	d   docker

	mu      sync.Mutex
	expires map[string]time.Time
	locks   map[string]*sync.Mutex
}

func newProvider(cfg config, d docker) *provider {
	return &provider{cfg: cfg, d: d, expires: map[string]time.Time{}, locks: map[string]*sync.Mutex{}}
}

// lock lets one request at a time change a sandbox.
func (p *provider) lock(id string) func() {
	p.mu.Lock()
	l := p.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		p.locks[id] = l
	}
	p.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (p *provider) setExpiry(id string, seconds int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expires[id] = time.Now().Add(time.Duration(min(max(seconds, 30), 7*24*3600)) * time.Second)
}

// find reads a sandbox that this provider made. One that isn't ours doesn't exist for a caller.
func (p *provider) find(ctx context.Context, id string) (container, error) {
	if !idRe.MatchString(id) {
		return container{}, errNotFound
	}
	c, err := p.d.inspect(ctx, namePrefix+id)
	if errors.Is(err, errNoSuch) || err == nil && c.Config.Labels[labelOurs] != "1" {
		return container{}, errNotFound
	}
	return c, err
}

func (p *provider) view(id string, c container) sandboxView {
	v := sandboxView{ID: id, State: "running", Image: c.Config.Image, VCPU: c.HostConfig.NanoCpus / 1e9, MemoryMB: c.HostConfig.Memory >> 20,
		StartedAt: c.State.StartedAt, Metadata: map[string]string{}}
	for k, val := range c.Config.Labels {
		if name, ok := strings.CutPrefix(k, labelMetadata); ok {
			v.Metadata[name] = val
		}
	}
	if !c.State.Running {
		v.State, v.PauseMode, v.PausedAt = "paused", "filesystem", c.State.FinishedAt
		return v
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if t, ok := p.expires[id]; ok {
		v.ExpiresAt = t.UTC().Format(time.RFC3339)
	}
	return v
}

func invalid(format string, args ...any) error {
	return &refusal{422, "invalid", fmt.Sprintf(format, args...)}
}

func (p *provider) checkCreate(r createRequest) error {
	switch {
	case r.VCPU < 1 || r.VCPU > 256:
		return invalid("vcpu must be 1 to 256")
	case r.MemoryMB < 128 || r.MemoryMB > 4<<20:
		return invalid("memoryMb must be at least 128")
	case r.Hostname != "" && !hostnameRe.MatchString(r.Hostname):
		return invalid("hostname is not a host name")
	case r.SnapshotID != "" && !snapshotRe.MatchString(r.SnapshotID):
		return &refusal{404, "not_found", "no such snapshot"}
	case r.DiskMB < 0:
		return invalid("diskMb must not be negative")
	case r.SnapshotID == "" && r.Image != "" && (!imageRe.MatchString(r.Image) || !p.cfg.allows(r.Image)):
		return &refusal{422, "image", fmt.Sprintf("this provider doesn't start the image %q", r.Image)}
	}
	for k := range r.Metadata {
		if !metaNameRe.MatchString(k) {
			return invalid("metadata: %q is not a name", k)
		}
	}
	return checkEnv(r.Env)
}

func checkEnv(env map[string]string) error {
	for k, v := range env {
		if !envNameRe.MatchString(k) {
			return invalid("env: %q is not a name", k)
		}
		if strings.ContainsAny(v, "\n\r\x00") {
			return invalid("env: %s has a line break", k)
		}
	}
	return nil
}

// create starts a sandbox. The same key again gives the one that it made: the name of the container comes from the key, so Docker
// itself lets only one be made.
func (p *provider) create(ctx context.Context, key string, r createRequest) (sandboxView, error) {
	if err := p.checkCreate(r); err != nil {
		return sandboxView{}, err
	}
	id := idFor(key)
	defer p.lock(id)()
	if c, err := p.find(ctx, id); err == nil {
		return p.view(id, c), nil
	} else if !errors.Is(err, errNotFound) {
		return sandboxView{}, err
	}
	if r.SnapshotID == "" && r.Image != "" && r.Image != p.cfg.image {
		if err := p.pull(ctx, r.Image); err != nil {
			return sandboxView{}, err
		}
	}
	image := firstOf(r.SnapshotID, r.Image, p.cfg.image)
	args := []string{"run", "-d", "--init", "--name", namePrefix + id, "--hostname", firstOf(r.Hostname, "cloud"),
		"--label", labelOurs + "=1", "--network", p.cfg.network,
		"--cpus", strconv.Itoa(r.VCPU), "--memory", strconv.Itoa(r.MemoryMB) + "m", "--memory-swap", strconv.Itoa(r.MemoryMB) + "m", "--pids-limit", "4096",
		"--cap-drop", "NET_RAW", "--cap-drop", "MKNOD", "--cap-drop", "SETFCAP", "--restart", "no", "--user", "0:0", "--workdir", "/", "--entrypoint", "sleep"}
	if r.SnapshotID != "" {
		args = append(args, "--pull", "never") // it is only here, and somebody else could offer an image with that name
	}
	if p.cfg.rootApart {
		args = append(args, "--security-opt", "no-new-privileges")
	}
	if p.cfg.diskLimit && r.DiskMB > 0 {
		args = append(args, "--storage-opt", "size="+strconv.Itoa(r.DiskMB)+"m")
	}
	if p.cfg.runtime != "" {
		args = append(args, "--runtime", p.cfg.runtime)
	}
	for _, k := range slices.Sorted(keys(r.Metadata)) {
		args = append(args, "--label", labelMetadata+k+"="+r.Metadata[k])
	}
	for _, k := range slices.Sorted(keys(r.Env)) {
		args = append(args, "-e", k+"="+r.Env[k]) // the protocol allows no secret here
	}
	if _, err := p.d.run(ctx, append(args, image, "infinity")...); err != nil {
		if errors.Is(err, errNoSuch) && r.SnapshotID != "" {
			return sandboxView{}, &refusal{404, "not_found", "no such snapshot"}
		}
		// A container that was made and couldn't start is empty, and nobody has its id yet.
		_, _ = p.d.run(context.WithoutCancel(ctx), "rm", "-f", namePrefix+id)
		if r.SnapshotID == "" && r.Image != "" && r.Image != p.cfg.image && cantRun(err) {
			log.Printf("docker-provider: the image %q: %v", r.Image, err)
			return sandboxView{}, &refusal{422, "image", fmt.Sprintf("Nothing can run in the image %q. The provider's log says why", r.Image)}
		}
		return sandboxView{}, err
	}
	p.setExpiry(id, r.TimeoutSeconds)
	c, err := p.find(ctx, id)
	return p.view(id, c), err
}

// pull gets a project's own image, if it isn't here. Whatever goes wrong with its registry, also a wrong host name, is about this
// image: as an error of the provider it would keep the sandboxes of everybody else out too.
func (p *provider) pull(ctx context.Context, image string) error {
	if _, err := p.d.image(ctx, image); !errors.Is(err, errNoSuch) {
		return err
	}
	_, err := p.d.run(ctx, "pull", "--quiet", image)
	if err == nil || ctx.Err() != nil || strings.Contains(err.Error(), "no space left") || strings.Contains(err.Error(), "Cannot connect to the Docker daemon") {
		return err
	}
	log.Printf("docker-provider: the image %q: %v", image, err)
	return &refusal{422, "image", fmt.Sprintf("Docker can't get the image %q. The provider's log says why", image)}
}

// cantRun reports whether Docker says that nothing can run in an image: it has no shell tools, or is for another processor.
func cantRun(err error) bool {
	for _, says := range []string{"executable file not found", "exec format error", "does not match the specified platform"} {
		if strings.Contains(err.Error(), says) {
			return true
		}
	}
	return false
}

// idFor makes the same id for the same key, and a new one without a key.
func idFor(key string) string {
	if key == "" {
		return randomID()
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:12])
}

type snapshotView struct {
	ID        string `json:"id"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
	CreatedAt string `json:"createdAt"`
}

// snapshot saves the disk of a sandbox. The same key again gives the snapshot that it made, also when its sandbox is gone by now.
func (p *provider) snapshot(ctx context.Context, key, sandboxID string) (snapshotView, error) {
	id := idFor(key)
	ref := snapshotRepo + ":" + id
	defer p.lock("snapshot " + id)()
	v, err := p.d.image(ctx, ref)
	if !errors.Is(err, errNoSuch) {
		return v, err
	}
	if _, err := p.find(ctx, sandboxID); err != nil {
		return snapshotView{}, err
	}
	if _, err := p.d.run(ctx, "commit", "--change", "LABEL "+labelOurs+"=1", namePrefix+sandboxID, ref); err != nil {
		return snapshotView{}, err
	}
	return p.d.image(ctx, ref)
}

func keys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (p *provider) pause(ctx context.Context, id string) (sandboxView, error) {
	defer p.lock(id)()
	return p.pauseLocked(ctx, id)
}

func (p *provider) pauseLocked(ctx context.Context, id string) (sandboxView, error) {
	c, err := p.find(ctx, id)
	if err == nil && c.State.Running {
		if _, err = p.d.run(ctx, "stop", "-t", "10", namePrefix+id); err == nil {
			c, err = p.find(ctx, id)
		}
	}
	if err != nil {
		return sandboxView{}, err
	}
	return p.view(id, c), nil
}

func (p *provider) resume(ctx context.Context, id string, seconds int64) (sandboxView, error) {
	defer p.lock(id)()
	c, err := p.find(ctx, id)
	if err == nil && !c.State.Running {
		if _, err = p.d.run(ctx, "start", namePrefix+id); err == nil {
			c, err = p.find(ctx, id)
		}
	}
	if err != nil {
		return sandboxView{}, err
	}
	p.setExpiry(id, seconds)
	return p.view(id, c), nil
}

// renew moves the end of a running sandbox. It never starts one.
func (p *provider) renew(ctx context.Context, id string, seconds int64) (sandboxView, error) {
	defer p.lock(id)()
	c, err := p.find(ctx, id)
	if err != nil {
		return sandboxView{}, err
	}
	if !c.State.Running {
		return sandboxView{}, errPaused
	}
	p.setExpiry(id, seconds)
	return p.view(id, c), nil
}

func (p *provider) remove(ctx context.Context, id string) error {
	defer p.lock(id)()
	if _, err := p.find(ctx, id); err != nil {
		return err
	}
	if _, err := p.d.run(ctx, "rm", "-f", "-v", namePrefix+id); err != nil && !errors.Is(err, errNoSuch) {
		return err
	}
	p.mu.Lock()
	delete(p.expires, id)
	p.mu.Unlock()
	return nil
}

func (p *provider) exec(ctx context.Context, id string, r execRequest) (execResult, error) {
	if len(r.Command) == 0 {
		return execResult{}, invalid("command is empty")
	}
	if err := checkEnv(r.Env); err != nil {
		return execResult{}, err
	}
	c, err := p.find(ctx, id)
	if err != nil {
		return execResult{}, err
	}
	if !c.State.Running {
		return execResult{}, errPaused
	}
	return p.d.exec(ctx, namePrefix+id, r)
}

const maxFile = 256 << 20

// writeFile puts a whole file in its place, or none.
func (p *provider) writeFile(ctx context.Context, id, path, user string, body io.Reader) error {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\n\r\x00") {
		return invalid("path must be absolute")
	}
	c, err := p.find(ctx, id)
	if err != nil {
		return err
	}
	if !c.State.Running {
		return errPaused
	}
	return p.d.write(ctx, namePrefix+id, path, user, body)
}

func (p *provider) list(ctx context.Context, scope string) ([]sandboxView, error) {
	args := []string{"ps", "-a", "--no-trunc", "--filter", "label=" + labelOurs + "=1", "--format", "{{.Names}}"}
	if scope != "" {
		args = append(args, "--filter", "label="+labelMetadata+"ton618.scope="+scope)
	}
	out, err := p.d.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	all := []sandboxView{}
	for _, name := range strings.Fields(out) {
		id := strings.TrimPrefix(name, namePrefix)
		c, err := p.find(ctx, id)
		if errors.Is(err, errNotFound) {
			continue // deleted since the list was read
		}
		if err != nil {
			return nil, err
		}
		all = append(all, p.view(id, c))
	}
	return all, nil
}

// stopExpired pauses sandboxes whose time is over, so none runs on when ton618 is away. It never deletes one. After a restart
// of the provider every running sandbox gets a new hour.
func (p *provider) stopExpired(ctx context.Context, every time.Duration) {
	for {
		all, err := p.list(ctx, "")
		if err != nil && ctx.Err() == nil {
			log.Printf("docker-provider: list: %v", err)
		}
		for _, v := range all {
			if v.State != "running" {
				continue
			}
			p.mu.Lock()
			until, known := p.expires[v.ID]
			if !known {
				p.expires[v.ID] = time.Now().Add(time.Hour)
			}
			p.mu.Unlock()
			if known && time.Now().After(until) {
				if err := p.pauseExpired(ctx, v.ID); err != nil {
					log.Printf("docker-provider: pause %s: %v", v.ID, err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// pauseExpired pauses id unless somebody has renewed it in between.
func (p *provider) pauseExpired(ctx context.Context, id string) error {
	defer p.lock(id)()
	p.mu.Lock()
	over := time.Now().After(p.expires[id])
	p.mu.Unlock()
	if !over {
		return nil
	}
	_, err := p.pauseLocked(ctx, id)
	return err
}
