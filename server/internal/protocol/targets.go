package protocol

// NodeStatus matches @ton618/core/protocol NodeStatus.
type NodeStatus string

const (
	NodeStatusOnline     NodeStatus = "online"
	NodeStatusOffline    NodeStatus = "offline"
	NodeStatusConnecting NodeStatus = "connecting"
	NodeStatusError      NodeStatus = "error"
)

// NodeInfo matches @ton618/core/protocol NodeInfo.
type NodeInfo struct {
	ID           string     `json:"id"`
	WorkspaceID  string     `json:"-"`
	Name         string     `json:"name"`
	Hostname     string     `json:"hostname"`
	OS           string     `json:"os"`
	Arch         string     `json:"arch"`
	Embedded     bool       `json:"embedded"`
	Kind         string     `json:"kind,omitempty"`
	OwnerUserID  string     `json:"ownerUserId,omitempty"`
	Access       string     `json:"access,omitempty"`
	Status       NodeStatus `json:"status"`
	Version      string     `json:"version,omitempty"`
	Capabilities []string   `json:"capabilities,omitempty"`
	LastSeenAt   string     `json:"lastSeenAt"`
	CreatedAt    string     `json:"createdAt,omitempty"`
	RevokedAt    string     `json:"revokedAt,omitempty"`
	// RunsAs is how a connected daemon is kept running (TON-143): service | desktop |
	// terminal; empty for older daemons. Live only (not stored).
	RunsAs string `json:"runsAs,omitempty"`
	// UpdateMode is how a connected daemon gets new versions (TON-198): auto | desktop | off |
	// managed | dev | terminal; empty for older daemons. Live only (not stored).
	UpdateMode string `json:"updateMode,omitempty"`
	// Drops is how often a connected daemon lost its connection lately (TON-374). Live only.
	Drops *ConnectionDrops `json:"-"`
	// KeepAwakeOn is the stored switch (TON-473). KeepAwake is the same for the owner of a device
	// that can do it, nil for everybody else and every other device.
	KeepAwakeOn bool  `json:"-"`
	KeepAwake   *bool `json:"keepAwake,omitempty"`
}

// ConnectionDrops is a device's own record of lost connections.
type ConnectionDrops struct {
	Last24h    int    `json:"last24h"`
	LastAt     string `json:"lastAt,omitempty"`
	LastReason string `json:"lastReason,omitempty"`
}

// TargetKind matches @ton618/core/protocol TargetKind.
type TargetKind string

const (
	TargetKindLocal  TargetKind = "local"
	TargetKindSSH    TargetKind = "ssh"
	TargetKindDocker TargetKind = "docker"
)

// TargetStatus matches @ton618/core/protocol TargetStatus.
type TargetStatus string

const (
	TargetStatusOnline  TargetStatus = "online"
	TargetStatusOffline TargetStatus = "offline"
	TargetStatusProbing TargetStatus = "probing"
	TargetStatusError   TargetStatus = "error"
	TargetStatusUnknown TargetStatus = "unknown"
)

// HarnessProbeInfo matches @ton618/core/protocol HarnessProbeInfo.
type HarnessProbeInfo struct {
	Harness      HarnessID      `json:"harness"`
	Installed    bool           `json:"installed"`
	Path         string         `json:"path,omitempty"`
	Version      string         `json:"version,omitempty"`
	AuthState    QuotaAuthState `json:"authState,omitempty"`
	AccountLabel string         `json:"accountLabel,omitempty"`
	PlanTier     string         `json:"planTier,omitempty"`
	Transport    string         `json:"transport,omitempty"`
	Error        string         `json:"error,omitempty"`
	ProbedAt     string         `json:"probedAt,omitempty"`
}

// SSHTargetConfig matches @ton618/core/protocol SSHTargetConfig.
//
// Since TON-160 an SSH host connects from the server with its own stored key only: Host, Port
// and User, the private key (sealed at rest, never in JSON) and the host key pinned when it was
// added. HostAlias, IdentityFile, ProxyJump and ControlMaster are left from hosts imported from
// ~/.ssh/config before TON-160; they are no longer used to connect.
type SSHTargetConfig struct {
	Host          string `json:"host"`
	HostAlias     string `json:"hostAlias,omitempty"`
	Port          int    `json:"port,omitempty"`
	User          string `json:"user,omitempty"`
	IdentityFile  string `json:"identityFile,omitempty"`
	ProxyJump     string `json:"proxyJump,omitempty"`
	DefaultCwd    string `json:"defaultCwd,omitempty"`
	ControlMaster *bool  `json:"controlMaster,omitempty"`
	// HostKey is the host's public key in authorized_keys form, pinned on first connect.
	HostKey            string `json:"hostKey,omitempty"`
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
	// KeyFingerprint identifies the stored private key ("ED25519 SHA256:…"); the key itself is
	// write-only.
	KeyFingerprint string `json:"keyFingerprint,omitempty"`
	// HasKey: a private key is stored for this host (sealed in its own column, write-only).
	HasKey bool `json:"hasKey,omitempty"`
}

// DockerTargetConfig matches @ton618/core/protocol DockerTargetConfig.
type DockerTargetConfig struct {
	ContainerID   string `json:"containerId,omitempty"`
	ContainerName string `json:"containerName,omitempty"`
	Image         string `json:"image,omitempty"`
	User          string `json:"user,omitempty"`
	Workdir       string `json:"workdir,omitempty"`
	ComposeFile   string `json:"composeFile,omitempty"`
	Service       string `json:"service,omitempty"`
}

// ExecutionTarget matches @ton618/core/protocol ExecutionTarget.
type ExecutionTarget struct {
	ID           string              `json:"id"`
	WorkspaceID  string              `json:"workspaceId,omitempty"`
	NodeID       string              `json:"nodeId"`
	Name         string              `json:"name"`
	Kind         TargetKind          `json:"kind"`
	Status       TargetStatus        `json:"status"`
	DefaultCwd   string              `json:"defaultCwd,omitempty"`
	SSH          *SSHTargetConfig    `json:"ssh,omitempty"`
	Docker       *DockerTargetConfig `json:"docker,omitempty"`
	Harnesses    []HarnessProbeInfo  `json:"harnesses"`
	Env          map[string]string   `json:"env,omitempty"`
	LastProbedAt string              `json:"lastProbedAt,omitempty"`
	Error        string              `json:"error,omitempty"`
	IsDefault    bool                `json:"isDefault,omitempty"`
	// MachineID is set when this target is the execution target of a managed cloud machine
	// (derived from machines.target_id; not stored on the target row).
	MachineID string `json:"machineId,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// HarnessMapToSlice converts a harness probe map into canonical ordered slice form.
func HarnessMapToSlice(m map[HarnessID]HarnessProbeInfo) []HarnessProbeInfo {
	out := make([]HarnessProbeInfo, 0, len(m))
	for _, h := range AllHarnesses() {
		if info, ok := m[h]; ok {
			out = append(out, info)
		}
	}
	for h, info := range m {
		found := false
		for _, known := range AllHarnesses() {
			if h == known {
				found = true
				break
			}
		}
		if !found {
			out = append(out, info)
		}
	}
	return out
}

// DockerContainerInfo matches @ton618/core/protocol DockerContainerInfo.
type DockerContainerInfo struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Image     string            `json:"image"`
	State     string            `json:"state"`
	Status    string            `json:"status"`
	Workdir   string            `json:"workdir,omitempty"`
	Ports     []string          `json:"ports,omitempty"`
	CreatedAt string            `json:"createdAt,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

// TargetFileEntry matches @ton618/core/protocol TargetFileEntry.
type TargetFileEntry struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	IsDir      bool   `json:"isDir"`
	Size       *int64 `json:"size,omitempty"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
}

// SkillEntry describes a user-invocable agent skill discovered on an execution target.
type SkillEntry struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Scope        string `json:"scope"`  // "project" | "user" | "system"
	Source       string `json:"source"` // "claude" | "codex" | "opencode" | "agents"
	Path         string `json:"path"`
	ArgumentHint string `json:"argumentHint,omitempty"`
}

// DirEntry represents a directory candidate returned by target directory autocomplete.
type DirEntry struct {
	Path          string `json:"path"`
	Name          string `json:"name"`
	IsGitRepo     bool   `json:"isGitRepo"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	Branch        string `json:"branch,omitempty"`
	// RemoteURL is the repository's origin URL, credentials stripped (TON-161 folder browser).
	RemoteURL string `json:"remoteUrl,omitempty"`
}

// EnableBypassPermissionsResult reports the result of enabling dangerous skip-permissions
// (`skipDangerousModePermissionPrompt: true`, clearing `disableBypassPermissionsMode`) on a target.
type EnableBypassPermissionsResult struct {
	Enabled        bool   `json:"enabled"`
	Updated        bool   `json:"updated"`
	ConfigPath     string `json:"configPath,omitempty"`
	StillBlockedBy string `json:"stillBlockedBy,omitempty"` // "" | "user" | "project" | "managed"
	BlockedPath    string `json:"blockedPath,omitempty"`
}
