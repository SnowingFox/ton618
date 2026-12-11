# gateway-relay

The `/gateway/v1` relay and the provider discovery layer it feeds. The relay carries
model API traffic to a Magpie gateway running on the user's own machine; the provider
package enumerates what that gateway and the local agent CLIs actually serve.

## What it owns

`server/internal/gateway` terminates the `/gateway/v1/*` routes and proxies each request
through an online `NodeRuntime` to the caller's local Magpie gateway, so the server never
holds provider credentials. `server/internal/provider` owns the pluggable discovery
sources (Magpie, Claude, Codex, OpenCode, BYOK) and the aggregator that merges their
models and quota windows into one catalog.

## Entry points

- `server/internal/gateway/relay.go:52` — `NewRelay`, defaults the base to `http://127.0.0.1:8618/gateway`.
- `server/internal/gateway/relay.go:127` — `ServeHTTP`, the entire `/gateway/v1/*` surface.
- `server/internal/gateway/relay.go:245` — `allowedGatewayRoute`, allowlist of the four relayable paths.
- `server/internal/gateway/relay.go:256` — `resolveActiveNode`, picks the first online node whose Magpie answers.
- `server/internal/gateway/relay.go:288` — `probeNodeMagpie`, config discovery plus a 2.5s health probe.
- `server/internal/provider/provider.go:22` — `Source`, the discovery plugin interface every source implements.
- `server/internal/provider/aggregator.go:58` — `DiscoverAll`, concurrent fan-out with dedupe, merge, and quota persistence.
- `server/internal/provider/magpie.go:44` — `MagpieSource.Discover`, reads `gateway.json`, `/v1/models`, and quota snapshots.
- `server/internal/provider/probe.go:45` — `ProbeProvider`, validates a BYOK endpoint and key before it is saved.

## Invariants

- Credentials never reach the server: header forwarding drops only hop-by-hop names (`relay.go:177`, `relay.go:362`) and passes `Authorization` through unchanged.
- Only `GET /v1/models` and `POST /v1/messages`, `/v1/chat/completions`, `/v1/responses` are relayable; anything else is 404 and a wrong method is 405 (`relay.go:245`).
- Bodies are capped at `node.MaxProxyBodyBytes` and rejected with 413 before the proxy call (`relay.go:160`).
- No daemon or no reachable Magpie yields `503 daemon_offline`, never a partial or empty 200 (`relay.go:350`).
- Aggregation is deterministic: models dedupe by `routeKind|routeId|key` and sort magpie < subscription < byok (`aggregator.go:105`, `aggregator.go:158`).

## Sharp edges

- `probeNodeMagpie` caches reachability per node for 5s (`relay.go:21`, `relay.go:291`), so a Magpie that dies right after a probe keeps receiving proxied traffic until the cache expires or a proxy call errors.
- `MagpieSource.Discover` guards `rt` for `Info()` but then calls `rt.ReadFile` unguarded (`magpie.go:53`); a nil runtime panics discovery.
- `rewriteLoopbackForDocker` rewrites only loopback hosts (`relay.go:88`), so a relay configured on a non-loopback address is handed to containers unchanged and is usually unreachable there.
- `mergeModelEntries` keeps the first source's fields and only fills gaps (`aggregator.go:171`), so the source order passed to `NewAggregator` decides which provider's metadata wins.
- BYOK models get hardcoded defaults — 200k context and low/medium/high efforts (`byok.go:90`) — describing capabilities the configured endpoint may not have.
