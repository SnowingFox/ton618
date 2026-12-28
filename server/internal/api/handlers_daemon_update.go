package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Daemon self-update, server side (TON-198):
//
//   - GET /api/daemon/release?os=&arch= (public) is the daemon build devices update to: this
//     server's own (TON618_DOWNLOADS_DIR/daemon, with ton618-daemon-version.txt) or the latest
//     GitHub release, cached.
//   - Each daemon reports its update state as node.event "update.status"; the server keeps the
//     last one per device in memory and shows it on the Devices page with the latest version.
//   - POST /api/devices/{nodeId}/update (owner or admin) asks a connected device to check now
//     (node.update_check).

const (
	daemonReleaseTTL      = 30 * time.Minute
	daemonReleaseErrorTTL = 5 * time.Minute
)

type daemonReleaseFlight struct {
	done chan struct{}
	rel  selfupdate.GitHubRelease
	err  error
}

// daemonReleases caches the latest GitHub release for the daemon (one request per TTL for all
// devices of this server, whatever their OS).
type daemonReleases struct {
	mu      sync.Mutex
	rel     selfupdate.GitHubRelease
	err     error
	fetched time.Time
	flight  *daemonReleaseFlight
	github  selfupdate.GitHub
	now     func() time.Time
}

func newDaemonReleases() *daemonReleases {
	return &daemonReleases{
		github: selfupdate.GitHub{
			HTTP:      &http.Client{Timeout: 15 * time.Second},
			APIBase:   os.Getenv("TON618_RELEASE_API_BASE_URL"),
			Repo:      os.Getenv("TON618_RELEASE_REPO"),
			UserAgent: "ton618-server/" + ServerVersion,
			Token:     os.Getenv("TON618_GITHUB_TOKEN"),
		},
		now: time.Now,
	}
}

func (d *daemonReleases) nowTimeLocked() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *daemonReleases) isFreshLocked() bool {
	if d.fetched.IsZero() {
		return false
	}
	ttl := daemonReleaseTTL
	if d.err != nil {
		ttl = daemonReleaseErrorTTL
	}
	return d.nowTimeLocked().Sub(d.fetched) < ttl
}

// startRefreshLocked launches one outbound GitHub fetch without holding d.mu across network I/O.
// Caller must hold d.mu and have verified d.flight == nil.
func (d *daemonReleases) startRefreshLocked() *daemonReleaseFlight {
	fl := &daemonReleaseFlight{done: make(chan struct{})}
	d.flight = fl
	gh := d.github
	go d.runRefresh(fl, gh)
	return fl
}

func (d *daemonReleases) runRefresh(fl *daemonReleaseFlight, gh selfupdate.GitHub) {
	completed := false
	defer func() {
		if !completed {
			d.mu.Lock()
			if d.flight == fl {
				d.flight = nil
			}
			d.mu.Unlock()
			fl.err = errors.New("daemon release refresh aborted")
		}
		close(fl.done)
	}()

	fetchCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rel, err := gh.LatestRelease(fetchCtx)

	d.mu.Lock()
	now := d.nowTimeLocked()
	if err != nil && !d.fetched.IsZero() && d.err == nil {
		// Keep the last good answer through a GitHub hiccup; try again sooner.
		d.fetched = now.Add(daemonReleaseErrorTTL - daemonReleaseTTL)
		fl.rel, fl.err = d.rel, nil
	} else {
		d.rel, d.err, d.fetched = rel, err, now
		fl.rel, fl.err = rel, err
	}
	if d.flight == fl {
		d.flight = nil
	}
	completed = true
	d.mu.Unlock()
}

// cached is the last good answer without waiting; a stale or missing one starts a refresh in
// the background (device lists never wait on GitHub).
func (d *daemonReleases) cached() (selfupdate.GitHubRelease, bool) {
	d.mu.Lock()
	rel, err, fetched := d.rel, d.err, d.fetched
	if !d.isFreshLocked() && d.flight == nil {
		d.startRefreshLocked()
	}
	d.mu.Unlock()
	return rel, !fetched.IsZero() && err == nil && rel.TagName != ""
}

func (d *daemonReleases) latest(ctx context.Context) (selfupdate.GitHubRelease, error) {
	d.mu.Lock()
	if d.isFreshLocked() {
		rel, err := d.rel, d.err
		d.mu.Unlock()
		return rel, err
	}
	if ctx.Err() != nil {
		d.mu.Unlock()
		return selfupdate.GitHubRelease{}, ctx.Err()
	}
	fl := d.flight
	if fl == nil {
		fl = d.startRefreshLocked()
	}
	d.mu.Unlock()

	select {
	case <-fl.done:
		return fl.rel, fl.err
	case <-ctx.Done():
		return selfupdate.GitHubRelease{}, ctx.Err()
	}
}

// daemonRelease is this server's answer for one OS and CPU.
func (s *Server) daemonRelease(ctx context.Context, base, goos, goarch string) (selfupdate.Release, error) {
	if s.cfg.DownloadsDir != "" {
		if rel, ok := selfupdate.FromDir(filepath.Join(s.cfg.DownloadsDir, "daemon"), base+"/downloads/daemon", goos, goarch); ok {
			return rel, nil
		}
	}
	if s.daemonReleases == nil {
		return selfupdate.Release{}, errors.New("release checks are off")
	}
	// The singleflight refresh runs on context.Background(), so a caller that hangs up returns
	// promptly without cancelling (or uncaching) the GitHub fetch.
	gh, err := s.daemonReleases.latest(ctx)
	if err != nil {
		return selfupdate.Release{}, err
	}
	return gh.For(goos, goarch), nil
}

// knownDaemonVersion is the latest daemon version this server knows for an OS and CPU, without
// waiting: its own build, else the cached GitHub release ("" until the first fetch lands).
func (s *Server) knownDaemonVersion(goos, goarch string) string {
	if s.cfg.DownloadsDir != "" {
		if rel, ok := selfupdate.FromDir(filepath.Join(s.cfg.DownloadsDir, "daemon"), "", goos, goarch); ok {
			return rel.Version
		}
	}
	if s.daemonReleases == nil {
		return ""
	}
	if gh, ok := s.daemonReleases.cached(); ok {
		return gh.For(goos, goarch).Version
	}
	return ""
}

// GET /api/daemon/release?os=darwin&arch=arm64 (public; daemons ask before they have a session).
func (s *Server) handleDaemonRelease(w http.ResponseWriter, r *http.Request) {
	goos, goarch := strings.TrimSpace(r.URL.Query().Get("os")), strings.TrimSpace(r.URL.Query().Get("arch"))
	if !selfupdate.SupportedPlatform(goos, goarch) {
		writeError(w, http.StatusBadRequest, "validation_error", "os must be darwin or linux and arch arm64 or amd64")
		return
	}
	rel, err := s.daemonRelease(r.Context(), s.serverURL(r), goos, goarch)
	if errors.Is(err, selfupdate.ErrNoRelease) {
		writeJSON(w, http.StatusOK, selfupdate.Release{Source: "github", Message: "no release is published yet"})
		return
	}
	if err != nil {
		// 503: daemons then ask GitHub themselves.
		writeError(w, http.StatusServiceUnavailable, "release_check_failed", err.Error())
		return
	}
	s.setOriginCacheHeaders(w, "public, max-age=300")
	writeJSON(w, http.StatusOK, rel)
}

// ── per-device update state ──────────────────────────────────────────────────

// deviceUpdate is the last update.status a device's daemon reported.
type deviceUpdate struct {
	State    string
	Mode     string
	Current  string
	Latest   string
	Version  string
	Message  string
	At       time.Time
	Received time.Time
}

type deviceUpdates struct {
	mu sync.Mutex
	m  map[string]deviceUpdate
}

func (d *deviceUpdates) put(nodeID string, u deviceUpdate) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.m == nil {
		d.m = map[string]deviceUpdate{}
	}
	d.m[nodeID] = u
}

func (d *deviceUpdates) get(nodeID string) (deviceUpdate, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	u, ok := d.m[nodeID]
	return u, ok
}

func eventString(data map[string]any, k string) string {
	v, _ := data[k].(string)
	return strings.TrimSpace(v)
}

// recordUpdateStatus keeps a daemon's update.status and tells the device's viewers.
func (s *Server) recordUpdateStatus(id node.NodeIdentity, data map[string]any) {
	if strings.TrimSpace(id.NodeID) == "" {
		return
	}
	u := deviceUpdate{
		State: eventString(data, "state"), Mode: eventString(data, "mode"), Current: eventString(data, "current"),
		Latest: eventString(data, "latest"), Version: eventString(data, "version"), Message: clip(eventString(data, "message"), 300),
		Received: time.Now().UTC(),
	}
	if t, err := time.Parse(time.RFC3339Nano, eventString(data, "at")); err == nil {
		u.At = t.UTC()
	}
	s.deviceUpdates.put(id.NodeID, u)
	s.broadcastNodeStatus(id.NodeID)
}

// broadcastNodeStatus re-sends a connected node's node.status so device lists refresh (the
// event scoper limits a personal device's events to its owner).
func (s *Server) broadcastNodeStatus(nodeID string) {
	if s.realtimeHub == nil || s.nodeHub == nil {
		return
	}
	rt, ok := s.nodeHub.GetNode(nodeID)
	if !ok {
		return
	}
	info := rt.Info()
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type: "node.status", NodeID: info.ID, Status: string(info.Status), Node: &info,
	})
}

// pairedDeviceUpdate is the update part of a PairedDevice (packages/core/protocol/machines.ts).
type pairedDeviceUpdate struct {
	// Mode: auto | desktop | off | managed | dev | terminal (see RegisterPayload.UpdateMode).
	Mode string `json:"mode,omitempty"`
	// State: the daemon's last report (checking | downloading | up_to_date | available |
	// installed | updated | failed | rolled_back | disabled), or "available" when the server
	// knows a newer version and the daemon has not said anything.
	State   string `json:"state,omitempty"`
	Latest  string `json:"latest,omitempty"`
	Version string `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
	At      string `json:"at,omitempty"`
	// CanUpdate: the device is online and updates itself, so "Update now" works.
	CanUpdate bool `json:"canUpdate,omitempty"`
}

// deviceVersionFields fills a device row's version and update state.
func (s *Server) deviceVersionFields(out *pairedDevice, n db.PairedDeviceRow, info *protocol.NodeInfo) {
	out.Version = strings.TrimSpace(n.Version)
	if info != nil && strings.TrimSpace(info.Version) != "" {
		out.Version = strings.TrimSpace(info.Version)
	}
	upd := pairedDeviceUpdate{}
	if info != nil {
		upd.Mode = info.UpdateMode
	}
	if u, ok := s.deviceUpdates.get(n.NodeID); ok && out.Online && (u.Current == "" || selfupdate.Same(u.Current, out.Version)) {
		upd.State, upd.Latest, upd.Version, upd.Message = u.State, u.Latest, u.Version, u.Message
		if upd.Mode == "" {
			upd.Mode = u.Mode
		}
		if !u.At.IsZero() {
			upd.At = u.At.Format(time.RFC3339Nano)
		}
	}
	if upd.Latest == "" && out.Version != "" && selfupdate.IsRelease(out.Version) && n.OS != "" {
		upd.Latest = s.knownDaemonVersion(n.OS, n.Arch)
	}
	if upd.State == "" && upd.Latest != "" && selfupdate.IsNewer(upd.Latest, out.Version) {
		upd.State = "available"
	}
	upd.CanUpdate = out.Online && upd.Mode == "auto"
	if upd != (pairedDeviceUpdate{}) {
		out.Update = &upd
	}
}

// POST /api/devices/{nodeId}/update: ask the device to check for a new version now and install
// it (it restarts on it once no agent is running). Owner or admin only, like rename and revoke.
func (s *Server) handleDeviceUpdate(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	n, ok := s.loadManagedDevice(w, r, caller)
	if !ok {
		return
	}
	if n.Kind == "ssh" || n.RevokedAt != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "this device has no daemon to update")
		return
	}
	if s.nodeHub == nil {
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", "the device is offline")
		return
	}
	rt, online := s.nodeHub.GetNode(n.NodeID)
	remote, isRemote := rt.(*node.RemoteDaemonNode)
	if !online || !isRemote {
		writeError(w, http.StatusConflict, "node_unavailable", "The device is offline. It checks for updates by itself once it is back.")
		return
	}
	info := remote.Info()
	if info.UpdateMode != "auto" {
		msg := "This device's daemon is too old to update itself. Install the new version on it: curl -fsSL " + strings.TrimRight(s.serverURL(r), "/") + "/install.sh | sh"
		switch info.UpdateMode {
		case "desktop":
			msg = "The desktop app on that computer updates it."
		case "off":
			msg = "Updates are turned off on that computer (TON618_DAEMON_AUTO_UPDATE=0). Run `ton618-daemon update` there."
		case "managed":
			msg = "Its daemon was installed by a package manager; update it there."
		case "dev":
			msg = "It runs a development build."
		case "terminal":
			msg = "It runs in a terminal. Run `ton618-daemon update` there, or pair it again to install the background service."
		}
		writeError(w, http.StatusConflict, "update_unsupported", msg)
		return
	}
	who := caller.UserID
	if who == "" {
		who = string(caller.Kind)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	resp, err := remote.Call(ctx, node.FrameUpdateCheck, node.UpdateCheckPayload{RequestedBy: who})
	if err != nil {
		writeError(w, http.StatusBadGateway, "update_failed", "The device did not answer: "+err.Error())
		return
	}
	var res node.UpdateCheckResultPayload
	_ = json.Unmarshal(resp.Payload, &res)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: n.WorkspaceID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "node.update", Resource: "node:" + n.NodeID, Outcome: map[bool]string{true: "allowed", false: "refused"}[res.Accepted],
		Detail: map[string]any{"version": info.Version, "state": res.State},
	})
	if !res.Accepted {
		writeError(w, http.StatusConflict, "update_unsupported", firstNonEmptyString(res.Message, "the device does not update itself"))
		return
	}
	if res.State != "" {
		prev, _ := s.deviceUpdates.get(n.NodeID)
		prev.State, prev.Current, prev.Mode, prev.Received = res.State, info.Version, info.UpdateMode, time.Now().UTC()
		if res.Version != "" {
			prev.Version = res.Version
		}
		prev.Message = res.Message
		s.deviceUpdates.put(n.NodeID, prev)
	}
	row, err := s.db.GetPairedDevice(r.Context(), n.NodeID)
	if err != nil {
		row = n
	}
	writeJSON(w, http.StatusAccepted, s.pairedDeviceWithOwner(r.Context(), row))
}
