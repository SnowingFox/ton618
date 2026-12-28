// Package open is the driver of the open sandbox provider protocol (docs/cloud/PROVIDER-PROTOCOL.md, TON-610): any service that
// speaks it over HTTP can run Cloud sandboxes. The provider owns the machine. What happens inside is ton618's agent, which the
// server starts with Exec and which connects to the server by itself.
package open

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

// Protocol is the version that this driver speaks.
const Protocol = "ton618.sandbox/1"

// settingsVersion: these sandboxes have had everything that a terminal needs from the first one on (sandbox.Info.SettingsVersion).
const settingsVersion = 1

// Config is the endpoint of one service.
type Config struct {
	URL       string // up to /v1, without it
	APIKey    string
	Image     string // base image of new sandboxes ("" = the provider's own)
	UserAgent string
	Transport http.RoundTripper // netguard's, where the address may only be public
	Poll      time.Duration     // tests
	ReadTime  time.Duration     // tests
	WorkTime  time.Duration     // tests
}

// Driver talks to one provider.
type Driver struct {
	cfg    Config
	base   string
	client *http.Client
	poll   time.Duration
	// readTime is how long one question may take, workTime how long any call may, when whoever asks has set no end.
	readTime, workTime time.Duration

	mu    sync.Mutex
	caps  wireCaps
	seen  bool
	ask   sync.Mutex // one question about the capabilities at a time
	asked time.Time
}

// A driver that has not heard from its provider yet asks at the first use, so the first sandbox after a start of the server isn't
// refused. A provider that is down is asked again after askAgain.
const (
	askTime  = 5 * time.Second
	askAgain = 30 * time.Second
)

// Learned implements sandbox.CapabilityLearner.
func (d *Driver) Learned() bool { return d.known() }

func (d *Driver) known() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen
}

func (d *Driver) learn(ctx context.Context, meta sandbox.CallMeta) error {
	var c wireCaps
	if _, err := d.do(ctx, meta, call{op: "read capabilities", method: http.MethodGet, path: "/v1/capabilities", out: &c}); err != nil {
		return err
	}
	if c.Protocol != Protocol {
		return fmt.Errorf("the provider speaks %q, this server %q", c.Protocol, Protocol)
	}
	d.mu.Lock()
	d.caps, d.seen = c, true
	d.mu.Unlock()
	return nil
}

type wireCaps struct {
	Protocol      string   `json:"protocol"`
	Pause         bool     `json:"pause"`
	MemoryPause   bool     `json:"memoryPause"`
	KeepsPaused   bool     `json:"keepsPaused"`
	Snapshots     bool     `json:"snapshots"`
	Images        bool     `json:"images"`
	RootApart     bool     `json:"rootApart"`
	Files         bool     `json:"files"`
	Isolation     string   `json:"isolation"`
	MaxRunSeconds int64    `json:"maxRunSeconds"`
	DefaultImage  string   `json:"defaultImage"`
	DiskFreePct   *float64 `json:"diskFreePercent"`
}

// ParseURL checks the address of a provider. It holds no name, password, query or fragment, so nothing secret gets into a log.
func ParseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, "/v1")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", errors.New("the provider's address must be an http(s) URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the provider's address must have no user, query or fragment")
	}
	return raw, nil
}

// New builds a driver. It fails only on settings that can't work.
func New(cfg Config) (*Driver, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("no API key")
	}
	base, err := ParseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	d := &Driver{cfg: cfg, base: base, poll: cfg.Poll, readTime: cfg.ReadTime, workTime: cfg.WorkTime}
	if d.poll <= 0 {
		d.poll = pollFirst
	}
	if d.readTime <= 0 {
		d.readTime = readTime
	}
	if d.workTime <= 0 {
		d.workTime = workTime
	}
	rt := cfg.Transport
	if rt == nil {
		rt = http.DefaultTransport.(*http.Transport).Clone()
	}
	// A redirect would take the key and the agent's token to an address that nobody entered.
	d.client = &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return d, nil
}

// Provider implements sandbox.Driver.
func (d *Driver) Provider() sandbox.ProviderID { return sandbox.ProviderOpen }

// Capabilities implements sandbox.Driver. Until the provider has answered once, it can do nothing.
func (d *Driver) Capabilities() sandbox.Capabilities {
	if !d.known() {
		d.ask.Lock()
		if !d.known() && time.Since(d.asked) > askAgain {
			ctx, cancel := context.WithTimeout(context.Background(), askTime)
			_ = d.learn(ctx, sandbox.CallMeta{RequestID: sandbox.NewRequestID()}) // Check says what is wrong
			cancel()
			d.asked = time.Now()
		}
		d.ask.Unlock()
	}
	d.mu.Lock()
	c := d.caps
	d.mu.Unlock()
	iso := sandbox.IsolationContainer // the weakest that still is one: an unknown word promises nothing
	switch sandbox.Isolation(c.Isolation) {
	case sandbox.IsolationMicroVM, sandbox.IsolationGVisor:
		iso = sandbox.Isolation(c.Isolation)
	}
	return sandbox.Capabilities{Pause: c.Pause, MemoryPause: c.Pause && c.MemoryPause, KeepsPaused: c.KeepsPaused, TimeoutAction: true, OwnTimer: true,
		RootApart: c.RootApart, SettingsVersion: settingsVersion,
		MaxRun: time.Duration(c.MaxRunSeconds) * time.Second, Isolation: iso, Snapshots: c.Snapshots, Images: c.Images,
		Template: firstNonEmpty(d.cfg.Image, c.DefaultImage)}
}

// Check implements sandbox.Driver: what the provider can do, and that the key may list.
func (d *Driver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	t0 := time.Now()
	res := sandbox.CheckResult{OK: true}
	step := func(name string, fn func() error) {
		if !res.OK {
			return
		}
		s := time.Now()
		cs := sandbox.CheckStep{Name: name, OK: true}
		if err := fn(); err != nil {
			cs.OK, cs.Error = false, err.Error()
			res.OK, res.Error = false, name+": "+cs.Error
		}
		cs.MS = time.Since(s).Milliseconds()
		res.Steps = append(res.Steps, cs)
	}
	step("capabilities", func() error {
		err := d.learn(ctx, meta)
		d.mu.Lock()
		res.DiskFree = d.caps.DiskFreePct
		d.mu.Unlock()
		return err
	})
	step("list", func() error {
		_, _, err := d.page(ctx, meta, "ton618-check", "")
		return err
	})
	res.LatencyMS = time.Since(t0).Milliseconds()
	if d.known() { // else what the last check stored stays
		caps := d.Capabilities()
		res.Caps = &caps
	}
	return res
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

var (
	_ sandbox.Driver      = (*Driver)(nil)
	_ sandbox.Snapshotter = (*Driver)(nil)
	_ sandbox.FileWriter  = (*Driver)(nil)

	_ sandbox.CapabilityLearner = (*Driver)(nil)
)
