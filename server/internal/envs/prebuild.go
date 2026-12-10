package envs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// MaxPrebuildLogBytes caps a stored build log (the tail is kept).
const MaxPrebuildLogBytes = 256 << 10

// BuildRunner builds one prebuild snapshot: a temporary build machine at size on provider runs
// the environment's setup (clone + initialize for every prebuild repository), is scrubbed of
// secrets and snapshotted. It returns the provider's native snapshot ref.
type BuildRunner interface {
	RunBuild(ctx context.Context, spec machines.EnvironmentSpec, size machines.Size, provider machines.ProviderID, log func(string)) (nativeRef string, err error)
}

// BuildKey is sha256 over the canonical JSON of a prebuild's frozen inputs. Identical inputs
// never rebuild; anything that moved (base image, a repo commit, the env version, the disk
// tier or provider) does.
func BuildKey(in machines.PrebuildInputs) string {
	canon := struct {
		BaseImage  string                       `json:"baseImage"`
		Repos      []machines.PrebuildRepoInput `json:"repos"`
		EnvVersion int                          `json:"envVersion"`
		DiskTier   string                       `json:"diskTier"`
		Size       string                       `json:"size"`
		Provider   machines.ProviderID          `json:"provider"`
	}{
		BaseImage:  in.BaseImageID,
		Repos:      in.Repos,
		EnvVersion: in.EnvVersion,
		DiskTier:   in.DiskTier,
		Size:       in.Size,
		Provider:   in.Provider,
	}
	if canon.BaseImage == "" {
		canon.BaseImage = in.BaseImage
	}
	if canon.Repos == nil {
		canon.Repos = []machines.PrebuildRepoInput{}
	}
	b, _ := json.Marshal(canon)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// BuildTargets returns the (size, disk tier) pairs an environment builds: its own size, plus,
// with "also snapshot smaller sizes", the largest size of every smaller disk tier.
func BuildTargets(spec machines.EnvironmentSpec) []machines.Size {
	own, ok := machines.SizeByID(spec.Size)
	if !ok {
		own, _ = machines.SizeByID(machines.DefaultSize)
	}
	out := []machines.Size{own}
	if !spec.Prebuild.SmallerSizes {
		return out
	}
	largest := map[string]machines.Size{}
	var order []string
	for _, s := range machines.Sizes {
		if s.DiskTier == own.DiskTier {
			continue
		}
		if sizeIndex(s.ID) > sizeIndex(own.ID) {
			continue
		}
		if _, seen := largest[s.DiskTier]; !seen {
			order = append(order, s.DiskTier)
		}
		largest[s.DiskTier] = s
	}
	for _, tier := range order {
		out = append(out, largest[tier])
	}
	return out
}

// PrebuildRepos returns the repositories baked into a prebuild (non-lazy, selected).
func PrebuildRepos(spec machines.EnvironmentSpec) []machines.EnvironmentRepo {
	var out []machines.EnvironmentRepo
	for _, r := range spec.Repositories {
		if InPrebuild(r) {
			out = append(out, r)
		}
	}
	return out
}

// ComputeInputs freezes a build's inputs: base image id, every prebuild repo at its branch
// head, the environment version, disk tier and provider.
func (s *Service) ComputeInputs(ctx context.Context, env machines.Environment, size machines.Size, provider machines.ProviderID, test bool) (machines.PrebuildInputs, error) {
	image := env.Spec.Image
	if image == "" {
		image = s.baseImage
	}
	in := machines.PrebuildInputs{
		BaseImage:  image,
		EnvVersion: env.CurrentVersion,
		DiskTier:   size.DiskTier,
		Size:       size.ID,
		Provider:   provider,
		Repos:      []machines.PrebuildRepoInput{},
		Test:       test,
	}
	id, err := s.images.ImageID(ctx, provider, image)
	if err != nil {
		return in, fmt.Errorf("resolve base image %s: %w", image, err)
	}
	in.BaseImageID = id
	for _, r := range PrebuildRepos(env.Spec) {
		branch, commit, err := s.repos.ResolveBranch(ctx, r.URL, r.Branch)
		if err != nil {
			return in, fmt.Errorf("resolve %s: %w", RepoName(r.URL), err)
		}
		in.Repos = append(in.Repos, machines.PrebuildRepoInput{URL: r.URL, Branch: branch, Commit: commit, Path: RepoPath(r)})
	}
	return in, nil
}

// StartPrebuild queues builds for an environment (one per build target) unless an identical
// build (same build key) is already queued, building or current. test=true is the test lane:
// it builds even when prebuilds are disabled and never becomes current. It returns the
// prebuild of the environment's own size.
func (s *Service) StartPrebuild(ctx context.Context, envID string, test bool, trigger string) (machines.Prebuild, error) {
	if s.builder == nil {
		return machines.Prebuild{}, ErrPrebuildUnavailable
	}
	env, err := s.store.GetEnvironment(ctx, envID)
	if err != nil {
		return machines.Prebuild{}, mapStoreErr(err)
	}
	if trigger == "" {
		trigger = machines.PrebuildTriggerManual
	}
	var first machines.Prebuild
	for i, size := range BuildTargets(env.Spec) {
		p, err := s.queue(ctx, env, size, test, trigger)
		if err != nil {
			if i == 0 {
				return machines.Prebuild{}, err
			}
			continue
		}
		if i == 0 {
			first = p
		}
	}
	return first, nil
}

// queue inserts one prebuild (deduplicated by build key) and starts it in the background.
func (s *Service) queue(ctx context.Context, env machines.Environment, size machines.Size, test bool, trigger string) (machines.Prebuild, error) {
	provider := s.defaultProvider
	in, err := s.ComputeInputs(ctx, env, size, provider, test)
	if err != nil {
		return machines.Prebuild{}, err
	}
	key := BuildKey(in)
	if p, err := s.store.FindActivePrebuild(ctx, env.ID, key, test); err == nil {
		return p, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return machines.Prebuild{}, err
	}
	p, err := s.store.InsertPrebuild(ctx, machines.Prebuild{
		ID:            uuid.NewString(),
		EnvironmentID: env.ID,
		EnvVersion:    env.CurrentVersion,
		BuildKey:      key,
		Provider:      provider,
		SizeTier:      size.DiskTier,
		Status:        machines.PrebuildQueued,
		Inputs:        in,
		Trigger:       trigger,
	})
	if err != nil {
		return machines.Prebuild{}, err
	}
	s.publish(env.ID, p)
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: "prebuild.queued", Source: "envs", Time: s.now(), WorkspaceID: env.WorkspaceID, Severity: "info",
		Data: map[string]any{"prebuildId": p.ID, "environmentId": env.ID, "trigger": trigger, "test": test, "sizeTier": size.DiskTier},
	})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runBuild(env, p, size, test)
	}()
	return p, nil
}

// runBuild executes one queued prebuild: queued → building → ready|failed (|test).
func (s *Service) runBuild(env machines.Environment, p machines.Prebuild, size machines.Size, test bool) {
	select {
	case s.buildSem <- struct{}{}:
	case <-s.runCtx.Done():
		_, _ = s.store.FinishPrebuild(context.Background(), p.ID, machines.PrebuildFailed, "", "", "server shutting down", 0, false)
		return
	}
	defer func() { <-s.buildSem }()

	ctx, cancel := context.WithTimeout(s.runCtx, s.buildTimeout)
	defer cancel()
	if err := s.store.MarkPrebuildBuilding(ctx, p.ID); err != nil {
		return
	}
	if cur, err := s.store.GetPrebuild(ctx, p.ID); err == nil {
		s.publish(env.ID, cur)
	}
	ctx, end := s.tracer.StartSpan(ctx, "prebuild.build")
	started := s.now()
	logs := newBuildLog(MaxPrebuildLogBytes)
	stopFlush := s.flushLogs(ctx, p.ID, logs)
	logs.Line(fmt.Sprintf("prebuild %s: environment %s v%d, size %s (disk tier %s), provider %s%s",
		p.ID, env.ID, env.CurrentVersion, size.ID, size.DiskTier, p.Provider, map[bool]string{true: ", test lane"}[test]))
	for _, r := range p.Inputs.Repos {
		logs.Line(fmt.Sprintf("  %s %s @ %s", r.URL, r.Branch, short(r.Commit)))
	}

	spec := Normalize(env.Spec)
	spec.Repositories = PrebuildRepos(spec)
	// Pin every repository to the frozen commit's branch so the snapshot matches its key.
	for i := range spec.Repositories {
		for _, in := range p.Inputs.Repos {
			if RepoKey(in.URL) == RepoKey(spec.Repositories[i].URL) {
				spec.Repositories[i].Branch = in.Branch
			}
		}
	}
	ref, err := s.builder.RunBuild(ctx, spec, size, p.Provider, logs.Line)
	stopFlush()
	dur := s.now().Sub(started).Milliseconds()
	finishCtx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer fcancel()
	if err != nil {
		logs.Line("build failed: " + err.Error())
		done, ferr := s.store.FinishPrebuild(finishCtx, p.ID, machines.PrebuildFailed, "", logs.String(), err.Error(), dur, false)
		if ferr == nil {
			s.publish(env.ID, done)
		}
		s.sink.Event(telemetry.Event{
			ID: uuid.NewString(), Type: telemetry.EventPrebuildFailed, Source: "envs", Time: s.now(), WorkspaceID: env.WorkspaceID, Severity: "error",
			Data: map[string]any{"prebuildId": p.ID, "environmentId": env.ID, "error": err.Error(), "durationMs": dur, "test": test},
		})
		end(err, map[string]any{"prebuildId": p.ID, "environmentId": env.ID})
		return
	}
	status := machines.PrebuildReady
	if test {
		status = machines.PrebuildTest
	}
	logs.Line("snapshot " + ref)
	done, ferr := s.store.FinishPrebuild(finishCtx, p.ID, status, ref, logs.String(), "", dur, !test)
	if ferr != nil {
		end(ferr, map[string]any{"prebuildId": p.ID, "environmentId": env.ID})
		return
	}
	s.pruneSnapshots(finishCtx, env.ID, logs.Line)
	_ = s.store.UpdatePrebuildLog(finishCtx, p.ID, logs.String())
	if cur, err := s.store.GetPrebuild(finishCtx, p.ID); err == nil {
		done = cur
	}
	s.publish(env.ID, done)
	s.sink.Event(telemetry.Event{
		ID: uuid.NewString(), Type: telemetry.EventPrebuildReady, Source: "envs", Time: s.now(), WorkspaceID: env.WorkspaceID, Severity: "info",
		Data: map[string]any{"prebuildId": p.ID, "environmentId": env.ID, "nativeRef": ref, "durationMs": dur, "test": test, "sizeTier": size.DiskTier},
	})
	end(nil, map[string]any{"prebuildId": p.ID, "environmentId": env.ID, "test": test})
}

// pruneSnapshots deletes provider snapshots that no longer serve machines: superseded builds
// and test-lane builds (a test build proves the whole pipeline, snapshot included, and is then
// discarded because nothing may boot from it). A snapshot still in use (docker refuses to
// remove an image a container was created from) stays and is retried after the next build.
func (s *Service) pruneSnapshots(ctx context.Context, envID string, log func(string)) {
	list, err := s.store.ListPrunablePrebuilds(ctx, envID)
	if err != nil {
		return
	}
	for _, p := range list {
		prov, err := s.providers.Get(p.Provider)
		if err != nil {
			continue
		}
		if err := prov.DeleteSnapshot(ctx, p.NativeRef); err != nil {
			log(fmt.Sprintf("kept snapshot %s of prebuild %s: %v", p.NativeRef, p.ID, firstLine(err.Error())))
			continue
		}
		log(fmt.Sprintf("deleted %s snapshot %s of prebuild %s", p.Status, p.NativeRef, p.ID))
		_ = s.store.ClearPrebuildNativeRef(ctx, p.ID)
	}
}

func (s *Service) publish(envID string, p machines.Prebuild) {
	p.Log = ""
	s.broadcast(protocol.WorkspaceEvent{Type: "prebuild.updated", EnvironmentID: envID, Prebuild: p})
}

// flushLogs stores the running build log every few seconds until stop is called.
func (s *Service) flushLogs(ctx context.Context, id string, logs *buildLog) (stop func()) {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		last := -1
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if v := logs.Version(); v != last {
					last = v
					_ = s.store.UpdatePrebuildLog(ctx, id, logs.String())
				}
			}
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}

// ListPrebuilds returns an environment's prebuilds, newest first (without logs).
func (s *Service) ListPrebuilds(ctx context.Context, envID string) ([]machines.Prebuild, error) {
	if _, err := s.store.GetEnvironment(ctx, envID); err != nil {
		return nil, mapStoreErr(err)
	}
	return s.store.ListPrebuilds(ctx, envID, 50)
}

// GetPrebuild returns one prebuild with its log.
func (s *Service) GetPrebuild(ctx context.Context, id string) (machines.Prebuild, error) {
	p, err := s.store.GetPrebuild(ctx, id)
	if err != nil {
		return machines.Prebuild{}, mapStoreErr(err)
	}
	return p, nil
}

// CheckPrebuilds is one pass of the hourly check: for every environment with prebuilds on,
// recompute the frozen inputs of each build target and queue a build when they differ from
// the current prebuild's. Failed builds are retried on the next pass; identical inputs
// never rebuild.
func (s *Service) CheckPrebuilds(ctx context.Context) error {
	if s.builder == nil {
		return nil
	}
	envs, err := s.store.ListPrebuildEnabledEnvironments(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, env := range envs {
		for _, size := range BuildTargets(env.Spec) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := s.queue(ctx, env, size, false, machines.PrebuildTriggerHourly); err != nil {
				errs = append(errs, fmt.Errorf("environment %s (%s): %w", env.ID, size.DiskTier, err))
			}
		}
	}
	return errors.Join(errs...)
}

// Start marks builds orphaned by a previous process failed and runs the prebuild check loop
// every CheckEvery until Stop.
func (s *Service) Start(logf func(format string, args ...any)) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if n, err := s.store.FailStalePrebuilds(s.runCtx, "the server restarted during the build"); err == nil && n > 0 {
		logf("prebuilds: marked %d interrupted build(s) failed", n)
	}
	if s.builder == nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(s.checkEvery)
		defer t.Stop()
		for {
			select {
			case <-s.runCtx.Done():
				return
			case <-t.C:
				if err := s.CheckPrebuilds(s.runCtx); err != nil && s.runCtx.Err() == nil {
					logf("prebuild check: %v", err)
				}
			}
		}
	}()
}

// Stop cancels running builds and the check loop and waits for them (bounded by ctx).
func (s *Service) Stop(ctx context.Context) {
	s.runCancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// buildLog keeps the tail of a build log, at most max bytes, cut at a line boundary.
type buildLog struct {
	mu      sync.Mutex
	max     int
	b       []byte
	trimmed bool
	version int
}

func newBuildLog(max int) *buildLog { return &buildLog{max: max} }

// Line appends one log line.
func (l *buildLog) Line(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b = append(l.b, strings.TrimRight(s, "\r\n")...)
	l.b = append(l.b, '\n')
	if len(l.b) > l.max {
		cut := len(l.b) - l.max
		if i := strings.IndexByte(string(l.b[cut:]), '\n'); i >= 0 {
			cut += i + 1
		}
		l.b = append([]byte(nil), l.b[cut:]...)
		l.trimmed = true
	}
	l.version++
}

func (l *buildLog) Version() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.version
}

// String returns the log (with a marker when the head was dropped).
func (l *buildLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.trimmed {
		const marker = "[earlier output truncated]\n"
		out := string(l.b)
		if len(out)+len(marker) > l.max {
			out = out[len(out)+len(marker)-l.max:]
		}
		return marker + out
	}
	return string(l.b)
}
