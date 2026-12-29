package sandbox

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Config is the Cloud policy and the env-seeded service (design §3.4). Read with LoadConfig.
type Config struct {
	// Provider: "" (Cloud off unless a service exists in the DB), "e2b", "fake".
	Provider string

	Sizes       []Size
	DefaultSize string

	IdleAction      IdleAction // what happens to an idle sandbox that nobody used
	IdleAfter       time.Duration
	PausedRetention time.Duration
	MaxRun          time.Duration
	Screens         ScreenLimits  // TON618_CLOUD_TERMINAL_IDLE, _UNATTENDED and _MAX_RUN (screen_limits.go)
	ScreenEvery     time.Duration // how often an open terminal or desktop is looked at
	MaxRunning      int           // per workspace
	// MaxKept, MaxKeptPerson and MaxKeptService bound the sandboxes that have a disk, running or paused, per
	// workspace, per person (over all workspaces) and per service. A provider refuses pauses above its own limit (300 on E2B-compatible ones we know), and
	// then nothing could be kept: stay below it.
	MaxKept, MaxKeptPerson, MaxKeptService int
	// SnapshotExpireAfter: a snapshot that started no sandbox for this long is deleted.
	SnapshotExpireAfter time.Duration
	// SnapshotsMax and SnapshotsMaxGB bound what a service that we pay from a balance stores of them.
	SnapshotsMax, SnapshotsMaxGB int

	// TurnLeaseTTL is the provider TTL kept while a turn holds the sandbox; it is refreshed
	// every TurnLeaseHeartbeat. If ton618 dies, the provider acts on its own within the TTL.
	TurnLeaseTTL       time.Duration
	TurnLeaseHeartbeat time.Duration

	// AgentWait bounds waiting for the daemon inside to register.
	AgentWait    time.Duration
	SaveRetryGap time.Duration // between two tries to save a sandbox's work
	// Reconcile / health intervals.
	ReconcileEvery   time.Duration
	HealthEvery      time.Duration
	CircuitAfter     int           // consecutive failures that open the circuit
	CircuitOpenFor   time.Duration // creates skip the service for this long
	StuckAfter       time.Duration // creating/resuming/killing longer than this are re-driven
	EventDataRetains time.Duration // event data older than this is pruned (rows stay)

	// Rates (nano-USD per unit-second, to keep integer math).
	RateVCPUSecondNanos int64
	RateGiBSecondNanos  int64
	// RatesSet: the operator set the rates (TON618_CLOUD_RATE_*); only then does the size
	// picker show prices (the E2B defaults still meter usage).
	RatesSet bool

	// Template is the base template name when a size names none.
	Template string
	// ShareCrew (TON618_CLOUD_SHARE_CREW=on) lets crew threads share a sandbox (TON-430). Off, the default, nobody joins one,
	// and neither the setting nor the captain's rule about it is there. Threads that share one already go on.
	ShareCrew bool

	// Hostname is the neutral machine hostname set at create time (TON618_CLOUD_HOSTNAME, default "cloud").
	Hostname string

	// SavesDir (TON618_CLOUD_SAVES_DIR) is where the checked saves of sandboxes are (package savestore). "" = this server
	// stores none. It has to be a folder that the server's backup leaves out: a backup keeps many copies of everything.
	SavesDir string
	// SaveMaxMB and SaveFileMaxMB bound one save and a file in it, SavesMaxMB all of them, before the compression. Below
	// SavesMinFreeMB of free disk space nothing new is stored.
	SaveMaxMB, SaveFileMaxMB, SavesMaxMB, SavesMinFreeMB int
	// Copies (TON618_CLOUD_COPIES=on): this server copies the disks of paused sandboxes into SavesDir. CopyEvery is how often it
	// looks for one, and CopyRest how long a sandbox sleeps before that: whoever has just saved it may want to delete it.
	Copies              bool
	CopyEvery, CopyRest time.Duration
	// CopyLimits bound what copies cost us in 24 hours (copy_limits.go). TON618_CLOUD_COPY_TIME_PER_DAY is that of one service.
	CopyLimits db.CloudCopyLimits

	// AgentURL (TON618_CLOUD_AGENT_URL) is where a sandbox whose template has no agent downloads
	// the linux ton618-daemon ("{arch}" = amd64|arm64). Default: this server's
	// /api/cloud/agent/ton618-daemon?arch={arch} (its own build, else the release).
	AgentURL string

	// Env-seeded e2b service (E2B_* variables). Empty APIKey = no env service.
	EnvE2B EnvE2B

	// OnlyUsers limits Cloud to these people (gate.go). EnvAgent37 is the service seeded from TON618_AGENT37_*.
	OnlyUsers     OnlyUsers
	OnlyUsersFile string
	EnvAgent37    EnvAgent37
	// Person bounds what one person may have (person_limits.go).
	Person PersonLimits
	// MaxRunningService is how many sandboxes run at once on the env-seeded Agent37 service.
	MaxRunningService int
}

// EnvE2B is the "default" service seeded from the official E2B SDK variables.
type EnvE2B struct {
	APIKey          string
	APIURL          string
	SandboxURL      string
	Domain          string
	MemorySnapshots string // auto | true | false
	Desktop         string // auto | true | false
	DesktopPort     int    // 0 = DefaultDesktopPort (6080)
	CAFile          string
}

// E2B public rates: $0.000014 per vCPU-second, $0.0000045 per GiB-second.
const (
	defaultRateVCPUSecondNanos = 14_000 // 0.000014 USD = 14 µ¢… expressed in nano-USD
	defaultRateGiBSecondNanos  = 4_500
)

// DefaultSizes is the fallback ladder: large (default) and xlarge.
func DefaultSizes() []Size {
	return []Size{
		{ID: "large", Label: "Large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960},
		{ID: "xlarge", Label: "XL", VCPU: 8, MemoryMB: 16384, DiskMB: 81920},
	}
}

// LoadConfig reads the Cloud config from env (getenv = os.Getenv in production).
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	var errs []string
	dur := func(k string, def time.Duration, floor time.Duration) time.Duration {
		raw := get(k)
		if raw == "" {
			return def
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Sprintf("%s=%q is not a duration", k, raw))
			return def
		}
		if d < floor {
			d = floor
		}
		return d
	}
	integer := func(k string, def int) int {
		raw := get(k)
		if raw == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			errs = append(errs, fmt.Sprintf("%s=%q is not a non-negative integer", k, raw))
			return def
		}
		return n
	}
	nanos := func(k string, def int64) int64 {
		raw := get(k)
		if raw == "" {
			return def
		}
		// Value is micro-USD per unit-second (may be fractional): store nano-USD.
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || f < 0 {
			errs = append(errs, fmt.Sprintf("%s=%q is not a rate", k, raw))
			return def
		}
		return int64(f * 1000)
	}

	c := Config{
		Provider:        strings.ToLower(get("TON618_CLOUD_PROVIDER")),
		DefaultSize:     firstNonEmpty(get("TON618_CLOUD_DEFAULT_SIZE"), "large"),
		IdleAfter:       dur("TON618_CLOUD_IDLE_AFTER", 5*time.Minute, time.Second),
		PausedRetention: dur("TON618_CLOUD_PAUSED_RETENTION", 7*24*time.Hour, time.Second),
		MaxRun:          dur("TON618_CLOUD_MAX_RUN", 24*time.Hour, time.Second),
		Screens: ScreenLimits{
			Idle:       dur("TON618_CLOUD_TERMINAL_IDLE", 30*time.Minute, time.Second),
			Unattended: dur("TON618_CLOUD_TERMINAL_UNATTENDED", 4*time.Hour, time.Second),
			MaxRun:     dur("TON618_CLOUD_TERMINAL_MAX_RUN", 12*time.Hour, time.Second),
		},
		ScreenEvery:         15 * time.Second,
		MaxRunning:          integer("TON618_CLOUD_MAX_RUNNING", 5),
		MaxKept:             integer("TON618_CLOUD_MAX_KEPT", 100),
		MaxKeptService:      integer("TON618_CLOUD_MAX_KEPT_SERVICE", 60),
		MaxKeptPerson:       integer("TON618_CLOUD_MAX_KEPT_PERSON", 20),
		SnapshotExpireAfter: dur("TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER", 7*24*time.Hour, time.Second),
		SnapshotsMax:        integer("TON618_CLOUD_SNAPSHOTS_MAX", 20),
		SnapshotsMaxGB:      integer("TON618_CLOUD_SNAPSHOTS_MAX_GB", 40),
		TurnLeaseTTL:        dur("TON618_CLOUD_TURN_TTL", 5*time.Minute, time.Second),
		TurnLeaseHeartbeat:  dur("TON618_CLOUD_TURN_HEARTBEAT", time.Minute, 100*time.Millisecond),
		AgentWait:           dur("TON618_CLOUD_AGENT_WAIT", 90*time.Second, time.Second),
		SaveRetryGap:        5 * time.Second,
		ReconcileEvery:      dur("TON618_CLOUD_RECONCILE_EVERY", 30*time.Second, 100*time.Millisecond),
		HealthEvery:         dur("TON618_CLOUD_HEALTH_EVERY", 30*time.Second, 100*time.Millisecond),
		CircuitAfter:        integer("TON618_CLOUD_CIRCUIT_AFTER", 3),
		CircuitOpenFor:      dur("TON618_CLOUD_CIRCUIT_OPEN", 2*time.Minute, 100*time.Millisecond),
		StuckAfter:          dur("TON618_CLOUD_STUCK_AFTER", 5*time.Minute, 100*time.Millisecond),
		EventDataRetains:    dur("TON618_CLOUD_EVENT_DATA_RETAIN", 90*24*time.Hour, time.Hour),
		RateVCPUSecondNanos: nanos("TON618_CLOUD_RATE_VCPU_SECOND_MICROS", defaultRateVCPUSecondNanos),
		RateGiBSecondNanos:  nanos("TON618_CLOUD_RATE_GIB_SECOND_MICROS", defaultRateGiBSecondNanos),
		Template:            firstNonEmpty(get("TON618_E2B_TEMPLATE"), "ton618-agent"),
		Hostname:            strings.ToLower(firstNonEmpty(get("TON618_CLOUD_HOSTNAME"), DefaultSandboxHostname)),
		AgentURL:            get("TON618_CLOUD_AGENT_URL"),
		SavesDir:            get("TON618_CLOUD_SAVES_DIR"),
		SaveMaxMB:           integer("TON618_CLOUD_SAVE_MAX_MB", 500),
		SaveFileMaxMB:       integer("TON618_CLOUD_SAVE_FILE_MAX_MB", 500),
		SavesMaxMB:          integer("TON618_CLOUD_SAVES_MAX_MB", 5<<10),
		SavesMinFreeMB:      integer("TON618_CLOUD_SAVES_MIN_FREE_MB", 15<<10),
		Copies:              strings.EqualFold(get("TON618_CLOUD_COPIES"), "on"),
		CopyEvery:           time.Minute,
		CopyRest:            2 * time.Minute,
		CopyLimits:          copyLimits(dur("TON618_CLOUD_COPY_TIME_PER_DAY", 5*time.Hour, time.Minute)),
		EnvE2B: EnvE2B{
			APIKey:          get("E2B_API_KEY"),
			APIURL:          get("E2B_API_URL"),
			SandboxURL:      get("E2B_SANDBOX_URL"),
			Domain:          get("E2B_DOMAIN"),
			MemorySnapshots: strings.ToLower(firstNonEmpty(get("E2B_MEMORY_SNAPSHOTS"), "auto")),
			Desktop:         strings.ToLower(firstNonEmpty(get("TON618_E2B_DESKTOP"), "auto")),
			CAFile:          get("TON618_E2B_CA_FILE"),
		},
	}
	if c.CircuitAfter < 1 {
		c.CircuitAfter = 1
	}
	c.RatesSet = get("TON618_CLOUD_RATE_VCPU_SECOND_MICROS") != "" || get("TON618_CLOUD_RATE_GIB_SECOND_MICROS") != ""
	// E2B's default: the sandbox is disposable and is killed at its timeout. "pause" keeps it
	// (files, and memory where the endpoint supports it) for the paused retention.
	switch strings.ToLower(get("TON618_CLOUD_SHARE_CREW")) {
	case "", "off":
	case "on":
		c.ShareCrew = true
	default:
		errs = append(errs, "TON618_CLOUD_SHARE_CREW must be on or off")
	}
	switch strings.ToLower(get("TON618_CLOUD_IDLE_ACTION")) {
	case "", "kill":
		c.IdleAction = IdleEnd
	case "pause":
		c.IdleAction = IdlePause
	default:
		errs = append(errs, "TON618_CLOUD_IDLE_ACTION must be kill or pause")
		c.IdleAction = IdleEnd
	}
	switch c.Provider {
	case "", string(ProviderE2B), string(ProviderFake), string(ProviderAgent37):
	case "off", "none", "false", "0":
		c.Provider = "off"
	default:
		errs = append(errs, fmt.Sprintf("TON618_CLOUD_PROVIDER=%q: want e2b, agent37, fake or off", c.Provider))
	}
	if c.Provider == "" && c.EnvE2B.APIKey != "" {
		c.Provider = string(ProviderE2B)
	}
	if raw := get("TON618_CLOUD_SIZES"); raw != "" {
		var sizes []Size
		if err := json.Unmarshal([]byte(raw), &sizes); err != nil {
			errs = append(errs, "TON618_CLOUD_SIZES is not a JSON array of sizes: "+err.Error())
		} else {
			for i := range sizes {
				sizes[i].ID = strings.TrimSpace(sizes[i].ID)
				sizes[i].Label = strings.TrimSpace(sizes[i].Label)
				sizes[i].Template = strings.TrimSpace(sizes[i].Template)
			}
			if err := ValidateSizes(sizes); err != nil {
				errs = append(errs, "TON618_CLOUD_SIZES: "+err.Error())
			} else {
				c.Sizes = sizes
			}
		}
	}
	c.MaxRunningService = integer("TON618_CLOUD_MAX_RUNNING_SERVICE", 0)
	running, memoryGB := 0, 0 // a wrong value gets these too, so on Agent37 it never means "no limit"
	if c.Provider == string(ProviderAgent37) {
		running, memoryGB = agent37PersonRunning, agent37PersonMemoryGB
	}
	c.Person = PersonLimits{Owner: get("TON618_OFFICIAL_OWNER_USER_ID"), Running: integer("TON618_CLOUD_MAX_RUNNING_PERSON", running), MemoryMB: 1024 * integer("TON618_CLOUD_MAX_MEMORY_PERSON_GB", memoryGB),
		OwnerRunning: integer("TON618_CLOUD_MAX_RUNNING_OWNER", 3), OwnerKept: integer("TON618_CLOUD_MAX_KEPT_OWNER", 5),
		FreeMinutes: integer("TON618_CLOUD_FREE_MINUTES", 0), FreeMaxRun: dur("TON618_CLOUD_MAX_RUN_FREE", 0, time.Second)}
	errs = append(errs, c.loadGate(get)...)
	if len(c.Sizes) == 0 {
		c.Sizes = DefaultSizes()
	}
	if _, ok := c.SizeByID(c.DefaultSize); !ok {
		errs = append(errs, fmt.Sprintf("TON618_CLOUD_DEFAULT_SIZE=%q is not in the size ladder", c.DefaultSize))
		c.DefaultSize = c.Sizes[0].ID
	}
	switch c.EnvE2B.MemorySnapshots {
	case "auto", "true", "false":
	default:
		errs = append(errs, "E2B_MEMORY_SNAPSHOTS must be auto, true or false")
		c.EnvE2B.MemorySnapshots = "auto"
	}
	switch c.EnvE2B.Desktop {
	case "auto", "true", "false":
	default:
		errs = append(errs, "TON618_E2B_DESKTOP must be auto, true or false")
		c.EnvE2B.Desktop = "auto"
	}
	if raw := get("TON618_E2B_DESKTOP_PORT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 {
			errs = append(errs, "TON618_E2B_DESKTOP_PORT must be between 1 and 65535")
		} else if n == EnvdPort {
			errs = append(errs, fmt.Sprintf("TON618_E2B_DESKTOP_PORT cannot use reserved envd port %d", EnvdPort))
		} else {
			c.EnvE2B.DesktopPort = n
		}
	}
	if !ValidHostname(c.Hostname) {
		errs = append(errs, fmt.Sprintf("TON618_CLOUD_HOSTNAME=%q must be a lowercase hostname label (a-z, 0-9, '-')", c.Hostname))
		c.Hostname = DefaultSandboxHostname
	}
	if len(errs) > 0 {
		return c, fmt.Errorf("cloud config: %s", strings.Join(errs, "; "))
	}
	return c, nil
}

// ValidateSizes checks a size ladder.
func ValidateSizes(sizes []Size) error {
	seen := map[string]bool{}
	for i, s := range sizes {
		id := strings.TrimSpace(s.ID)
		if id == "" {
			return fmt.Errorf("size %d has no id", i)
		}
		if seen[id] {
			return fmt.Errorf("size %q is listed twice", id)
		}
		seen[id] = true
		if s.VCPU < 1 || s.MemoryMB < 128 {
			return fmt.Errorf("size %q needs vcpu >= 1 and memoryMb >= 128", id)
		}
		if s.DiskMB < 0 {
			return fmt.Errorf("size %q diskMb must be non-negative", id)
		}
	}
	return nil
}

// SizeByID finds a size in the ladder.
func (c Config) SizeByID(id string) (Size, bool) {
	return findSize(c.Sizes, id)
}

// SizeIDs lists the ladder's size ids in order.
func (c Config) SizeIDs() []string {
	out := make([]string, 0, len(c.Sizes))
	for _, s := range c.Sizes {
		out = append(out, s.ID)
	}
	return out
}

func findSize(sizes []Size, id string) (Size, bool) {
	for _, s := range sizes {
		if s.ID == id {
			if s.Label == "" {
				s.Label = s.ID
			}
			return s, true
		}
	}
	return Size{}, false
}

// CostMicros is the estimate for seconds at size (rounded down to whole micro-USD).
func (c Config) CostMicros(seconds int64, vcpu, memoryMB int) int64 {
	if seconds <= 0 {
		return 0
	}
	nanos := seconds * (int64(vcpu)*c.RateVCPUSecondNanos + int64(memoryMB)*c.RateGiBSecondNanos/1024)
	return nanos / 1000
}

// RatePerHourMicros is the estimate for one running hour at size.
func (c Config) RatePerHourMicros(s Size) int64 { return c.CostMicros(3600, s.VCPU, s.MemoryMB) }

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
