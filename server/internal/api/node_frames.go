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
		return s.brokerCredential(id, req)

	case node.FrameGitIdentity:
		var req node.GitIdentityRequestPayload
		if err := json.Unmarshal(f.Payload, &req); err != nil {
			return nil, fmt.Errorf("invalid node.git_identity payload: %w", err)
		}
		return s.brokerGitIdentity(id, req), nil
	}
	return nil, fmt.Errorf("unsupported node frame %q", f.Type)
}

// brokerCredential maps a git credential request from a machine onto the grants broker:
// connector github, resource repo:<owner>/<name>, action write (git push), principals the
// requesting thread (when known), the machine and the workspace.
func (s *Server) brokerCredential(id node.NodeIdentity, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
	host := strings.ToLower(strings.TrimSpace(req.Host))
	if host != "github.com" && host != "www.github.com" {
		return node.CredentialResultPayload{}, fmt.Errorf("no connector for %s", req.Host)
	}
	if p := strings.TrimSpace(req.Protocol); p != "" && p != "https" {
		return node.CredentialResultPayload{}, fmt.Errorf("unsupported protocol %q", req.Protocol)
	}
	repo := node.RepoFromCredentialPath(req.Path)
	if repo == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("git credential request for %s has no repository path (set credential.useHttpPath)", req.Host)
	}

	var principals []grants.PrincipalRef
	if t := strings.TrimSpace(req.ThreadID); t != "" {
		principals = append(principals, grants.PrincipalRef{Type: "thread", ID: t})
	}
	if id.MachineID != "" {
		principals = append(principals, grants.PrincipalRef{Type: "machine", ID: id.MachineID})
	}
	workspaceID := id.WorkspaceID
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	principals = append(principals, grants.PrincipalRef{Type: "workspace", ID: workspaceID})

	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		purpose = grants.PurposeGitCredential
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	breq := grants.Request{
		WorkspaceID: workspaceID,
		Connector:   grants.ConnectorGitHub,
		Resource:    "repo:" + repo,
		Action:      grants.ActionWrite,
		Principals:  principals,
		Purpose:     purpose,
	}
	if strings.TrimSpace(req.Action) == string(grants.ActionRead) {
		breq.Action = grants.ActionRead
	}
	cred, err := s.grants.Credential(ctx, breq)
	if errors.Is(err, grants.ErrDenied) && breq.Action == grants.ActionWrite {
		// A read-only grant still lets the machine clone and fetch.
		breq.Action = grants.ActionRead
		cred, err = s.grants.Credential(ctx, breq)
	}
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
	var principals []grants.PrincipalRef
	if t := strings.TrimSpace(req.ThreadID); t != "" {
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalThread, ID: t})
	}
	if id.MachineID != "" {
		principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalMachine, ID: id.MachineID})
	}
	principals = append(principals, grants.PrincipalRef{Type: grants.PrincipalWorkspace, ID: workspaceID})
	resource := ""
	if repo := node.RepoFromCredentialPath(req.Repo); repo != "" {
		resource = "repo:" + repo
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ident, err := s.grants.Identity(ctx, grants.IdentityRequest{WorkspaceID: workspaceID, Principals: principals, Resource: resource})
	if err != nil {
		return node.GitIdentityPayload{Reason: err.Error()}
	}
	return node.GitIdentityPayload{Name: ident.Name, Email: ident.Email, Login: ident.Login, ID: ident.ID, Source: ident.Source}
}
