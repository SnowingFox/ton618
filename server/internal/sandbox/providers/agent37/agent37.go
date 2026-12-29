// Package agent37 is the Agent37 provider (https://www.agent37.com/docs/agents-api/): sandboxes with a disk of their
// own that sleep with their memory and are kept until we delete them.
//
// What differs from E2B:
//   - There is no timeout to set. Agent37 can put a sandbox to sleep when nothing comes in through its URLs, but what goes
//     out does not count, so that would stop a running turn. ton618 pauses by itself. Their timer is only the net for a
//     server that is away: SetTimeout keeps it from acting as long as somebody holds the sandbox.
//   - A command wakes a sleeping sandbox, and nobody would pause it again. So Exec looks first.
//   - Every sandbox gets a token that spends our balance. Create replaces it and sets the budget to nothing.
//   - Only Kill deletes. The one thing Agent37 deletes by itself is a sandbox whose balance has been below zero for
//     30 days; Info reports that date.
package agent37

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

const (
	DefaultAPIURL     = "https://api.agent37.com/v1"
	DefaultExecURL    = "https://sandbox.agent37.app/v1"
	DefaultTemplate   = "agent37-base"
	workspaceDir      = "/workspace"
	sleepNet          = time.Hour        // their own timer, for when our server is away
	activityEvery     = 10 * time.Minute // well below sleepNet
	suspendedDeletion = 30 * 24 * time.Hour
)

// Config is the endpoint. The key comes from the environment and is stored nowhere else.
type Config struct {
	APIKey     string
	APIURL     string
	ExecURL    string
	Template   string
	NamePrefix string // of the sandboxes' names at Agent37, "ton618-" by default
	UserAgent  string
	HTTPClient *http.Client
	Logf       func(format string, args ...any)
	// Scope is what our sandboxes carry as ton618.scope. KeyChanged: there are sandboxes from before this key.
	Scope      string
	KeyChanged bool
	RetryGap   time.Duration // tests
}

// Driver talks to one Agent37 workspace.
type Driver struct {
	cfg       Config
	api, exec string
	client    *http.Client
	retryGap  time.Duration

	mu       sync.Mutex
	otherKey bool // it isn't known yet that this key shows the sandboxes of the one before
	balance  sandbox.Balance
	asleep   map[string]time.Time // when we put it to sleep: their status can be a moment behind
	lastUsed map[string]time.Time // when a command last went there
	woken    map[string]time.Time
	metrics  map[metricsKey]*metricsRead
}

// New builds a driver. It fails only on settings that can't work.
func New(cfg Config) (*Driver, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("no API key (TON618_AGENT37_API_KEY)")
	}
	d := &Driver{cfg: cfg, client: cfg.HTTPClient, retryGap: cfg.RetryGap, otherKey: cfg.KeyChanged, asleep: map[string]time.Time{}, lastUsed: map[string]time.Time{}, woken: map[string]time.Time{}, metrics: map[metricsKey]*metricsRead{}}
	for _, u := range []struct {
		name, raw, def string
		to             *string
	}{{"TON618_AGENT37_API_URL", cfg.APIURL, DefaultAPIURL, &d.api}, {"TON618_AGENT37_EXEC_URL", cfg.ExecURL, DefaultExecURL, &d.exec}} {
		*u.to = strings.TrimRight(strings.TrimSpace(u.raw), "/")
		if *u.to == "" {
			*u.to = u.def
		}
		if p, err := url.Parse(*u.to); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
			return nil, fmt.Errorf("%s is not an http(s) URL", u.name)
		}
	}
	if d.cfg.Template = strings.TrimSpace(cfg.Template); d.cfg.Template == "" {
		d.cfg.Template = DefaultTemplate
	}
	if d.cfg.NamePrefix == "" {
		d.cfg.NamePrefix = "ton618-"
	}
	if d.client == nil {
		d.client = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	}
	if d.retryGap <= 0 {
		d.retryGap = time.Second
	}
	return d, nil
}

func (d *Driver) logf(format string, args ...any) {
	if d.cfg.Logf != nil {
		d.cfg.Logf(format, args...)
	}
}

// Provider implements sandbox.Driver.
func (d *Driver) Provider() sandbox.ProviderID { return sandbox.ProviderAgent37 }

// Capabilities implements sandbox.Driver. Terminal, desktop, ports and logs are off: nothing here serves them yet.
func (d *Driver) Capabilities() sandbox.Capabilities {
	return sandbox.Capabilities{Pause: true, MemoryPause: true, TimeoutAction: true, KeepsPaused: true, OwnTimer: true, Isolation: sandbox.IsolationGVisor, RootApart: true, SettingsVersion: settingsVersion, Metrics: true, Snapshots: true, Template: d.cfg.Template}
}

type resources struct {
	CPU    int `json:"cpu"`
	Memory int `json:"memory"` // GB
	Disk   int `json:"disk,omitempty"`
}

type instance struct {
	ID           string         `json:"id"`
	Status       string         `json:"status"`
	StatusReason *statusReason  `json:"status_reason"`
	Template     string         `json:"template"`
	Resources    resources      `json:"resources"`
	Metadata     map[string]any `json:"metadata"`
	AutoDelete   *int64         `json:"auto_delete_seconds"`
	SleptAt      *int64         `json:"slept_at"`
	PastDue      bool           `json:"past_due"`
	Created      int64          `json:"created"`
}

type statusReason struct {
	Code string `json:"code"`
}

func (i instance) reason() string {
	if i.StatusReason == nil {
		return ""
	}
	return i.StatusReason.Code
}

func (d *Driver) url(ref, action string) string {
	u := d.api + "/instances/" + url.PathEscape(ref)
	if action != "" {
		u += "/" + action
	}
	return u
}

// info is a sandbox as the service sees it. A state that this version doesn't know is an error: it proves nothing.
func (d *Driver) info(i instance) (sandbox.Info, error) {
	out := sandbox.Info{Ref: i.ID, VCPU: i.Resources.CPU, MemoryMB: i.Resources.Memory * 1024, DiskMB: i.Resources.Disk * 1024, Template: i.Template,
		Metadata: map[string]string{}}
	if i.Created > 0 {
		out.StartedAt = time.Unix(i.Created, 0)
	}
	for k, v := range i.Metadata {
		if s, ok := v.(string); ok {
			out.Metadata[k] = s
		}
	}
	switch i.Status {
	case "running", "provisioning", "starting", "restarting", "updating", "waking":
		out.State = sandbox.ProviderRunning
	case "stopping":
		out.State = sandbox.ProviderPausing
	case "sleeping":
		out.State, out.PauseMode = sandbox.ProviderPaused, "full"
		if i.reason() == "memory_not_saved" {
			out.PauseMode = "filesystem"
		}
	case "stopped", "failed": // the files are there, the programs are not
		out.State, out.PauseMode = sandbox.ProviderStopped, "filesystem"
	case "deleted":
		out.State = sandbox.ProviderGone
		return out, nil
	default:
		return sandbox.Info{}, &sandbox.ProviderError{Op: "get sandbox", Message: "it is in a state that says nothing about its disk", Kind: sandbox.ErrConflict}
	}
	if i.SleptAt == nil || out.State == sandbox.ProviderRunning {
		return out, nil
	}
	slept := time.Unix(*i.SleptAt, 0)
	d.mu.Lock()
	woken := d.woken[i.ID]
	d.mu.Unlock()
	if slept.After(woken) { // else it is the time of the sleep before: they write the new one only when they are done
		out.PausedAt = slept
	}
	switch { // nothing of ours sets a timer; the balance is the one end that Agent37 decides about
	case i.PastDue:
		out.DeletesAt = slept.Add(suspendedDeletion)
		if now := time.Now(); out.DeletesAt.Before(now) { // the 30 days began later, with the balance: they don't say when
			out.DeletesAt = now.Truncate(24 * time.Hour).Add(48 * time.Hour)
		}
	case i.AutoDelete != nil:
		out.DeletesAt = slept.Add(time.Duration(*i.AutoDelete) * time.Second)
	}
	return out, nil
}

func (d *Driver) get(ctx context.Context, meta sandbox.CallMeta, ref string) (instance, error) {
	var out instance
	_, _, err := d.send(ctx, meta, call{op: "get sandbox", method: http.MethodGet, url: d.url(ref, ""), out: &out}, 3*d.retryGap)
	if err == nil && out.ID != ref {
		err = &sandbox.ProviderError{Op: "get sandbox", Message: "the answer is about something else", Kind: sandbox.ErrRetryable}
	}
	return out, err
}

func (d *Driver) list(ctx context.Context, meta sandbox.CallMeta) ([]instance, error) {
	var out struct {
		Data *[]*instance `json:"data"`
		// None of these exists today. With one of them the list would not be complete.
		HasMore    bool `json:"has_more"`
		Next       any  `json:"next"`
		Cursor     any  `json:"cursor"`
		NextCursor any  `json:"next_cursor"`
	}
	_, _, err := d.send(ctx, meta, call{op: "list sandboxes", method: http.MethodGet, url: d.api + "/instances", out: &out}, 3*d.retryGap)
	if err == nil && (out.Data == nil || out.HasMore || out.Next != nil || out.Cursor != nil || out.NextCursor != nil) {
		err = &sandbox.ProviderError{Op: "list sandboxes", Message: "the answer has no complete list", Kind: sandbox.ErrRetryable}
	}
	if err != nil {
		return nil, err
	}
	all := make([]instance, 0, len(*out.Data))
	for _, i := range *out.Data {
		if i == nil || i.ID == "" {
			return nil, &sandbox.ProviderError{Op: "list sandboxes", Message: "the list is not complete", Kind: sandbox.ErrRetryable}
		}
		all = append(all, *i)
	}
	return all, nil
}

// gone reports whether err is the proof that ref no longer exists: Agent37 itself says "not_found", and its complete list,
// read with the same key, doesn't have it either. Everything else proves nothing, also a 404 of something in between.
func (d *Driver) gone(ctx context.Context, meta sandbox.CallMeta, ref string, err error) (bool, error) {
	var pe *sandbox.ProviderError
	if !errors.As(err, &pe) || pe.Status != http.StatusNotFound || pe.Message != "not_found" {
		return false, err
	}
	all, lerr := d.list(ctx, meta)
	if lerr != nil {
		return false, lerr
	}
	if err := d.sameWorkspace(all); err != nil {
		return false, err
	}
	for _, i := range all {
		if i.ID == ref && i.Status != "deleted" {
			return false, &sandbox.ProviderError{Op: pe.Op, Message: "not found, but it is in the list", Kind: sandbox.ErrRetryable}
		}
	}
	return true, nil
}

// sameWorkspace fails while this key may belong to another Agent37 workspace than the sandboxes we have. There, each of
// them would be "not found". One of ours in the list is the proof that it is the same one.
func (d *Driver) sameWorkspace(all []instance) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, i := range all {
		if s, _ := i.Metadata["ton618.scope"].(string); s != "" && s == d.cfg.Scope {
			d.otherKey = false
		}
	}
	if d.otherKey {
		return &sandbox.ProviderError{Op: "check the key", Kind: sandbox.ErrAuth, Message: "the API key has changed, and the new one shows none of this server's sandboxes: " +
			"it may belong to another Agent37 workspace. Set the former key again"}
	}
	return nil
}

// checkKey asks for the list only after a change of the key.
func (d *Driver) checkKey(ctx context.Context, meta sandbox.CallMeta) error {
	d.mu.Lock()
	other := d.otherKey
	d.mu.Unlock()
	if !other {
		return nil
	}
	all, err := d.list(ctx, meta)
	if err != nil {
		return err
	}
	return d.sameWorkspace(all)
}

// Info implements sandbox.Driver.
func (d *Driver) Info(ctx context.Context, meta sandbox.CallMeta, ref string) (sandbox.Info, error) {
	i, err := d.get(ctx, meta, ref)
	if err != nil {
		if yes, gerr := d.gone(ctx, meta, ref, err); !yes {
			return sandbox.Info{}, gerr
		}
		return sandbox.Info{Ref: ref, State: sandbox.ProviderGone}, nil
	}
	return d.info(i)
}

// List implements sandbox.Driver. One that is being created or is in an unknown state is listed too: there is a disk.
func (d *Driver) List(ctx context.Context, meta sandbox.CallMeta, scope string) ([]sandbox.Info, error) {
	all, err := d.list(ctx, meta)
	if err != nil {
		return nil, err
	}
	var out []sandbox.Info
	for _, i := range all {
		if s, _ := i.Metadata["ton618.scope"].(string); scope == "" || s != scope || i.Status == "deleted" {
			continue
		}
		info, err := d.info(i)
		if err != nil {
			i.Status = "stopped"
			if info, err = d.info(i); err != nil {
				return nil, err
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// diskGBDayUSD is their list price: 0.08 USD per GB for a month of 730 hours. A sleeping sandbox costs only that.
const diskGBDayUSD = 0.08 * 24 / 730

// balanceFor is how long a balance counts before it is read again.
const balanceFor = 50 * time.Second

// Balance implements sandbox.BalanceReader. Agent37 is asked about once a minute.
func (d *Driver) Balance(ctx context.Context, meta sandbox.CallMeta) (sandbox.Balance, error) {
	d.mu.Lock()
	b := d.balance
	d.mu.Unlock()
	if !b.At.IsZero() && time.Since(b.At) < balanceFor {
		return b, nil
	}
	var out struct {
		USD      *float64 `json:"balance_usd"`
		PastDue  bool     `json:"past_due"`
		MemoryGB int      `json:"memory_limit_gb"`
	}
	_, _, err := d.send(ctx, meta, call{op: "read the account", method: http.MethodGet, url: d.api + "/billing", out: &out}, 0)
	if err == nil && out.USD == nil {
		err = &sandbox.ProviderError{Op: "read the account", Message: "the answer has no balance", Kind: sandbox.ErrRetryable}
	}
	if err != nil {
		return sandbox.Balance{}, err
	}
	b = sandbox.Balance{USD: *out.USD, PastDue: out.PastDue, At: time.Now(), MemoryMB: out.MemoryGB * 1024, DiskGBDayUSD: diskGBDayUSD}
	d.mu.Lock()
	d.balance = b
	d.mu.Unlock()
	return b, nil
}

// Check implements sandbox.Driver: the wallet shows that the service answers and the key works.
func (d *Driver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	t0 := time.Now()
	b, err := d.Balance(ctx, meta)
	if err == nil {
		err = d.checkKey(ctx, meta)
	}
	if err == nil && b.PastDue {
		err = errors.New("the Agent37 balance is empty: sandboxes can't start, and Agent37 deletes them 30 days after that. Top it up")
	}
	caps := d.Capabilities()
	res := sandbox.CheckResult{OK: err == nil, LatencyMS: time.Since(t0).Milliseconds(), Caps: &caps}
	step := sandbox.CheckStep{Name: "auth", OK: err == nil, MS: res.LatencyMS}
	if err != nil {
		step.Error = err.Error()
		res.Error = "auth: " + step.Error
	}
	res.Steps = []sandbox.CheckStep{step}
	return res
}

var (
	_ sandbox.Driver        = (*Driver)(nil)
	_ sandbox.FileWriter    = (*Driver)(nil)
	_ sandbox.BalanceReader = (*Driver)(nil)
	_ sandbox.MetricsReader = (*Driver)(nil)
	_ sandbox.Snapshotter   = (*Driver)(nil)
	_ sandbox.SnapshotNamer = (*Driver)(nil)
)
