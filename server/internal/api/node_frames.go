package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

const maxMetricsHistory = 120

// metricsCache keeps the latest node.metrics sample per machine/node plus a bounded recent
// history per machine so live sparklines populate immediately without waiting for telemetry
// DB flushes (and still work when the telemetry DB is disabled).
type metricsCache struct {
	mu               sync.RWMutex
	byMachine        map[string]telemetry.MetricSample
	historyByMachine map[string][]telemetry.MetricSample
	byNode           map[string]telemetry.MetricSample
}

func newMetricsCache() *metricsCache {
	return &metricsCache{
		byMachine:        map[string]telemetry.MetricSample{},
		historyByMachine: map[string][]telemetry.MetricSample{},
		byNode:           map[string]telemetry.MetricSample{},
	}
}

func (c *metricsCache) put(m telemetry.MetricSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.MachineID != "" {
		c.byMachine[m.MachineID] = m
		hist := append(c.historyByMachine[m.MachineID], m)
		if len(hist) > maxMetricsHistory {
			hist = append([]telemetry.MetricSample(nil), hist[len(hist)-maxMetricsHistory:]...)
		}
		c.historyByMachine[m.MachineID] = hist
	}
	if m.NodeID != "" {
		c.byNode[m.NodeID] = m
	}
}

func (c *metricsCache) recentMachine(machineID string, since time.Time) []telemetry.MetricSample {
	c.mu.RLock()
	defer c.mu.RUnlock()
	hist := c.historyByMachine[machineID]
	if len(hist) == 0 {
		return nil
	}
	out := make([]telemetry.MetricSample, 0, len(hist))
	for _, s := range hist {
		if !since.IsZero() && s.Time.Before(since) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// mergeMetricSamples combines persisted telemetry rows with recent in-memory samples so
// live charts never wait on DB batch flushes or miss samples when telemetry storage is off.
// When both contain a sample within the same second, the persisted row wins unless a cached
// sample is strictly newer than the last persisted timestamp.
func mergeMetricSamples(dbSamples, cached []telemetry.MetricSample) []telemetry.MetricSample {
	if len(cached) == 0 {
		if dbSamples == nil {
			return []telemetry.MetricSample{}
		}
		return dbSamples
	}
	if len(dbSamples) == 0 {
		out := append([]telemetry.MetricSample(nil), cached...)
		sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
		return out
	}
	out := make([]telemetry.MetricSample, 0, len(dbSamples)+len(cached))
	seenSec := make(map[int64]struct{}, len(dbSamples)+len(cached))
	for _, s := range dbSamples {
		out = append(out, s)
		seenSec[s.Time.Unix()] = struct{}{}
	}
	for _, s := range cached {
		sec := s.Time.Unix()
		if _, exists := seenSec[sec]; exists {
			continue
		}
		seenSec[sec] = struct{}{}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

// LatestMetrics returns the most recent resource sample a machine's daemon reported (for
// MachineDetail and the admin views). ok is false when none arrived since server start.
func (s *Server) LatestMetrics(machineID string) (telemetry.MetricSample, bool) {
	s.metrics.mu.RLock()
	defer s.metrics.mu.RUnlock()
	m, ok := s.metrics.byMachine[machineID]
	return m, ok
}

// RecentMetrics returns recent in-memory samples for a machine at or after since.
func (s *Server) RecentMetrics(machineID string, since time.Time) []telemetry.MetricSample {
	return s.metrics.recentMachine(machineID, since)
}

// LatestNodeMetrics returns the most recent sample from any node (machines, devices, pools).
func (s *Server) LatestNodeMetrics(nodeID string) (telemetry.MetricSample, bool) {
	s.metrics.mu.RLock()
	defer s.metrics.mu.RUnlock()
	m, ok := s.metrics.byNode[nodeID]
	return m, ok
}

// HandleNodeFrame is the node.NodeFrameHandler for unsolicited daemon frames (installed with
// nodeHub.SetFrameHandler). node.metrics and node.event go to telemetry; node.credential
// asks the grants broker for a git credential scoped to the requesting machine.
func (s *Server) HandleNodeFrame(id node.NodeIdentity, f node.Frame) (any, error) {
	s.renewConnectedNodeToken(id)
	switch f.Type {
	case node.FrameNodeMetrics:
		var m node.MetricsPayload
		if err := json.Unmarshal(f.Payload, &m); err != nil {
			return nil, fmt.Errorf("invalid node.metrics payload: %w", err)
		}
		sample := telemetry.MetricSample{
			Time:           parseFrameTime(m.TS),
			MachineID:      id.MachineID,
			NodeID:         id.NodeID,
			CPUPercent:     m.CPUPercent,
			MemUsedBytes:   m.MemUsedBytes,
			MemLimitBytes:  m.MemLimitBytes,
			DiskUsedBytes:  m.DiskUsedBytes,
			DiskTotalBytes: m.DiskTotalBytes,
			Processes:      m.Processes,
			OOMKills:       m.OOMKills,
			NetRxBytes:     m.NetRxBytes,
			NetTxBytes:     m.NetTxBytes,
		}
		s.metrics.put(sample)
		s.telemetry.Metric(sample)
		return nil, nil

	case node.FrameNodeEvent:
		var ev node.NodeEventPayload
		if err := json.Unmarshal(f.Payload, &ev); err != nil {
			return nil, fmt.Errorf("invalid node.event payload: %w", err)
		}
		typ := strings.TrimSpace(ev.Type)
		if typ == "" {
			return nil, errors.New("node.event without type")
		}
		data := map[string]any{"nodeId": id.NodeID, "nodeKind": id.Kind}
		for k, v := range ev.Data {
			data[k] = v
		}
		if id.Generation != 0 {
			data["generation"] = id.Generation
		}
		if typ == "update.status" {
			s.recordUpdateStatus(id, ev.Data)
		}
		severity := "info"
		if strings.Contains(typ, "oom") || strings.Contains(typ, "error") || strings.Contains(typ, "fail") {
			severity = "warn"
		}
		s.telemetry.Event(telemetry.Event{
			ID:          uuid.NewString(),
			Type:        "daemon." + typ,
			Source:      "daemon",
			Time:        time.Now().UTC(),
			WorkspaceID: id.WorkspaceID,
			MachineID:   id.MachineID,
			Severity:    severity,
			Data:        data,
		})
		return nil, nil

	case node.FrameCredential:
		var req node.CredentialRequestPayload
		if err := json.Unmarshal(f.Payload, &req); err != nil {
			return nil, fmt.Errorf("invalid node.credential payload: %w", err)
		}
		if err := s.credentialFramesAllowed(id); err != nil {
			return nil, err
		}
		return s.brokerCredential(id, req)

	case node.FrameGitIdentity:
		var req node.GitIdentityRequestPayload
		if err := json.Unmarshal(f.Payload, &req); err != nil {
			return nil, fmt.Errorf("invalid node.git_identity payload: %w", err)
		}
		if err := s.credentialFramesAllowed(id); err != nil {
			return node.GitIdentityPayload{Reason: err.Error()}, nil
		}
		return s.brokerGitIdentity(id, req), nil
	}
	return nil, fmt.Errorf("unsupported node frame %q", f.Type)
}

// nodeTokenRenewEvery is how often a connected device's token expiry is pushed forward.
const nodeTokenRenewEvery = time.Hour

// renewConnectedNodeToken keeps a connected device or pool host's token alive (TON-123: node
// tokens expire after NodeTokenIdleTTL without use, and a daemon that stays connected only
// authenticates once). Throttled per node; best effort, off the frame path.
func (s *Server) renewConnectedNodeToken(id node.NodeIdentity) {
	if s.db == nil || (id.Kind != "device" && id.Kind != "pool") || strings.TrimSpace(id.NodeID) == "" {
		return
	}
	now := time.Now()
	s.nodeRenewMu.Lock()
	if s.nodeRenewed == nil {
		s.nodeRenewed = map[string]time.Time{}
	}
	if last, ok := s.nodeRenewed[id.NodeID]; ok && now.Sub(last) < nodeTokenRenewEvery {
		s.nodeRenewMu.Unlock()
		return
	}
	s.nodeRenewed[id.NodeID] = now
	s.nodeRenewMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.db.RenewNodeTokens(ctx, id.NodeID, now)
	}()
}

// errNoNodeCredentials: the node is not a cloud machine, so the server brokers no GitHub
// credentials for it (TON-123). Paired devices and pool hosts use their owner's own git and
// gh login; clones on devices get a one-repo read token from the server-side checkout instead.
var errNoNodeCredentials = errors.New("this node does not receive credentials from the server; only cloud machines do")

// credentialFramesAllowed reports whether a node may ask for credentials at all (TON-123):
// only cloud machines (node tokens bound to a machine id and generation), whose daemon runs the
// credential helper. Paired devices, pool hosts and plain daemons are refused, so a device
// can never name a teammate's thread to borrow their GitHub token, and a removed member's
// device mints nothing even before its token is revoked.
func (s *Server) credentialFramesAllowed(id node.NodeIdentity) error {
	if (id.Kind == "machine" || id.Kind == "sandbox") && strings.TrimSpace(id.MachineID) != "" {
		return nil
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: id.WorkspaceID, ActorKind: "node", ActorID: id.NodeID,
		Action: "node.credential", Resource: "node:" + id.NodeID, Outcome: "denied",
		Detail: map[string]any{"kind": id.Kind, "reason": "not a cloud machine"},
	})
	return errNoNodeCredentials
}

// credentialThread returns the thread id a machine's credential request may act for: the one
// the daemon names only when the server knows that thread runs on this very machine (its
// workspace, and its target is the machine's target). For a cloud sandbox, both the owning main
// thread and its read-only side threads (TON-217) resolve to the main thread; anything else is
// dropped, so a credential is never minted for a thread the requesting machine does not run (TON-123).
func (s *Server) credentialThread(ctx context.Context, id node.NodeIdentity, workspaceID, threadID string) string {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" || s.db == nil || strings.TrimSpace(id.MachineID) == "" {
		return ""
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil || th.WorkspaceID != workspaceID {
		return ""
	}
	if id.Kind == "sandbox" {
		// A cloud sandbox acts only for the running main thread it serves and that main thread's side threads.
		sb, err := s.db.GetCloudSandbox(ctx, id.MachineID)
		if err != nil || sb.WorkspaceID != workspaceID || sb.Kind != string(protocol.CloudSandboxKindThread) || sb.ThreadID == "" || sb.State != protocol.CloudSandboxRunning {
			return ""
		}
		if sb.ThreadID == th.ID {
			return th.ID
		}
		if strings.TrimSpace(th.ParentThreadID) != "" {
			if parent, ok := s.sideThreadParent(ctx, th); ok && parent.ID == sb.ThreadID {
				return parent.ID
			}
		}
		return ""
	}
	m, err := s.db.GetMachine(ctx, id.MachineID)
	if err != nil || m.WorkspaceID != workspaceID || strings.TrimSpace(m.TargetID) == "" || th.TargetID != m.TargetID {
		return ""
	}
	return th.ID
}

// isSideThreadRequest reports whether threadID names a side thread (strictly read-only, TON-163/TON-217).
func (s *Server) isSideThreadRequest(ctx context.Context, workspaceID, threadID string) bool {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" || s.db == nil {
		return false
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil || th.WorkspaceID != workspaceID {
		return false
	}
	return strings.TrimSpace(th.ParentThreadID) != ""
}

// brokerCredential maps a git credential request from a machine onto the grants broker:
// connector github, resource repo:<owner>/<name>, action write (git push), principals the
// requesting thread (only one the server knows runs on this machine), the machine and the
// workspace. Side threads are strictly read-only and never receive write/push credentials.
func (s *Server) brokerCredential(id node.NodeIdentity, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
	host := strings.ToLower(strings.TrimSpace(req.Host))
	if host != "github.com" && host != "www.github.com" {
		// TON-230: GitLab.com and self-hosted GitLab-compatible hosts use the project creator's
		// sealed token, strictly pinned to the requesting sandbox/machine thread's project repo.
		return s.brokerNonGitHubCredential(id, req)
	}
	if p := strings.TrimSpace(req.Protocol); p != "" && p != "https" {
		return node.CredentialResultPayload{}, fmt.Errorf("unsupported protocol %q", req.Protocol)
	}
	repo := node.RepoFromCredentialPath(req.Path)
	if repo == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("git credential request for %s has no repository path (set credential.useHttpPath)", req.Host)
	}

	workspaceID := id.WorkspaceID
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != string(grants.ActionRead) && action != string(grants.ActionWrite) {
		return node.CredentialResultPayload{}, errors.New("unrecognized git operation action; credential requests must specify read or write")
	}
	var (
		principals []grants.PrincipalRef
		sideThread bool
		resource   = "repo:" + repo
	)
	if id.Kind == "sandbox" {
		scope, err := s.resolveSandboxCredentialScope(ctx, id, workspaceID, req.ThreadID, action, true)
		if err != nil {
			return node.CredentialResultPayload{}, err
		}
		reqRes, err := cleanGitHubCredentialRepo(req.Path)
		if err != nil {
			s.auditSandboxCredentialDenied(workspaceID, id, "invalid_repo_path", map[string]any{"host": host, "boundThreadId": scope.ownerThread.ID})
			return node.CredentialResultPayload{}, fmt.Errorf("invalid git credential path for %s: %w", req.Host, err)
		}
		projRes, err := projectGitHubResource(scope.project.RepoURL)
		if err != nil || !strings.EqualFold(reqRes, projRes) {
			s.auditSandboxCredentialDenied(workspaceID, id, "repo_mismatch", map[string]any{
				"host":          host,
				"requested":     reqRes,
				"boundThreadId": scope.ownerThread.ID,
				"projectId":     scope.project.ID,
			})
			return node.CredentialResultPayload{}, fmt.Errorf("credential request for %s/%s does not match this thread's project repository", host, repo)
		}
		resource = reqRes
		sideThread = scope.sideThread
		// Always bind the DB-verified sandbox thread principal (never omit {Type: "thread"}).
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalThread, ID: scope.ownerThread.ID})
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalWorkspace, ID: workspaceID})
	} else {
		sideThread = s.isSideThreadRequest(ctx, workspaceID, req.ThreadID)
		if sideThread && action != string(grants.ActionRead) {
			return node.CredentialResultPayload{}, errors.New("side threads are read-only and cannot receive write credentials")
		}
		if t := s.credentialThread(ctx, id, workspaceID, req.ThreadID); t != "" {
			principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalThread, ID: t})
		} else if sideThread {
			return node.CredentialResultPayload{}, errors.New("side thread does not belong to this node")
		}
		if id.MachineID != "" && id.Kind == "machine" {
			principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalMachine, ID: id.MachineID})
		}
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalWorkspace, ID: workspaceID})
	}

	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		purpose = grants.PurposeGitCredential
	}
	breq := grants.Request{
		WorkspaceID: workspaceID,
		Connector:   grants.ConnectorGitHub,
		Resource:    resource,
		Action:      grants.ActionWrite,
		Principals:  principals,
		Purpose:     purpose,
	}
	if sideThread || action == string(grants.ActionRead) {
		breq.Action = grants.ActionRead
	}
	cred, err := s.grants.Credential(ctx, breq)
	if err != nil {
		return node.CredentialResultPayload{}, err
	}
	out := node.CredentialResultPayload{Username: cred.Username, Password: cred.Secret}
	if out.Username == "" {
		out.Username = "x-access-token"
	}
	if cred.ExpiresAt != nil {
		out.ExpiresAt = cred.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}

func parseFrameTime(ts string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ts)); err == nil {
		return t.UTC()
	}
	return time.Now().UTC()
}

// brokerGitIdentity answers node.git_identity: the GitHub account the machine's commits are
// attributed to (the thread creator's sign-in, else the account the broker pushes with). No
// identity is an empty answer with a reason, not an error: the daemon then leaves git alone.
func (s *Server) brokerGitIdentity(id node.NodeIdentity, req node.GitIdentityRequestPayload) node.GitIdentityPayload {
	workspaceID := id.WorkspaceID
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var principals []grants.PrincipalRef
	if id.Kind == "sandbox" {
		scope, err := s.resolveSandboxCredentialScope(ctx, id, workspaceID, req.ThreadID, "", false)
		if err != nil {
			return node.GitIdentityPayload{Reason: err.Error()}
		}
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalThread, ID: scope.ownerThread.ID})
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalWorkspace, ID: workspaceID})
	} else {
		if t := s.credentialThread(ctx, id, workspaceID, req.ThreadID); t != "" {
			principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalThread, ID: t})
		}
		if id.MachineID != "" {
			principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalMachine, ID: id.MachineID})
		}
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalWorkspace, ID: workspaceID})
	}
	resource := ""
	if repo := node.RepoFromCredentialPath(req.Repo); repo != "" {
		resource = "repo:" + repo
	}
	ident, err := s.grants.Identity(ctx, grants.IdentityRequest{WorkspaceID: workspaceID, Principals: principals, Resource: resource})
	if err != nil {
		return node.GitIdentityPayload{Reason: err.Error()}
	}
	return node.GitIdentityPayload{Name: ident.Name, Email: ident.Email, Login: ident.Login, ID: ident.ID, Source: ident.Source}
}
