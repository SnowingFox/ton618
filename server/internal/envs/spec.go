// Package envs implements per-project dev environments: versioned
// specs with rollback, `.ton618/setup.json` sync from the repository, boot plans (prebuild
// snapshot or base image), boot hooks (clone/initialize, fetch/refresh, startup tasks) and the
// prebuild builder with its hourly input check.
package envs

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Validation limits: phase timeouts 60..3600 s, startup entries 1..3600 s.
const (
	MinPhaseTimeout   = 60
	MaxPhaseTimeout   = 3600
	MinStartupTimeout = 1
	MaxStartupTimeout = 3600
	MaxRepositories   = 20
	MaxStartupTasks   = 32
	MaxCommands       = 64
	MaxScriptBytes    = 64 << 10
	MaxSetupFileBytes = 256 << 10
	WorkspaceRoot     = "/workspace"
	SetupFilePath     = ".ton618/setup.json"
	CurrentFormat     = 1
)

// ErrInvalidSpec wraps every validation failure (the API maps it to 400).
var ErrInvalidSpec = errors.New("invalid environment")

var (
	taskNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	envKeyRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	branchRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	ghRepoRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
)

// ValidationError lists every problem in a spec (field path → message).
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid environment: " + strings.Join(e.Problems, "; ")
}

// Unwrap lets errors.Is(err, ErrInvalidSpec) match.
func (e *ValidationError) Unwrap() error { return ErrInvalidSpec }

// RepoKey is a stable identity for a repository URL: github.com/owner/name for GitHub URLs
// (https, ssh, with or without .git), the cleaned URL otherwise.
func RepoKey(raw string) string {
	u := strings.TrimSpace(raw)
	u = strings.TrimSuffix(strings.TrimRight(u, "/"), ".git")
	if strings.HasPrefix(u, "git@") {
		if host, p, ok := strings.Cut(strings.TrimPrefix(u, "git@"), ":"); ok {
			return strings.ToLower(host) + "/" + strings.ToLower(p)
		}
	}
	if pu, err := url.Parse(u); err == nil && pu.Host != "" {
		return strings.ToLower(pu.Host) + "/" + strings.ToLower(strings.Trim(pu.Path, "/"))
	}
	return strings.ToLower(u)
}

// GitHubRepo returns "owner/name" for a GitHub repository URL.
func GitHubRepo(raw string) (string, bool) {
	k := RepoKey(raw)
	if !strings.HasPrefix(k, "github.com/") {
		return "", false
	}
	slug := strings.TrimPrefix(k, "github.com/")
	if !ghRepoRe.MatchString(slug) {
		return "", false
	}
	// Preserve the original casing of owner/name for API calls.
	u := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(raw), "/"), ".git")
	if i := strings.LastIndex(u, "/"); i > 0 {
		name := u[i+1:]
		rest := u[:i]
		owner := rest[strings.LastIndexAny(rest, "/:")+1:]
		if strings.EqualFold(owner+"/"+name, slug) {
			return owner + "/" + name, true
		}
	}
	return slug, true
}

// CloneURL is the URL machines clone from: GitHub repos as https (the in-machine git
// credential helper asks the control plane for a token; none is ever put in the URL).
func CloneURL(raw string) string {
	if slug, ok := GitHubRepo(raw); ok {
		return "https://github.com/" + slug + ".git"
	}
	return strings.TrimSpace(raw)
}

// RepoName is the default directory name of a repository (as `git clone` would name it).
func RepoName(raw string) string {
	return target.RepoNameFromURL(raw)
}

// RepoPath is where a repository is checked out inside a machine.
func RepoPath(r machines.EnvironmentRepo) string {
	if p := strings.TrimSpace(r.Path); p != "" {
		if !strings.HasPrefix(p, "/") {
			p = WorkspaceRoot + "/" + p
		}
		return path.Clean(p)
	}
	return WorkspaceRoot + "/" + RepoName(r.URL)
}

// InPrebuild reports whether a repository is baked into prebuild snapshots.
func InPrebuild(r machines.EnvironmentRepo) bool {
	if r.Lazy {
		return false
	}
	return r.Prebuild == nil || *r.Prebuild
}

// InitializeTimeout / RefreshTimeout / StartupTimeout apply defaults (seconds).
func InitializeTimeout(r machines.EnvironmentRepo) int {
	if r.Timeouts.Initialize > 0 {
		return r.Timeouts.Initialize
	}
	return machines.DefaultInitializeTimeout
}

func RefreshTimeout(r machines.EnvironmentRepo) int {
	if r.Timeouts.Refresh > 0 {
		return r.Timeouts.Refresh
	}
	return machines.DefaultRefreshTimeout
}

func StartupTimeout(t machines.StartupTask) int {
	if t.Timeout > 0 {
		return t.Timeout
	}
	return machines.DefaultStartupTimeout
}

// Normalize trims fields and fills defaults that are stored (format version, size).
func Normalize(spec machines.EnvironmentSpec) machines.EnvironmentSpec {
	if spec.FormatVersion == 0 {
		spec.FormatVersion = CurrentFormat
	}
	spec.Size = strings.TrimSpace(spec.Size)
	if spec.Size == "" {
		spec.Size = machines.DefaultSize
	}
	spec.Image = strings.TrimSpace(spec.Image)
	if spec.Repositories == nil {
		spec.Repositories = []machines.EnvironmentRepo{}
	}
	for i := range spec.Repositories {
		r := &spec.Repositories[i]
		r.URL = strings.TrimSpace(r.URL)
		r.Branch = strings.TrimSpace(r.Branch)
		r.Path = strings.TrimSpace(r.Path)
		r.Source = strings.TrimSpace(r.Source)
	}
	for i := range spec.Startup {
		spec.Startup[i].Name = strings.TrimSpace(spec.Startup[i].Name)
		spec.Startup[i].Cwd = strings.TrimSpace(spec.Startup[i].Cwd)
	}
	for i := range spec.Commands {
		spec.Commands[i].Name = strings.TrimSpace(spec.Commands[i].Name)
		spec.Commands[i].Cwd = strings.TrimSpace(spec.Commands[i].Cwd)
	}
	return spec
}

// Validate checks a (normalized) spec and returns a *ValidationError listing every problem.
func Validate(spec machines.EnvironmentSpec) error {
	var probs []string
	add := func(format string, args ...any) { probs = append(probs, fmt.Sprintf(format, args...)) }

	if spec.FormatVersion != CurrentFormat {
		add("format_version must be %d", CurrentFormat)
	}
	if _, ok := machines.SizeByID(spec.Size); !ok {
		add("size %q is not a machine size", spec.Size)
	}
	if spec.Image != "" && !machines.ValidImage(spec.Image) {
		add("image %q is not the name of an image", spec.Image)
	}
	if len(spec.Repositories) > MaxRepositories {
		add("at most %d repositories", MaxRepositories)
	}
	seenPath := map[string]bool{}
	seenRepo := map[string]bool{}
	for i, r := range spec.Repositories {
		f := fmt.Sprintf("repositories[%d]", i)
		if r.URL == "" {
			add("%s.url is required", f)
		} else if !validRepoURL(r.URL) {
			add("%s.url %q must be an https:// or git@ repository URL without credentials", f, r.URL)
		} else if k := RepoKey(r.URL); seenRepo[k] {
			add("%s.url %q is listed twice", f, r.URL)
		} else {
			seenRepo[k] = true
		}
		if r.Branch != "" && (!branchRe.MatchString(r.Branch) || strings.HasPrefix(r.Branch, "-") || strings.Contains(r.Branch, "..")) {
			add("%s.branch %q is not a valid branch name", f, r.Branch)
		}
		if r.Path != "" {
			p := RepoPath(r)
			if !strings.HasPrefix(p, WorkspaceRoot+"/") || strings.HasPrefix(p, WorkspaceRoot+"/.ton618") || strings.Contains(r.Path, "..") {
				add("%s.path %q must be inside /workspace (and not /workspace/.ton618)", f, r.Path)
			}
		}
		if r.URL != "" {
			p := RepoPath(r)
			if seenPath[p] {
				add("%s.path %q is used by another repository", f, p)
			}
			seenPath[p] = true
		}
		checkTimeout := func(name string, v int) {
			if v != 0 && (v < MinPhaseTimeout || v > MaxPhaseTimeout) {
				add("%s.timeouts.%s must be %d..%d seconds", f, name, MinPhaseTimeout, MaxPhaseTimeout)
			}
		}
		checkTimeout("initialize", r.Timeouts.Initialize)
		checkTimeout("refresh", r.Timeouts.Refresh)
		if len(r.Scripts.Initialize) > MaxScriptBytes || len(r.Scripts.Refresh) > MaxScriptBytes {
			add("%s.scripts must be at most %d bytes each", f, MaxScriptBytes)
		}
		if r.Source != "" && r.Source != machines.EnvironmentSourceApp && r.Source != machines.EnvironmentSourceRepo {
			add("%s.source must be app or repo", f)
		}
	}

	if len(spec.Startup) > MaxStartupTasks {
		add("at most %d startup entries", MaxStartupTasks)
	}
	names := map[string]bool{}
	for i, t := range spec.Startup {
		f := fmt.Sprintf("startup[%d]", i)
		if !taskNameRe.MatchString(t.Name) {
			add("%s.name %q must be 1-64 letters, digits, '.', '_' or '-'", f, t.Name)
		} else if names[t.Name] {
			add("%s.name %q is used twice", f, t.Name)
		}
		names[t.Name] = true
		if strings.TrimSpace(t.Command) == "" {
			add("%s.command is required", f)
		}
		if t.Port != 0 && (t.Port < 1 || t.Port > 65535) {
			add("%s.port must be 1..65535", f)
		}
		if t.Timeout != 0 && (t.Timeout < MinStartupTimeout || t.Timeout > MaxStartupTimeout) {
			add("%s.timeout must be %d..%d seconds", f, MinStartupTimeout, MaxStartupTimeout)
		}
		if t.Cwd != "" && !validCwd(t.Cwd) {
			add("%s.cwd %q must be inside /workspace", f, t.Cwd)
		}
	}
	if len(spec.Commands) > MaxCommands {
		add("at most %d commands", MaxCommands)
	}
	cmdNames := map[string]bool{}
	for i, c := range spec.Commands {
		f := fmt.Sprintf("commands[%d]", i)
		if !taskNameRe.MatchString(c.Name) {
			add("%s.name %q must be 1-64 letters, digits, '.', '_' or '-'", f, c.Name)
		} else if cmdNames[c.Name] {
			add("%s.name %q is used twice", f, c.Name)
		}
		cmdNames[c.Name] = true
		if strings.TrimSpace(c.Command) == "" {
			add("%s.command is required", f)
		}
		if c.Port != 0 && (c.Port < 1 || c.Port > 65535) {
			add("%s.port must be 1..65535", f)
		}
		if c.Cwd != "" && !validCwd(c.Cwd) {
			add("%s.cwd %q must be inside /workspace", f, c.Cwd)
		}
	}
	for k := range spec.EnvVars {
		if !envKeyRe.MatchString(k) || strings.HasPrefix(k, "TON618_") {
			add("env %q must be a shell variable name and not start with TON618_", k)
		}
	}
	if len(probs) > 0 {
		return &ValidationError{Problems: probs}
	}
	return nil
}

func validRepoURL(u string) bool {
	if strings.HasPrefix(u, "git@") {
		_, p, ok := strings.Cut(u, ":")
		return ok && p != "" && !strings.ContainsAny(u, " \t\n'\"`$")
	}
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" || pu.User != nil {
		return false
	}
	switch pu.Scheme {
	case "https", "http", "ssh", "file":
	default:
		return false
	}
	return !strings.ContainsAny(u, " \t\n'\"`$")
}

func validCwd(c string) bool {
	if !strings.HasPrefix(c, "/") {
		c = WorkspaceRoot + "/" + c
	}
	c = path.Clean(c)
	return c == WorkspaceRoot || strings.HasPrefix(c, WorkspaceRoot+"/")
}

// TaskCwd resolves a startup/command cwd (relative to /workspace; default: the first repo).
func TaskCwd(spec machines.EnvironmentSpec, cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		if len(spec.Repositories) > 0 {
			return RepoPath(spec.Repositories[0])
		}
		return WorkspaceRoot
	}
	if !strings.HasPrefix(cwd, "/") {
		cwd = WorkspaceRoot + "/" + cwd
	}
	return path.Clean(cwd)
}

// DefaultSpec is the environment created for a project on first read.
func DefaultSpec(repoURL, branch string) machines.EnvironmentSpec {
	spec := machines.EnvironmentSpec{
		FormatVersion: CurrentFormat,
		Size:          machines.DefaultSize,
		Repositories:  []machines.EnvironmentRepo{},
		// "Use cloud snapshots" is on by default (TON-203): the first cloud thread builds the
		// repo's snapshot so the next ones start in seconds.
		Prebuild: machines.PrebuildSettings{Enabled: true},
	}
	if strings.TrimSpace(repoURL) != "" {
		spec.Repositories = append(spec.Repositories, machines.EnvironmentRepo{
			URL:    strings.TrimSpace(repoURL),
			Branch: strings.TrimSpace(branch),
		})
	}
	return spec
}

// SetupFile is `.ton618/setup.json`: one repository's entry, without
// the repository URL and branch. Machine size and env vars stay in the app.
type SetupFile struct {
	Schema        string                  `json:"$schema,omitempty"`
	FormatVersion int                     `json:"format_version"`
	Scripts       machines.SetupScripts   `json:"scripts"`
	Timeouts      machines.SetupTimeouts  `json:"timeouts"`
	Startup       []machines.StartupTask  `json:"startup"`
	Commands      []machines.NamedCommand `json:"commands"`
}

// ParseSetupFile decodes and validates a setup file. Unknown fields are rejected so typos
// ("initialise") don't silently do nothing; optional `icon` on commands is accepted for compatibility.
func ParseSetupFile(data []byte) (SetupFile, error) {
	if len(data) > MaxSetupFileBytes {
		return SetupFile{}, &ValidationError{Problems: []string{fmt.Sprintf("%s is larger than %d bytes", SetupFilePath, MaxSetupFileBytes)}}
	}
	var raw struct {
		Schema        string                 `json:"$schema,omitempty"`
		FormatVersion *int                   `json:"format_version"`
		Scripts       machines.SetupScripts  `json:"scripts"`
		Timeouts      machines.SetupTimeouts `json:"timeouts"`
		Startup       []machines.StartupTask `json:"startup"`
		Commands      []struct {
			Name    string `json:"name"`
			Command string `json:"command"`
			Cwd     string `json:"cwd,omitempty"`
			Port    int    `json:"port,omitempty"`
			Icon    string `json:"icon,omitempty"`
		} `json:"commands"`
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return SetupFile{}, &ValidationError{Problems: []string{fmt.Sprintf("%s: %v", SetupFilePath, err)}}
	}
	f := SetupFile{Schema: raw.Schema, Scripts: raw.Scripts, Timeouts: raw.Timeouts, Startup: raw.Startup}
	if raw.FormatVersion == nil {
		return SetupFile{}, &ValidationError{Problems: []string{SetupFilePath + ": format_version is required"}}
	}
	f.FormatVersion = *raw.FormatVersion
	for _, c := range raw.Commands {
		f.Commands = append(f.Commands, machines.NamedCommand{Name: c.Name, Command: c.Command, Cwd: c.Cwd, Port: c.Port})
	}
	// Validate through the spec rules with a placeholder repository.
	probe := Normalize(machines.EnvironmentSpec{
		FormatVersion: f.FormatVersion,
		Repositories:  []machines.EnvironmentRepo{{URL: "https://example.invalid/r", Scripts: f.Scripts, Timeouts: f.Timeouts}},
		Startup:       f.Startup,
		Commands:      f.Commands,
	})
	if err := Validate(probe); err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			for i, p := range ve.Problems {
				ve.Problems[i] = SetupFilePath + ": " + strings.Replace(p, "repositories[0].", "", 1)
			}
		}
		return SetupFile{}, err
	}
	return f, nil
}

// ApplySetupFile makes repository repoURL owned by its setup file at commit sha: the repo's
// scripts/timeouts come from the file and its startup/commands entries replace the previous
// ones from that file. Entries the app added (Repo == "") and other repos' entries stay.
func ApplySetupFile(spec machines.EnvironmentSpec, repoURL string, f SetupFile, sha string) (machines.EnvironmentSpec, error) {
	key := RepoKey(repoURL)
	idx := -1
	for i, r := range spec.Repositories {
		if RepoKey(r.URL) == key {
			idx = i
			break
		}
	}
	if idx < 0 {
		return spec, fmt.Errorf("repository %s is not part of this environment", repoURL)
	}
	out := cloneSpec(spec)
	r := &out.Repositories[idx]
	r.Scripts = f.Scripts
	r.Timeouts = f.Timeouts
	r.Source = machines.EnvironmentSourceRepo
	r.SourceRef = sha
	owner := r.URL

	// Its entries stay where they were: with two such repositories they would change places at every sync, and each new order
	// would be a new version.
	startup := make([]machines.StartupTask, 0, len(out.Startup)+len(f.Startup))
	place := -1
	for _, t := range out.Startup {
		if t.Repo == "" || RepoKey(t.Repo) != key {
			startup = append(startup, t)
		} else if place < 0 {
			place = len(startup)
		}
	}
	var own []machines.StartupTask
	for _, t := range f.Startup {
		t.Repo = owner
		if t.Cwd == "" {
			t.Cwd = RepoPath(*r)
		}
		own = append(own, t)
	}
	if place < 0 {
		place = len(startup)
	}
	startup = slices.Insert(startup, place, own...)
	commands := make([]machines.NamedCommand, 0, len(out.Commands)+len(f.Commands))
	place = -1
	for _, c := range out.Commands {
		if c.Repo == "" || RepoKey(c.Repo) != key {
			commands = append(commands, c)
		} else if place < 0 {
			place = len(commands)
		}
	}
	var ownCommands []machines.NamedCommand
	for _, c := range f.Commands {
		c.Repo = owner
		if c.Cwd == "" {
			c.Cwd = RepoPath(*r)
		}
		ownCommands = append(ownCommands, c)
	}
	if place < 0 {
		place = len(commands)
	}
	commands = slices.Insert(commands, place, ownCommands...)
	out.Startup = startup
	out.Commands = commands
	return out, nil
}

// ReleaseSetupFile turns a repository previously owned by its setup file back into an ordinary,
// editable entry (the file was removed): the last values it produced stay.
func ReleaseSetupFile(spec machines.EnvironmentSpec, repoURL string) machines.EnvironmentSpec {
	key := RepoKey(repoURL)
	out := cloneSpec(spec)
	for i := range out.Repositories {
		if RepoKey(out.Repositories[i].URL) == key {
			out.Repositories[i].Source = ""
			out.Repositories[i].SourceRef = ""
		}
	}
	for i := range out.Startup {
		if out.Startup[i].Repo != "" && RepoKey(out.Startup[i].Repo) == key {
			out.Startup[i].Repo = ""
		}
	}
	for i := range out.Commands {
		if out.Commands[i].Repo != "" && RepoKey(out.Commands[i].Repo) == key {
			out.Commands[i].Repo = ""
		}
	}
	return out
}

// EnforceRepoOwned rejects edits to repo-owned entries: for every repository whose source is
// "repo" in prev, next must keep its scripts, timeouts and file-owned startup/commands
// unchanged (read-only in the app). Repo-owned entries are carried over from prev.
func EnforceRepoOwned(prev, next machines.EnvironmentSpec) (machines.EnvironmentSpec, error) {
	owned := map[string]machines.EnvironmentRepo{}
	for _, r := range prev.Repositories {
		if r.Source == machines.EnvironmentSourceRepo {
			owned[RepoKey(r.URL)] = r
		}
	}
	out := cloneSpec(next)
	var probs []string
	for i := range out.Repositories {
		r := &out.Repositories[i]
		p, ok := owned[RepoKey(r.URL)]
		if !ok {
			if r.Source == machines.EnvironmentSourceRepo {
				// Only sync-repo may mark a repository as file-owned.
				r.Source, r.SourceRef = "", ""
			}
			continue
		}
		if !jsonEqual(r.Scripts, p.Scripts) || !jsonEqual(r.Timeouts, p.Timeouts) {
			probs = append(probs, fmt.Sprintf("%s is configured by its %s; edit the file and merge it instead", RepoName(r.URL), SetupFilePath))
		}
		r.Scripts, r.Timeouts, r.Source, r.SourceRef = p.Scripts, p.Timeouts, p.Source, p.SourceRef
	}
	// File-owned startup/commands of repos still in the spec are kept exactly as in prev.
	present := map[string]bool{}
	for _, r := range out.Repositories {
		present[RepoKey(r.URL)] = true
	}
	ownedEntry := func(repo string) bool {
		if repo == "" {
			return false
		}
		_, ok := owned[RepoKey(repo)]
		return ok && present[RepoKey(repo)]
	}
	var startup []machines.StartupTask
	for _, t := range out.Startup {
		if t.Repo != "" && !ownedEntry(t.Repo) {
			t.Repo = ""
		}
		if !ownedEntry(t.Repo) {
			startup = append(startup, t)
		}
	}
	var prevOwnedStartup []machines.StartupTask
	for _, t := range prev.Startup {
		if ownedEntry(t.Repo) {
			prevOwnedStartup = append(prevOwnedStartup, t)
		}
	}
	var nextOwnedStartup []machines.StartupTask
	for _, t := range next.Startup {
		if ownedEntry(t.Repo) {
			nextOwnedStartup = append(nextOwnedStartup, t)
		}
	}
	if len(nextOwnedStartup) > 0 && !jsonEqual(nextOwnedStartup, prevOwnedStartup) {
		probs = append(probs, "startup entries from "+SetupFilePath+" are read-only")
	}
	out.Startup = append(startup, prevOwnedStartup...)

	var commands []machines.NamedCommand
	for _, c := range out.Commands {
		if c.Repo != "" && !ownedEntry(c.Repo) {
			c.Repo = ""
		}
		if !ownedEntry(c.Repo) {
			commands = append(commands, c)
		}
	}
	var prevOwnedCmds, nextOwnedCmds []machines.NamedCommand
	for _, c := range prev.Commands {
		if ownedEntry(c.Repo) {
			prevOwnedCmds = append(prevOwnedCmds, c)
		}
	}
	for _, c := range next.Commands {
		if ownedEntry(c.Repo) {
			nextOwnedCmds = append(nextOwnedCmds, c)
		}
	}
	if len(nextOwnedCmds) > 0 && !jsonEqual(nextOwnedCmds, prevOwnedCmds) {
		probs = append(probs, "commands from "+SetupFilePath+" are read-only")
	}
	out.Commands = append(commands, prevOwnedCmds...)
	if len(probs) > 0 {
		return next, &ValidationError{Problems: probs}
	}
	return out, nil
}

// SpecSource is "repo" when any repository is owned by its setup file, "app" otherwise.
func SpecSource(spec machines.EnvironmentSpec) string {
	for _, r := range spec.Repositories {
		if r.Source == machines.EnvironmentSourceRepo {
			return machines.EnvironmentSourceRepo
		}
	}
	return machines.EnvironmentSourceApp
}

func cloneSpec(s machines.EnvironmentSpec) machines.EnvironmentSpec {
	b, _ := json.Marshal(s)
	var out machines.EnvironmentSpec
	_ = json.Unmarshal(b, &out)
	if out.Repositories == nil {
		out.Repositories = []machines.EnvironmentRepo{}
	}
	return out
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
