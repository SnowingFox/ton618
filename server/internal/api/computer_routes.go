package api

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func (s *Server) localPlan(ws, user, nodeID string) bool {
	// The OSS client is for a locally hosted app. A paired daemon is not consent
	// for a remotely hosted service to act as an OpenAI client.
	return s.cfg.AuthMode == "local" && user != "" && user == s.userID && ws == s.workspaceID && nodeID == db.DefaultLocalNodeID
}

func (s *Server) ownComputer(n protocol.NodeInfo, ws, user string) bool {
	if n.ID == "" || user == "" || n.RevokedAt != "" || n.WorkspaceID != ws || n.OwnerUserID != user || n.Access != "personal" {
		return false
	}
	if n.Embedded {
		return n.Kind == "embedded" && s.localPlan(ws, user, n.ID)
	}
	return n.Kind == "device"
}

func (s *Server) computer(ctx context.Context, ws, user, id string) (node.NodeRuntime, subscriptions.ComputerCLI, error) {
	var cli subscriptions.ComputerCLI
	unavailable := errors.New("Choose your own online computer in Settings > Models.")
	if s.db == nil || id == "" {
		return nil, cli, unavailable
	}
	n, err := s.db.GetNode(ctx, id)
	if err != nil || !s.ownComputer(n, ws, user) {
		return nil, cli, unavailable
	}
	rt, ok := s.resolveNodeRuntime(id)
	if !ok || rt == nil || rt.Info().ID != id || rt.Info().Embedded != n.Embedded {
		return nil, cli, unavailable
	}
	cli.Target, err = rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal, NodeID: id})
	if err != nil || cli.Target == nil {
		return nil, cli, unavailable
	}
	return rt, cli, nil
}

type computerConnection struct {
	db.ComputerSubscription
	Background bool
	PlanModels []subscriptions.PlanModel
}

func (s *Server) computerConnections(ctx context.Context, ws, user, nodeID string) []computerConnection {
	if s.db == nil || user == "" {
		return nil
	}
	var out []computerConnection
	if (nodeID == "" || nodeID == db.DefaultLocalNodeID) && s.localPlan(ws, user, db.DefaultLocalNodeID) {
		if p, err := subscriptions.LocalChatGPT(); err == nil {
			if status, err := p.Status(ctx); err == nil && status.Connected {
				out = append(out, computerConnection{ComputerSubscription: db.ComputerSubscription{NodeID: db.DefaultLocalNodeID, Provider: "chatgpt"}, Background: status.Background, PlanModels: status.Models})
			}
		}
	}
	rows, _ := s.db.ComputerSubscriptions(ctx, ws, user, nodeID)
	for _, row := range rows {
		out = append(out, computerConnection{ComputerSubscription: row})
	}
	return out
}

func (c computerConnection) catalog() []protocol.ModelCatalogEntry {
	id := protocol.ComputerRoute(c.Provider, c.NodeID)
	var models []protocol.ModelCatalogEntry
	switch c.Provider {
	case "grok":
		for _, key := range c.Models {
			models = append(models, protocol.ModelCatalogEntry{Key: key, Name: provider.ModelDisplayName(key), Provider: "xai", Maker: "xai", RouteLabel: "Grok · OpenCode", ProviderModelID: key})
		}
	case "chatgpt":
		for _, m := range c.PlanModels {
			models = append(models, protocol.ModelCatalogEntry{Key: m.Slug, Name: m.Name, Provider: "openai", Maker: "openai", RouteLabel: "ChatGPT", ProviderModelID: m.Slug})
		}
	}
	for i := range models {
		m := &models[i]
		m.RouteID, m.ID, m.RouteKind = id, id+":"+m.Key, protocol.RouteKindSubscription
		m.Harnesses = []protocol.HarnessID{protocol.ComputerHarness(c.Provider)}
		if m.Efforts == nil {
			m.Efforts = []protocol.EffortLevel{}
		}
		if m.ProviderModelID == "" {
			m.ProviderModelID = m.Key
		}
	}
	return models
}

func (s *Server) computerModels(ctx context.Context, ws, user, nodeID string) []protocol.ModelCatalogEntry {
	var models []protocol.ModelCatalogEntry
	for _, c := range s.computerConnections(ctx, ws, user, nodeID) {
		models = append(models, c.catalog()...)
	}
	return models
}

// A fresh, per-launch check, independent of picker caches. A permit is never
// serialized or stored on a thread. Auxiliary launches without one fail closed.
func (s *Server) authorizeComputer(ctx context.Context, in turn.RoutePreflightInput, kind, nodeID string) *turn.RouteError {
	fail := func(msg string) *turn.RouteError {
		return &turn.RouteError{Code: turn.ErrorCodeSubscriptionNotConnected, Message: msg}
	}
	if !in.TargetIsLocal || nodeID == "" || nodeID != in.NodeID || in.LaunchMeta == nil || in.Harness != protocol.ComputerHarness(kind) {
		return fail("This subscription runs only on the computer where you connected it. Choose that computer or another model.")
	}
	if in.ActorID == "" || in.UserID != in.ActorID {
		return fail("This subscription only runs for the person who connected it. Choose your own model.")
	}
	_, cli, err := s.computer(ctx, in.WorkspaceID, in.UserID, nodeID)
	if err != nil {
		return fail(err.Error())
	}
	for _, c := range s.computerConnections(ctx, in.WorkspaceID, in.UserID, nodeID) {
		if c.Provider != kind {
			continue
		}
		m, found, mm := provider.CheckCatalog(c.catalog(), in.Harness, protocol.ComputerRoute(kind, nodeID), in.ModelKey)
		if !found || !mm.OK() {
			return fail("This model isn’t available on this subscription. Choose another model.")
		}
		permit := &harness.ComputerPermit{}
		switch kind {
		case "chatgpt":
			if in.Background && !c.Background {
				return fail(subscriptions.ErrBackground.Error())
			}
			p, err := subscriptions.LocalChatGPT()
			if err != nil {
				return fail(err.Error())
			}
			model, background := m.ProviderModelID, in.Background
			ws, user := in.WorkspaceID, in.UserID
			permit.ChatGPT = func(ctx context.Context) (string, error) {
				access, err := p.Access(ctx, background, model)
				if errors.Is(err, subscriptions.ErrChatGPTSignInRequired) {
					s.afterSubscriptionConnectChange(ws, user, "chatgpt")
				}
				return access, err
			}
		case "grok":
			if err := cli.CheckGrok(ctx, c.OpenCodeAccountID); err != nil {
				return fail(err.Error())
			}
		default:
			return fail("Unknown subscription.")
		}
		in.LaunchMeta.ProviderModelID = strings.TrimSpace(m.ProviderModelID)
		in.LaunchMeta.Computer = permit
		return nil
	}
	return fail("This computer is no longer connected. Reconnect in Settings > Models.")
}
