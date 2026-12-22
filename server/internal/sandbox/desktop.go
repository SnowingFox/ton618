package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Errors returned by desktop and port routing helpers.
var (
	ErrDesktopUnsupported = errors.New("this sandbox provider does not support remote desktop")
	ErrDesktopNotRunning  = errors.New("the sandbox desktop is not running yet")
	ErrPortsUnsupported   = errors.New("this sandbox provider does not support port routing")
	ErrReservedPort       = errors.New("port 49983 is reserved for the sandbox control daemon")
)

// waitForInFlightSandbox polls a sandbox currently in requested/creating/resuming until it
// reaches running (ok=true), settles into another state (ok=false), or ctx expires.
func (s *Service) waitForInFlightSandbox(ctx context.Context, sandboxID string) (db.CloudSandboxRow, bool, error) {
	deadline := time.Now().Add(90 * time.Second)
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		row, err := s.db.GetCloudSandbox(ctx, sandboxID)
		if err != nil {
			return db.CloudSandboxRow{}, false, nil
		}
		switch row.State {
		case protocol.CloudSandboxRunning:
			return row, true, nil
		case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating, protocol.CloudSandboxResuming:
			if time.Now().After(deadline) {
				return db.CloudSandboxRow{}, false, fmt.Errorf("%w: sandbox is still starting", db.ErrConflict)
			}
		default:
			return row, false, nil
		}
		select {
		case <-ctx.Done():
			return db.CloudSandboxRow{}, false, ctx.Err()
		case <-t.C:
		}
	}
}

// AppendEvent writes an audit event row onto a cloud sandbox timeline (e.g. desktop_opened /
// desktop_closed).
func (s *Service) AppendEvent(ctx context.Context, ev db.CloudEventRow) error {
	return s.db.AppendCloudSandboxEvent(ctx, ev)
}

// MarkDesktopUnavailable disables the Desktop capability on a service's driver after an upstream
// port proxy rejects WebSocket upgrades (e.g. 426, or 404 on a confirmed running desktop from an
// intermediate proxy that strips Upgrade headers) so the UI stops advertising Desktop and fails
// calmly instead of retrying. Persists the updated capabilities snapshot to cloud_services.
// Subsequent health checks recover Desktop automatically when a fresh trusted template probe
// reports Desktop: true.
func (s *Service) MarkDesktopUnavailable(ctx context.Context, serviceID string) {
	e := s.entry(serviceID)
	if e == nil || e.driver == nil {
		return
	}
	if cd, ok := e.driver.(CapabilityDisabler); ok {
		cd.MarkCapabilityUnsupported("desktop")
		caps := e.driver.Capabilities()
		now := s.now()
		s.mu.Lock()
		cur := s.services[e.row.ID]
		if cur != e {
			s.mu.Unlock()
			return
		}
		rowSnap := cur.row
		s.mu.Unlock()
		ci := capsInfo(rowSnap, caps, s.reachable(e, now), rowSnap.HealthError)
		if ci.Template == "" {
			ci.Template = s.serviceTemplate(e)
		}
		if b, err := marshalPersistedCapabilities(e.driver, ci); err == nil {
			s.mu.Lock()
			stillCurrent := s.services[rowSnap.ID] == e
			if stillCurrent {
				s.services[rowSnap.ID].row.Capabilities = b
			}
			s.mu.Unlock()
			if stillCurrent {
				_ = s.db.SetCloudServiceHealth(ctx, rowSnap.ID, db.CloudServiceHealthUpdate{
					Health:              rowSnap.Health,
					Error:               rowSnap.HealthError,
					CheckedAt:           now,
					LatencyMS:           rowSnap.LatencyMS,
					ConsecutiveFailures: rowSnap.ConsecutiveFailures,
					CircuitOpenUntil:    rowSnap.CircuitOpenUntil,
					Capabilities:        b,
				})
			}
		}
		s.serviceChanged()
	}
}

func driverNeedsTrafficToken(d Driver) bool {
	if d == nil {
		return false
	}
	if _, ok := d.(PortRouter); !ok {
		return false
	}
	if t, ok := d.(interface{ UsesTrafficAccessToken() bool }); ok {
		return t.UsesTrafficAccessToken()
	}
	return d.Provider() != ProviderFake
}

func (s *Service) sandboxTemplate(r db.CloudSandboxRow, e *svcEntry) string {
	tpl := strings.TrimSpace(r.Template)
	if r.StartedFrom == "snapshot" || (strings.TrimSpace(r.SnapshotRef) != "" && tpl == strings.TrimSpace(r.SnapshotRef)) {
		// Snapshot refs inherit capabilities from the size's template or service default template.
		if sz, ok := s.sizeFor(e, r.Size); ok && strings.TrimSpace(sz.Template) != "" {
			return strings.TrimSpace(sz.Template)
		}
		return strings.TrimSpace(s.serviceTemplate(e))
	}
	return tpl
}

func (s *Service) sandboxCapabilities(ctx context.Context, r db.CloudSandboxRow, e *svcEntry) Capabilities {
	if e == nil || e.driver == nil {
		return Capabilities{}
	}
	tpl := s.sandboxTemplate(r, e)
	if tpl != "" {
		if tcp, ok := e.driver.(TemplateCapabilitiesProvider); ok {
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			caps, found := tcp.TemplateCapabilities(pctx, CallMeta{RequestID: r.RequestID}, tpl)
			cancel()
			if found {
				return caps
			}
		}
	}
	return e.driver.Capabilities()
}

// ensureDesktopConn returns a live Conn for a running sandbox, refreshing via Connect when this
// server process does not yet hold the in-memory connection (e.g. after a server restart) OR when
// a cached connection is missing TrafficAccessToken for a private port-routed driver. Preserves
// any longer remaining TTL from r.ExpiresAt (e.g. a manual Extend), bounded by MaxRun.
func (s *Service) ensureDesktopConn(ctx context.Context, r db.CloudSandboxRow, e *svcEntry) (Conn, error) {
	s.mu.Lock()
	cachedConn, cached := s.conns[r.ID]
	s.mu.Unlock()
	var drv Driver
	if e != nil {
		drv = e.driver
	}
	needsTrafficToken := driverNeedsTrafficToken(drv)
	if cached && cachedConn.Ref != "" && (!needsTrafficToken || cachedConn.TrafficAccessToken != "") {
		return cachedConn, nil
	}
	fallback := cachedConn
	if fallback.Ref == "" {
		fallback.Ref = r.ProviderRef
	}
	if fallback.Domain == "" {
		fallback.Domain = r.ProviderDomain
	}
	if fallback.AccessToken == "" {
		fallback.AccessToken = r.AccessToken
	}
	if drv == nil || fallback.Ref == "" {
		return fallback, nil
	}
	now := s.now()
	ttl := s.cfg.IdleAfter + s.idleGrace()
	if r.ExpiresAt != nil {
		if rem := r.ExpiresAt.Sub(now); rem > 0 {
			if extended := rem + s.idleGrace(); extended > ttl {
				ttl = extended
			}
		}
	}
	if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		if left := s.cfg.MaxRun - now.Sub(*r.LastRunningAt); left > 0 && ttl > left {
			ttl = left
		}
	}
	// Refresh from provider to obtain TrafficAccessToken (not persisted in DB).
	done, err := s.beginStart(ctx, r)
	if err != nil {
		return Conn{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	fresh, _, _, err := drv.Connect(cctx, CallMeta{RequestID: r.RequestID}, fallback.Ref, ttl)
	cancel()
	done()
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			s.dropConn(r.ID)
			return Conn{}, err
		}
		// If we already have a stored Ref + AccessToken, fall back rather than breaking callers
		// on a transient control-plane hiccup when traffic token isn't required.
		if fallback.Ref != "" {
			return fallback, nil
		}
		return Conn{}, err
	}
	if fresh.Ref == "" {
		fresh.Ref = fallback.Ref
	}
	if fresh.Domain == "" {
		fresh.Domain = fallback.Domain
	}
	if fresh.AccessToken == "" {
		fresh.AccessToken = fallback.AccessToken
	}
	if fresh.TrafficAccessToken == "" {
		fresh.TrafficAccessToken = fallback.TrafficAccessToken
	}
	s.setConn(r.ID, fresh)
	return fresh, nil
}

func desktopPortOf(caps Capabilities) int {
	if caps.DesktopPort > 0 && caps.DesktopPort < 65536 && caps.DesktopPort != EnvdPort {
		return caps.DesktopPort
	}
	return DefaultDesktopPort
}

func clampGeometry(width, height int) (int, int, bool) {
	if width <= 0 || height <= 0 {
		return 0, 0, false
	}
	if width < 320 {
		width = 320
	} else if width > 3840 {
		width = 3840
	}
	if height < 320 {
		height = 320
	} else if height > 2160 {
		height = 2160
	}
	// X11 / VNC prefers even pixel dimensions.
	width &^= 1
	height &^= 1
	return width, height, true
}

func parseDesktopStatusJSON(stdout string, fallbackPort int) (DesktopStatus, bool) {
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var st DesktopStatus
		if err := json.Unmarshal([]byte(line), &st); err == nil {
			if st.WSPort <= 0 || st.WSPort > 65535 || st.WSPort == EnvdPort {
				st.WSPort = fallbackPort
			}
			if st.WSPath == "" {
				st.WSPath = DefaultDesktopWSPath
			}
			return st, true
		}
	}
	return DesktopStatus{}, false
}

// EnsureDesktop starts the sandbox's on-demand XFCE + VNC + websockify stack (idempotent) and
// waits until its websocket port is accepting connections. If the sandbox is paused, it resumes it
// first.
func (s *Service) EnsureDesktop(ctx context.Context, id string, width, height int) (DesktopStatus, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return DesktopStatus{}, err
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return DesktopStatus{}, errors.New(s.serviceProblem(e))
	}
	caps := s.sandboxCapabilities(ctx, r, e)
	if !caps.Desktop || !caps.Ports {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if r.State == protocol.CloudSandboxPaused {
		resumed, rerr := s.Resume(ctx, r.ID, Actor{Kind: protocol.CloudActorSystem})
		if rerr != nil {
			return DesktopStatus{}, rerr
		}
		r = resumed
	}
	if r.State != protocol.CloudSandboxRunning {
		return DesktopStatus{}, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	if r, err = s.countUse(ctx, r, ""); err != nil {
		return DesktopStatus{}, err
	}
	conn, err := s.ensureDesktopConn(ctx, r, e)
	if err != nil {
		return DesktopStatus{}, err
	}
	port := desktopPortOf(caps)
	w, h, hasGeom := clampGeometry(width, height)

	var st DesktopStatus
	if ds, ok := e.driver.(DesktopStarter); ok {
		st, err = ds.StartDesktop(ctx, CallMeta{RequestID: r.RequestID}, conn, w, h)
		if err != nil {
			return DesktopStatus{}, err
		}
		if st.WSPort <= 0 || st.WSPort > 65535 || st.WSPort == EnvdPort {
			st.WSPort = port
		}
		if st.WSPath == "" {
			st.WSPath = DefaultDesktopWSPath
		}
	} else {
		cmd := []string{DesktopCommand, "start", "--port", strconv.Itoa(port)}
		if hasGeom {
			cmd = append(cmd, "--geometry", fmt.Sprintf("%dx%d", w, h))
		}
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		res, eerr := e.driver.Exec(cctx, CallMeta{RequestID: r.RequestID}, conn, ExecSpec{
			Cmd:     cmd,
			Cwd:     "/workspace",
			User:    "user",
			Timeout: 60 * time.Second,
		})
		cancel()
		if eerr != nil {
			return DesktopStatus{}, eerr
		}
		if res.ExitCode == 127 || strings.Contains(strings.ToLower(res.Stderr), "no such file or directory") && strings.Contains(res.Stderr, DesktopCommand) {
			return DesktopStatus{}, fmt.Errorf("%w: this sandbox template doesn't include a desktop environment", ErrDesktopUnsupported)
		}
		if res.ExitCode != 0 {
			msg := lastLine(firstNonEmpty(res.Stderr, res.Stdout, fmt.Sprintf("exit %d", res.ExitCode)))
			return DesktopStatus{}, fmt.Errorf("start desktop: %s", msg)
		}
		if parsed, ok := parseDesktopStatusJSON(res.Stdout, port); ok {
			st = parsed
		} else {
			st = DesktopStatus{Running: true, WSPort: port, WSPath: DefaultDesktopWSPath, Width: w, Height: h}
		}
	}
	st.Running = true
	_ = s.TouchInteractive(ctx, r.ID)
	return st, nil
}

// CheckDesktopStatus reports whether a running sandbox already has its desktop stack running,
// without starting anything (used for read-only viewers).
func (s *Service) CheckDesktopStatus(ctx context.Context, id string) (DesktopStatus, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return DesktopStatus{}, err
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return DesktopStatus{}, errors.New(s.serviceProblem(e))
	}
	caps := s.sandboxCapabilities(ctx, r, e)
	if !caps.Desktop || !caps.Ports {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if r.State != protocol.CloudSandboxRunning {
		return DesktopStatus{}, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	conn, err := s.ensureDesktopConn(ctx, r, e)
	if err != nil {
		return DesktopStatus{}, err
	}
	port := desktopPortOf(caps)
	if ds, ok := e.driver.(DesktopStarter); ok {
		st, serr := ds.DesktopStatus(ctx, CallMeta{RequestID: r.RequestID}, conn)
		if serr != nil {
			return DesktopStatus{}, serr
		}
		if !st.Running {
			return DesktopStatus{}, ErrDesktopNotRunning
		}
		if st.WSPort <= 0 || st.WSPort > 65535 || st.WSPort == EnvdPort {
			st.WSPort = port
		}
		if st.WSPath == "" {
			st.WSPath = DefaultDesktopWSPath
		}
		return st, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	res, eerr := e.driver.Exec(cctx, CallMeta{RequestID: r.RequestID}, conn, ExecSpec{
		Cmd:     []string{DesktopCommand, "status"},
		Cwd:     "/workspace",
		User:    "user",
		Timeout: 15 * time.Second,
	})
	cancel()
	if eerr != nil {
		return DesktopStatus{}, eerr
	}
	if res.ExitCode == 127 {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if res.ExitCode != 0 {
		return DesktopStatus{}, ErrDesktopNotRunning
	}
	if parsed, ok := parseDesktopStatusJSON(res.Stdout, port); ok && parsed.Running {
		return parsed, nil
	}
	return DesktopStatus{}, ErrDesktopNotRunning
}

// ResizeDesktop resizes an already-running remote desktop to match the user's pane dimensions
// (calling `ton618-desktop resize <W>x<H>` via envd, or DesktopResizer on the fake provider).
func (s *Service) ResizeDesktop(ctx context.Context, id string, width, height int) (DesktopStatus, error) {
	w, h, ok := clampGeometry(width, height)
	if !ok {
		return DesktopStatus{}, errors.New("width and height must be positive")
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return DesktopStatus{}, err
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return DesktopStatus{}, errors.New(s.serviceProblem(e))
	}
	caps := s.sandboxCapabilities(ctx, r, e)
	if !caps.Desktop || !caps.Ports {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if r.State != protocol.CloudSandboxRunning {
		return DesktopStatus{}, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	conn, err := s.ensureDesktopConn(ctx, r, e)
	if err != nil {
		return DesktopStatus{}, err
	}
	port := desktopPortOf(caps)
	if dr, ok := e.driver.(DesktopResizer); ok {
		st, rerr := dr.ResizeDesktop(ctx, CallMeta{RequestID: r.RequestID}, conn, w, h)
		if rerr != nil {
			return DesktopStatus{}, rerr
		}
		if st.WSPort <= 0 || st.WSPort > 65535 || st.WSPort == EnvdPort {
			st.WSPort = port
		}
		if st.WSPath == "" {
			st.WSPath = DefaultDesktopWSPath
		}
		return st, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	res, eerr := e.driver.Exec(cctx, CallMeta{RequestID: r.RequestID}, conn, ExecSpec{
		Cmd:     []string{DesktopCommand, "resize", fmt.Sprintf("%dx%d", w, h)},
		Cwd:     "/workspace",
		User:    "user",
		Timeout: 15 * time.Second,
	})
	cancel()
	if eerr != nil {
		return DesktopStatus{}, eerr
	}
	if res.ExitCode == 127 {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if res.ExitCode != 0 {
		if strings.Contains(strings.ToLower(res.Stderr), "not running") {
			return DesktopStatus{}, ErrDesktopNotRunning
		}
		msg := lastLine(firstNonEmpty(res.Stderr, res.Stdout, fmt.Sprintf("exit %d", res.ExitCode)))
		return DesktopStatus{}, fmt.Errorf("resize desktop: %s", msg)
	}
	if parsed, ok := parseDesktopStatusJSON(res.Stdout, port); ok {
		return parsed, nil
	}
	return DesktopStatus{Running: true, WSPort: port, WSPath: DefaultDesktopWSPath, Width: w, Height: h}, nil
}

// PortTarget resolves how the server reaches an arbitrary port inside a running sandbox.
func (s *Service) PortTarget(ctx context.Context, id string, port int, path string, websocket bool) (PortTarget, error) {
	if port <= 0 || port > 65535 {
		return PortTarget{}, fmt.Errorf("invalid port %d", port)
	}
	if port == EnvdPort {
		return PortTarget{}, fmt.Errorf("%w: port %d is reserved for envd", ErrReservedPort, EnvdPort)
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return PortTarget{}, err
	}
	if r.State != protocol.CloudSandboxRunning {
		return PortTarget{}, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return PortTarget{}, errors.New(s.serviceProblem(e))
	}
	caps := s.sandboxCapabilities(ctx, r, e)
	if !caps.Ports {
		return PortTarget{}, ErrPortsUnsupported
	}
	pr, ok := e.driver.(PortRouter)
	if !ok {
		return PortTarget{}, ErrPortsUnsupported
	}
	conn, err := s.ensureDesktopConn(ctx, r, e)
	if err != nil {
		return PortTarget{}, err
	}
	return pr.PortTarget(conn, CallMeta{RequestID: r.RequestID}, port, path, websocket)
}

// DesktopPortTarget resolves the upstream WebSocket target for a running sandbox's VNC port.
func (s *Service) DesktopPortTarget(ctx context.Context, id string, wsPath string, port int) (PortTarget, error) {
	if port == EnvdPort {
		return PortTarget{}, fmt.Errorf("%w: port %d is reserved for envd", ErrReservedPort, EnvdPort)
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return PortTarget{}, err
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return PortTarget{}, errors.New(s.serviceProblem(e))
	}
	caps := s.sandboxCapabilities(ctx, r, e)
	if !caps.Desktop || !caps.Ports {
		return PortTarget{}, ErrDesktopUnsupported
	}
	if port <= 0 {
		port = desktopPortOf(caps)
	}
	if port == EnvdPort {
		return PortTarget{}, fmt.Errorf("%w: port %d is reserved for envd", ErrReservedPort, EnvdPort)
	}
	if wsPath == "" {
		wsPath = DefaultDesktopWSPath
	}
	return s.PortTarget(ctx, id, port, wsPath, true)
}
