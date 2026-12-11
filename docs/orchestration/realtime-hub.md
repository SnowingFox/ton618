# Realtime hub

## What it owns

The Go hub in `server/internal/realtime` owns every live WebSocket connection between the server and
the browser/desktop client: per-thread event streams at `/ws/threads/{id}`, workspace-wide broadcasts
at `/ws/events`, gap-free replay of persisted events from Postgres, and inbound turn commands
(steer, cancel, approval, question, plan) routed to the turn coordinator. It never persists events
itself — the writer stores the event and stamps its `seq`, then calls `BroadcastThreadEvent`.
On the client, `ThreadWSClient` owns reconnect/backoff/ping, and `thread-stream-store` owns
converting seq-stamped events into transcript blocks.

It does not own turn execution or event persistence: `internal/turn` writes records and broadcasts
them, and the store only borrows the hub's subscriber map.

## Entry points

- `server/internal/realtime/hub.go:84` — `Mount` wires the two routes onto the chi router.
- `server/internal/realtime/hub.go:175` — `HandleThreadWS` upgrades `/ws/threads/{id}?after_seq=N`.
- `server/internal/realtime/hub.go:206` — `subscribeAndReplay`: hello, paged replay, subscribe, buffer flush.
- `server/internal/realtime/hub.go:90` — `BroadcastThreadEvent` fans a persisted record out to that thread's clients.
- `server/internal/realtime/hub.go:349` — `handleThreadClientMessage` maps client commands onto `ClientActions`.
- `packages/core/api/ws-client.ts:89` — `ThreadWSClient`: connect, ping, validated dispatch, reconnect backoff.
- `packages/core/stores/thread-stream-store.ts:598` — `reduceThreadEvent`, the pure event→state reducer.
- `packages/core/stores/thread-stream-store.ts:2070` — `hydrate` / `applyServerMessage`, REST snapshot plus live deltas.

## Invariants

- Every event delivered on a thread socket carries a monotonic `seq`; the reducer applies strictly increasing seq only (`thread-stream-store.ts:605`).
- No gaps: anything broadcast while a client is replaying is buffered and flushed after the replay cursor, dropping frames the replay already covered (`hub.go:519`).
- Replay and live delivery converge: `after_seq` comes from the client's highest seen seq, not from wall clock or block ids (`ws-client.ts:160`).
- A client that cannot keep up is disconnected rather than blocked; reconnect plus replay is the recovery path (`hub.go:564`).
- Replay is bounded by page size, never one unbounded query: `ListEventsAfterSeq` is looped at `replayPageLimit` (`hub.go:241`).

## Sharp edges

- Two independent dedupe layers must agree. `hydrate` sets `lastAppliedSeq` to `detail.latestSeq` (`thread-stream-store.ts:528`), so any event at or below the snapshot's seq is discarded even if its block is missing from the snapshot — the REST snapshot must be consistent up to `latestSeq`.
- During replay, live frames past `clientSendBuffer*2` are silently dropped, not queued for reconnect (`hub.go:551`), so a very long replay can lose events with no error surfaced.
- If `GetThread` fails at subscribe time the hub still sends `hello` with `LatestSeq: 0` and skips replay entirely (`hub.go:218`), leaving the client to reconcile from REST.
- `applyServerMessage` handles only `type: "event"` (`thread-stream-store.ts:2103`); `hello.ActiveTurnID` and `replay_end.LatestSeq` are parsed by the socket and then ignored by the store.
- Client commands run on `context.Background()` (`hub.go:350`), so a steer/cancel already dispatched keeps running after its socket closes and has no deadline.
- `ThreadWSClient` is bound to one `threadId` at construction (`ws-client.ts:89`); switching threads means a new client, not a resubscribe on the same socket.
