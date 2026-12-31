package envs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Errors the API maps to status codes.
var (
	ErrNotFound            = errors.New("environment not found")
	ErrConflict            = errors.New("the environment was changed concurrently; reload and try again")
	ErrPrebuildUnavailable = errors.New("no machine provider can build prebuilds")
)

// Store is the database side of the service (satisfied by *db.DB).
type Store interface {
	GetProjectRepoInfo(ctx context.Context, projectID string) (db.ProjectRepoInfo, error)
	GetTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error)

	CreateEnvironment(ctx context.Context, env machines.Environment, author, note string) (machines.Environment, error)
	GetEnvironment(ctx context.Context, id string) (machines.Environment, error)
	GetEnvironmentByProject(ctx context.Context, projectID string) (machines.Environment, error)
	AddEnvironmentVersion(ctx context.Context, envID string, expectedVersion int, spec machines.EnvironmentSpec, source, author, note string) (machines.Environment, error)
	ListEnvironmentVersions(ctx context.Context, envID string) ([]machines.EnvironmentVersion, error)
	GetEnvironmentVersion(ctx context.Context, envID string, version int) (machines.EnvironmentVersion, error)
	ListPrebuildEnabledEnvironments(ctx context.Context) ([]machines.Environment, error)

	InsertPrebuild(ctx context.Context, p machines.Prebuild) (machines.Prebuild, error)
	GetPrebuild(ctx context.Context, id string) (machines.Prebuild, error)
	ListPrebuilds(ctx context.Context, envID string, limit int) ([]machines.Prebuild, error)
	ListCurrentPrebuilds(ctx context.Context, envID string) ([]machines.Prebuild, error)
	FindActivePrebuild(ctx context.Context, envID, buildKey string, test bool) (machines.Prebuild, error)
	MarkPrebuildBuilding(ctx context.Context, id string) error
	FinishPrebuild(ctx context.Context, id string, status machines.PrebuildStatus, nativeRef, logText, errMsg string, durationMS int64, activate bool) (machines.Prebuild, error)
	UpdatePrebuildLog(ctx context.Context, id, logText string) error
	ListPrunablePrebuilds(ctx context.Context, envID string) ([]machines.Prebuild, error)
	ClearPrebuildNativeRef(ctx context.Context, id string) error
	FailStalePrebuilds(ctx context.Context, reason string) (int64, error)
}

// Options configures a Service. Zero values get local-first defaults.
type Options struct {
	// BaseImage is the machine base image (cfg.Machines.Image; "" = the provider's own).
	BaseImage string
	// DefaultProvider is where prebuilds are built and which current prebuild an environment
	// shows (cfg.Machines.DefaultProvider; "" when none is configured).
	DefaultProvider machines.ProviderID
	// Providers is the machine provider registry (prebuild snapshots, image ids).
	Providers *machines.Registry
	// Exec runs commands inside a machine (machineexec.New(nodeHub)).
	Exec machineexec.MachineExec
	// Nodes resolves project targets (default-branch / remote discovery) and the host node.
	Nodes node.NodeLookup
	// Repos reads remote branches and .ton618/setup.json (default: HostRepos on Nodes).
	Repos RepoInspector
	// NoGitHub: the server's code provider is another one (TON-534), so it asks GitHub for no setup file.
	NoGitHub bool
	// Images resolves base image ids for build keys (default: HostImages on Nodes).
	Images ImageResolver
	// Builder builds prebuild snapshots (nil disables prebuild builds).
	Builder BuildRunner
	// Telemetry receives boot.warning and prebuild.* events.
	Telemetry telemetry.Sink
	Tracer    *telemetry.Tracer
	// Broadcast publishes prebuild.updated workspace events (realtimeHub.BroadcastWorkspaceEvent).
	Broadcast func(protocol.WorkspaceEvent)
	// CheckEvery is the prebuild input check interval (TON618_PREBUILD_CHECK_EVERY, default 1h).
	CheckEvery time.Duration
	// MaxConcurrentBuilds bounds parallel prebuild builds (default 1).
	MaxConcurrentBuilds int
	// BuildTimeout bounds one build (default 90m).
	BuildTimeout time.Duration
	// ReadinessPoll is how often a startup entry is probed (default 1s).
	ReadinessPoll time.Duration
	Now           func() time.Time
}

// Service owns dev environments, boot hooks and prebuilds. It implements
// machines.EnvironmentService.
type Service struct {
	store           Store
	baseImage       string
	defaultProvider machines.ProviderID
	providers       *machines.Registry
	exec            machineexec.MachineExec
	nodes           node.NodeLookup
	repos           RepoInspector
	noGitHub        bool
	images          ImageResolver
	builder         BuildRunner
	sink            telemetry.Sink
	tracer          *telemetry.Tracer
	broadcast       func(protocol.WorkspaceEvent)
	checkEvery      time.Duration
	buildTimeout    time.Duration
	readinessPoll   time.Duration
	now             func() time.Time

	buildSem chan struct{}
	createMu sync.Mutex

	runMu     sync.Mutex
	runCtx    context.Context
	runCancel context.CancelFunc
	wg        sync.WaitGroup
}

var _ machines.EnvironmentService = (*Service)(nil)

// NewService returns the environment service.
func NewService(store Store, opts Options) *Service {
	s := &Service{
		store:           store,
		baseImage:       strings.TrimSpace(opts.BaseImage),
		defaultProvider: opts.DefaultProvider,
		providers:       opts.Providers,
		exec:            opts.Exec,
		nodes:           opts.Nodes,
		repos:           opts.Repos,
		noGitHub:        opts.NoGitHub,
		images:          opts.Images,
		builder:         opts.Builder,
		sink:            opts.Telemetry,
		tracer:          opts.Tracer,
		broadcast:       opts.Broadcast,
		checkEvery:      opts.CheckEvery,
		buildTimeout:    opts.BuildTimeout,
		readinessPoll:   opts.ReadinessPoll,
		now:             opts.Now,
	}

	if s.providers == nil {
		s.providers = machines.NewRegistry()
	}
	if s.exec == nil && opts.Nodes != nil {
		s.exec = machineexec.New(opts.Nodes)
	}
	if s.repos == nil {
		s.repos = &HostRepos{Nodes: opts.Nodes}
	}
	if s.images == nil {
		s.images = &HostImages{Nodes: opts.Nodes}
	}
	if s.sink == nil {
		s.sink = telemetry.NoopSink{}
	}
	if s.tracer == nil {
		s.tracer = telemetry.Default()
	}
	if s.broadcast == nil {
		s.broadcast = func(protocol.WorkspaceEvent) {}
	}
	if s.checkEvery <= 0 {
		s.checkEvery = time.Hour
	}
	if s.buildTimeout <= 0 {
		s.buildTimeout = 90 * time.Minute
	}
	if s.readinessPoll <= 0 {
		s.readinessPoll = time.Second
	}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	n := opts.MaxConcurrentBuilds
	if n <= 0 {
		n = 1
	}
	s.buildSem = make(chan struct{}, n)
	s.runCtx, s.runCancel = context.WithCancel(context.Background())
	return s
}

// ParseCheckEvery parses TON618_PREBUILD_CHECK_EVERY (default 1h, minimum 10s).
func ParseCheckEvery(raw string) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || d <= 0 {
		return time.Hour
	}
	if d < 10*time.Second {
		return 10 * time.Second
	}
	return d
}

func mapStoreErr(err error) error {
	switch {
	case errors.Is(err, db.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, db.ErrConflict):
		return ErrConflict
	}
	return err
}

// --- environments ------------------------------------------------------------------------

// GetForProject returns a project's environment, creating the default one (the project's
// repository at its default branch) on first read.
func (s *Service) GetForProject(ctx context.Context, projectID string) (machines.Environment, error) {
	env, err := s.store.GetEnvironmentByProject(ctx, projectID)
	if err == nil {
		return s.withPrebuild(ctx, env), nil
	}
	if !errors.Is(err, db.ErrNotFound) {
		return machines.Environment{}, err
	}
	proj, err := s.store.GetProjectRepoInfo(ctx, projectID)
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	repoURL, branch := s.discoverProjectRepo(ctx, proj)

	s.createMu.Lock()
	defer s.createMu.Unlock()
	if env, err := s.store.GetEnvironmentByProject(ctx, projectID); err == nil {
		return s.withPrebuild(ctx, env), nil
	}
	// A project's default branch may be a local-only branch; pin it only when the remote has
	// it, otherwise machines use the remote's default branch.
	if repoURL != "" && branch != "" {
		if _, _, err := s.repos.ResolveBranch(ctx, repoURL, branch); errors.Is(err, ErrBranchNotFound) {
			branch = ""
		}
	}
	spec := Normalize(DefaultSpec(repoURL, branch))
	env, err = s.store.CreateEnvironment(ctx, machines.Environment{
		WorkspaceID: proj.WorkspaceID,
		ProjectID:   proj.ProjectID,
		Name:        proj.Name,
		Source:      machines.EnvironmentSourceApp,
		Spec:        spec,
	}, "system", "default environment")
	if errors.Is(err, db.ErrConflict) {
		env, err = s.store.GetEnvironmentByProject(ctx, projectID)
	}
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	return s.withPrebuild(ctx, env), nil
}

// discoverProjectRepo returns the project's repository URL and default branch: the stored
// repo_url, else the origin remote of the project checkout on its (awake, non-machine) target. It
// only fills a new environment: the project's own address changes when a person saves one (TON-368).
// The branch is the project's default branch, else origin/HEAD; empty means "the remote's
// default branch" (never the branch that happens to be checked out locally).
func (s *Service) discoverProjectRepo(ctx context.Context, p db.ProjectRepoInfo) (string, string) {
	repoURL, branch := strings.TrimSpace(p.RepoURL), strings.TrimSpace(p.DefaultBranch)
	if repoURL != "" || s.nodes == nil || strings.TrimSpace(p.Cwd) == "" {
		return repoURL, branch
	}
	tgtCfg, err := s.store.GetTarget(ctx, p.TargetID)
	if err != nil || tgtCfg.MachineID != "" {
		return repoURL, branch // never wake a machine to read a remote
	}
	rt, err := node.ResolveTargetNode(s.nodes, tgtCfg)
	if err != nil {
		return repoURL, branch
	}
	tgt, err := rt.Target(tgtCfg)
	if err != nil {
		return repoURL, branch
	}
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := tgt.ExecOnce(qctx, target.ExecRequest{
		Command: target.RemoteAddressShellFn + `name=origin; git remote get-url origin >/dev/null 2>&1 || name=$(git remote | head -n1); remote_address . "$name"; ` +
			`echo "--"; git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null || true`,
		Cwd:     p.Cwd,
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil || res == nil {
		return repoURL, branch
	}
	remotePart, branchPart, _ := strings.Cut(res.Stdout, "\n--\n")
	if u := target.ParseRemoteAddress(remotePart); u != "" && validRepoURL(u) {
		repoURL = u
	}
	if branch == "" {
		branch = strings.TrimPrefix(firstLine(branchPart), "origin/")
	}
	return repoURL, branch
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

// Get returns an environment with its current prebuild.
func (s *Service) Get(ctx context.Context, envID string) (machines.Environment, error) {
	env, err := s.store.GetEnvironment(ctx, envID)
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	return s.withPrebuild(ctx, env), nil
}

func (s *Service) withPrebuild(ctx context.Context, env machines.Environment) machines.Environment {
	cur, err := s.store.ListCurrentPrebuilds(ctx, env.ID)
	if err != nil || len(cur) == 0 {
		return env
	}
	tier := ""
	if sz, ok := machines.SizeByID(env.Spec.Size); ok {
		tier = sz.DiskTier
	}
	best := 0
	for i := range cur {
		if scoreOf(cur[i], s.defaultProvider, tier) > scoreOf(cur[best], s.defaultProvider, tier) {
			best = i
		}
	}
	p := cur[best]
	env.CurrentPrebuild = &p
	return env
}

// scoreOf ranks current prebuilds for display: the default provider first, then the
// environment's own disk tier.
func scoreOf(p machines.Prebuild, provider machines.ProviderID, tier string) int {
	score := 0
	if p.Provider == provider {
		score += 2
	}
	if p.SizeTier == tier {
		score++
	}
	return score
}

// Update saves spec as a new version. Repositories owned by their .ton618/setup.json keep
// their scripts/timeouts and file entries (edits to them are rejected).
func (s *Service) Update(ctx context.Context, envID string, spec machines.EnvironmentSpec, author, note string) (machines.Environment, error) {
	cur, err := s.store.GetEnvironment(ctx, envID)
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	next, err := EnforceRepoOwned(cur.Spec, Normalize(spec))
	if err != nil {
		return machines.Environment{}, err
	}
	next = Normalize(next)
	if err := Validate(next); err != nil {
		return machines.Environment{}, err
	}
	next = keepNoSize(cur.Spec, spec, next)
	if author == "" {
		author = "user"
	}
	env, err := s.store.AddEnvironmentVersion(ctx, envID, cur.CurrentVersion, next, SpecSource(next), author, note)
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	return s.withPrebuild(ctx, env), nil
}

// Versions lists an environment's versions, newest first.
func (s *Service) Versions(ctx context.Context, envID string) ([]machines.EnvironmentVersion, error) {
	if _, err := s.store.GetEnvironment(ctx, envID); err != nil {
		return nil, mapStoreErr(err)
	}
	return s.store.ListEnvironmentVersions(ctx, envID)
}

// Rollback saves a copy of version's spec as a new version.
func (s *Service) Rollback(ctx context.Context, envID string, version int, author string) (machines.Environment, error) {
	cur, err := s.store.GetEnvironment(ctx, envID)
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	old, err := s.store.GetEnvironmentVersion(ctx, envID, version)
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	spec := Normalize(old.Spec)
	if err := Validate(spec); err != nil {
		return machines.Environment{}, err
	}
	spec = keepNoSize(old.Spec, old.Spec, spec)
	if author == "" {
		author = "user"
	}
	env, err := s.store.AddEnvironmentVersion(ctx, envID, cur.CurrentVersion, spec, SpecSource(spec), author, fmt.Sprintf("rollback to version %d", version))
	if err != nil {
		return machines.Environment{}, mapStoreErr(err)
	}
	return s.withPrebuild(ctx, env), nil
}

// SyncResult reports what SyncRepo did per repository.
type SyncResult struct {
	Environment machines.Environment `json:"environment"`
	Changed     bool                 `json:"changed"`
	Repos       []RepoSyncResult     `json:"repos"`
}

// RepoSyncResult is one repository of a sync.
type RepoSyncResult struct {
	URL    string `json:"url"`
	Branch string `json:"branch"`
	Commit string `json:"commit,omitempty"`
	Status string `json:"status"` // applied | unchanged | released | absent | skipped | error
	Detail string `json:"detail,omitempty"`
}

// SyncRepo re-reads .ton618/setup.json of every repository from its branch (the default
// branch when none is set) and saves a new version, attributed to repo@<sha>, when anything
// changed. A repository whose file disappeared keeps the last values as an app entry.
func (s *Service) SyncRepo(ctx context.Context, envID string) (SyncResult, error) {
	return s.syncRepo(ctx, envID, s.repos)
}

func (s *Service) syncRepo(ctx context.Context, envID string, repos RepoInspector) (SyncResult, error) {
	cur, err := s.store.GetEnvironment(ctx, envID)
	if err != nil {
		return SyncResult{}, mapStoreErr(err)
	}
	normal := func(spec machines.EnvironmentSpec) machines.EnvironmentSpec {
		return keepNoSize(cur.Spec, spec, Normalize(spec))
	}
	spec := normal(cur.Spec)
	res := SyncResult{Repos: []RepoSyncResult{}}
	var shas []string
	var invalid []string
	var last error // why a repository couldn't be read
	for _, r := range cur.Spec.Repositories {
		rr := RepoSyncResult{URL: r.URL, Branch: r.Branch}
		if _, ok := GitHubRepo(r.URL); !ok {
			rr.Status, rr.Detail = "skipped", "only GitHub repositories can carry "+SetupFilePath
			res.Repos = append(res.Repos, rr)
			continue
		}
		if s.noGitHub {
			rr.Status, rr.Detail = "skipped", "this server doesn't work with GitHub"
			res.Repos = append(res.Repos, rr)
			continue
		}
		branch, commit, err := repos.ResolveBranch(ctx, r.URL, r.Branch)
		if err != nil {
			last = err
			rr.Status, rr.Detail = "error", err.Error()
			res.Repos = append(res.Repos, rr)
			continue
		}
		rr.Branch, rr.Commit = branch, commit
		data, found, err := repos.FetchSetupFile(ctx, r.URL, commit)
		switch {
		case err != nil:
			last = err
			rr.Status, rr.Detail = "error", err.Error()
		case !found:
			if r.Source == machines.EnvironmentSourceRepo {
				spec = ReleaseSetupFile(spec, r.URL)
				rr.Status = "released"
				shas = append(shas, short(commit))
			} else {
				rr.Status = "absent"
			}
		default:
			file, perr := ParseSetupFile(data)
			if perr != nil {
				rr.Status, rr.Detail = "error", perr.Error()
				invalid = append(invalid, perr.Error())
				break
			}
			next, aerr := ApplySetupFile(spec, r.URL, file, commit)
			if aerr != nil {
				rr.Status, rr.Detail = "error", aerr.Error()
				break
			}
			if sameButCommit(next, spec) {
				rr.Status = "unchanged" // another commit with the same file is no new version: each one rebuilds the snapshot
				next = spec
			} else {
				rr.Status = "applied"
				shas = append(shas, short(commit))
			}
			spec = next
		}
		res.Repos = append(res.Repos, rr)
	}
	spec = normal(spec)
	if sameButCommit(spec, normal(cur.Spec)) {
		res.Environment = s.withPrebuild(ctx, cur)
		if len(invalid) > 0 {
			return res, &ValidationError{Problems: invalid}
		}
		if errs := res.errors(); len(errs) > 0 && len(errs) == len(res.Repos) {
			return res, &unreadableError{text: ErrRepoUnreadable.Error() + ": " + strings.Join(errs, "; "), last: last}
		}
		return res, nil
	}
	if err := Validate(Normalize(spec)); err != nil {
		return res, err
	}
	env, err := s.store.AddEnvironmentVersion(ctx, envID, cur.CurrentVersion, spec, SpecSource(spec), "repo@"+strings.Join(shas, ","), "synced "+SetupFilePath)
	if err != nil {
		return res, mapStoreErr(err)
	}
	res.Environment = s.withPrebuild(ctx, env)
	res.Changed = true
	return res, nil
}

// sameButCommit reports whether a and b differ at most in the commits that their setup files were read at.
func sameButCommit(a, b machines.EnvironmentSpec) bool {
	a, b = cloneSpec(a), cloneSpec(b)
	for _, s := range []machines.EnvironmentSpec{a, b} {
		for i := range s.Repositories {
			s.Repositories[i].SourceRef = ""
		}
	}
	return jsonEqual(a, b)
}

// ErrRepoUnreadable means no repository's setup file could be read (network, access).
var ErrRepoUnreadable = errors.New("could not read " + SetupFilePath)

// unreadableError is ErrRepoUnreadable with what the Git host said last, so that a request limit is known as one.
type unreadableError struct {
	text string
	last error
}

func (e *unreadableError) Error() string   { return e.text }
func (e *unreadableError) Unwrap() []error { return []error{ErrRepoUnreadable, e.last} }

func (r SyncResult) errors() []string {
	var out []string
	for _, rr := range r.Repos {
		if rr.Status == "error" {
			out = append(out, RepoName(rr.URL)+": "+rr.Detail)
		}
	}
	return out
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// environmentFor returns the environment a machine boots with (by id, else its project's).
func (s *Service) environmentFor(ctx context.Context, m machines.Machine) (machines.Environment, bool, error) {
	if id := strings.TrimSpace(m.EnvironmentID); id != "" {
		env, err := s.store.GetEnvironment(ctx, id)
		if err != nil {
			return machines.Environment{}, false, mapStoreErr(err)
		}
		return env, true, nil
	}
	if pid := strings.TrimSpace(m.ProjectID); pid != "" {
		env, err := s.GetForProject(ctx, pid)
		if errors.Is(err, ErrNotFound) {
			return machines.Environment{}, false, nil
		}
		if err != nil {
			return machines.Environment{}, false, err
		}
		return env, true, nil
	}
	return machines.Environment{}, false, nil
}

// sizeIndex is a size's position in machines.Sizes (small → large), -1 if unknown.
func sizeIndex(id string) int {
	for i, s := range machines.Sizes {
		if s.ID == id {
			return i
		}
	}
	return -1
}

// ResolveBoot picks how to create an instance for m: the current ready prebuild of its
// environment for m's provider and disk tier when that snapshot was built at m's size or
// larger, else the base image (environment image override or the configured base image).
// Snapshots never gate boot: any lookup failure falls back to the base image.
func (s *Service) ResolveBoot(ctx context.Context, m machines.Machine) (machines.BootPlan, error) {
	size := strings.TrimSpace(m.Size)
	if size == "" {
		size = machines.DefaultSize
	}
	plan := machines.BootPlan{Image: s.baseImage, Size: size, Env: map[string]string{}}
	if img := strings.TrimSpace(m.Image); img != "" {
		plan.Image = img
	}
	env, ok, err := s.environmentFor(ctx, m)
	if err != nil {
		return plan, nil
	}
	if !ok {
		return plan, nil
	}
	if env.Spec.Image != "" && strings.TrimSpace(m.Image) == "" {
		plan.Image = env.Spec.Image
	}
	for k, v := range env.Spec.EnvVars {
		plan.Env[k] = v
	}
	if p, ok := s.pickPrebuild(ctx, env.ID, m.Provider, size); ok {
		plan.NativeSnapshot = p.NativeRef
		plan.PrebuildID = p.ID
	}
	return plan, nil
}

// pickPrebuild returns the current ready prebuild serving size on provider.
func (s *Service) pickPrebuild(ctx context.Context, envID string, provider machines.ProviderID, size string) (machines.Prebuild, bool) {
	want, ok := machines.SizeByID(size)
	if !ok {
		return machines.Prebuild{}, false
	}
	if provider == "" {
		provider = s.defaultProvider
	}
	cur, err := s.store.ListCurrentPrebuilds(ctx, envID)
	if err != nil {
		return machines.Prebuild{}, false
	}
	for _, p := range cur {
		if !p.IsCurrent || p.Status != machines.PrebuildReady || p.NativeRef == "" || p.Provider != provider || p.SizeTier != want.DiskTier {
			continue
		}
		built := p.Inputs.Size
		if built == "" {
			built = want.ID
		}
		// One snapshot serves equal or smaller machines of its tier, never bigger ones.
		if sizeIndex(built) >= sizeIndex(want.ID) {
			return p, true
		}
	}
	return machines.Prebuild{}, false
}
