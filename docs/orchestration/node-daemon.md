# Node daemon

The `node` package is ton618's edge layer: it lets the server run work on machines other than
its own. One `NodeRuntime` interface is implemented twice — in-process for single-binary mode
(`EmbeddedLocalNode`) and over a WebSocket tunnel for remote hosts (`RemoteDaemonNode`) driven by
`ton618-daemon`. The `NodeHub` owns the registry of live nodes and resolves targets to one.

## What it owns

The lifecycle of remote execution nodes: registration over `/ws/nodes`, RPC framing, streamed
command I/O, and host discovery (SSH configs, Docker containers). It also owns the trust boundary
for host access — allowlisted file reads, loopback-only HTTP, and body-size caps — and the routing
rule that a target runs on exactly the node it names, or not at all.

## Entry points

- `server/cmd/ton618-daemon/main.go:15` — daemon binary: flags, env defaults, signal context.
- `server/cmd/ton618-daemon/main.go:54` — hands off to `RunWithReconnect`.
- `server/internal/node/daemon_client.go:84` — connect loop with exponential backoff (cap 30s).
- `server/internal/node/daemon_client.go:227` — `dispatch`: frame-type switch for the session.
- `server/internal/node/hub.go:48` — `Mount` registers the `/ws/nodes` handler on chi.
- `server/internal/node/hub.go:110` — `HandleNodeWS`: upgrade, register frame, ack, registry insert.
- `server/internal/node/remote_node.go:164` — `NewRemoteDaemonNode`: read loop + heartbeat.
- `server/internal/node/remote_node.go:542` — `ExecStream` builds the remote stream over frames.

## Invariants

- A non-empty node ID that is not connected yields `ErrNodeUnavailable`; it never falls back to
  another node (`hub.go:221`).
- A `local`-kind target with no `NodeID` only ever resolves to the embedded node, never to a
  daemon's machine (`hub.go:244`).
- Reads are confined to `~/.config/magpie/*.json` (minus credential files) and `~/.ssh/config*`,
  with symlinks resolved before the prefix check (`node.go:84`).
- `HTTPGetLocal`/`ProxyHTTP` accept only plain `http://` loopback hosts, no userinfo, no
  `https://` (`node.go:155`); hop-by-hop headers are stripped both ways.
- Payloads are capped: 4 MiB reads, 4 MiB local HTTP bodies, 32 MiB proxy bodies (`node.go:19-21`).

## Sharp edges

- The first frame must be `node.register` within 15s or the server closes the socket
  (`hub.go:116-121`); the daemon mirrors the same deadline (`daemon_client.go:151`).
- `exec_stream.stdin` and `exec_stream.cancel` are handled inline on the read loop
  (`daemon_client.go:238-242`), so a blocking stdin write stalls every other frame on that session.
- Stream state lives in one `map[frameID]` per session and only exits via `proc.Wait`
  (`daemon_client.go:344-349`) or `cancelAllStreams` on disconnect (`daemon_client.go:213`); a
  leaked process pins memory until reconnect.
- Stream start waits 15s and RPCs default to 30s (`remote_node.go:574`, `remote_node.go:21`); a
  daemon that never acks `exec_stream.started` fails the caller even though the child may run.
- `ProxyHTTPResponse.Stream` (SSE pass-through) must be read and closed by the caller; dropping it
  leaks the upstream connection (`remote_node.go:434`).
