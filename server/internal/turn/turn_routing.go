package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TurnActingUser is the user a turn acts as: whoever sent it, else (crew updates, wakes, plan
// follow-ups) the thread owner. The turn's model route, its gateway turn token and personal MCP
// servers follow this user, never someone else's, so another member's message on your thread
// runs on their own models and keys (TON-107). Lark-started turns use it too (TON-134).
func TurnActingUser(thread protocol.Thread, senderUserID string) string {
	if sender := strings.TrimSpace(senderUserID); sender != "" {
		return sender
	}
	return strings.TrimSpace(thread.CreatedByUserID)
}

// modelDeviceAccess applies to main and auxiliary requests. Sharing a device
// grants execution, not access to its CLI logins. A thread can also be created
// by a guest on a shared device, so its creator alone cannot identify the host.
func (c *Coordinator) modelDeviceAccess(ctx context.Context, tgt protocol.ExecutionTarget, actor, creator string, kind protocol.ModelRouteKind) (relay bool, denied *RouteError) {
	if kind == protocol.RouteKindOfficial || remoteTarget(tgt) {
		return true, nil
	}
	foreignDevice := false
	if ns, ok := c.store.(NodeStore); ok {
		nodeID := strings.TrimSpace(tgt.NodeID)
		// Legacy local targets may omit their node. Check the computer the
		// launcher will actually use before allowing an implicit CLI login.
		if nodeID == "" {
			if rt, found := c.resolveNode(""); found && rt != nil {
				nodeID = rt.Info().ID
			}
		}
		n, err := ns.GetNode(ctx, nodeID)
		subscription := kind == protocol.RouteKindSubscription
		if (err != nil || nodeID == "" || n.RevokedAt != "") && (subscription || c.strictNodeTenancyEnabled()) {
			return false, &RouteError{Code: "route_unavailable", Message: "Could not verify the computer’s owner. Try again."}
		}
		personal := n.Kind == "device" || n.Kind == "ssh" || (subscription && (n.Kind == "embedded" || n.OwnerUserID != ""))
		foreignDevice = personal && (actor == "" || actor != n.OwnerUserID)
	}
	if kind == protocol.RouteKindBYOK || kind == protocol.RouteKindMagpie {
		// Never put a key or a loopback gateway address on a teammate's computer.
		return foreignDevice || (creator != "" && actor != creator), nil
	}
	if foreignDevice {
		return false, &RouteError{
			Code:    ErrorCodePersonalRouteNotYours,
			Message: "Only this computer’s owner can use its model login. Pick an endpoint or use your own computer.",
		}
	}
	return false, nil
}

// SubscriptionCredentialUser is whose web-signed-in subscription a turn may carry: the thread
// owner's, and only when the owner sent the turn (or nobody did: crew updates, wakes). A turn
// another member or a linked chat user sent never gets the owner's token, which the agent could
// otherwise read from its environment. A device login is also owner-only.
func SubscriptionCredentialUser(ownerUserID, senderUserID string) string {
	owner, sender := strings.TrimSpace(ownerUserID), strings.TrimSpace(senderUserID)
	if sender != "" && sender != owner {
		return ""
	}
	return owner
}

// applySubscriptionCredential places only a Codex device-code sign-in. Claude Code
// continues to use its own local login, or the configured API key or Magpie route.
func (c *Coordinator) applySubscriptionCredential(ctx context.Context, harnessID protocol.HarnessID, routeKind protocol.ModelRouteKind,
	routeID, ownerUserID string, execTarget target.ExecutionTarget, extraEnv map[string]string, res *turnResources) bool {
	c.cfgMu.RLock()
	src := c.subscriptionCreds
	c.cfgMu.RUnlock()
	if src == nil || routeKind != protocol.RouteKindSubscription || ownerUserID == "" || harnessID != protocol.HarnessCodex || routeID != "subscription:codex" {
		return false
	}
	credCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cred, err := src.CredentialFor(credCtx, ownerUserID, harnessID, routeID)
	if err != nil || cred == nil {
		if err != nil {
			log.Printf("turn: subscription credential for %s: %s", routeID, errkind.Of(err))
		}
		return false
	}
	env, err := subscriptions.Materialize(credCtx, execTarget, cred)
	if err != nil {
		log.Printf("turn: place subscription credential for %s: %s", routeID, errkind.Of(err))
		return false
	}
	for k, v := range env {
		extraEnv[k] = v
	}
	if len(cred.CodexAuth) > 0 && res != nil {
		res.addCleanup(func(ctx context.Context) {
			if err := subscriptions.Unplace(ctx, execTarget, cred); err != nil {
				log.Printf("turn: %s", errkind.Of(err))
			}
		})
	}
	return true
}

// resolveNode returns the node for nodeID. A non-empty id that is not connected is offline:
// the turn must never silently run on another machine. An empty id means the default node
// (none under strict node tenancy). No access check: anything that runs for a thread uses
// resolveThreadNode.
func (c *Coordinator) resolveNode(nodeID string) (node.NodeRuntime, bool) {
	if c.nodes == nil {
		return nil, false
	}
	if strings.TrimSpace(nodeID) != "" {
		return c.nodes.GetNode(nodeID)
	}
	if c.strictNodeTenancyEnabled() {
		return nil, false
	}
	return c.nodes.DefaultNode()
}

// NodeStore is an optional Store extension (implemented by *db.DB): the persisted row
// (workspace, kind, owner, access) of a node.
type NodeStore interface {
	GetNode(ctx context.Context, id string) (protocol.NodeInfo, error)
}

// nodeIdentityLookup is implemented by *node.NodeHub: the authenticated identity (workspace,
// kind) a connected daemon registered with.
type nodeIdentityLookup interface {
	Identity(nodeID string) (node.NodeIdentity, bool)
}

// ErrSenderNotDeviceOwner: the sender of a turn or steer is not the owner of the personal
// device the thread runs on (TON-120). Only the device's owner may run agents on it.
var ErrSenderNotDeviceOwner = fmt.Errorf("%w: the sender does not have access to this device", ErrNodeNotAllowed)

// SenderDeviceCheck reports whether senderUserID may run work on the device thread runs on.
// It is called only for turns and steers that name a sender: a person, an agent's owner, an
// issue comment's author, or a chat connector's linked sender (Lark messages to a bot that runs
// on its owner's personal device are refused for everyone else, TON-134). Internal wakes
// without a sender act as the thread's owner.
type SenderDeviceCheck func(ctx context.Context, thread protocol.Thread, senderUserID string) bool

// SetSenderDeviceCheck installs the TON-120 defense-in-depth check (the API server wires
// it; the HTTP routes refuse first with a clear error).
func (c *Coordinator) SetSenderDeviceCheck(fn SenderDeviceCheck) {
	c.cfgMu.Lock()
	c.senderDeviceCheck = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) senderDeviceCheckFn() SenderDeviceCheck {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.senderDeviceCheck
}

func (c *Coordinator) checkSenderDevice(ctx context.Context, thread protocol.Thread, input StartTurnInput) error {
	sender := strings.TrimSpace(input.UserID)
	if sender == "" {
		return nil
	}
	if fn := c.senderDeviceCheckFn(); fn != nil && !fn(ctx, thread, sender) {
		return ErrSenderNotDeviceOwner
	}
	return nil
}

// ErrNodeNotAllowed: the thread's target names a node the thread may not run on (another
// workspace's node, or someone else's personal device). Reported like an offline node.
var ErrNodeNotAllowed = errors.New("node is not available to this thread")

// SetStrictNodeTenancy turns on multi-tenant (jwt) node checks: a thread runs only on a node
// of its own workspace (no embedded-node exception, no default node) and a node whose
// workspace cannot be established is refused.
func (c *Coordinator) SetStrictNodeTenancy(on bool) {
	c.cfgMu.Lock()
	c.strictNodeTenancy = on
	c.cfgMu.Unlock()
}

func (c *Coordinator) strictNodeTenancyEnabled() bool {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.strictNodeTenancy
}

// resolveThreadNode is resolveNode for work done on behalf of thread (TON-114, defense in
// depth behind the API's target checks): the node must belong to the thread's workspace, and
// a personal device may only run threads its owner created.
func (c *Coordinator) resolveThreadNode(ctx context.Context, thread protocol.Thread, nodeID string) (node.NodeRuntime, error) {
	rt, ok := c.resolveNode(nodeID)
	if !ok {
		return nil, fmt.Errorf("%w: node %s is not connected", node.ErrNodeUnavailable, nodeID)
	}
	if err := c.nodeAllowedFor(ctx, thread, strings.TrimSpace(nodeID), rt); err != nil {
		return nil, err
	}
	return rt, nil
}

func (c *Coordinator) nodeAllowedFor(ctx context.Context, thread protocol.Thread, nodeID string, rt node.NodeRuntime) error {
	strict := c.strictNodeTenancyEnabled()
	if nodeID == "" && rt != nil {
		nodeID = rt.Info().ID
	}
	// A cloud sandbox's node runs only its own thread (TON-203).
	if err := c.cloudNodeAllowed(ctx, thread, nodeID); err != nil {
		return err
	}
	var row protocol.NodeInfo
	haveRow := false
	if ns, ok := c.store.(NodeStore); ok && nodeID != "" {
		if n, err := ns.GetNode(ctx, nodeID); err == nil {
			row, haveRow = n, true
		}
	}
	nodeWS, kind := "", ""
	if haveRow {
		if strings.TrimSpace(row.RevokedAt) != "" {
			return fmt.Errorf("%w: node %s is revoked", ErrNodeNotAllowed, nodeID)
		}
		nodeWS, kind = strings.TrimSpace(row.WorkspaceID), strings.TrimSpace(row.Kind)
	}
	// The workspace a daemon authenticated as wins over a row it may have registered earlier.
	if il, ok := c.nodes.(nodeIdentityLookup); ok {
		if id, found := il.Identity(nodeID); found {
			if ws := strings.TrimSpace(id.WorkspaceID); ws != "" {
				nodeWS = ws
			}
			if kind == "" {
				kind = strings.TrimSpace(id.Kind)
			}
		}
	}
	embedded := rt != nil && rt.Info().Embedded
	threadWS := strings.TrimSpace(thread.WorkspaceID)
	switch {
	case strict && (nodeWS == "" || threadWS == ""):
		return fmt.Errorf("%w: node %s has no workspace", ErrNodeNotAllowed, nodeID)
	case nodeWS != "" && threadWS != "" && nodeWS != threadWS && (strict || !embedded):
		// Local mode keeps the built-in Local Machine usable from every workspace of its owner.
		return fmt.Errorf("%w: node %s belongs to another workspace", ErrNodeNotAllowed, nodeID)
	}
	if (kind == "device" || kind == "ssh") && !haveRow {
		// A personal device's owner lives in its row; without it ownership can't be checked.
		if strict {
			return fmt.Errorf("%w: device %s is not registered", ErrNodeNotAllowed, nodeID)
		}
		return nil
	}
	if haveRow && (row.Kind == "device" || row.Kind == "ssh") && (row.Access == "selected" || (strict && row.Access == "shared")) {
		policy, ok := c.store.(interface {
			DeviceAllows(context.Context, string, string, string) bool
		})
		if (ok && !policy.DeviceAllows(ctx, nodeID, row.WorkspaceID, thread.CreatedByUserID)) || (!ok && row.Access == "selected") {
			return fmt.Errorf("%w: device unavailable", ErrNodeNotAllowed)
		}
		return nil
	}
	if haveRow && (row.Kind == "device" || row.Kind == "ssh") && row.Access != "shared" && strings.TrimSpace(row.OwnerUserID) != "" {
		actor := strings.TrimSpace(thread.CreatedByUserID)
		if actor == "" && !strict {
			return nil // local-mode threads from before creators were recorded
		}
		if actor != strings.TrimSpace(row.OwnerUserID) {
			return fmt.Errorf("%w: %s is someone else's personal device", ErrNodeNotAllowed, nodeID)
		}
	}
	return nil
}

// MachineServerURL is the server base URL as reachable from inside a machine: the target's
// TON618_API_URL (set by the machine controller per provider), else base with loopback
// rewritten for containers (ResolveWorkspaceAPIURL). Pass the machine listener's URL
// (config.Config.MachineBaseURL) as base, never the main listener's.
func MachineServerURL(serverAPIURL string, tgt protocol.ExecutionTarget) string {
	if v := strings.TrimSpace(tgt.Env["TON618_API_URL"]); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ResolveWorkspaceAPIURL(serverAPIURL, protocol.TargetKindDocker)
}

// MachineGatewayURL is the gateway base URL a harness on a cloud machine uses for a route.
// Official → /gateway/official; magpie/byok → /gateway/r/<routeId> (server-side upstream).
func MachineGatewayURL(machineServerURL string, kind protocol.ModelRouteKind, routeID string) string {
	base := machineServerURL
	if kind == protocol.RouteKindOfficial {
		return strings.TrimRight(base, "/") + "/gateway/official"
	}
	if routeID == "" {
		routeID = string(kind)
	}
	return strings.TrimRight(base, "/") + "/gateway/r/" + routeID
}

// placeMagpie fixes a Magpie route for a turn on a paired device that is not the computer the
// route's address was found on (TON-378): that address is loopback there. The device's own Magpie
// is used when it has one; viaServer means the turn must go through the server gateway to the
// user's other computer. With neither, the turn fails here instead of on a dead address.
func (c *Coordinator) placeMagpie(ctx context.Context, workspaceID, userID string, tgt protocol.ExecutionTarget, route *RouteInfo) (viaServer bool, rerr *RouteError) {
	nodeID, magpieNode := strings.TrimSpace(tgt.NodeID), strings.TrimSpace(route.MagpieNodeID)
	if route.RouteKind != protocol.RouteKindMagpie || tgt.Kind != protocol.TargetKindLocal ||
		nodeID == "" || magpieNode == "" || nodeID == magpieNode {
		return false, nil
	}
	c.cfgMu.RLock()
	locate, serverURL := c.magpieLocator, c.serverAPIURL
	c.cfgMu.RUnlock()
	if locate == nil {
		return false, nil
	}
	localURL, viaServer := locate(ctx, workspaceID, userID, nodeID)
	if localURL != "" {
		route.Meta.BaseURL = localURL
		return false, nil
	}
	if viaServer && !isLoopbackURL(serverURL) {
		return true, nil
	}
	return false, MagpieUnavailable(route.Meta.ProviderModelID)
}

// isLoopbackURL reports whether raw only works on the server's own computer.
func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	return host == "" || host == "localhost" || (ip != nil && ip.IsLoopback())
}

func (c *Coordinator) isCloudThread(ctx context.Context, thread protocol.Thread) bool {
	if isCloudThreadTarget(thread) {
		return true
	}
	tgt, err := c.store.GetTarget(ctx, thread.TargetID)
	return err == nil && isCloudTarget(tgt)
}

func (c *Coordinator) resolveRouteForActor(ctx context.Context, thread protocol.Thread, senderUserID string) RouteInfo {
	actor := TurnActingUser(thread, senderUserID)
	c.cfgMu.RLock()
	urf := c.userRouteFn
	c.cfgMu.RUnlock()
	if urf != nil {
		return urf(ctx, thread.WorkspaceID, actor, thread.RouteID, thread.ModelKey)
	}
	return c.resolveRoute(ctx, thread.WorkspaceID, thread.RouteID, thread.ModelKey)
}

func (c *Coordinator) resolveRoute(ctx context.Context, workspaceID, routeID, modelKey string) RouteInfo {
	if c.routeResolver != nil {
		info := c.routeResolver(ctx, workspaceID, routeID, modelKey)
		if info.RouteKind != "" || info.Meta.BaseURL != "" || info.Meta.APIKey != "" {
			return info
		}
	}
	// Fallback: inspect persisted BYOK provider configs directly by routeID.
	if routeID != "" {
		if configs, err := c.store.ListProviderConfigs(ctx, workspaceID); err == nil {
			for _, cfg := range configs {
				// Personal providers serve only their owner, which this fallback can't check.
				if cfg.ID == routeID && cfg.Enabled && cfg.Scope != "personal" {
					rk := cfg.RouteKind
					if rk == "" {
						rk = protocol.RouteKindBYOK
					}
					return RouteInfo{
						RouteKind: rk,
						Meta: harness.RouteMeta{
							RouteID:         cfg.ID,
							RouteLabel:      cfg.Name,
							BaseURL:         cfg.BaseURL,
							APIKey:          cfg.APIKey,
							Provider:        cfg.Kind,
							ProviderModelID: modelKey,
							WireAPI:         cfg.WireAPI,
							Headers:         cfg.Headers,
						},
					}
				}
			}
		}
	}
	switch r := strings.ToLower(strings.TrimSpace(routeID)); {
	case r == "magpie":
		// No resolver gave a Magpie gateway: an unreachable Magpie route (preflight fails it).
		return RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: routeID, ProviderModelID: modelKey}}
	}
	return RouteInfo{
		RouteKind: protocol.RouteKindSubscription,
		Meta: harness.RouteMeta{
			RouteID:         routeID,
			ProviderModelID: modelKey,
		},
	}
}
