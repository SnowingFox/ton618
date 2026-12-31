package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DriverFactory builds a driver for one service row.
type DriverFactory func(svc db.CloudServiceRow) (Driver, error)

// persistedCapabilities stores protocol.CloudProviderInfo alongside runtime-detected hints and
// their config fingerprint so restarts restore hints only for matching service configs.
type persistedCapabilities struct {
	protocol.CloudProviderInfo
	Hints *CapabilityHints `json:"hints,omitempty"`
}

func marshalPersistedCapabilities(drv Driver, ci protocol.CloudProviderInfo) ([]byte, error) {
	pc := persistedCapabilities{CloudProviderInfo: ci}
	if hs, ok := drv.(CapabilityHintStore); ok {
		h := hs.ExportCapabilityHints()
		pc.Hints = &h
	}
	return json.Marshal(pc)
}

// svcEntry is a loaded service with its driver.
type svcEntry struct {
	row    db.CloudServiceRow
	driver Driver
	err    error // driver construction error (misconfigured)
	// diskFree is how much of the provider's disk was free at the last check, in percent (nil = it doesn't say).
	diskFree *float64
	// balance is what the provider's account said last.
	balance Balance
	// balanceSaid is what the log said last about its balance.
	balanceSaid string
}

func (e *svcEntry) label() string { return ProviderLabel(e.row.Provider) + " · " + e.row.Name }

// ProviderLabel is a provider type's display name.
func ProviderLabel(p string) string {
	switch ProviderID(p) {
	case ProviderE2B:
		return "E2B"
	case ProviderFake:
		return "Local test sandbox"
	case ProviderAgent37:
		return "Agent37"
	case ProviderOpen:
		return "Custom provider"
	}
	if p == "" {
		return ""
	}
	return strings.ToUpper(p[:1]) + p[1:]
}

// EnvServiceID is the id of the service seeded from E2B_* env.
const EnvServiceID = "svc_env_default"

// LoadServices (re)reads service rows, seeding the env service first, and rebuilds drivers.
func (s *Service) LoadServices(ctx context.Context) error {
	if err := s.seedEnvService(ctx); err != nil {
		return err
	}
	rows, err := s.db.ListCloudServices(ctx)
	if err != nil {
		return err
	}
	next := map[string]*svcEntry{}
	var order []string
	for _, r := range rows {
		e := &svcEntry{row: r}
		s.mu.Lock()
		old := s.services[r.ID]
		s.mu.Unlock()
		if old != nil && old.driver != nil && sameServiceConfig(old.row, r) {
			e.driver = old.driver
			s.mu.Lock()
			e.balance, e.balanceSaid = old.balance, old.balanceSaid
			s.mu.Unlock()
		} else if f := s.factories[ProviderID(r.Provider)]; f == nil {
			e.err = fmt.Errorf("provider %q is not available on this server", r.Provider)
		} else {
			d, err := f(r)
			if err != nil {
				e.driver, e.err = nil, err
			} else {
				e.driver = d
				if d != nil && len(r.Capabilities) > 2 {
					if hs, ok := d.(CapabilityHintStore); ok {
						var prev persistedCapabilities
						if json.Unmarshal(r.Capabilities, &prev) == nil && prev.ID == r.Provider && prev.Hints != nil {
							h := *prev.Hints
							if h.DesktopPort == EnvdPort {
								h.DesktopPort = 0
							}
							hs.SeedCapabilities(h)
						}
					}
				}
			}
		}
		next[r.ID] = e
		order = append(order, r.ID)
	}
	s.mu.Lock()
	s.services = next
	s.order = order
	s.mu.Unlock()
	return nil
}

func sameServiceConfig(a, b db.CloudServiceRow) bool {
	return a.Provider == b.Provider && a.APIKey == b.APIKey && string(a.Config) == string(b.Config)
}

// seedEnvService upserts the read-only "default" service from E2B_* env, or the fake service
// when TON618_CLOUD_PROVIDER=fake.
func (s *Service) seedEnvService(ctx context.Context) error {
	switch {
	case s.cfg.Provider == string(ProviderFake):
		cfg, _ := json.Marshal(map[string]any{})
		_, err := s.db.UpsertCloudService(ctx, db.CloudServiceRow{ID: "svc_env_fake", Name: "local", Provider: string(ProviderFake),
			Enabled: true, Priority: -1, Source: "env", Config: cfg}, false)
		return err
	case s.cfg.Provider == string(ProviderAgent37):
		// No key: it stays in the environment, and without it the service is off.
		known, err := s.agent37KeyMark(ctx)
		if err != nil {
			return err
		}
		_, err = s.db.UpsertCloudService(ctx, db.CloudServiceRow{ID: EnvAgent37ServiceID, Name: "default", Provider: string(ProviderAgent37),
			Enabled: true, Priority: -1, MaxRunning: s.cfg.MaxRunningService, Source: "env", Config: known}, false)
		return err
	case s.cfg.EnvE2B.APIKey != "":
		cfg, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: s.cfg.EnvE2B.APIURL, SandboxURL: s.cfg.EnvE2B.SandboxURL,
			Domain: s.cfg.EnvE2B.Domain, MemorySnapshots: s.cfg.EnvE2B.MemorySnapshots, Template: s.cfg.Template,
			Desktop: s.cfg.EnvE2B.Desktop, DesktopPort: s.cfg.EnvE2B.DesktopPort})
		existing, err := s.db.GetCloudService(ctx, EnvServiceID)
		enabled, priority, maxRunning := true, -1, 0
		var sizes []protocol.CloudSize
		switch {
		case err == nil:
			// Operators may toggle, reorder, cap and override sizes on the env row; endpoint,
			// template and key stay env-owned.
			enabled, priority, maxRunning, sizes = existing.Enabled, existing.Priority, existing.MaxRunning, existing.Sizes
		case !errors.Is(err, db.ErrNotFound):
			return err
		}
		_, err = s.db.UpsertCloudService(ctx, db.CloudServiceRow{ID: EnvServiceID, Name: "default", Provider: string(ProviderE2B),
			Enabled: enabled, Priority: priority, MaxRunning: maxRunning, Source: "env", Config: cfg, APIKey: s.cfg.EnvE2B.APIKey,
			Sizes: sizes}, false)
		return err
	}
	return nil
}

// Enabled reports whether Cloud is on: a provider is configured and at least one enabled
// service exists.
func (s *Service) Enabled() bool {
	if s == nil || s.cfg.Provider == "off" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		if e := s.services[id]; e.row.Enabled && e.driver != nil {
			return true
		}
	}
	return false
}

func (s *Service) entry(id string) *svcEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.services[id]
}

func (s *Service) entries() []*svcEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*svcEntry, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.services[id])
	}
	return out
}

// healthy reports whether creates may use a service now.
func (s *Service) healthy(e *svcEntry, now time.Time) bool {
	if e == nil || !e.row.Enabled || e.driver == nil {
		return false
	}
	if e.row.CircuitOpenUntil != nil && now.Before(*e.row.CircuitOpenUntil) {
		return false
	}
	return e.row.Health != string(protocol.CloudServiceUnhealthy) || e.row.CircuitOpenUntil == nil || !now.Before(*e.row.CircuitOpenUntil)
}

// reachable reports whether pinned calls may go to a service (its circuit is closed).
func (s *Service) reachable(e *svcEntry, now time.Time) bool {
	if e == nil || e.driver == nil {
		return false
	}
	if e.row.CircuitOpenUntil != nil && now.Before(*e.row.CircuitOpenUntil) {
		return false
	}
	return true
}

// serviceProblem explains why a service is unavailable.
func (s *Service) serviceProblem(e *svcEntry) string {
	if e == nil {
		return "its service was removed"
	}
	if e.err != nil {
		return e.label() + " is misconfigured: " + e.err.Error()
	}
	if !e.row.Enabled {
		return e.label() + " is disabled"
	}
	msg := e.label() + " is unreachable"
	if e.row.ConsecutiveFailures > 0 {
		msg += fmt.Sprintf(" (%d failed checks)", e.row.ConsecutiveFailures)
	}
	return msg
}

// sizeFor resolves a size id on a service (its ladder override, else the deployment's).
func (s *Service) sizeFor(e *svcEntry, id string) (Size, bool) {
	if e != nil && len(e.row.Sizes) > 0 {
		for _, ps := range e.row.Sizes {
			if ps.ID == id {
				return Size{ID: ps.ID, Label: firstNonEmpty(ps.Label, ps.ID), VCPU: ps.VCPU, MemoryMB: ps.MemoryMB, DiskMB: ps.DiskMB, Template: ps.Template}, true
			}
		}
	}
	size, ok := s.cfg.SizeByID(id)
	if e != nil && e.row.Provider == string(ProviderOpen) {
		size.Template = "" // the deployment's sizes name E2B templates, and here it would be taken for an image
	}
	return withRealDisk(e, size), ok
}

// withRealDisk: an E2B endpoint takes no disk size. A sandbox gets the disk of its template, whatever the list of sizes says (TON-639).
func withRealDisk(e *svcEntry, size Size) Size {
	if e != nil && e.driver != nil && e.row.Provider == string(ProviderE2B) && size.Template == "" {
		if disk := e.driver.Capabilities().DiskMB; disk > 0 {
			size.DiskMB = disk
		}
	}
	return size
}

// HealthCheckAll checks every enabled service once and records the result. A service opens its
// circuit after CircuitAfter consecutive failures.
func (s *Service) HealthCheckAll(ctx context.Context) {
	now := s.now()
	s.onlyUsers() // a change of the list is in the log also when nobody asks
	var changed bool
	for _, e := range s.entries() {
		if e == nil {
			continue
		}
		upd := db.CloudServiceHealthUpdate{CheckedAt: now, ConsecutiveFailures: e.row.ConsecutiveFailures}
		switch {
		case !e.row.Enabled:
			upd.Health = string(protocol.CloudServiceDisabled)
			upd.ConsecutiveFailures = 0
		case e.err != nil || e.driver == nil:
			upd.Health = string(protocol.CloudServiceMisconfig)
			if e.err != nil {
				upd.Error = e.err.Error()
			}
		default:
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			res := e.driver.Check(cctx, CallMeta{RequestID: NewRequestID()})
			cancel()
			s.watchBalance(ctx, e)
			upd.LatencyMS = res.LatencyMS
			s.mu.Lock()
			e.diskFree = res.DiskFree
			s.mu.Unlock()
			var nextCaps *protocol.CloudProviderInfo
			if res.Caps != nil {
				ci := s.capsInfo(e.row, *res.Caps, res.OK, res.Error)
				if ci.Template == "" {
					ci.Template = s.serviceTemplate(e)
				}
				nextCaps = &ci
				if b, err := marshalPersistedCapabilities(e.driver, ci); err == nil {
					upd.Capabilities = b
				}
			}
			if res.OK {
				upd.Health = string(protocol.CloudServiceHealthy)
				upd.ConsecutiveFailures = 0
			} else {
				upd.Health = string(protocol.CloudServiceUnhealthy)
				upd.Error = res.Error
				upd.ConsecutiveFailures++
				if upd.ConsecutiveFailures >= s.cfg.CircuitAfter {
					until := now.Add(s.cfg.CircuitOpenFor)
					upd.CircuitOpenUntil = &until
				}
			}
			if nextCaps != nil {
				var prevCaps protocol.CloudProviderInfo
				if json.Unmarshal(e.row.Capabilities, &prevCaps) != nil || prevCaps != *nextCaps {
					changed = true
				}
			}
		}
		if upd.Health != e.row.Health || upd.ConsecutiveFailures != e.row.ConsecutiveFailures || (upd.CircuitOpenUntil == nil) != (e.row.CircuitOpenUntil == nil) {
			changed = true
		}
		// Skip persisting if LoadServices replaced or removed this service entry while Check was in flight.
		s.mu.Lock()
		stillCurrent := s.services[e.row.ID] == e
		s.mu.Unlock()
		if !stillCurrent {
			continue
		}
		if err := s.db.SetCloudServiceHealth(ctx, e.row.ID, upd); err != nil {
			s.logf("cloud: record health of %s: %v", e.row.ID, err)
			continue
		}
		s.mu.Lock()
		if cur := s.services[e.row.ID]; cur == e {
			cur.row.Health, cur.row.HealthError, cur.row.LatencyMS = upd.Health, upd.Error, upd.LatencyMS
			cur.row.ConsecutiveFailures, cur.row.CircuitOpenUntil = upd.ConsecutiveFailures, upd.CircuitOpenUntil
			t := upd.CheckedAt
			cur.row.LastCheckedAt = &t
			if upd.Capabilities != nil {
				cur.row.Capabilities = upd.Capabilities
			}
		}
		s.mu.Unlock()
	}
	if changed && s.onServiceChange != nil {
		s.onServiceChange()
	}
}

// recordCallFailure counts a failed pinned/create call against a service's circuit (a down
// service is noticed before the next health check). A provider without room (ErrNoRoom) is not down.
func (s *Service) recordCallFailure(ctx context.Context, e *svcEntry, err error) {
	if e == nil || !(errors.Is(err, ErrRetryable) || errors.Is(err, ErrAuth)) {
		return
	}
	now := s.now()
	s.mu.Lock()
	cur := s.services[e.row.ID]
	if cur == nil {
		s.mu.Unlock()
		return
	}
	cur.row.ConsecutiveFailures++
	cur.row.Health = string(protocol.CloudServiceUnhealthy)
	cur.row.HealthError = err.Error()
	if cur.row.ConsecutiveFailures >= s.cfg.CircuitAfter {
		until := now.Add(s.cfg.CircuitOpenFor)
		cur.row.CircuitOpenUntil = &until
	}
	upd := db.CloudServiceHealthUpdate{Health: cur.row.Health, Error: cur.row.HealthError, CheckedAt: now,
		LatencyMS: cur.row.LatencyMS, ConsecutiveFailures: cur.row.ConsecutiveFailures, CircuitOpenUntil: cur.row.CircuitOpenUntil}
	s.mu.Unlock()
	_ = s.db.SetCloudServiceHealth(ctx, e.row.ID, upd)
	if s.onServiceChange != nil {
		s.onServiceChange()
	}
}

// TestService runs a connection test on one service (admin "Test connection").
func (s *Service) TestService(ctx context.Context, id string) (protocol.CloudServiceTestResult, error) {
	e := s.entry(id)
	if e == nil {
		return protocol.CloudServiceTestResult{}, db.ErrNotFound
	}
	reqID := NewRequestID()
	if e.driver == nil {
		msg := "not configured"
		if e.err != nil {
			msg = e.err.Error()
		}
		return protocol.CloudServiceTestResult{OK: false, Health: protocol.CloudServiceMisconfig, Error: msg, RequestID: reqID}, nil
	}
	res := e.driver.Check(ctx, CallMeta{RequestID: reqID})
	out := protocol.CloudServiceTestResult{OK: res.OK, Error: res.Error, LatencyMS: res.LatencyMS, RequestID: reqID}
	out.Health = protocol.CloudServiceUnhealthy
	if res.OK {
		out.Health = protocol.CloudServiceHealthy
	}
	for _, st := range res.Steps {
		out.Steps = append(out.Steps, protocol.CloudServiceTestStep{Name: st.Name, OK: st.OK, Error: st.Error, MS: st.MS})
	}
	if res.OK {
		// Can a sandbox on this service reach this server (TON618_CLOUD_SERVER_URL)?
		step := s.testServerReachable(ctx, e, reqID)
		out.Steps = append(out.Steps, step)
		if !step.OK {
			out.OK = false
			out.Error = step.Error
		}
	}
	if res.Caps != nil {
		ci := s.capsInfo(e.row, *res.Caps, out.OK, out.Error)
		if ci.Template == "" {
			ci.Template = s.serviceTemplate(e)
		}
		out.Capabilities = &ci
	}
	return out, nil
}

func (s *Service) capsInfo(row db.CloudServiceRow, c Capabilities, available bool, problem string) protocol.CloudProviderInfo {
	desktopPort := 0
	if c.Desktop {
		desktopPort = c.DesktopPort
		if desktopPort <= 0 || desktopPort > 65535 || desktopPort == EnvdPort {
			desktopPort = DefaultDesktopPort
		}
	}
	return protocol.CloudProviderInfo{
		ID: row.Provider, Label: ProviderLabel(row.Provider), Available: available, Problem: problem,
		Isolation: string(c.Isolation), Pause: c.Pause, MemoryPause: c.MemoryPause, Snapshots: c.Snapshots, KeepsPaused: c.KeepsPaused,
		MemorySnapshot: c.MemorySnapshot, Metrics: c.Metrics, Logs: c.Logs, Images: c.Images,
		PTY: c.PTY || (c.RootApart && s.hasAgentTerminals()), Desktop: c.Desktop, Ports: c.Ports, DesktopPort: desktopPort,
		Template: c.Template, OS: c.OS,
	}
}

// ServiceViews returns every service for the admin page (keys masked).
func (s *Service) ServiceViews(ctx context.Context) ([]protocol.CloudService, error) {
	running, _ := s.db.CountLiveCloudSandboxesByService(ctx)
	var out []protocol.CloudService
	for _, e := range s.entries() {
		if e == nil {
			continue
		}
		out = append(out, s.serviceView(e, running[e.row.ID]))
	}
	return out, nil
}

func (s *Service) serviceView(e *svcEntry, running int) protocol.CloudService {
	r := e.row
	v := protocol.CloudService{ID: r.ID, Name: r.Name, Provider: r.Provider, ProviderLabel: ProviderLabel(r.Provider), Enabled: r.Enabled,
		Priority: r.Priority, MaxRunning: r.MaxRunning, WorkspaceID: r.WorkspaceID, Source: r.Source, APIKeySet: r.APIKey != "" || r.APIKeyHint != "", APIKeyHint: r.APIKeyHint,
		Health: protocol.CloudServiceHealth(r.Health), HealthError: r.HealthError, LatencyMS: r.LatencyMS, ConsecutiveFailures: r.ConsecutiveFailures,
		Running: running, CreatedAt: rfc(r.CreatedAt), UpdatedAt: rfc(r.UpdatedAt), LastCheckedAt: rfcPtr(r.LastCheckedAt), CircuitOpenUntil: rfcPtr(r.CircuitOpenUntil)}
	if e.err != nil {
		v.Health = protocol.CloudServiceMisconfig
		v.HealthError = e.err.Error()
	}
	if !r.Enabled {
		v.Health = protocol.CloudServiceDisabled
	}
	if r.Provider == string(ProviderE2B) {
		var c protocol.CloudServiceE2BConfig
		_ = json.Unmarshal(r.Config, &c)
		v.E2B = &c
	}
	if r.Provider == string(ProviderOpen) {
		var c protocol.CloudServiceOpenConfig
		_ = json.Unmarshal(r.Config, &c)
		v.Open = &c
	}
	for _, sz := range r.Sizes {
		v.Sizes = append(v.Sizes, sz)
	}
	if e.driver != nil {
		ci := s.capsInfo(r, e.driver.Capabilities(), r.Health != string(protocol.CloudServiceUnhealthy), r.HealthError)
		if ci.Template == "" {
			ci.Template = s.serviceTemplate(e)
		}
		v.Capabilities = &ci
	}
	return v
}

// ServiceSummaries are what members see (GET /api/cloud).
func (s *Service) ServiceSummaries(workspaceID string) []protocol.CloudServiceSummary {
	now := s.now()
	var out []protocol.CloudServiceSummary
	for _, e := range s.entries() {
		if e == nil || !e.row.Enabled || !s.servesWorkspace(e, workspaceID) {
			continue
		}
		out = append(out, protocol.CloudServiceSummary{ID: e.row.ID, Name: e.row.Name, Provider: e.row.Provider,
			ProviderLabel: ProviderLabel(e.row.Provider), Available: s.healthy(e, now) && e.row.Health != string(protocol.CloudServiceUnhealthy)})
	}
	return out
}

// PrimaryProviderInfo is the capability summary of the first usable service (GET /api/cloud).
func (s *Service) PrimaryProviderInfo(workspaceID string) *protocol.CloudProviderInfo {
	now := s.now()
	var first *svcEntry
	for _, e := range s.entries() {
		if e == nil || !e.row.Enabled || !s.servesWorkspace(e, workspaceID) {
			continue
		}
		if first == nil {
			first = e
		}
		if s.healthy(e, now) && e.row.Health != string(protocol.CloudServiceUnhealthy) {
			first = e
			break
		}
	}
	if first == nil {
		return nil
	}
	var caps Capabilities
	if first.driver != nil {
		caps = first.driver.Capabilities()
	}
	available := first.driver != nil && s.healthy(first, now) && first.row.Health != string(protocol.CloudServiceUnhealthy)
	problem := ""
	if !available {
		problem = s.serviceProblem(first)
	} else if s.publicURLMissing != nil && s.publicURLMissing(first.row.Provider) {
		available = false
		problem = ErrNoServerURL.Error()
	}
	ci := s.capsInfo(first.row, caps, available, problem)
	if ci.Template == "" {
		ci.Template = s.serviceTemplate(first)
	}
	return &ci
}

func rfc(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func rfcPtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// logf logs a line. Of an error it gets the kind, not the text.
func (s *Service) logf(format string, args ...any) {
	args = errkind.Args(args)
	if s.log != nil {
		s.log.Printf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// serviceMu guards service maps.
var _ sync.Locker = (*sync.Mutex)(nil)
