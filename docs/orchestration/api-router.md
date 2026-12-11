# api-router

## What it owns

The HTTP/WebSocket surface of ton618-server: one chi router that mounts the node and realtime
websocket hubs, the gateway relay, and every `/api` REST route the desktop client calls, plus an
optional single-port SPA fallback. `*Server` also carries the collaborators (coordinator, db,
provider aggregator, node hub, gateway) and the small caches the handlers read. Thread and turn
handlers live beside it and translate REST calls into coordinator operations.

## Entry points

- [server/internal/api/router.go:70](server/internal/api/router.go:70) — `NewServer` builds the server, defaulting workspace/user and wiring the turn-finished cache hook.
- [server/internal/api/router.go:184](server/internal/api/router.go:184) — `Router()` is the single mount point: middleware, hubs, gateway, then `/api`.
- [server/internal/api/router.go:94](server/internal/api/router.go:94) — `ResolveModelRoute` decides Magpie vs BYOK vs subscription metadata before a turn starts.
- [server/internal/api/router.go:413](server/internal/api/router.go:413) — `getOrDiscover` serves provider discovery from a 30s cache or a live aggregate.
- [server/internal/api/handlers_threads.go:18](server/internal/api/handlers_threads.go:18) — `handleListThreads` maps query params onto `db.ThreadFilter` and overlays live turn status.
- [server/internal/api/handlers_threads.go:59](server/internal/api/handlers_threads.go:59) — `handleCreateThread` persists a thread and optionally starts its first turn.
- [server/internal/api/handlers_threads.go:215](server/internal/api/handlers_threads.go:215) — `handleGetThread` returns `ThreadDetail` with live-active turn fields.
- [server/internal/api/handlers_threads.go:369](server/internal/api/handlers_threads.go:369) — `handleSendTurn` is the send/steer entry: 201 for a new turn,
  202 `{steered:true}` when a live turn accepts the message, 409 when the turn is already active.

## Invariants

- Route paths under `/api` mirror `packages/core/api/client.ts`; a rename is a client-breaking change.
- Every handler writes exactly one JSON body through `writeJSON`/`writeError`; errors carry `code`, `error`, and `message`.
- Websocket and gateway mounts are nil-guarded; the server must boot with any collaborator absent.
- `ResolveModelRoute` never returns a route whose model was not matched by discovery or a persisted
  `provider_configs` row; unmatched models fall back to subscription with the requested ids passed through.
- Live turn state is read from the coordinator, never inferred from the persisted thread status alone.

## Sharp edges

- The discovery cache is a single slot keyed by nothing (router.go:414, 438): a discovery call for one node/target is served to every other node/target for 30s, so multi-node setups can report the wrong provider base URL or model list.
- `handleCreateThread` swallows `StartTurn` failures (handlers_threads.go:201): the thread is created, no turn exists, and the caller still gets 201.
- `decodeJSON` builds `http.MaxBytesReader` with a nil `ResponseWriter` (router.go:375), so an oversized body is rejected without the request-too-large signal the writer would normally carry; the 150 MiB limit is also far above ordinary JSON.
- `handleListThreads` mutates status to `running` in the response only (handlers_threads.go:52); other readers
  of the same thread see the persisted `idle` unless they go through this handler.
- The SPA fallback is registered as `r.NotFound` (router.go:320) only when `WebDist` is set, so unknown
  `/api` paths return index.html in dev builds and terse JSON in production — the two modes differ.
