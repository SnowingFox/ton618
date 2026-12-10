package machines

// EnvironmentSpec is a versioned dev-environment recipe (Capy "Dev environment" /
// `.ton618/setup.json` format_version 1). Stored as JSON in environment_versions.spec.
type EnvironmentSpec struct {
	FormatVersion int               `json:"format_version"`
	Size          string            `json:"size,omitempty"`  // machine size id
	Image         string            `json:"image,omitempty"` // base image override (default: ton618 machine image)
	Repositories  []EnvironmentRepo `json:"repositories"`
	Startup       []StartupTask     `json:"startup,omitempty"`
	Commands      []NamedCommand    `json:"commands,omitempty"`
	EnvVars       map[string]string `json:"env,omitempty"` // non-secret env; secrets go through grants
	Prebuild      PrebuildSettings  `json:"prebuild"`
	Extra         map[string]any    `json:"extra,omitempty"`
}

// EnvironmentRepo is one repository in an environment.
type EnvironmentRepo struct {
	URL      string        `json:"url"` // https://github.com/owner/name(.git)
	Branch   string        `json:"branch,omitempty"`
	Path     string        `json:"path,omitempty"` // default /workspace/<name>
	Scripts  SetupScripts  `json:"scripts,omitempty"`
	Timeouts SetupTimeouts `json:"timeouts,omitempty"`
	Lazy     bool          `json:"lazy,omitempty"`     // clone on demand; never in a prebuild
	Prebuild *bool         `json:"prebuild,omitempty"` // include in prebuild (default true unless lazy)
	// Source is "repo" when the repository's scripts, timeouts and its startup/commands
	// entries come from its .ton618/setup.json (read-only in the app); SourceRef is the commit
	// that file was read at.
	Source    string `json:"source,omitempty"`
	SourceRef string `json:"sourceRef,omitempty"`
}

// SetupScripts are bash scripts run from the repo dir with passwordless sudo.
type SetupScripts struct {
	Initialize string `json:"initialize,omitempty"` // fresh clones + prebuild builds
	Refresh    string `json:"refresh,omitempty"`    // restored checkouts whose HEAD moved
}

// SetupTimeouts in seconds (60..3600). Defaults: initialize 900, refresh 300.
type SetupTimeouts struct {
	Initialize int `json:"initialize,omitempty"`
	Refresh    int `json:"refresh,omitempty"`
}

// StartupTask runs on every boot, sequentially, in a named session.
// Exit 0 = ready; Port set = ready when listening (keeps running); timeout = "not ready".
type StartupTask struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	Cwd     string `json:"cwd,omitempty"`
	Port    int    `json:"port,omitempty"`
	Timeout int    `json:"timeout,omitempty"` // seconds, 1..3600, default 300
	Repo    string `json:"repo,omitempty"`    // url of the repository whose .ton618/setup.json owns it
}

// NamedCommand is an on-demand action (test, lint, build, servers).
type NamedCommand struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	Cwd     string `json:"cwd,omitempty"`
	Port    int    `json:"port,omitempty"`
	Repo    string `json:"repo,omitempty"` // url of the repository whose .ton618/setup.json owns it
}

// PrebuildSettings controls snapshot builds.
type PrebuildSettings struct {
	Enabled      bool `json:"enabled"`
	SmallerSizes bool `json:"smallerSizes,omitempty"` // also build smaller disk tiers
}

// Default timeouts (seconds).
const (
	DefaultInitializeTimeout = 900
	DefaultRefreshTimeout    = 300
	DefaultStartupTimeout    = 300
)
