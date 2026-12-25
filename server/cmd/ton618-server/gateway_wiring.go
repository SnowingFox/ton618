package main

import (
	"context"
	"errors"
	"log"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// modelSources lists the model catalog sources. The built-in Official catalog
// (official/<maker>/<model>, billed to workspace credits) is left out on a server with
// TON618_OFFICIAL_ROUTES=off, so no client ever sees an Official provider there (TON-200).
func modelSources(cfg config.Config, byok provider.ProviderConfigLister, official provider.Source) []provider.Source {
	sources := []provider.Source{
		provider.NewMagpieSource(cfg.MagpieURL),
		provider.NewClaudeSource(),
		provider.NewCodexSource(),
		provider.NewOpenCodeSource(),
		provider.NewBYOKSource(byok, db.DefaultWorkspaceID),
	}
	if !cfg.OfficialRoutesOff {
		sources = append(sources, official)
	}
	return sources
}

func setupGatewayRelay(
	cfg config.Config,
	store *db.DB,
	nodeHub *node.NodeHub,
	aggregator *provider.Aggregator,
	authSvc *auth.Service,
	serverBaseURL string,
) *gateway.Relay {
	return gateway.NewRelay(gateway.Config{
		NodeHub:      nodeHub,
		Aggregator:   aggregator,
		MagpieURL:    cfg.MagpieURL,
		RelayBaseURL: serverBaseURL + "/gateway",
		Auth:         authSvc,
		LocalMode:    cfg.AuthMode != "jwt",
		NodeOwnerLookup: func(nodeID string) (gateway.NodeOwnerInfo, bool) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			n, err := store.GetNode(ctx, nodeID)
			if err != nil || n.RevokedAt != "" {
				return gateway.NodeOwnerInfo{}, false
			}
			return gateway.NodeOwnerInfo{
				WorkspaceID: n.WorkspaceID,
				OwnerUserID: n.OwnerUserID,
				Access:      n.Access,
				Embedded:    n.Embedded,
			}, true
		},
	})
}

func setupModelGateway(
	cfg config.Config,
	store *db.DB,
	authSvc *auth.Service,
	kvStore kv.Store,
	billingLedger *billing.Ledger,
	sink telemetry.Sink,
	gatewayRelay *gateway.Relay,
	officialSource *provider.OfficialSource,
	coordinatorRef *atomic.Pointer[turn.Coordinator],
	apiServerRef *atomic.Pointer[api.Server],
	logger *log.Logger,
) *gateway.ModelGateway {
	officialUpstreamURL, officialUpstreamKey := cfg.OfficialUpstream()
	officialRouting := gateway.OfficialRouting{
		Default: gateway.OfficialUpstream{URL: officialUpstreamURL, Key: officialUpstreamKey},
		Makers:  map[string]gateway.OfficialUpstream{},
		Aliases: cfg.OfficialGateway.Aliases,
	}
	for maker, u := range cfg.OfficialGateway.Makers {
		officialRouting.Makers[maker] = gateway.OfficialUpstream{URL: u.URL, Key: u.Key}
	}
	modelGateway := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		UpstreamURL: officialUpstreamURL,
		UpstreamKey: officialUpstreamKey,
		Official:    officialRouting,
		OfficialOff: cfg.OfficialRoutesOff,
		Auth:        authSvc,
		Limiter:     auth.NewRateLimiter(kvStore),
		Billing:     billingLedger,
		Telemetry:   sink,
		Relay:       gatewayRelay,
		LocalMode:   cfg.AuthMode != "jwt",
		OnTurnAdmissionDenied: func(threadID, turnID, code, message string) {
			if c := coordinatorRef.Load(); c != nil {
				c.RecordGatewayError(threadID, turnID, code, message)
			}
		},
		OnTurnModelAnswer: func(threadID, turnID string, status int, wait time.Duration) {
			if c := coordinatorRef.Load(); c != nil {
				c.ModelAnswered(threadID, turnID, status, wait)
			}
		},
		RouteResolverForUser: func(ctx context.Context, workspaceID, userID, routeID, modelKey string) (gateway.RouteTarget, error) {
			srv := apiServerRef.Load()
			if srv == nil {
				return gateway.RouteTarget{}, errors.New("server is starting")
			}
			info := srv.ResolveModelRouteForUser(ctx, workspaceID, userID, routeID, modelKey)
			tgt := gateway.RouteTarget{
				Kind: info.RouteKind, BaseURL: info.Meta.BaseURL, APIKey: info.Meta.APIKey,
				Headers: info.Meta.Headers, Provider: info.Meta.Provider, WireAPI: info.Meta.WireAPI,
			}
			if info.RouteKind == protocol.RouteKindBYOK && info.Meta.RouteID != "" {
				if pcfg, err := store.GetProviderConfig(ctx, info.Meta.RouteID); err == nil {
					tgt.OwnerUserID = pcfg.OwnerUserID
					tgt.Scope = pcfg.Scope
				}
			}
			return tgt, nil
		},
		Routes: func(ctx context.Context, workspaceID, routeID, modelKey string) (gateway.RouteTarget, error) {
			srv := apiServerRef.Load()
			if srv == nil {
				return gateway.RouteTarget{}, errors.New("server is starting")
			}
			info := srv.ResolveModelRoute(ctx, workspaceID, routeID, modelKey)
			return gateway.RouteTarget{Kind: info.RouteKind, BaseURL: info.Meta.BaseURL, APIKey: info.Meta.APIKey,
				Headers: info.Meta.Headers, Provider: info.Meta.Provider, WireAPI: info.Meta.WireAPI}, nil
		},
	})
	if og := cfg.OfficialGateway; og.GatewayURL != "" && !cfg.OfficialRoutesOff {
		ownerUser, ownerWS := og.OwnerUserID, og.OwnerWorkspaceID
		modelGateway.SetRemoteOfficial(&gateway.RemoteOfficial{
			URL: og.GatewayURL, Token: og.GatewayToken, PrincipalKey: []byte(og.GatewayPrincipalKey),
			Ledger: billingLedger,
			Tier: func(ctx context.Context, workspaceID, userID string) gatewayapi.Tier {
				return gatewayapi.TierFor(ctx, ownerUser, ownerWS, workspaceID, userID, func(ctx context.Context, ws, u string) bool {
					_, err := store.GetWorkspaceMemberRole(ctx, ws, u)
					return err == nil
				})
			},
		})
		if modelGateway.RemoteOfficialConfigured() {
			logger.Printf("official gateway: served by ton618-gateway at %s (operator supply only)", og.GatewayURL)
			billingLedger.SetModelFree(billing.ModelFreeLimits{PersonMicros: og.FreeMicros, ServiceMicros: og.FreeCapMicros,
				Calls: og.FreeCalls, CallsPerMinute: og.FreeCallsPerMinute, MaxOutputTokens: og.FreeMaxOutput})
		} else {
			logger.Printf("official gateway: TON618_OFFICIAL_GATEWAY_URL set but the token or principal key is missing; Official is unavailable")
		}
	}
	go modelGateway.Warm(context.Background())
	officialSource.SetStatus(modelGateway.OfficialStatus)
	if cfg.OfficialRoutesOff {
		logger.Printf("official gateway: off (TON618_OFFICIAL_ROUTES=off); no Official models, routes or /gateway/official on this server")
	} else if !modelGateway.OfficialConfigured() {
		logger.Printf("official gateway: not configured (set TON618_OFFICIAL_UPSTREAM_URL); Official models are listed disabled")
	}
	return modelGateway
}
