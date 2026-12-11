# Machines round — shared contract

Read this before touching code. Branch `feat/machines`; the plan is in `~/.claude/plans/cloud-machine-snug-bentley.md`. Cloudflare references: developers.cloudflare.com/sandbox (lifetime, save-a-sandbox-automatically), /containers (durable-object-container API, snapshots, limits, local-dev).

## Principles

- **Brain/hands.** The control plane (ton618-server) owns all durable state: threads, events, scheduling, credentials, the model gateway, billing and telemetry.
  - A cloud machine runs `ton618-daemon` in machine mode, which dials `/ws/nodes` as node `machine-<id>` with a node token.
  - The harness CLI for a turn runs on that node through a `local`-kind target.
  - Machines never hold provider keys or GitHub tokens:
    - model calls go to `/gateway/official` or `/gateway/r/<routeId>` with a turn token (`ton_tt_…`);
    - git calls `ton618-daemon credential`, a git credential helper that asks the server through the `node.credential` frame.
- **Persistent devboxes are untouched.** SSH targets, paired devices/pool nodes (`ton618-daemon pair`) and this computer are always on, with no lifecycle and no billing. Only `machines` rows get lifecycle.
- **Local first.** Docker on the embedded node is the default provider. Cloudflare is used only when `TON618_CF_WORKER_URL` and `TON618_CF_TOKEN` are set. Redis is used only when `TON618_REDIS_URL` is set (memory fallback otherwise). The blob store is local FS at `~/.ton618/blobs`.
- **UI.** Follow CLAUDE.md: skeletons with the same footprint as the content, tabular digits for live numbers (`NumberRoll`/`DurationRoll`, `formatDuration`), stable ordering, `DotGridLoader` and text shimmer (no ring spinners), and keep the established look (cards `rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card`, `TopBar`, `SettingsSection/Card/Row`).
- **Money.** Integer micro-USD everywhere (`*Micros`). Never floats for money.
- **Time.** Store UTC `TIMESTAMPTZ`, send RFC3339 on the wire.

## Lifecycle (machines.State)

```
provisioning → booting → ready ⇄ (display active|idle by leases)
ready → checkpointing → stopping → sleeping       docker: stop (volume kept) | cf: snapshotContainer + destroy
sleeping --24h--> hibernated                       docker: rm container, keep volume | cf: keep snapshot (30d TTL)
hibernated/sleeping --7d--> reclaimed              delete volume/native snapshot; the thread's checkpoint remains
sleeping|hibernated|reclaimed → waking → booting → ready (generation++ whenever a new instance is created)
any → error (reconciler retries / surfaces) ; any → deleting → deleted
```

- **CAS and fencing.**
  - Every transition is `UPDATE machines SET state=$new, state_version=state_version+1 … WHERE id=$id AND state_version=$seen`.
  - Losing the race returns `ErrStateConflict`. Re-read the row and decide again.
  - Provider calls carry `(machineID, generation)`. Machine node tokens are bound to a generation, so a stale instance's daemon is refused.
- **Keep-awake = active leases** (`machine_leases.released_at IS NULL AND expires_at > now()`):

  | Lease | Rules |
  |---|---|
  | `agent_run` | Acquired by `Gate.EnsureReady`, heartbeat every 30 s, TTL 90 s, max 6 h. Held through turn_waiting because the turn is still active. |
  | `manual` | "Keep awake" for 4 h; renewable after it expires. |
  | `checkpoint` / `prebuild` / `boot` | Internal. |
  | `terminal` / `preview` | Reserved, not implemented this round. |

- **Idle.** The controller ticks every `ReconcileInterval`:
  - A `ready` machine with no active lease for `IdleSleepAfter` goes to checkpoint, then stop, then `sleeping`.
  - Billing charges the `WindDown` (2 min) after each sleep.
  - Defaults: 2m / 2m / 24h / 14d. Override with `TON618_MACHINE_IDLE_SLEEP` etc.
- **Waking.** `Gate.EnsureReady`:
  1. `billing.AdmitMachine` (credits, plan size, memory cap); on refusal return `ErrOutOfCredits`/`ErrCapacity`.
  2. Start or recreate the instance; for hibernated or reclaimed machines restore the portable checkpoint.
  3. Wait for node `machine-<id>` to connect.
  4. Run boot hooks: refresh, then startup tasks.
  5. Acquire the `agent_run` lease.
  - Stages go to the transcript as `machine_status` StreamEvents: admission, scheduling, provisioning, waking, restoring, booting, setup, ready, failed.
- **Reconciler.** Runs at boot and every 30 s:
  - Compare DB state with provider `Inspect`/`List` and node connectivity.
  - Machines stuck in transitional states past `BootTimeout` are retried or marked `error`.
  - Orphan provider instances labelled `ton618.machine=<id>` with no live row are destroyed.
- **Billing ticks.** Every minute, and on each transition out of an awake state, the controller calls `billing.RecordMachineUsage` for each awake machine. Idempotency key: `machine:<id>:<from-unix>`.

## Interfaces (already in the foundation commit; implement, don't rename)

| Package | Contract |
|---|---|
| `internal/machines` | `State`, `Size`/`Sizes`/`SizeByID`, `Machine`, `Instance`, `Lease`/`LeaseKind`, `Checkpoint`, `Policy`/`DefaultPolicy`, `Provider` + `Capabilities` + `CreateRequest` + `InstanceStatus` + `NativeSnapshotRef`, `Registry`, `Gate` + `TurnLease` + `NoopGate`, `EnvironmentSpec`… (`environment.go`), errors `ErrNotMachine`, `ErrCapacity`, `ErrOutOfCredits`, `ErrStaleGeneration`, `ErrStateConflict`, `ErrDeleted`, `NodeIDFor`. |
| `internal/kv` | `Store`, `NewMemory`, `NewRedis`, `Open(ctx, url) (Store, warning)`. |
| `internal/blobstore` | `Store`, `LocalFS`, `BlobKey`, `PutContent`. |
| `internal/auth` | `Principal`, `Role`, `Scope`, `WithPrincipal`/`FromContext`, `Authenticator`, `NoopAuthenticator`, token prefixes `ton_sk_` (API key), `ton_nt_` (node), `ton_tt_` (turn). |
| `internal/billing` | `Service` (`RecordMachineUsage`, `RecordModelUsage`, `AdmitMachine`, `AdmitModel`), `NoopService`, `MachineUsage`, `ModelUsage`, `Admission`. |
| `internal/grants` | `Broker`, `Connector`, `Request`, `Credential`, `Account`, `NoopBroker`. |
| `internal/telemetry` | `Sink` (`Event`, `Span`, `Metric`, `Gateway`, `Audit`), `NoopSink`, record types. |
| `internal/node` | `NodeHub.SetAuthenticator(NodeAuthenticator)`, `SetFrameHandler(NodeFrameHandler)`, `Identity(nodeID)`, `Disconnect(nodeID)`. `RegisterPayload` gains `Token`, `Kind`, `MachineID`, `Generation`, `Version`. New frames: `node.metrics`, `node.event`, `node.credential`/`.result`, `node.read_file_abs`/`.result`. Payloads: `MetricsPayload`, `NodeEventPayload`, `CredentialRequestPayload`, `CredentialResultPayload`. |
| `internal/turn` | `Coordinator.SetMachineGate(machines.Gate)`, `SetTurnTokenIssuer(TurnTokenIssuer)`, `SetTurnTracer(TurnTracer)`, `MachineGatewayURL`, `MachineServerURL`. For targets with `MachineID`, node resolution is deferred until `EnsureReady` returns. `resolveNode` no longer falls back to the default node for a non-empty id. |
| `internal/protocol` | `RouteKindOfficial = "official"`, `ExecutionTarget.MachineID` (derived from `machines.target_id`). StreamEvent type `machine_status` uses `Status` (stage) and `Message`. |
| `internal/config` | `PublicURL`, `RedisURL`, `TelemetryDSN()`, `BlobDir`, `R2`, `Machines` (`MachinesConfig`), `Cloudflare` (`.Enabled()`), `OfficialGateway`, `SecretKey`, `MachineAddr` + `MachineBaseURL()`/`MachineWSURL()` (W11), `LocalTrust`, `LocalSecretFile`, `MachineAddrFile`, `ListenMachine`/`PublishMachineAddr` (W12) — see "Machine listener". |

Migrations: `011_machines`, `012_environments`, `013_auth`, `014_billing`, `015_grants`, `016_github_app` (main DB). Telemetry DB tables are owned by `internal/telemetry` with its own embedded migrations under `internal/telemetry/migrations`.

## Wiring owner (`cmd/ton618-server/main.go`)

The foundation leaves main.go wiring to each workstream as small additive blocks, in this order after `jobManager`:
1. `kvStore, warn := kv.Open(...)`
2. telemetry sink (W6)
3. `auth.Service` (W4) → `nodeHub.SetAuthenticator`, `api` middleware, `coordinator.SetTurnTokenIssuer`
4. billing (W5)
5. grants broker (W5)
6. blob store
7. machines registry and providers (W1 docker, W10 cloudflare)
8. env service (W3)
9. controller (W2) → `coordinator.SetMachineGate`, `nodeHub.SetFrameHandler` (W1 metrics/credential dispatch)
10. `coordinator.SetTurnTracer` (W6)

Add your block with a `// W<n>:` comment. Pass new collaborators to `api.NewServer` through new fields on `api.Dependencies`; add, don't reorder.

## REST API (all under `/api`, JSON, errors `{code,error,message}` via `writeError`)

**Machines (W2; per-thread sandboxes since migration 022)**

Every cloud thread runs on its own sandbox (`machines.thread_id`). It is created with the thread
(`POST /threads` `{runOn: "cloud", machineSize?}`) or when the thread moves to cloud
(`PATCH /threads/{id}` `{runOn: "cloud"}`, which reuses the thread's sandbox if it still has one),
and it is deleted when the thread is archived or deleted; the thread's checkpoint is kept until
retention expires it. `machineId` on a new thread is refused (400), and a thread may never be
pointed at another thread's sandbox (409 `machine_in_use`). At start the server gives every
thread still on a shared machine its own sleeping sandbox (`Controller.EnsureThreadSandboxes`).

- `GET /machines/config` → `MachinesConfig` (policy includes `checkpointTtlSeconds`).
- `GET /machines` → `MachineDetail[]`; `?projectId=`. Rows carry `threadId`, `threadTitle`,
  `threadLastActivityAt`, the thread's current `checkpoint` and `checkpointExpiresAt`.
- `GET /machines/{id}` → `MachineDetail` (instances, checkpoint history, leases, latest metrics).
- `PATCH /machines/{id}` with `{name?, size?}`. A size change applies on the next boot.
- `POST /machines/{id}/wake`: the thread footer starts its own sleeping sandbox.
- `GET /machines/{id}/events?limit=` (from telemetry), `GET /machines/{id}/metrics?range=1h` (W6 query API).
- Removed: `POST /machines`, `DELETE /machines/{id}`, `/sleep`, `/keep-awake`, `/checkpoint`,
  `/restore` (sandboxes sleep on their own, checkpoints are internal, delete = archive the thread).

**Devices and pairing (W1)**
- `POST /devices/pair/start` (unauthenticated, rate-limited) with `{hostname, os, arch, name, kind}` → `{pairingId, code, pollSecret, expiresAt, approveUrl}`.
- `POST /devices/pair/poll` with `{pairingId, pollSecret}` → `{status, nodeId?, token?}`. The token is returned once, on the first poll after approval.
- `GET /devices/pairings` → `DevicePairing[]` (pending).
- `POST /devices/pairings/{id}/approve` with `{name, access}`; `POST /devices/pairings/{id}/reject`.
- `GET /devices` → `PairedDevice[]`.
- `PATCH /devices/{nodeId}` with `{name?, access?}`; `DELETE /devices/{nodeId}` revokes it (and disconnects).

**Environments and prebuilds (W3)**
- `GET /projects/{id}/environment` → `Environment`. Creates a default from the project (repo URL + default branch) on first read.
- `PUT /projects/{id}/environment` with `UpdateEnvironmentInput` → `Environment` (new version).
- `GET /environments/{id}/versions` → `EnvironmentVersion[]`; `POST /environments/{id}/rollback` with `{version}`.
- `POST /environments/{id}/sync-repo` re-reads `.ton618/setup.json` from the repo default branch.
- `GET /environments/{id}/prebuilds` → `Prebuild[]`; `POST /environments/{id}/prebuilds` with `{test?: boolean}` → `Prebuild` (`test` = non-activating).
- `GET /prebuilds/{id}` → `Prebuild` (with log).

**Auth (W4)**
- `GET /auth/whoami` → `WhoAmI`.
- `GET /api-keys` → `ApiKey[]`; `POST /api-keys` with `CreateApiKeyInput` → `CreatedApiKey`; `DELETE /api-keys/{id}`.

**Gateway (W4)** at the root, not under `/api`:
- `/gateway/official/v1/{models,messages,chat/completions,responses}`. Bearer is `ton_sk_` (scope `gateway`) or `ton_tt_`. Upstream: `OfficialGateway.UpstreamURL`, defaulting to Magpie.
- `/gateway/r/{routeId}/v1/*`. Bearer `ton_tt_` only. Proxies to the route's upstream (Magpie via the existing relay, or the BYOK `base_url` + key held server-side).
- Both meter usage (`billing.RecordModelUsage` + `telemetry.Gateway`) and enforce rate limits through kv.
- The existing `/gateway/v1/*` relay stays.

**Billing (W5)**
- `GET /billing/plans` → `BillingPlan[]`.
- `GET /billing/account` → `BillingAccount`.
- `GET /billing/ledger?limit=&before=` → `LedgerEntry[]`.
- `GET /billing/usage?from=&to=&groupBy=` → `BillingUsageReport`.
- `POST /billing/topup` with `TopUpInput` (admin) → `BillingAccount`.
- `POST /billing/plan` with `ChangePlanInput` (admin) → `BillingAccount`.

**Connectors and grants (W5)** (under `/api/permissions` because `/api/connectors` belongs to the bot connectors on feat/cli)
- `GET /permissions/connectors` → `ConnectorInfo[]`; `POST /permissions/connectors/{id}/discover` → `ConnectorAccount[]`.
- `GET /grants` → `PermissionGrant[]`; `POST /grants` with `CreateGrantInput`; `DELETE /grants/{id}`.
- `POST /grants/check` with `{connector, resource, action, principalType, principalId}` → `{allowed, reason}`.

**Admin (W6)** (`/api/admin/*`, requires `Principal.IsAdmin()`)
- `GET /admin/overview?range=24h|7d|30d` → `AdminOverview`.
- `GET /admin/machines` → `MachineDetail[]` across the workspace.
- `GET /admin/machines/{id}/metrics?range=` → `MachineMetricsSeries`.
- `GET /admin/events?type=&machineId=&threadId=&severity=&limit=&before=` → `TelemetryEvent[]`.
- `GET /admin/runs?status=&limit=&before=` → `AdminRun[]`; `GET /admin/runs/{turnId}/trace` → `AdminTrace`.
- `GET /admin/stability?range=` → `AdminStability`.
- `GET /admin/gateway?limit=&before=&apiKeyId=` → `GatewayRequestLog[]`.
- `GET /admin/audit?limit=&before=&action=` → `AuditLogEntry[]`.

**WS workspace events:** `machine.updated` (`{machineId, machine?: MachineDetail}`), `machine.deleted`, `prebuild.updated`, `billing.updated`, `device.pairing`. They are already in the TS union and the zod list. Go broadcasts them through `realtime.Hub.BroadcastWorkspaceEvent`: add fields to `protocol.WorkspaceEvent` as `Machine any \`json:"machine,omitempty"\``, `MachineID`, `EnvironmentID`, `Prebuild any`, `Pairing any`.

## TS client and query naming (W7–W9 add these to `packages/core`)

- Client methods on `Ton618ApiClient`, one per route:
  - machines: `getMachinesConfig`, `listMachines`, `createMachine`, `getMachine`, `updateMachine`, `deleteMachine`, `wakeMachine`, `sleepMachine`, `keepMachineAwake`, `cancelKeepAwake`, `checkpointMachine`, `restoreMachine`, `listMachineEvents`, `getMachineMetrics`;
  - devices: `listDevices`, `listDevicePairings`, `approvePairing`, `rejectPairing`, `updateDevice`, `revokeDevice`;
  - environments: `getProjectEnvironment`, `updateProjectEnvironment`, `listEnvironmentVersions`, `rollbackEnvironment`, `syncEnvironmentRepo`, `listPrebuilds`, `startPrebuild`, `getPrebuild`;
  - auth: `whoami`, `listApiKeys`, `createApiKey`, `revokeApiKey`;
  - billing: `listBillingPlans`, `getBillingAccount`, `listLedger`, `getBillingUsage`, `topUp`, `changePlan`;
  - connectors: `listPermissionConnectors`, `discoverPermissionConnector`, `listGrants`, `createGrant`, `deleteGrant`, `checkGrant`;
  - admin: `getAdminOverview`, `listAdminMachines`, `getAdminMachineMetrics`, `listAdminEvents`, `listAdminRuns`, `getAdminTrace`, `getAdminStability`, `listGatewayRequests`, `listAuditLog`.
- **W7 owns** the client methods and query hooks for machines, devices, environments and api-keys (`packages/core/queries/machines.ts`, re-exported from `queries/index.ts`).
- **W8 owns** billing, connectors/grants and admin (`packages/core/queries/admin.ts`).
- **W9 (CLI) consumes** the same client methods. W9 therefore adds any it needs that W7/W8 haven't added yet, in the same file sections, with identical signatures. Duplicates are resolved at merge.
- `applyWorkspaceEventToQueryClient` handles the new events: invalidate `["machines"]`, `["environments"]`, `["billing"]`, `["devices"]`.

## CLI (W9)

- `ton machines [list] | show <id> | wake <id> [--wait] | events <id> | sizes | config` (read-only overview of per-thread sandboxes; a cloud thread is `ton threads create --cloud [--size <id>]`)
- `ton devices [list] | pairings | approve <code|id> [--name --shared] | reject <id> | revoke <nodeId>`
- `ton env show [--project] | edit --file setup.json | versions | rollback <v> | prebuild [--test] | prebuilds`
- `ton billing [account] | plans | usage [--group-by] | ledger | topup <usd> | plan <id>`
- `ton api-keys [list] | create <name> [--scope ...] | revoke <id>`
- `ton grants [list] | create ... | delete <id> | check ... | connectors | discover <id>` (`ton connectors` belongs to the bot connectors on feat/cli)
- `ton github-app create [--org --name --base-url] | show [--refresh] | delete`, `ton auth login | logout | status`, `ton github installations` (W14)
- `ton admin overview | runs | trace <turnId> | events | stability | gateway | audit`
- Rules: `--json` prints the raw payload; text uses `renderTable`. ids resolve by prefix where the list is cheap.
- Daemon CLI (W1, Go): `ton618-daemon pair --server http://… [--name --pool]` (interactive code, stores the token in `~/.ton618/daemon.json`), `ton618-daemon machine` (env-driven machine mode), `ton618-daemon credential get|store|erase` (git credential helper).

## Base image (W1)

- `deploy/machines/Dockerfile`:
  - `FROM node:22-bookworm`, which is already cached locally. Docker Hub pulls currently fail on this Mac (EOF), so don't depend on new pulls.
  - Adds git, curl, python3, sudo, a `user` account with passwordless sudo, the claude-code CLI (`npm i -g @anthropic-ai/claude-code`, cached npm OK), the `ton` CLI bundle, and `ton618-daemon` (linux/arm64 + amd64 build, `CGO_ENABLED=0`).
  - Layout: `/workspace` (volume), `/opt/ton618/bin`, `/var/lib/ton618`. git `credential.helper` = `/opt/ton618/bin/ton618-daemon credential`.
  - `ENTRYPOINT ["/opt/ton618/bin/ton618-daemon","machine"]`.
- Build with `make machine-image`, tagged `ton618/machine:latest`.
- `CLAUDE_CONFIG_DIR=/workspace/.ton618/claude` so session JSONL lives on the volume and goes into the portable checkpoint.

## Portable checkpoint (W3)

- Captured inside the machine by a bash script embedded in the server (`internal/checkpoint/scripts/capture.sh`, `go:embed`) and run through ExecStream. No daemon subcommand: the image only needs bash, git, GNU tar and coreutils.
- The script streams a tar of per-checkout metadata plus files to stdout. The server stores every file, bundle and patch as a content-addressed blob (`blobs/sha256/..`) while reading the stream and writes the manifest to `checkpoints/<machineId>/<checkpointId>.json`.
- Contents, per git checkout under `/workspace` (`find -maxdepth 3 -name .git`, plus the linked worktrees under `/workspace/.ton618/worktrees`):
  - HEAD, branch, remote URL, upstream and local branch heads;
  - one git bundle of every commit not on a remote (`git bundle create … HEAD --branches --not --remotes`, which also covers unpushed branches and detached worktrees);
  - staged and unstaged binary diffs;
  - untracked non-ignored files of 2 MB or less (larger ones are listed as skipped). Ignored files such as `.env` and `node_modules` never leave the machine.
- Plus `/workspace/.ton618/claude` (session JSONL, ≤ 64 MB total) and every other non-repo file under `/workspace` (≤ 2 MB each; `node_modules`, virtualenvs, build and cache dirs skipped). The whole checkpoint is capped at 512 MB; over a limit, capture fails with a clear error.
- Skipped when `content_hash` (the manifest without timestamps, machine id or generation) equals the latest committed checkpoint's: the latest is returned and no row is written.
- Restore streams the reverse tar into `restore.sh` on a fresh instance after clone/prebuild. It first prepares everything without touching existing checkouts (clone missing repos, fetch bundles into temporary refs, check both patches apply on a throwaway index). Only then does it stash stray local changes, check out the branch at the captured HEAD, apply the staged patch to index and worktree and the unstaged patch to the worktree, and write the files. A failed restore leaves the workspace untouched and records `checkpoint.restore_failed`.

## Machine listener (W11) and local owner secret (W12)

Cloud machines are untrusted: code on them runs whatever an agent decides. They hold only their node token (`ton_nt_`) and per-turn tokens (`ton_tt_`). They never get the local owner.

**The problem.** In `TON618_AUTH_MODE=local` the person at this computer is the owner. Docker Desktop and Colima deliver container traffic for `host.docker.internal:<port>` to the host from `127.0.0.1`, and a container can send any `Host` header. So "loopback peer + local Host" cannot tell a container from the user: any container that guessed the main port could mint API keys, top up billing and read every thread.

**Local owner secret (W12).** At boot the server loads or creates `~/.ton618/local-secret` (`TON618_LOCAL_SECRET_FILE`, 0600, `ton_ls_` + 32 random bytes). Containers cannot read host files, so the secret is the boundary:

| Caller | How it presents the secret |
|---|---|
| `ton` CLI on the host (`apps/cli/src/runtime.ts`) | reads the file when no token is configured and the API URL is loopback; sends `Authorization: Bearer ton_ls_…` |
| Desktop app (`apps/desktop/src/main/index.ts`) | the main process adds the bearer header to renderer requests (HTTP and WebSocket) that go to its loopback API server |
| Desktop daemon (`ton618-daemon` without `--token`) | reads the file when its server URL is loopback; registers with it as kind `daemon` |
| Vite dev proxy (`apps/web/vite.config.ts`, bound to 127.0.0.1) | adds the bearer header to proxied `/api` and `/ws` requests (never `/gateway`) |
| Browser on the single-port server / docker compose | opens the login link `http://<server>/?ls=<secret>`, printed in the server log at startup (`TON618_LOGIN_BASE_URL` overrides the base). The link sets the cookie `ton618_ls` (HttpOnly, SameSite=Strict, Path=/) and redirects without the parameter. Cookies are per host, so the Vite origin `127.0.0.1:5178` sends the same cookie |

`TON618_LOCAL_TRUST` picks which tokenless callers are the owner:

- `secret`: only the secret (bearer or cookie). This is the default when machines are enabled (`TON618_MACHINES_ENABLED`, default true, registers the docker provider). Unknown values also mean `secret`.
- `loopback`: the pre-W12 rule, a loopback peer with a local `Host` header, or a peer in `TON618_AUTH_TRUSTED_NETWORKS`. This is the default when machines are disabled, so nothing changes for users without machines. The secret works in both modes.

Browser requests authenticated by an ambient credential (the cookie, a trusted loopback peer) pass CSRF checks on mutating `/api` calls: `Content-Type: application/json`, an `Origin` that is an app origin if present, and no `Sec-Fetch-Site: cross-site`. WebSocket upgrades check `Origin` the same way (an empty Origin means a non-browser client, which is allowed).

**Two listeners, one router.**

| Listener | Config | Serves | Tokenless callers |
|---|---|---|---|
| Main | `TON618_ADDR` (127.0.0.1:8618) | everything, plus the `?ls=` login link | the local owner only with the local secret (cookie); with `TON618_LOCAL_TRUST=loopback` also loopback peers with a local `Host`, and `TON618_AUTH_TRUSTED_NETWORKS` |
| Machine | `TON618_MACHINE_ADDR` (default: the main host with an **ephemeral port**, remembered per main address in `TON618_MACHINE_ADDR_FILE` = `~/.ton618/machine-addr.json` and reused on restart so sleeping machines keep their URL; `off` disables) | only `/ws/nodes`, `/gateway/*` and `/api/*` (no SPA, no `/ws/threads`, `/ws/events` or device pairing; non-canonical paths 404) | never: `auth.UntrustedListener` marks the request, so `Service.Resolve`/`TrustedPeer` return anonymous (401). The local secret is refused there too, and `NodeAuthenticator` refuses tokenless daemons. The `/gateway/v1` relay is unmetered, so it admits only turn tokens of a **magpie** route (the token records its `RouteKind`) or a `gateway`-scope key. Official and BYOK turns use the metered `/gateway/official` and `/gateway/r/{routeId}`. |

- The machine listener is bound at boot, before any URL is handed out. `main.go` rewrites `cfg.MachineAddr` to the bound address and calls `config.PublishMachineAddr`, so `MachineBaseURL`/`MachineWSURL` return the real port even from a config copy taken earlier. A port is never derived from the main port. If an explicit port is taken, the server logs a warning and machines use the main listener (tokens work there; tokenless container calls are refused).
- `/ws/threads/{id}` and `/ws/events` authenticate like `/api`:
  - the token comes from `Authorization` or `?token=`; `packages/core` `ThreadWSClient`/`WorkspaceWSClient` take `getAuthToken`;
  - API keys need `read` or `threads`; keys without `threads` get a view-only socket;
  - turn tokens get a view-only socket, and only for their own thread and its crew;
  - node tokens are refused.
- Docker targets and machine turns export a turn token as `TON618_TOKEN` for the `ton` CLI even when the model route needs none. That token has no route (`RouteID ""`), so it opens no gateway.

**Turn tokens are scoped (W12).** `api.TurnTokenMayCall` with a `TurnScope` (own thread, its target, its machine, its crew):

- Reads: what the agent briefs advertise (fleet, threads, targets, projects and their environment, environments and prebuilds, machines, billing account/usage/plans, models, usage, quotas, jobs, nodes, gateway status).
- Writes:
  - `POST /threads`: the handler pins it to the token thread's target and permission mode (a crew thread asked for on the agent's own cloud sandbox, or with `runOn: "cloud"` from a cloud thread or a bot with crew on cloud, gets a sandbox of its own), allows no captains, and sets `captainId` to the token's thread (or its captain);
  - turns, steer, cancel, btw, worktree and task stop/resume on its own thread and crew, with no permission-mode change on send;
  - its own target's routes.
- Refused (403): approval, plan and question decisions on any thread (a human decides), `PATCH`/`DELETE` threads, edit, rewind, compact, crew changes, API keys, billing writes, grants, devices, providers, environment writes, admin, and every other machine write.

**URLs handed to machines.** Never the main listener. Use these helpers:

- `cfg.MachineBaseURL()`: `TON618_PUBLIC_URL` if set, else the machine listener (the published bound address) with loopback and wildcard hosts rewritten to `host.docker.internal`.
- `cfg.MachineWSURL()`: `TON618_MACHINE_SERVER_WS` if set, else `MachineBaseURL` as `ws(s)://…/ws/nodes`.
- `envs.MachineServerWS(cfg)` is the same as `cfg.MachineWSURL()`.
- `coordinator.SetMachineServerURL(cfg.MachineBaseURL())` is wired in main.go. Machine turns then take their gateway base (`MachineGatewayURL`) and `TON618_API_URL` from it, unless the target's `Env["TON618_API_URL"]` overrides.

**W2 (controller) must:**

- set the daemon env `TON618_SERVER_WS = cfg.MachineWSURL()`;
- set the machine target's `Env["TON618_API_URL"] = cfg.MachineBaseURL()`;
- never derive either from `TON618_ADDR` or `api.ServerBaseURL`.

**Remote deployments.** With `TON618_PUBLIC_URL` set (Cloudflare machines, a VPS), machines use the public URL, normally a reverse proxy or tunnel to the main listener.

- Public callers then arrive with the public `Host`, so they are not the local owner even when the proxy connects from loopback.
- Non-loopback peers are anonymous unless they are in `TON618_AUTH_TRUSTED_NETWORKS`, as before.
- Don't put a container bridge in `TON618_AUTH_TRUSTED_NETWORKS` on a host that runs machines.

**docker compose.** The server runs in a container, so the host's browser arrives from the bridge, not loopback. The compose file sets `TON618_LOCAL_TRUST=secret` and keeps the secret in the `ton618_state` volume (`/var/lib/ton618/local-secret`). Sign in with the link in `docker compose logs ton618`. The host CLI uses `TON618_TOKEN=$(docker compose exec ton618 cat /var/lib/ton618/local-secret)`.

## GitHub App (W14)

ton618 has one **platform GitHub App** per server. People use it to sign in with GitHub and to choose which repositories cloud agents may use. Code: `internal/githubapp`, `internal/grants/github_sources.go`, `internal/api/handlers_github_auth.go`, `internal/auth/session.go`, migration `016_github_app`.

**One-time setup (the owner, on the server's computer):**

1. Run `ton github-app create` (optional `--org <org>`, `--name`, `--base-url`; the default base URL is `http://localhost:5178`, the Vite dev UI, which proxies `/api` to the server). The CLI asks the server for a manifest, writes a self-submitting form to `/tmp/ton618-github-app-<state>.html` and opens it. Settings → GitHub → "Create GitHub App" does the same in the browser.
2. On GitHub, click **Create GitHub App**. GitHub has no API or `gh` command for this; the [manifest flow](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest) is the official way.
3. GitHub redirects to `http://localhost:5178/settings/github-app/callback?code&state`. That page calls `POST /api/github-app/conversions`, which checks the state (kv, 1 h, single use) and exchanges the code (`POST /app-manifests/{code}/conversions`). The app id, slug, client id and permissions are stored in `github_apps`. The client secret, webhook secret and private key are sealed with `grants.SecretBox`; they are never logged and never returned. The CLI polls `GET /api/github-app` until the app appears.
4. Install the app on the repositories agents may use (`https://github.com/apps/<slug>/installations/new`), then sign in at `http://localhost:5178` with **Continue with GitHub** (or run `ton auth login`).

**Manifest choices**, checked against GitHub docs on 2026-12-11:

| Setting | Value | Why |
|---|---|---|
| `public` | `true` | A private app can only be installed on the account that owns it. |
| `request_oauth_on_install` | `false` | With it on, GitHub ignores `setup_url` and sends people to the callback without our state. Instead, `setup_url` = `<base>/settings/github?installed=1` (with `setup_on_update`) returns to ton618, which re-lists installations and offers sign-in. |
| Expiring user tokens | default | On by default for new apps: 8 h access token, 6 month refresh token. |
| Permissions | see list | contents, pull_requests, issues, statuses, workflows: write. metadata, actions, checks, members, email_addresses: read. |
| Webhooks | off | `hook_attributes.active: false`; no public URL locally. |

**Sign-in.**

- `GET /api/auth/github/login?return=` starts the OAuth web flow with PKCE S256. The state and verifier live in kv for 10 min. `redirect_uri` is the app's stored base URL + `/api/auth/github/callback`.
- `GET /api/auth/github/callback` exchanges the code, then reads `/user` and the primary verified email from `/user/emails`.
- Who may sign in:
  - The first GitHub user is linked to the local owner (`local-owner`, owner role).
  - `TON618_GITHUB_ALLOWED` (logins and `org:<name>`) admits others as `member`.
  - Everyone else gets `/signin?error=not_invited`.
- Storage and the session:
  - The user token pair goes into `user_github_tokens`, sealed with SecretBox, and is refreshed on demand.
  - Each signed-in user gets a `github_user` connector account (`user:<login>`).
  - The session cookie is `ton618_session`: HttpOnly, SameSite=Lax, Secure on https, 30 days. Only its sha256 is stored in `sessions`.
  - `auth.Service.Resolve` checks the cookie after bearer tokens and before the local-owner fallback, never on the machine listener.
- `POST /api/auth/logout` ends the session. `/api/admin/users` lists users, and `PATCH /api/admin/users/{id}` `{role}` changes a role; only owners manage owners, and the last owner stays.

**Repo access for cloud agents.** The GitHub connector mints per request. It is set up in `PlanGitHubSources`, and grants still decide whether a request is allowed at all:

| Request | Order of sources |
|---|---|
| Write (push, PRs, `gh` writes) | the thread creator's `github_user` token (pushes attributed to them) → a `github_app` installation token for that one repo → the host `gh_cli` login |
| Read (clone, fetch, `gh` reads) | a `github_app` installation token for that one repo with read-only permissions → the creator's token → `gh_cli` |

- Installation tokens are cached until 5 min before they expire.
- Installations live in `github_installations`. They are synced from users' tokens at sign-in and on Settings → GitHub refresh, and re-listed with the app JWT (RS256, stdlib) when a repo has no installation (at most every 30 s, since there are no webhooks).
- A grant bound to a specific account keeps that account.

**On the machine.**

- **git:** `ton618-daemon credential` sends the hint read/write (from the parent git command) with the request.
- **gh:** `/usr/local/bin/gh` is a shim to `ton618-daemon gh`. It finds the repo from `-R`/`--repo`, a `repos/<o>/<n>` API path or `origin`, asks the daemon socket for a token (`node.credential`, purpose `gh-api`), and execs `/usr/bin/gh` with `GH_TOKEN` in that process only. `ton618-daemon gh-token --repo o/n` prints one for scripts.
- No GitHub token is written to disk or to the machine's env. The daemon also removes `TON618_NODE_TOKEN` from its env, so agent processes never see it.

**Commit identity.**

- `Broker.Identity` returns the thread creator's linked GitHub account, else the host gh login, as `<login>` / `<id>+<login>@users.noreply.github.com`. The id is recorded at discovery.
- The daemon sets `git config --global user.name/user.email` plus `ton618.identity-source` through `node.git_identity` on every registration, and the coordinator runs `ton618-daemon git-identity --thread <id>` at each machine turn start (best effort, 5 s).
- With no account, or when grants deny, it removes only the values ton618 set before.

**Verified** with `TON618_GITHUB_E2E=1 [TON618_GITHUB_E2E_PUSH=1] go test ./internal/api -run TestGitHubMachineE2E`. A real `ton618/machine` container, using the host gh login, did all of the following:

- set its identity on register;
- ran clone and ls-remote, `gh api user` and `gh pr list -R SnowingFox/ton618`;
- showed no token in the agent env or files;
- pushed `test/machines-identity-20261211-0607`, which GitHub reports as authored by SnowingFox.

**Next:**

- Switch the remaining `gh_cli` uses (host repo pickers) to the app.
- Add a webhook endpoint (`installation`, `installation_repositories`, `push`) once ton618 has a public URL (`TON618_PUBLIC_URL`) and turn on `hook_attributes`.
- Port PR, CI and review status from Orca.

## Testing rules (all workstreams)

- Go tests use your own DB: `DATABASE_URL=postgres://bytedance@127.0.0.1:5432/ton618_test_machines_w<N>?sslmode=disable`. Create it first with `createdb -h 127.0.0.1 -U bytedance ton618_test_machines_w<N>`; skip if unreachable, as the existing tests do. Never use the `:5438/ton618` live DB.
- Docker tests: label everything `ton618.test=w<N>`, cap memory at 512 MB, clean up in `t.Cleanup`, and gate behind `TON618_DOCKER_TESTS=1` so `go test ./...` stays fast.
- TS: `bun run typecheck`, `bun test packages/core packages/views apps/cli`.
- Smoke servers: port 8650+N, DB `ton618_smoke_machines_w<N>`. Never restart :8618, never touch `~/dev/ton618`, never `docker rm` containers you didn't create.
- Commit on your branch (`feat/machines-w<N>-<slug>`) with conventional commits, ending with:
  `Co-Authored-By: Ton618 <noreply@ton618.dev>` and `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. No `[TMates]` (GitHub repo).

## Checkpoint storage (R2)

A thread's checkpoint (the portable checkpoint above, now keyed by thread) is **one object**: `ckpt/<threadId>/<unixMillis>-<sha12>.tar.zst`, a zstd tar (level 3) with `manifest.json` (manifest version 2, with `threadId`, per-checkout `base` and `unpushedCommits`/`changedFiles` counts) first and every distinct file, bundle and patch as `blobs/<sha256>` (`internal/checkpoint/archive.go`). Rows record `format=2`, `object_key`, `base_commit`, `env_version`, a JSON `summary` and the compressed size. Format 1 checkpoints (blob manifests) still restore. Superseding one deletes only its manifest, never the shared blobs.

- **Write path:** capture into a local spool → content hash; when it matches the thread's current checkpoint nothing is written → one `PutIfAbsent` (`If-None-Match: *`) → `CommitCheckpoint` supersedes the previous checkpoint and its object is deleted → `threads.checkpoint_expires_at = now + TTL`.
- **When:** every sleep (reason `idle` or `sleep`) and, debounced per sandbox by `Policy.CheckpointDebounce` (30 s), after every completed turn on a cloud machine (reason `turn`; `turn.Coordinator` → `machines.CheckpointScheduler` → `lifecycle.Controller.ScheduleCheckpoint`; skipped while a turn, boot or capture holds the sandbox). None right before a sleeping disk is reclaimed (7 d): the sandbox is asleep then and the capture at sleep is already its last state.
- **Restore:** v2 objects are unpacked into a spool (sha256-checked) and streamed to `restore.sh` like v1. In phase 1 the script now fetches the recorded `base` commit by id from origin when the clone lacks it (best effort, objects only), so a base that is on no branch anymore still restores.
- **Retention** (`checkpoint.Service.RunRetention`, hourly from the lifecycle controller as `machines.CheckpointRetention`): checkpoints of threads inactive for `TON618_CHECKPOINT_TTL` (168h) and of threads deleted over 7 d ago → object deleted, row `expired`, `checkpoint.expired` event. Superseded/failed rows older than 1 h whose object survived → object deleted. At most daily, an orphan sweep lists `ckpt/` and deletes unreferenced objects older than 48 h (object mtime or the time in the key). `GET /api/machines/config` exposes `policy.checkpointTtlSeconds`.
- **Driver:** `TON618_BLOB_DRIVER=local` (default, `TON618_BLOB_DIR`) or `r2` (`internal/blobstore/r2.go`, aws-sdk-go-v2 S3 client, region `auto`, `https://<account>.r2.cloudflarestorage.com`, checksums only when required). The server logs `checkpoint storage: …` on start.

| Variable | Meaning |
|---|---|
| `TON618_BLOB_DRIVER` | `local` (default) or `r2` |
| `TON618_R2_ACCOUNT_ID` | Cloudflare account id (endpoint `https://<id>.r2.cloudflarestorage.com`) |
| `TON618_R2_ACCESS_KEY_ID` / `TON618_R2_SECRET_ACCESS_KEY` | R2 S3 API token, Object Read & Write on the bucket only |
| `TON618_R2_BUCKET` | bucket, `ton618-checkpoints` by convention |
| `TON618_R2_ENDPOINT` | optional endpoint override (MinIO, a fake), path-style |
| `TON618_CHECKPOINT_TTL` | checkpoint lifetime after the thread's last activity (default `168h`) |

**Setup:** `scripts/r2-setup.sh` (wrangler via `npx`, after `npx wrangler login` once) creates the bucket, adds the lifecycle rules (`ckpt/` expire after 14 d as a backstop, incomplete multipart uploads aborted after 1 d) and prints the dashboard steps for the S3 token plus the lines for `~/.ton618/server.env` (mode 0600). `TON618_R2_LIVE_TEST=1 go test -run TestR2Live ./internal/blobstore/` checks the credentials with one object under `test/`.

## agent37 provider

`server/internal/machines/providers/agent37` (`client.go`, `provider.go`, `refs.go`, `webhook.go`) drives [agent37](https://www.agent37.com/docs/agents-api/) sandboxes, the production cloud sandbox pool. Each sandbox is an agent37 instance with a persistent disk; ton618 drives its lifecycle itself.

**Turning it on.** The provider registers only when both of these are set. Otherwise the server logs `agent37 provider disabled: <reason>` and docker stays the default:

- `TON618_AGENT37_API_KEY`;
- `TON618_PUBLIC_URL`, a public `https` host. Each sandbox's daemon dials `wss://<public host>/ws/nodes` from inside agent37. agent37 blocks private ranges, so loopback, private and `localhost` URLs are refused.

In production also set `TON618_MACHINE_DEFAULT_PROVIDER=agent37`.

| Env | Default | Meaning |
|---|---|---|
| `TON618_AGENT37_API_KEY` | (none) | `sk_live_…` workspace key. Sent only as `Authorization: Bearer`; never logged. |
| `TON618_AGENT37_URL` | `https://api.agent37.com/v1` | Sandbox API base. |
| `TON618_AGENT37_TEMPLATE` | `ton618-machine` | Workspace template of the machine image; `name@rev` pins a revision. |
| `TON618_AGENT37_REGION` | `us` | `us`, `eu` or `ap-south`. `eu` and `ap-south` run only `vm` or `performance` instances. |
| `TON618_AGENT37_TYPE` | `default` | `default`, `vm` (2.5x the rate) or `performance` (4x). |
| `TON618_AGENT37_WEBHOOK_SECRET` | (none) | `whsec_…` secret of the status webhook. Without it the webhook route is not mounted. |
| `TON618_MACHINE_DEFAULT_PROVIDER` | `docker` | `agent37` in production. |

**Sizes** (agent37 default-type shapes, `Capabilities.Sizes = [small medium large ultra]`):

| ton618 size | agent37 shape | Disk |
|---|---|---|
| small | 2 vCPU / 4 GB | 12 GB (shape max) |
| medium | 4 vCPU / 8 GB | 20 GB (shape max) |
| large (default) | 4 vCPU / 16 GB | 40 GB (shape max) |
| ultra | 4 vCPU / 32 GB | 64 GB (the tier; the shape allows 80) |

`hyper` and `bigguy` need the 8 vCPU / 64 GB shape, which is `vm` only, so agent37 does not offer them this round. The capabilities are `MaxVCPU 4`, `MaxMemoryGB 32` and `MaxDiskGB 64`, with `PersistentDisk`, `StopStart` and `NativeSnapshot` set and no snapshot TTL.

**Mapping.**

- **Refs.** `ProviderRef` and `VolumeRef` are both `agent37/<instanceId>`. agent37 has no detached volumes: the disk belongs to the instance.
  - When the controller recreates a generation and keeps the disk (`CreateRequest.VolumeRef`), the provider reuses that instance:
    1. It PATCHes the new env (new node token and generation).
    2. It rebuilds the container: restart if running, start if stopped, or start then restart if asleep, because a wake restores the old environment. When the size changed it resizes instead, which also rebuilds the container.
    3. It returns the same ref.
  - If the instance is gone, a fresh one is created.
- **Create** is `POST /instances` with:
  - `template` set to the project snapshot (`CreateRequest.NativeSnapshot`) or the base template;
  - the size's `resources`, the daemon `env`, `mount_path: /workspace` and `auto_sleep: false`;
  - `metadata {ton618_machine, ton618_gen, ton618_ws, ton618_scope, ton618_size}`;
  - an `Idempotency-Key` from `machineID/generation`.

  A snapshot that cannot boot the size (agent37 only grows a snapshot's disk) falls back to the base template; a project snapshot never gates boot.
- **Start** is `/start`, polled until `running`; a host move answers `202`.
- **Stop** is `/sleep`, which keeps memory and processes on a best-effort basis. It falls back to `/stop` if the sleep fails.
- **Destroy.** `Destroy(keepVolume)` calls `/stop`, keeping the disk; otherwise it calls `DELETE`. `DeleteVolume` deletes the instance.
- **Restart** (`machines.Restarter`) is `/restart`.
- **Inspect** is `GET /instances/{id}`, mapped as follows:
  - `provisioning` → creating;
  - `running`, `starting`, `restarting`, `updating`, `waking` → running;
  - `sleeping`, `stopped`, `stopping` → stopped;
  - `failed` → failed;
  - `deleting`, `deleted` → destroyed;
  - 404 → missing.

  For running and failed instances the provider also reads the `/logs` health. `oom_suspected`, or `resource_verdict.memory = critical`, adds "out of memory" to `Detail` for the crash-cause classifier.
- **List** is `GET /instances`, filtered client-side to `metadata.ton618_scope`, which is the same per-database scope as docker's. `MachineRef` answers from what List, Create and Inspect saw.
- **Available** is `GET /billing`. A workspace that is past due or has a balance ≤ 0 is unavailable. agent37 needs one day of the instance's running rate to create it.
- **Retries.**
  - The client retries 429, `try_again`, 5xx and transport errors with exponential backoff, jitter and `Retry-After`.
  - Create is not retried after `provisioning_failed`.
  - A snapshot is retried only after 429 or `try_again`, because a repeat would publish another revision.

**Why `auto_sleep` is off.** agent37's auto-sleep counts only inbound traffic to the instance URLs and exec as activity. It never counts the daemon's outbound WebSocket to ton618, so it would sleep sandboxes in the middle of a turn. ton618 sleeps them itself on idle (`/sleep`) and never sets `auto_sleep`. `KeepAlive` is a no-op.

**Project snapshots (L2).**

- `Snapshot(inst, name)` calls `POST /instances/{id}/snapshot {name}`. It publishes a workspace template under the requested name, fitted to `^[a-z][a-z0-9-]{1,62}$`, for example `ton618-p<project>-<tier>-<hash8>`.
- It polls `GET /templates/{name}` until the status is `ready` and returns `name@revision` together with the revision's `size_bytes`.
- `DeleteSnapshot` calls `DELETE /templates/{name}` (a 404 counts as deleted). That deletes every revision, so ton618 uses one template name per snapshot.
- The base template and `agent37-*` system templates are never deleted through this path.
- Storage costs $0.08/GB-month until the template is deleted.

**Machine template.** `make machine-template-agent37` publishes the machine image as the agent37 template `$TON618_AGENT37_TEMPLATE` (default `ton618-machine`). The run costs money, so ask first. Steps:

1. It builds `deploy/machines/bin` with `make machine-daemon MACHINE_ARCH=amd64`, because agent37 runs linux/amd64 only.
2. `scripts/agent37-template-build.sh` packs `deploy/machines` (the Dockerfile at its root) into a gzipped context of at most 1 GB.
3. It calls `POST /template-builds {name, size_bytes}`, `PUT`s the context to the presigned `upload_url`, calls `POST /template-builds/{id}/start` and tails `/template-builds/{id}/logs` until the build reads `succeeded`.
4. It pins the template `entrypoint` to the Dockerfile's `["/usr/bin/tini","--","/opt/ton618/bin/entrypoint.sh"]`.

`DRY_RUN=1` only packs the context and prints the requests. The disk mounts at `/workspace` (`mount_path`); the image keeps its binaries in `/opt/ton618/bin` and its user home outside the mount, so the mount hides nothing the image ships.

**Webhook (optional).** `POST /api/machines/providers/agent37/webhook` is mounted only when `TON618_AGENT37_WEBHOOK_SECRET` is set.

- **Auth.** The route needs no session; a Standard Webhooks signature authenticates it. The signature is HMAC-SHA256 over `webhook-id.webhook-timestamp.body`, keyed with the base64 secret after `whsec_`. Timestamps more than 5 minutes off are refused. The machine listener never serves the route.
- **Dispatch.** An `instance.status.updated` event with status `failed`, `stopped`, `sleeping` or `deleted` for an instance with `metadata.ton618_machine` calls `machines.InstanceEventSink.OnInstanceDown`. The lifecycle controller implements it in `lifecycle/instance_events.go`.
- **Recovery.** The controller starts the same `opRecover` wake flight the reconciler would, if all of these hold:
  - the machine is `ready` and no other operation is in flight on it;
  - the event's generation is current;
  - `Inspect` confirms the instance is not running.

  Events arrive out of order and are retried, so anything else is ignored.
- **Registration.** Register the webhook once with `POST /v1/webhooks {"url":"<TON618_PUBLIC_URL>/api/machines/providers/agent37/webhook"}` and store the returned secret.
- **Limits.** agent37 sends no event when a process crashes inside a running instance. Disconnect detection still covers that case.
