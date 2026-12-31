// Package sandbox is the cloud sandbox layer (TON-201/203): disposable compute for one thread
// or one project prebuild, behind a provider-agnostic interface. Users see it as "Cloud".
// Contract: docs/cloud/CONTRACT.md.
//
// A Provider is a type ("e2b", "fake"). A Service is one configured endpoint of a provider
// (several per provider); a Driver is a Provider bound to one service's config. The Service
// layer (service.go) owns records, the state machine, failover, policy and reconciliation;
// drivers only talk to their endpoint.
package sandbox

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base32"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultDesktopPort is the sandbox port websockify listens on for VNC-over-WebSocket traffic.
	DefaultDesktopPort = 6080
	// EnvdPort is the reserved envd control-plane port inside every sandbox; never routed as user/desktop traffic.
	EnvdPort = 49983
	// DesktopCommand is the on-demand launcher script installed in desktop-capable sandbox templates.
	DesktopCommand = "/usr/local/bin/ton618-desktop"
	// DefaultDesktopWSPath is the canonical WebSocket path on the sandbox's websockify port.
	DefaultDesktopWSPath = "/websockify"
)

// ProviderID names a provider type.
type ProviderID string

const (
	ProviderE2B  ProviderID = "e2b"
	ProviderFake ProviderID = "fake"
	// ProviderAgent37 has an API of its own (providers/agent37).
	ProviderAgent37 ProviderID = "agent37"
	// ProviderOpen is any service that speaks the open provider protocol (providers/open, docs/cloud/PROVIDER-PROTOCOL.md).
	ProviderOpen ProviderID = "open"
)

// Isolation is the boundary between a sandbox and its host, as the provider documents it.
type Isolation string

const (
	IsolationMicroVM   Isolation = "microvm"
	IsolationGVisor    Isolation = "gvisor"
	IsolationContainer Isolation = "container"
	IsolationNone      Isolation = "none"
)

// Size is one rung of the size ladder.
type Size struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	VCPU     int    `json:"vcpu"`
	MemoryMB int    `json:"memoryMb"`
	DiskMB   int    `json:"diskMb"`
	Template string `json:"template,omitempty"`
}

// DefaultSandboxHostname is the neutral container/VM hostname set on cloud machines at create
// time so interactive prompts (user@cloud) never leak the underlying provider name.
const DefaultSandboxHostname = "cloud"

// ValidHostname reports whether s is a single lowercase RFC 1123 hostname label (1..63 chars,
// [a-z0-9-], starting and ending with an ASCII letter or digit).
func ValidHostname(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (c == '-' && i > 0 && i < len(s)-1)
		if !ok {
			return false
		}
	}
	return true
}

// Capabilities tell the service which lifecycle strategy and interactive features a provider supports.
type Capabilities struct {
	Pause           bool
	MemoryPause     bool          // pause keeps RAM + processes
	TimeoutAction   bool          // provider pauses/kills on its own at the TTL
	KeepsPaused     bool          // it says that no timer of its own deletes a paused sandbox
	CleanStart      bool          // FreshStarter runs nothing that somebody wrote in the sandbox, so the files are as they were at the pause
	OwnTimer        bool          // it also pauses by a timer of its own, whatever SetTimeout has confirmed
	MaxRun          time.Duration // 0 = unlimited
	Isolation       Isolation
	RootApart       bool // the sandbox user can't become root: the agent gets its key from root (TON-436)
	SettingsVersion int  // Info.SettingsVersion of the sandboxes that Create makes now
	Snapshots       bool
	Images          bool // Create takes CreateSpec.Image
	MemorySnapshot  bool
	Metrics         bool
	Logs            bool
	// Interactive & template capabilities (TON-223/224/225):
	// PTY: interactive terminal sessions via envd (gates the Shell tab).
	// Desktop: template ships an on-demand graphical desktop stack (XFCE + VNC/websockify; gates the Desktop tab).
	// Ports: provider routes HTTP/WebSocket traffic to exposed sandbox ports (<port>-<id>.<domain> or E2b-Sandbox-Port).
	PTY         bool
	Desktop     bool
	Ports       bool
	DesktopPort int    // WebSocket VNC port inside the sandbox when Desktop is true (default DefaultDesktopPort)
	Template    string // base template alias/id when known
	OS          string // base template OS slug when reported (e.g. "ubuntu-24.04")
	DiskMB      int    // every sandbox of the base template gets this disk, whatever its size says (0 = not reported)
}

// IdleAction is what this server does with an idle sandbox that nobody used. A used one is always paused. The
// provider itself never deletes: it pauses at a sandbox's timeout and keeps it (TON-362).
type IdleAction string

const (
	IdleEnd   IdleAction = "kill"
	IdlePause IdleAction = "pause"
)

// CallMeta travels with every provider call: the ton618 request id (sent as X-Request-Id).
type CallMeta struct {
	RequestID string
}

// CallResult carries what a provider call learned beyond its payload.
type CallResult struct {
	// ProviderRequestID is the provider's own request/trace id from the response, when any.
	ProviderRequestID string
}

// CreateSpec asks for a new sandbox. Create is idempotent on Key.
type CreateSpec struct {
	Key          string // cloud_sandboxes.id
	Template     string
	FromSnapshot string // start from this snapshot instead of Template ("" = template)
	Image        string // the project's own base image instead of Template. Only for a service with Capabilities.Images
	Hostname     string // neutral hostname set at create time ("" = DefaultSandboxHostname)
	Size         Size
	Timeout      time.Duration
	Metadata     map[string]string // never secrets
	Env          map[string]string // non-secret env only
}

// ProviderState is what the provider reports.
type ProviderState string

const (
	ProviderRunning ProviderState = "running"
	ProviderPausing ProviderState = "pausing"
	ProviderPaused  ProviderState = "paused"
	ProviderStopped ProviderState = "stopped" // filesystem kept, no memory
	ProviderGone    ProviderState = "gone"    // killed, deleted or unknown
)

// Info is a provider's view of one sandbox.
type Info struct {
	Ref          string
	State        ProviderState
	StartedAt    time.Time
	EndAt        time.Time
	VCPU         int
	MemoryMB     int
	DiskMB       int
	Template     string
	AgentVersion string
	PauseMode    string    // full | filesystem
	PausedAt     time.Time // since when it is paused (zero = the provider does not say)
	DeletesAt    time.Time // when the provider itself would delete it (zero = never, or it does not say)
	Metadata     map[string]string
	// SettingsVersion counts the changes of the settings that Create makes a sandbox with. Only from Create.
	SettingsVersion int
}

// Conn is how the service reaches a sandbox after Create/Connect.
type Conn struct {
	Ref                string
	Domain             string
	AccessToken        string // envd token; never sent to browsers; sealed at rest
	TrafficAccessToken string // non-envd port routing token (e2b-traffic-access-token); never sent to browsers
}

// ExecSpec runs a command in a sandbox.
type ExecSpec struct {
	Cmd        []string
	Env        map[string]string // may hold secrets (node token); never logged
	Cwd        string
	User       string
	UserEnv    bool // with User root: the environment of the sandbox user, for a program that becomes that user. Cmd needs a full path
	Background bool
	Timeout    time.Duration
}

// ExecResult is a finished (or started, when Background) command.
type ExecResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	PID      int
}

// PauseResult says what a pause kept.
type PauseResult struct {
	Mode string // full | filesystem
}

// SnapshotSpec captures a sandbox as a reusable start point.
type SnapshotSpec struct {
	Name        string
	Description string // for whoever looks at the provider's own list
	Memory      bool
}

// SnapshotRef is a saved snapshot.
type SnapshotRef struct {
	Ref       string
	SizeBytes int64
	CreatedAt time.Time
}

// Metric is one resource sample.
type Metric struct {
	At         time.Time
	CPUCount   int
	CPUUsedPct float64
	MemUsed    int64
	MemTotal   int64
	DiskUsed   int64
	DiskTotal  int64
}

// LogLine is one provider log line.
type LogLine struct {
	At      time.Time
	Level   string
	Message string
}

// LogPage is a page of provider logs.
type LogPage struct {
	Lines []LogLine
	Next  string
}

// Driver is a provider bound to one service. Every verb is idempotent; Kill of an unknown ref
// is nil. Implementations must send meta.RequestID as X-Request-Id on every HTTP call.
type Driver interface {
	Provider() ProviderID
	Capabilities() Capabilities
	// Check verifies the endpoint (health, auth, list) and returns per-step results.
	Check(ctx context.Context, meta CallMeta) CheckResult

	Create(ctx context.Context, meta CallMeta, spec CreateSpec) (Conn, Info, CallResult, error)
	// Connect returns a live connection, resuming a paused sandbox, and extends its TTL to at
	// least timeout from now (never shortens).
	Connect(ctx context.Context, meta CallMeta, ref string, timeout time.Duration) (Conn, Info, CallResult, error)
	// SetTimeout sets the TTL to timeout from now; may shorten.
	SetTimeout(ctx context.Context, meta CallMeta, ref string, timeout time.Duration) (CallResult, error)
	Pause(ctx context.Context, meta CallMeta, ref string) (PauseResult, CallResult, error)
	// Kill deletes the sandbox and its disk. Only a stored permit gives an EndPermit (end_permit.go).
	Kill(ctx context.Context, meta CallMeta, permit EndPermit) (CallResult, error)
	Info(ctx context.Context, meta CallMeta, ref string) (Info, error)
	// List returns sandboxes carrying metadata ton618.scope = scope.
	List(ctx context.Context, meta CallMeta, scope string) ([]Info, error)
	Exec(ctx context.Context, meta CallMeta, c Conn, spec ExecSpec) (ExecResult, error)
}

// FreshStarter is implemented by drivers that can start a paused sandbox without the programs that ran before its pause
// (TON-362). A program that wakes up can empty a file before anybody has looked at it.
type FreshStarter interface {
	// StartFresh starts ref with its files and without its memory. No error is the proof that none of its earlier programs
	// ran again. It says nothing about a program that the sandbox starts at every boot, like Agent37's
	// ~/.agent37/hooks/post-restart.sh: who needs a proof has to look for one. ErrConflict: it isn't paused. ErrUnsupported: this sandbox can only wake up as it was, and it still sleeps.
	// NotAsked marks an error from before the request to start. After any other one nobody knows whether it runs. The caller holds the sandbox's operation claim before the call and
	// until its next pause (operation_claim.go): only the database keeps a wake by another server out, no driver can.
	StartFresh(ctx context.Context, meta CallMeta, ref string, timeout time.Duration) (Conn, Info, CallResult, error)
}

// CapabilityLearner is implemented by drivers that hear from the provider what it can do. Until Learned, their Capabilities
// say nothing about it.
type CapabilityLearner interface{ Learned() bool }

// Snapshotter is implemented by drivers with Capabilities.Snapshots.
type Snapshotter interface {
	CreateSnapshot(ctx context.Context, meta CallMeta, c Conn, spec SnapshotSpec) (SnapshotRef, CallResult, error)
	DeleteSnapshot(ctx context.Context, meta CallMeta, ref string) error
}

// SnapshotNamer is implemented by a Snapshotter whose snapshots have a name that we choose: SnapshotRefFor is the
// SnapshotRef.Ref that CreateSnapshot with this Name gives. So one that nobody heard of again can be deleted.
type SnapshotNamer interface {
	SnapshotRefFor(name string) string
}

// MetricsReader is implemented by drivers with Capabilities.Metrics.
type MetricsReader interface {
	Metrics(ctx context.Context, meta CallMeta, ref string, from, to time.Time) ([]Metric, error)
}

// LogReader is implemented by drivers with Capabilities.Logs.
type LogReader interface {
	Logs(ctx context.Context, meta CallMeta, ref string, cursor, level string, limit int) (LogPage, error)
}

// CheckStep is one step of a connection test.
type CheckStep struct {
	Name  string
	OK    bool
	Error string
	MS    int64
}

// CheckResult is a connection test.
type CheckResult struct {
	OK        bool
	Error     string
	LatencyMS int64
	Steps     []CheckStep
	Caps      *Capabilities // when detection learned something
	DiskFree  *float64      // percent of the provider's disk that is free (nil = it does not say)
}

// Errors drivers return (wrapped). The service decides failover and state from them.
var (
	// ErrRetryable: 5xx, timeout, capacity, rate limit; another service may succeed.
	ErrRetryable = errors.New("retryable provider error")
	// ErrNotFound: the provider does not know the sandbox (or snapshot).
	ErrNotFound = errors.New("not found at provider")
	// ErrUnsupported: the endpoint does not implement the call (404/501 on a route).
	ErrUnsupported = errors.New("not supported by this endpoint")
	// ErrAuth: the key was rejected.
	ErrAuth = errors.New("provider rejected the API key")
	// ErrNoRoom: the provider works, but has no room for this sandbox (disk, memory, CPU or number).
	ErrNoRoom = errors.New("no room at the provider")
	// ErrImage: the provider works, but it can't start the image that was asked for.
	ErrImage = errors.New("the provider can't start this image")
	// ErrSnapshot: the snapshot is there, but this sandbox can't start from it (it needs a larger disk, for example).
	ErrSnapshot = errors.New("the sandbox can't start from this snapshot")
	// ErrConflict: the sandbox is changing state (409); retry shortly.
	ErrConflict = errors.New("sandbox is changing state")
)

// ProviderError carries an HTTP status and the provider's request id.
type ProviderError struct {
	Op                string
	Status            int
	Message           string
	ProviderRequestID string
	Kind              error  // one of the sentinel errors above, or nil
	Reason            string // of ErrNoRoom: disk | memory | cpu | count
}

func (e *ProviderError) Error() string {
	var b strings.Builder
	b.WriteString(e.Op)
	if e.Status > 0 {
		b.WriteString(": ")
		b.WriteString(http.StatusText(e.Status))
		b.WriteString(" (")
		b.WriteString(itoa(e.Status))
		b.WriteString(")")
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	return b.String()
}

func (e *ProviderError) Unwrap() error { return e.Kind }

// ProviderRequestIDOf extracts a provider request id from err, if any.
func ProviderRequestIDOf(err error) string {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.ProviderRequestID
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func randomID(prefix string, n int) string {
	b := make([]byte, 15)
	_, _ = rand.Read(b)
	s := idEncoding.EncodeToString(b)
	if len(s) > n {
		s = s[:n]
	}
	return prefix + s
}

// NewRequestID returns a ton618 request id: "req_" + 24 lowercase base32 chars.
func NewRequestID() string { return randomID("req_", 24) }

// NewSandboxID returns a sandbox id: "sbx_" + 24 lowercase base32 chars.
func NewSandboxID() string { return randomID("sbx_", 24) }

// NewServiceID returns a service id: "svc_" + 16 chars.
func NewServiceID() string { return randomID("svc_", 16) }

// FileWriter is implemented by drivers that can write a file into a sandbox (E2B envd /files).
// Bootstrap uses it to put the agent in a template that has none.
type FileWriter interface {
	WriteFile(ctx context.Context, meta CallMeta, c Conn, path string, data []byte, user string) error
}

// PTYSpec starts an interactive PTY process in a sandbox.
type PTYSpec struct {
	Cmd  []string          // default ["/bin/bash", "-l"]
	Env  map[string]string // TERM, COLORTERM, etc.; never logged
	Cwd  string            // default "/workspace"
	User string            // default "user"
	Cols uint32            // default 80
	Rows uint32            // default 24
	Tag  string            // optional process tag for reconnect
}

// PTYEvent is one event from a live PTY stream.
type PTYEvent struct {
	PID      uint32
	Data     []byte
	Exited   bool
	ExitCode int
	Status   string
	Error    string
}

// PTYSession is a live interactive PTY stream inside a sandbox.
type PTYSession interface {
	// PID returns the remote process id once started.
	PID() uint32
	// Events yields output and lifecycle events until the stream ends or Close is called.
	Events() <-chan PTYEvent
	// Err returns any stream error after Events closes (nil on clean process exit).
	Err() error
	// Write sends raw terminal input bytes to the PTY in order.
	Write(ctx context.Context, data []byte) error
	// Resize updates the PTY terminal dimensions (cols x rows).
	Resize(ctx context.Context, cols, rows uint32) error
	// Signal delivers a POSIX signal ("SIGTERM" or "SIGKILL") to the PTY process.
	Signal(ctx context.Context, sig string) error
	// Close detaches from the PTY output stream (without killing the remote process so ConnectPTY
	// can reattach after a transient disconnect; call Signal to terminate).
	Close() error
}

// PTYRunner is implemented by drivers with Capabilities.PTY.
type PTYRunner interface {
	// StartPTY starts a new PTY process and returns its live session.
	StartPTY(ctx context.Context, meta CallMeta, c Conn, spec PTYSpec) (PTYSession, error)
	// ConnectPTY reattaches to an existing PTY process by PID or tag.
	ConnectPTY(ctx context.Context, meta CallMeta, c Conn, pid uint32, tag string) (PTYSession, error)
}

// PortTarget describes how the server dials an exposed port inside a sandbox (HTTP or WebSocket).
type PortTarget struct {
	URL       string      // http(s)://... or ws(s)://...
	Headers   http.Header // provider routing & traffic auth headers
	TLSConfig *tls.Config // custom CA trust when configured on the provider
}

// PortRouter is implemented by drivers with Capabilities.Ports: resolves how the server reaches
// a port listening inside a sandbox (e.g. E2B <port>-<id>.<domain> or SandboxURL header routing).
type PortRouter interface {
	PortTarget(c Conn, meta CallMeta, port int, path string, websocket bool) (PortTarget, error)
}

// DesktopStatus describes an on-demand remote desktop session inside a sandbox.
type DesktopStatus struct {
	Running bool   `json:"running"`
	Display string `json:"display,omitempty"`
	VNCPort int    `json:"vncPort,omitempty"`
	WSPort  int    `json:"wsPort"`
	WSPath  string `json:"wsPath"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
}

// DesktopStarter is an optional interface for drivers (such as the local fake provider) that manage
// a desktop stack directly rather than invoking DesktopCommand via Exec.
type DesktopStarter interface {
	StartDesktop(ctx context.Context, meta CallMeta, c Conn, width, height int) (DesktopStatus, error)
}

// DesktopResizer is an optional interface for drivers that handle remote desktop resize directly.
type DesktopResizer interface {
	ResizeDesktop(ctx context.Context, meta CallMeta, c Conn, width, height int) (DesktopStatus, error)
}

// CapabilityDisabler is implemented by drivers that can disable a capability at runtime when a
// live operation reveals the endpoint doesn't support it (e.g. a proxy stripping WebSocket
// upgrades and returning 404/426).
type CapabilityDisabler interface {
	MarkCapabilityUnsupported(capability string)
}

// TemplateCapabilitiesProvider is an optional Driver interface for resolving effective capabilities
// for a specific sandbox template (such as a per-size Size.Template override or a legacy template
// that differs from the service's current default). Returns (caps, true) when template-specific
// capabilities are known, or (_, false) to fall back to Driver.Capabilities().
type TemplateCapabilitiesProvider interface {
	TemplateCapabilities(ctx context.Context, meta CallMeta, template string) (Capabilities, bool)
}

// CapabilityHints carries runtime-detected capability hints persisted in cloud_services.capabilities
// together with the config fingerprint that produced them, so restarts or API-key rotations only
// restore hints when the endpoint, template, and capability modes still match.
type CapabilityHints struct {
	ConfigFingerprint string `json:"configFingerprint,omitempty"`
	Template          string `json:"template,omitempty"`
	OS                string `json:"os,omitempty"`
	Desktop           bool   `json:"desktop,omitempty"`
	DesktopPort       int    `json:"desktopPort,omitempty"`
	DetectedFSOnly    bool   `json:"detectedFSOnly,omitempty"`
}

// CapabilityHintStore is an optional Driver interface for saving and restoring runtime-detected
// capability hints across restarts without conflating explicit config flags with runtime detection.
type CapabilityHintStore interface {
	ExportCapabilityHints() CapabilityHints
	SeedCapabilities(hints CapabilityHints)
}
