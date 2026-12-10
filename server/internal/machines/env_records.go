package machines

import "time"

// Environment is a project's dev environment (Capy "Dev environment"): the current version of
// its EnvironmentSpec plus prebuild state. Every save is a new EnvironmentVersion.
type Environment struct {
	ID              string          `json:"id"`
	WorkspaceID     string          `json:"workspaceId"`
	ProjectID       string          `json:"projectId,omitempty"`
	Name            string          `json:"name"`
	CurrentVersion  int             `json:"currentVersion"`
	PrebuildEnabled bool            `json:"prebuildEnabled"`
	Source          string          `json:"source"` // "app" | "repo" (some repo is owned by .ton618/setup.json)
	Spec            EnvironmentSpec `json:"spec"`
	CurrentPrebuild *Prebuild       `json:"currentPrebuild,omitempty"`
	CreatedAt       time.Time       `json:"createdAt"`
	UpdatedAt       time.Time       `json:"updatedAt"`
}

// EnvironmentVersion is one saved revision of an environment's spec.
type EnvironmentVersion struct {
	EnvironmentID string          `json:"environmentId"`
	Version       int             `json:"version"`
	Spec          EnvironmentSpec `json:"spec"`
	Author        string          `json:"author"` // user id, 'agent', 'system' or 'repo@<sha>'
	Note          string          `json:"note,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
}

// Environment sources.
const (
	EnvironmentSourceApp  = "app"
	EnvironmentSourceRepo = "repo"
)

// PrebuildStatus is a prebuild's build state.
type PrebuildStatus string

const (
	PrebuildQueued     PrebuildStatus = "queued"
	PrebuildBuilding   PrebuildStatus = "building"
	PrebuildReady      PrebuildStatus = "ready"
	PrebuildFailed     PrebuildStatus = "failed"
	PrebuildSuperseded PrebuildStatus = "superseded"
	PrebuildTest       PrebuildStatus = "test" // test lane: built successfully, never activated
)

// Prebuild triggers.
const (
	PrebuildTriggerManual = "manual"
	PrebuildTriggerHourly = "hourly"
	PrebuildTriggerConfig = "config"
	PrebuildTriggerEnable = "enable"
)

// PrebuildRepoInput is one repository frozen into a prebuild's build inputs.
type PrebuildRepoInput struct {
	URL    string `json:"url"`
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Path   string `json:"path"`
}

// PrebuildInputs are the frozen inputs a prebuild was built from (prebuilds.inputs).
type PrebuildInputs struct {
	BaseImage   string              `json:"baseImage"`
	BaseImageID string              `json:"baseImageId"`
	Repos       []PrebuildRepoInput `json:"repos"`
	EnvVersion  int                 `json:"envVersion"`
	DiskTier    string              `json:"diskTier"`
	Size        string              `json:"size"` // size the snapshot was built at; serves <= sizes in its tier
	Provider    ProviderID          `json:"provider"`
	Test        bool                `json:"test,omitempty"`
}

// Prebuild is a snapshot of an environment after setup, keyed by its build inputs.
type Prebuild struct {
	ID            string         `json:"id"`
	EnvironmentID string         `json:"environmentId"`
	EnvVersion    int            `json:"envVersion"`
	BuildKey      string         `json:"buildKey"`
	Provider      ProviderID     `json:"provider"`
	SizeTier      string         `json:"sizeTier"`
	Status        PrebuildStatus `json:"status"`
	IsCurrent     bool           `json:"isCurrent"`
	NativeRef     string         `json:"nativeRef,omitempty"`
	Inputs        PrebuildInputs `json:"inputs"`
	Log           string         `json:"log,omitempty"`
	Error         string         `json:"error,omitempty"`
	Trigger       string         `json:"trigger"`
	DurationMS    int64          `json:"durationMs"`
	StartedAt     *time.Time     `json:"startedAt,omitempty"`
	CompletedAt   *time.Time     `json:"completedAt,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
}
