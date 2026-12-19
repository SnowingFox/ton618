package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Errors returned by desktop and port routing helpers.
var (
	ErrDesktopUnsupported = errors.New("this sandbox provider does not support remote desktop")
	ErrDesktopNotRunning  = errors.New("the sandbox desktop is not running yet")
	ErrPortsUnsupported   = errors.New("this sandbox provider does not support port routing")
)

// TouchInteractive refreshes a running sandbox's idle clock while an interactive session
// (Shell or Desktop) is active, without shortening an existing longer deadline (such as a manual
// Extend) and while still respecting MaxRun.
func (s *Service) TouchInteractive(ctx context.Context, id string) error {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return err
	}
	if r.State != protocol.CloudSandboxRunning {
		return fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return errors.New(s.serviceProblem(e))
	}
	now := s.now()
	if r.BusyHolder != "" {
		// An active turn lease heartbeat already owns the provider TTL; just note activity.
		_, err = s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{LastActiveAt: &now}, nil)
		return err
	}
	idle := s.cfg.IdleAfter
	if r.ExpiresAt != nil {
		if rem := r.ExpiresAt.Sub(now); rem > idle {
			idle = rem
		}
	}
	if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		left := s.cfg.MaxRun - now.Sub(*r.LastRunningAt)
		if left <= 0 {
			return nil
		}
		if left < idle {
			idle = left
		}
	}
	providerTTL := idle + s.idleGrace()
	if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		if left := s.cfg.MaxRun - now.Sub(*r.LastRunningAt); left > 0 && left+s.idleGrace() < providerTTL {
			providerTTL = left + s.idleGrace()
		}
	}
	if s.reachable(e, now) {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err = e.driver.SetTimeout(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, providerTTL)
		cancel()
		if err != nil {
			s.logSandbox(r, "interactive keepalive: %v", err)
			return err
		}
	}
	exp := now.Add(idle)
	_, err = s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp), LastActiveAt: &now}, nil)
	return err
}

func (s *Service) threadLock(threadID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.threadLocks == nil {
		s.threadLocks = map[string]*sync.Mutex{}
	}
	m := s.threadLocks[threadID]
	if m == nil {
		m = &sync.Mutex{}
		s.threadLocks[threadID] = m
	}
	return m
}

// WakeForThread ensures a thread has a running cloud sandbox (resuming a paused one or creating a
// fresh one) for an interactive session such as Shell or Desktop, and arms its idle timer.
//
// Serialized per thread and safe to call while a turn is concurrently creating or resuming a
// sandbox: an in-flight requested/creating/resuming row is waited on instead of calling Ensure
// (which would otherwise treat it as an abandoned start and retire it).
func (s *Service) WakeForThread(ctx context.Context, req StartRequest) (db.CloudSandboxRow, error) {
	if req.ThreadID != "" {
		lock := s.threadLock(req.ThreadID)
		lock.Lock()
		defer lock.Unlock()

		if live, err := s.db.GetLiveThreadSandbox(ctx, req.ThreadID); err == nil {
			switch live.State {
			case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating, protocol.CloudSandboxResuming:
				waited, ok, werr := s.waitForInFlightSandbox(ctx, live.ID)
				if werr != nil {
					return db.CloudSandboxRow{}, werr
				}
				if ok {
					_ = s.TouchInteractive(ctx, waited.ID)
					if refreshed, rerr := s.db.GetCloudSandbox(ctx, waited.ID); rerr == nil {
						return refreshed, nil
					}
					return waited, nil
				}
				// Previous start ended/failed while we waited: fall through to Ensure.
			}
		}
	}
	st, err := s.Ensure(ctx, req)
	if err != nil {
		return db.CloudSandboxRow{}, err
	}
	if err := s.TouchInteractive(ctx, st.Row.ID); err == nil {
		if refreshed, rerr := s.db.GetCloudSandbox(ctx, st.Row.ID); rerr == nil {
			return refreshed, nil
		}
	}
	return st.Row, nil
}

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
func (s *Service) MarkDesktopUnavailable(ctx context.Context, serviceID string) {
	e := s.entry(serviceID)
	if e == nil || e.driver == nil {
		return
	}
	if cd, ok := e.driver.(CapabilityDisabler); ok {
		cd.MarkCapabilityUnsupported("desktop")
		caps := e.driver.Capabilities()
		if b, err := json.Marshal(capsInfo(e.row, caps, s.reachable(e, s.now()), e.row.HealthError)); err == nil {
			s.mu.Lock()
			if cur := s.services[e.row.ID]; cur != nil {
				cur.row.Capabilities = b
			}
			s.mu.Unlock()
			_ = s.db.SetCloudServiceHealth(ctx, e.row.ID, db.CloudServiceHealthUpdate{
				Health:              e.row.Health,
				Error:               e.row.HealthError,
				CheckedAt:           s.now(),
				LatencyMS:           e.row.LatencyMS,
				ConsecutiveFailures: e.row.ConsecutiveFailures,
				CircuitOpenUntil:    e.row.CircuitOpenUntil,
				Capabilities:        b,
			})
		}
		s.serviceChanged()
	}
}

// ensureConn returns a live Conn for a running sandbox, refreshing via Connect when this server
// process does not yet hold the in-memory connection (e.g. after a server restart, so
// TrafficAccessToken is recovered for non-envd port routing). Preserves any longer remaining TTL
// from r.ExpiresAt (e.g. a manual Extend) so reconnecting never shortens the sandbox's lifetime.
func (s *Service) ensureConn(ctx context.Context, r db.CloudSandboxRow, e *svcEntry) (Conn, error) {
	s.mu.Lock()
	c, cached := s.conns[r.ID]
	s.mu.Unlock()
	if cached && c.Ref != "" {
		return c, nil
	}
	c = Conn{Ref: r.ProviderRef, Domain: r.ProviderDomain, AccessToken: r.AccessToken}
	if e == nil || e.driver == nil || r.ProviderRef == "" {
		return c, nil
	}
	ttl := s.cfg.IdleAfter + s.idleGrace()
	if r.ExpiresAt != nil {
		if rem := r.ExpiresAt.Sub(s.now()); rem > 0 {
			if extended := rem + s.idleGrace(); extended > ttl {
				ttl = extended
			}
		}
	}
	// Refresh from provider once to obtain TrafficAccessToken (not persisted in DB).
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	fresh, _, _, err := e.driver.Connect(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, ttl)
	cancel()
	if err != nil {
		// If we already have a stored Ref + AccessToken, fall back rather than breaking callers
		// on a transient control-plane hiccup when traffic token isn't required.
		if c.Ref != "" {
			return c, nil
		}
		return Conn{}, err
	}
	if fresh.Ref == "" {
		fresh.Ref = r.ProviderRef
	}
	if fresh.Domain == "" {
		fresh.Domain = r.ProviderDomain
	}
	if fresh.AccessToken == "" {
		fresh.AccessToken = r.AccessToken
	}
	s.setConn(r.ID, fresh)
	return fresh, nil
}

func desktopPortOf(caps Capabilities) int {
	if caps.DesktopPort > 0 && caps.DesktopPort < 65536 {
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
			if st.WSPort <= 0 {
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
	caps := e.driver.Capabilities()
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
	conn, err := s.ensureConn(ctx, r, e)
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
		if st.WSPort <= 0 {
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
	caps := e.driver.Capabilities()
	if !caps.Desktop || !caps.Ports {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if r.State != protocol.CloudSandboxRunning {
		return DesktopStatus{}, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	conn, err := s.ensureConn(ctx, r, e)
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
		if st.WSPort <= 0 {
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
	caps := e.driver.Capabilities()
	if !caps.Desktop || !caps.Ports {
		return DesktopStatus{}, ErrDesktopUnsupported
	}
	if r.State != protocol.CloudSandboxRunning {
		return DesktopStatus{}, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	conn, err := s.ensureConn(ctx, r, e)
	if err != nil {
		return DesktopStatus{}, err
	}
	port := desktopPortOf(caps)
	if dr, ok := e.driver.(DesktopResizer); ok {
		st, rerr := dr.ResizeDesktop(ctx, CallMeta{RequestID: r.RequestID}, conn, w, h)
		if rerr != nil {
			return DesktopStatus{}, rerr
		}
		if st.WSPort <= 0 {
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
	caps := e.driver.Capabilities()
	if !caps.Ports {
		return PortTarget{}, ErrPortsUnsupported
	}
	pr, ok := e.driver.(PortRouter)
	if !ok {
		return PortTarget{}, ErrPortsUnsupported
	}
	conn, err := s.ensureConn(ctx, r, e)
	if err != nil {
		return PortTarget{}, err
	}
	return pr.PortTarget(conn, CallMeta{RequestID: r.RequestID}, port, path, websocket)
}

// DesktopPortTarget resolves the upstream WebSocket target for a running sandbox's VNC port.
func (s *Service) DesktopPortTarget(ctx context.Context, id string, wsPath string, port int) (PortTarget, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return PortTarget{}, err
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return PortTarget{}, errors.New(s.serviceProblem(e))
	}
	caps := e.driver.Capabilities()
	if !caps.Desktop || !caps.Ports {
		return PortTarget{}, ErrDesktopUnsupported
	}
	if port <= 0 {
		port = desktopPortOf(caps)
	}
	if wsPath == "" {
		wsPath = DefaultDesktopWSPath
	}
	return s.PortTarget(ctx, id, port, wsPath, true)
}
