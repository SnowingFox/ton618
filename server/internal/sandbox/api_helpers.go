package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ProviderInfoFor is the capability summary of a sandbox's service (detail pane panels).
func (s *Service) ProviderInfoFor(serviceID string) *protocol.CloudProviderInfo {
	e := s.entry(serviceID)
	if e == nil || e.driver == nil {
		return nil
	}
	ci := s.capsInfo(e.row, e.driver.Capabilities(), s.reachable(e, s.now()), "")
	if ci.Template == "" {
		ci.Template = s.serviceTemplate(e)
	}
	return &ci
}

// ErrNoMetrics / ErrNoLogs / ErrNoPTY: the sandbox's service has no such capability.
var (
	ErrNoMetrics = errors.New("this sandbox's service has no metrics")
	ErrNoLogs    = errors.New("this sandbox's service has no logs")
	ErrNoPTY     = errors.New("this sandbox's service does not support interactive shell (PTY)")
)

// CanPTY reports whether the named service (or primary enabled service when empty) supports PTY.
func (s *Service) CanPTY(serviceID string) bool {
	if s == nil {
		return false
	}
	if strings.TrimSpace(serviceID) != "" {
		return s.hasTerminal(s.entry(serviceID))
	}
	info := s.PrimaryProviderInfo("")
	return info != nil && info.PTY
}

func (s *Service) ensureConn(ctx context.Context, r db.CloudSandboxRow) (Conn, *svcEntry, error) {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return Conn{}, nil, errors.New(s.serviceProblem(e))
	}
	c := s.conn(r)
	if c.Ref == "" {
		c.Ref = r.ProviderRef
	}
	if onlyAttaches(ctx) {
		c, err := s.attach(ctx, r, e, c, func(c Conn) bool { return c.AccessToken != "" })
		return c, e, err
	}
	if c.AccessToken == "" && c.Ref != "" {
		ttl := s.cfg.IdleAfter + s.idleGrace()
		if r.ExpiresAt != nil {
			if rem := r.ExpiresAt.Sub(s.now()); rem > 0 {
				if extended := rem + s.idleGrace(); extended > ttl {
					ttl = extended
				}
			}
		}
		done, err := s.beginStart(ctx, r)
		if err != nil {
			return Conn{}, e, err
		}
		answered, err := s.meterBeforeWake(ctx, r)
		if err != nil {
			done()
			return Conn{}, e, err
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		conn, _, _, err := e.driver.Connect(cctx, CallMeta{RequestID: r.RequestID}, c.Ref, ttl)
		cancel()
		answered(err)
		done()
		if err != nil {
			return Conn{}, e, err
		}
		c = conn
		s.setConn(r.ID, c)
	}
	return c, e, nil
}

// StartPTY starts a new interactive PTY process inside a running sandbox.
func (s *Service) StartPTY(ctx context.Context, r db.CloudSandboxRow, spec PTYSpec) (PTYSession, error) {
	pr, t, err := s.ptyOf(r)
	if err != nil {
		return nil, err
	}
	if t != nil {
		return s.startAgentTerminal(ctx, t, r, spec)
	}
	c, _, err := s.ensureConn(ctx, r)
	if err != nil {
		return nil, err
	}
	return pr.StartPTY(ctx, CallMeta{RequestID: NewRequestID()}, c, spec)
}

// ConnectPTY reattaches to an existing PTY process inside a running sandbox by PID or tag.
func (s *Service) ConnectPTY(ctx context.Context, r db.CloudSandboxRow, pid uint32, tag string) (PTYSession, error) {
	pr, t, err := s.ptyOf(r)
	if err != nil {
		return nil, err
	}
	if t != nil {
		return s.connectAgentTerminal(r, pid, tag)
	}
	c, _, err := s.ensureConn(ctx, r)
	if err != nil {
		return nil, err
	}
	return pr.ConnectPTY(ctx, CallMeta{RequestID: NewRequestID()}, c, pid, tag)
}

// Metrics reads a sandbox's resource samples over the last rng.
func (s *Service) Metrics(ctx context.Context, r db.CloudSandboxRow, rng time.Duration) ([]protocol.CloudSandboxMetric, error) {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return nil, ErrNoMetrics
	}
	mr, ok := e.driver.(MetricsReader)
	if !ok || !e.driver.Capabilities().Metrics {
		return nil, ErrNoMetrics
	}
	to := s.now()
	switch {
	case r.EndedAt != nil:
		to = *r.EndedAt
	case r.State == protocol.CloudSandboxPaused && r.PausedAt != nil:
		to = *r.PausedAt // its last values, however long ago that is
	}
	ms, err := mr.Metrics(ctx, CallMeta{RequestID: NewRequestID()}, r.ProviderRef, to.Add(-rng), to)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.CloudSandboxMetric, 0, len(ms))
	for _, m := range ms {
		out = append(out, protocol.CloudSandboxMetric{At: rfc(m.At), CPUCount: m.CPUCount, CPUUsedPct: m.CPUUsedPct,
			MemUsed: m.MemUsed, MemTotal: m.MemTotal, DiskUsed: m.DiskUsed, DiskTotal: m.DiskTotal})
	}
	return out, nil
}

// Logs reads a page of a sandbox's provider logs.
func (s *Service) Logs(ctx context.Context, r db.CloudSandboxRow, cursor, level string, limit int) (protocol.CloudSandboxLogPage, error) {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return protocol.CloudSandboxLogPage{}, ErrNoLogs
	}
	lr, ok := e.driver.(LogReader)
	if !ok || !e.driver.Capabilities().Logs {
		return protocol.CloudSandboxLogPage{}, ErrNoLogs
	}
	pg, err := lr.Logs(ctx, CallMeta{RequestID: NewRequestID()}, r.ProviderRef, cursor, level, limit)
	if err != nil {
		return protocol.CloudSandboxLogPage{}, err
	}
	out := protocol.CloudSandboxLogPage{Lines: []protocol.CloudSandboxLogLine{}, Next: pg.Next}
	for _, l := range pg.Lines {
		out.Lines = append(out.Lines, protocol.CloudSandboxLogLine{At: rfc(l.At), Level: l.Level, Message: l.Message})
	}
	return out, nil
}

// Running counts a workspace's running (or starting) sandboxes.
func (s *Service) Running(ctx context.Context, workspaceID string) int {
	n, _ := s.db.CountRunningCloudSandboxes(ctx, workspaceID, "")
	return n
}

// ConfigView is GET /api/cloud for a workspace.
func (s *Service) ConfigView(ctx context.Context, workspaceID string) protocol.CloudConfig {
	cfg := s.cfg
	out := protocol.CloudConfig{Enabled: s.Enabled(), DefaultSize: cfg.DefaultSize, DeploymentDefaultSize: cfg.DefaultSize, Sizes: []protocol.CloudSize{},
		Limits: protocol.CloudLimits{MaxRunning: cfg.MaxRunning, IdleAction: string(cfg.IdleAction),
			IdleAfterSeconds: int64(cfg.IdleAfter / time.Second), PausedRetentionSeconds: int64(cfg.PausedRetention / time.Second),
			MaxRunSeconds: int64(s.longestRun(ctx, db.CloudSandboxRow{WorkspaceID: workspaceID, Kind: string(protocol.CloudSandboxKindThread)}).Max / time.Second), SnapshotExpireAfterSeconds: int64(cfg.SnapshotExpireAfter / time.Second)}}
	out.RatesSet = cfg.RatesSet
	var first *svcEntry
	if es := s.orderedHealthyServices(workspaceID, "", nil); len(es) > 0 {
		first = es[0]
	}
	for _, sz := range cfg.Sizes {
		sz = withRealDisk(first, sz)
		v := protocol.CloudSize{ID: sz.ID, Label: firstNonEmpty(sz.Label, sz.ID), VCPU: sz.VCPU, MemoryMB: sz.MemoryMB, DiskMB: sz.DiskMB, Template: sz.Template}
		if cfg.RatesSet {
			v.RatePerHourMicros = cfg.RatePerHourMicros(sz)
		}
		out.Sizes = append(out.Sizes, v)
	}
	if ws := s.WorkspaceDefaultSize(ctx, workspaceID); ws != "" {
		out.WorkspaceDefaultSize, out.DefaultSize = ws, ws
	}
	if n, set, err := s.CrewPerSandbox(ctx, workspaceID); err == nil && s.SharesCrew() {
		out.CrewPerSandbox, out.CrewPerSandboxSet, out.MaxCrewPerSandbox = n, set, MaxCrewPerSandbox
	}
	if def, ok := cfg.SizeByID(out.DefaultSize); ok {
		out.RatePerHourMicros = cfg.RatePerHourMicros(def)
	}
	if out.Enabled {
		out.Provider = s.PrimaryProviderInfo(workspaceID)
		out.Services = s.ServiceSummaries(workspaceID)
		out.Images = s.ImageHere("any") != ""
		out.Running = s.Running(ctx, workspaceID)
	}
	out.Copies = s.KeepsCopies(ctx)
	return out
}

// --- operator: services ---

// ErrServiceReadOnly: the env-seeded service's endpoint and key are owned by the environment.
var ErrServiceReadOnly = errors.New("this service comes from the server's E2B_* environment; change its endpoint and key there")

// SaveService creates (id "") or updates a service from operator input and reloads services.
func (s *Service) SaveService(ctx context.Context, id string, in protocol.CloudServiceInput) (protocol.CloudService, error) {
	var row db.CloudServiceRow
	keepKey := true
	if id != "" {
		cur, err := s.db.GetCloudService(ctx, id)
		if err != nil {
			return protocol.CloudService{}, err
		}
		row = cur
	} else {
		row = db.CloudServiceRow{ID: NewServiceID(), Provider: firstNonEmpty(in.Provider, string(ProviderE2B)), Enabled: true, Source: "admin", WorkspaceID: strings.TrimSpace(in.WorkspaceID)}
		services, _ := s.db.ListCloudServices(ctx)
		row.Priority = len(services)
	}
	if row.Source == "env" && (in.E2B != nil || in.Open != nil || in.APIKey != "" || in.Name != nil) {
		return protocol.CloudService{}, ErrServiceReadOnly
	}
	if row.Provider != string(ProviderE2B) && row.Provider != string(ProviderOpen) {
		return protocol.CloudService{}, fmt.Errorf("provider %q can't be configured here", row.Provider)
	}
	if in.Name != nil {
		row.Name = strings.TrimSpace(*in.Name)
	}
	if row.Name == "" {
		return protocol.CloudService{}, errors.New("name is required")
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	if in.Priority != nil {
		row.Priority = *in.Priority
	}
	if in.MaxRunning != nil {
		if *in.MaxRunning < 0 {
			return protocol.CloudService{}, errors.New("maxRunning must be 0 (no cap) or more")
		}
		row.MaxRunning = *in.MaxRunning
	}
	if row.Provider == string(ProviderOpen) && in.Open != nil {
		b, err := s.openConfig(*in.Open)
		if err != nil {
			return protocol.CloudService{}, err
		}
		row.Config = b
	} else if row.Provider == string(ProviderOpen) && id == "" {
		return protocol.CloudService{}, errors.New("the provider's address is required")
	}
	if in.E2B != nil && row.Provider == string(ProviderE2B) {
		e2bCfg := *in.E2B
		e2bCfg.APIURL = strings.TrimSpace(e2bCfg.APIURL)
		e2bCfg.SandboxURL = strings.TrimSpace(e2bCfg.SandboxURL)
		e2bCfg.Domain = strings.TrimSpace(e2bCfg.Domain)
		e2bCfg.Template = strings.TrimSpace(e2bCfg.Template)
		e2bCfg.MemorySnapshots = strings.ToLower(strings.TrimSpace(e2bCfg.MemorySnapshots))
		e2bCfg.Desktop = strings.ToLower(strings.TrimSpace(e2bCfg.Desktop))
		for name, raw := range map[string]string{"apiUrl": e2bCfg.APIURL, "sandboxUrl": e2bCfg.SandboxURL} {
			if raw != "" && !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
				return protocol.CloudService{}, fmt.Errorf("%s must be an http(s) URL", name)
			}
		}
		switch e2bCfg.MemorySnapshots {
		case "", "auto", "true", "false":
		default:
			return protocol.CloudService{}, errors.New("memorySnapshots must be auto, true or false")
		}
		switch e2bCfg.Desktop {
		case "", "auto", "true", "false":
		default:
			return protocol.CloudService{}, errors.New("desktop must be auto, true or false")
		}
		if e2bCfg.DesktopPort < 0 || e2bCfg.DesktopPort > 65535 {
			return protocol.CloudService{}, errors.New("desktopPort must be between 1 and 65535")
		}
		if e2bCfg.DesktopPort == EnvdPort {
			return protocol.CloudService{}, fmt.Errorf("desktopPort cannot use reserved envd port %d", EnvdPort)
		}
		b, _ := json.Marshal(e2bCfg)
		row.Config = b
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		if protocol.IsMaskedSecret(k) {
			return protocol.CloudService{}, errors.New("the API key is hidden once saved; type it again to change it")
		}
		row.APIKey = k
		keepKey = false
	} else if id == "" {
		return protocol.CloudService{}, errors.New("apiKey is required")
	}
	if in.Sizes != nil {
		normalized := make([]protocol.CloudSize, 0, len(*in.Sizes))
		var sizes []Size
		for _, sz := range *in.Sizes {
			ns := protocol.CloudSize{
				ID:       strings.TrimSpace(sz.ID),
				Label:    strings.TrimSpace(sz.Label),
				VCPU:     sz.VCPU,
				MemoryMB: sz.MemoryMB,
				DiskMB:   sz.DiskMB,
				Template: strings.TrimSpace(sz.Template),
			}
			normalized = append(normalized, ns)
			sizes = append(sizes, Size{ID: ns.ID, Label: ns.Label, VCPU: ns.VCPU, MemoryMB: ns.MemoryMB, DiskMB: ns.DiskMB, Template: ns.Template})
		}
		if len(sizes) > 0 {
			if err := ValidateSizes(sizes); err != nil {
				return protocol.CloudService{}, err
			}
		}
		row.Sizes = normalized
	}
	saved, err := s.db.SaveCloudService(ctx, row, keepKey, func(all []db.CloudServiceRow) error { return oneEntryPerAccount(row, all) })
	if err != nil {
		return protocol.CloudService{}, err
	}
	if err := s.LoadServices(ctx); err != nil {
		s.logf("cloud: reload services: %v", err)
	}
	s.serviceChanged()
	return s.serviceViewByID(ctx, saved.ID), nil
}

// DeleteService removes a service (refused while it holds live sandboxes, or env-seeded).
func (s *Service) DeleteService(ctx context.Context, id string) error {
	cur, err := s.db.GetCloudService(ctx, id)
	if err != nil {
		return err
	}
	if cur.Source == "env" {
		return ErrServiceReadOnly
	}
	if err := s.db.DeleteCloudService(ctx, id); err != nil {
		return err
	}
	_ = s.LoadServices(ctx)
	s.serviceChanged()
	return nil
}

// ReorderServices sets the priority order and reloads.
func (s *Service) ReorderServices(ctx context.Context, ids []string) ([]protocol.CloudService, error) {
	if err := s.db.ReorderCloudServices(ctx, ids); err != nil {
		return nil, err
	}
	_ = s.LoadServices(ctx)
	s.serviceChanged()
	return s.ServiceViews(ctx)
}

// AdminOverview groups services by provider type and includes deployment template/size defaults.
func (s *Service) AdminOverview(ctx context.Context) (protocol.CloudAdminOverview, error) {
	views, err := s.ServiceViews(ctx)
	if err != nil {
		return protocol.CloudAdminOverview{}, err
	}
	sizes := make([]protocol.CloudSize, 0, len(s.cfg.Sizes))
	for _, sz := range s.cfg.Sizes {
		v := protocol.CloudSize{ID: sz.ID, Label: firstNonEmpty(sz.Label, sz.ID), VCPU: sz.VCPU, MemoryMB: sz.MemoryMB, DiskMB: sz.DiskMB, Template: sz.Template}
		if s.cfg.RatesSet {
			v.RatePerHourMicros = s.cfg.RatePerHourMicros(sz)
		}
		sizes = append(sizes, v)
	}
	out := protocol.CloudAdminOverview{
		Providers:       []protocol.CloudAdminProvider{},
		EnvSeeded:       s.cfg.EnvE2B.APIKey != "",
		DefaultTemplate: s.cfg.Template,
		DefaultSize:     s.cfg.DefaultSize,
		Sizes:           sizes,
	}
	byID := map[string]int{}
	for _, v := range views {
		i, ok := byID[v.Provider]
		if !ok {
			out.Providers = append(out.Providers, protocol.CloudAdminProvider{ID: v.Provider, Label: ProviderLabel(v.Provider), Services: []protocol.CloudService{}})
			i = len(out.Providers) - 1
			byID[v.Provider] = i
		}
		out.Providers[i].Services = append(out.Providers[i].Services, v)
	}
	if _, ok := byID[string(ProviderE2B)]; !ok {
		out.Providers = append(out.Providers, protocol.CloudAdminProvider{ID: string(ProviderE2B), Label: ProviderLabel(string(ProviderE2B)), Services: []protocol.CloudService{}})
	}
	return out, nil
}

func (s *Service) serviceViewByID(ctx context.Context, id string) protocol.CloudService {
	views, _ := s.ServiceViews(ctx)
	for _, v := range views {
		if v.ID == id {
			return v
		}
	}
	return protocol.CloudService{ID: id}
}

func (s *Service) serviceChanged() {
	if s.onServiceChange != nil {
		s.onServiceChange()
	}
}

// SetCallbacks wires the WS broadcasts after construction (the API server exists later). Call
// it before Start and before any turn can use the service: the callbacks are read unlocked.
func (s *Service) SetCallbacks(onSandbox func(protocol.CloudSandbox), onSnapshot func(protocol.CloudSnapshot, []string, bool), onService func()) {
	s.onSandbox, s.onSnapshot, s.onServiceChange = onSandbox, onSnapshot, onService
}

// LiveThreadSandbox returns a thread's live (not ended) sandbox.
func (s *Service) LiveThreadSandbox(ctx context.Context, threadID string) (db.CloudSandboxRow, error) {
	return s.db.GetLiveThreadSandbox(ctx, threadID)
}

// WorkspaceDefaultSize is the workspace's default sandbox size ("" = the deployment default; a
// size the ladder no longer has counts as unset).
func (s *Service) WorkspaceDefaultSize(ctx context.Context, workspaceID string) string {
	if workspaceID == "" {
		return ""
	}
	ws, err := s.db.GetWorkspaceCloudDefaultSize(ctx, workspaceID)
	if err != nil || ws == "" {
		return ""
	}
	if _, ok := s.cfg.SizeByID(ws); !ok {
		return ""
	}
	return ws
}

// ErrUnknownSize is a size id that isn't on the deployment's ladder.
var ErrUnknownSize = errors.New("unknown cloud size")

// SetWorkspaceDefaultSize sets the workspace default ("" = back to the deployment default). It
// applies to the next sandbox; running ones keep their size.
func (s *Service) SetWorkspaceDefaultSize(ctx context.Context, workspaceID, size string) error {
	size = strings.TrimSpace(size)
	if size != "" {
		if _, ok := s.cfg.SizeByID(size); !ok {
			return fmt.Errorf("%w %q (sizes: %s)", ErrUnknownSize, size, strings.Join(s.cfg.SizeIDs(), ", "))
		}
	}
	return s.db.SetWorkspaceCloudDefaultSize(ctx, workspaceID, size)
}

// CanOpen reports whether a wake that is no message has a purpose. On Agent37, where every start costs from a prepaid balance,
// it has one only when somebody clicked (asked) and there is a terminal or a desktop to open. A page asks for a wake also
// when a thread is only looked at.
func (s *Service) CanOpen(asked bool) bool {
	return s.cfg.Provider != string(ProviderAgent37) || asked && slices.ContainsFunc(s.entries(), func(e *svcEntry) bool {
		return e != nil && e.row.Enabled && e.driver != nil && (s.hasTerminal(e) || e.driver.Capabilities().Desktop)
	})
}

// CanPorts reports whether the service can show what listens on a port of a sandbox.
func (s *Service) CanPorts(serviceID string) bool {
	e := s.entry(serviceID)
	return e != nil && e.driver != nil && e.driver.Capabilities().Ports
}
