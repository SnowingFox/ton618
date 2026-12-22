# Cloud sandboxes: shared contract (TON-201 / TON-203 server, TON-204 UI)

Read this before touching cloud code. Types live in `server/internal/protocol/cloud.go` and `packages/core/protocol/cloud.ts`, which are exact mirrors. API client methods are in `packages/core/api/client.ts` (`// Cloud sandboxes`), hooks in `packages/core/queries/cloud.ts`, and fixtures in every state in `packages/core/fixtures/cloud.ts` (`@ton618/core/fixtures/cloud`).

## Model

- **Cloud** is the user-facing name. A **cloud sandbox** is disposable compute for one thread (`kind: "thread"`) or for one project's environment prebuild (`kind: "prebuild"`). Sandbox rows are history and are never deleted.
- A **provider** is a type: `e2b` now, more later. `fake` exists only in local auth mode for dev and tests.
- A **service** is one configured endpoint of a provider. A provider can have several. Services are operator-only and kept in the `cloud_services` table. When `E2B_*` env is set, it seeds one read-only service named `default` (`source: "env"`).
- **Choosing a service on create**:
  - Services are tried in `priority` order (lower first).
  - A service is skipped when it is disabled, unhealthy (circuit open), or at `maxRunning`.
  - A retryable failure (5xx, timeout, capacity) moves on to the next service. Each failed try is a `create_attempt_failed` event.
  - Affinity: the service that holds the project snapshot is preferred when it is healthy. Any other service starts the sandbox from the template.
- **Pinned**: every later call for a sandbox (connect/resume, timeout, pause, kill, exec, snapshot) goes to the service it lives on. If that service is down, the sandbox is `unavailable` (display `"unavailable"`, never failed), and the thread's next turn starts a fresh sandbox elsewhere.
- **Request id**:
  - Every sandbox gets a ton618 request id at create time: `req_` followed by 24 lowercase base32 characters, unique, stored on the row.
  - Every provider call for that sandbox sends it as `X-Request-Id`, alongside `Idempotency-Key` on create.
  - Every event stores the request id of the call that caused it. A user or admin action gets its own per-call id.
  - The provider's own request or trace id, when its response carries one, is stored as `providerRequestId`.
  - Server log lines about a sandbox include `request_id=`.
  - Users quote the request id when something goes wrong.
- **Snapshots are keyed by git**: `(workspace, normalized repo remote, branch)`, with one latest snapshot per key. There is no history and there are no checkpoints. Projects on the same repo share snapshots.
  - A multi-repo project keys on its primary repo and branch, and records the other repos' commits in `otherRepoCommits`.
  - A prebuild sandbox runs the setup and saves the snapshot. A rebuild replaces the key's snapshot and deletes the old one at its service; the reconciler retries failed deletes.
  - A snapshot lives on one service. Sandboxes prefer that service when it is healthy.
  - **Lookup when a sandbox starts**: the thread's branch snapshot, then the repo's default-branch snapshot, then the base template with full setup. After starting from a snapshot, the sandbox runs `git fetch`, switches to the thread's branch, and runs `refresh` only if the lockfile or setup inputs changed.
  - **Prebuilds**:
    - The default-branch snapshot is built on first use, on a setup or config change, on a lockfile change, or by a manual Rebuild.
    - A branch snapshot is built only on the first cloud use of a non-default branch whose lockfile or setup inputs differ from the default branch's. Otherwise the default-branch snapshot is reused.
  - **Expiry**: `lastUsedAt` is set whenever a sandbox starts from the snapshot. A snapshot unused for `TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER` (default 168h, i.e. 7 days) is deleted at its service and its row removed. The reconciler runs expiry with retries.
  - **Released with the last project** (TON-212): when the workspace's last project on a repo is deleted, or moves to another repo (its repo URL changes, or another folder becomes its primary), the repo's snapshot rows are removed in the same transaction. Their refs (current and still-pending) go to `cloud_snapshot_deletes`. Project deletion and primary-folder changes trigger an immediate attempt. The reconciler drains the queue in batches, retrying failures until the service confirms. While another project still uses the repo, its snapshots stay. A build that finishes after its row went queues its new snapshot for deletion too. A queued ref that a rebuilt row holds again (the project was added back) is dropped from the queue, not deleted.
  - **E2B named snapshots**: the stable display name is `ton618-<repo-slug>-<hash>:<branch-slug>`. Each build gets a distinct provider template (`ton618-<repo-slug>-<generation>:<branch-slug>`) so a late build or delayed delete cannot overwrite or delete a replacement.
    - Create with `POST /sandboxes/{id}/snapshots {name}`.
    - Start a sandbox with `templateID` = the snapshot id.
    - Delete with `DELETE /templates/{id}`. For a legacy template still used by another branch, delete only the released tag (`DELETE /templates/tags`), never the whole template.
  - **Evicted by the service**: lookups fall back, the row is marked `missing`, and a rebuild is queued only for the default branch.

## The sandbox is stateless

Nothing may live only in a sandbox. The default (like E2B) is to **kill** the sandbox at its timeout: 5 minutes after the last turn, with a heartbeat keeping it alive while a turn runs. `TON618_CLOUD_IDLE_ACTION=pause` keeps it instead, and the paused retention then applies.

- At the end of each cloud turn the daemon makes sure the thread branch is pushed. The agent is told to commit and push before it finishes a turn. A thread without a branch to push (a folder copy, carried local work, or no project code) saves its files on the server instead.
- The next sandbox gets everything back through injection.

### Saving before a sandbox ends (TON-362)

Every way a sandbox ends follows one rule: idle, longest run, End, archive, move to a device, project deletion, paused retention and the provider's own timeout. **Save first. "Nothing to save" and "saved" let it end. "Could not save" keeps its disk.**

What is saved:
- **A git checkout**: uncommitted changes are committed as `WIP: …` on the **thread's own branch** and pushed. The default branch and other people's branches are never touched. If the push is refused, the changed files are kept on the server instead.
- **A folder copy or carried local work**: its change set, as before (TON-213).
- **Everything else under the workspace**: files next to the checkout, all files of a thread with no git remote and no uploaded folder, and repositories created in the sandbox (their files, not their history). They are stored as one change set with the folder caps, ignore rules and secret deny list, for 7 days, and come back in the `restore_files` step. `GET /threads/{id}/cloud-changes` reports them as `workspace`; the ZIP has them under `workspace/`.

How it went is on the sandbox:

| `saveState` | Meaning | What happens to the sandbox |
|---|---|---|
| `saved` / `nothing` | Everything is stored, or there was nothing new | It ends (or pauses, with `TON618_CLOUD_IDLE_ACTION=pause`) |
| `failed` (`saveError`) | Some files are only in the sandbox: no answer, over a cap, a file over the per-file cap, commits that can't be pushed | Tried 3 times, one reconcile pass apart, then **paused whatever the idle action is** (reason `not_saved`) |
| `discarded` | A person ended it with `{discard: true}` | It ends |

- `unsaved` is true on a paused or ended sandbox that was used after its last good save. The thread says so, with the reason and `expiresAt`.
- **Bounded**: a sandbox with unsaved files is kept for the paused retention, counted from the first failed save, however often it is woken. It is woken for one more save shortly before the deadline. A service that can't pause keeps it running for at most 24 h.
- A paused sandbox is woken and saved before anything deletes it. If its agent doesn't start, or its service is down, it is kept, and a turn fails with the reason instead of starting an empty sandbox.
- `POST /cloud/sandboxes/{id}/kill` and moving a thread to a device answer `409 cloud_work_not_saved` when the files can't be saved. Deleting a thread deletes its files.
- Sandboxes are created with the provider's timeout action set to pause wherever the service supports it: that timeout only fires when ton618 was not there to save first.

What is not kept, by design: secret files (the count is on the event), ignored and generated directories, symlinks, and, when a branch can't be pushed, commit messages and deletions of that checkout (its changed files are kept).

### Opening a sandbox without a turn

Waking a sandbox for Shell, Desktop or a preview runs the same injection steps as a turn, except the harness, through the same code and lock, so a turn and a shell that race restore once. The sandbox opens once steps 2 to 4 are done; setup and startup entries go on behind it. `filesState` is `restoring`, `ready` or `failed` (`filesError`). Until it is `ready`, a shell shows "Restoring files", `desktop/start` answers `409 files_restoring`, and file routes answer `409 sandbox_not_running` with that text. After a failure they show the reason, and opening again retries. A failed restore is never saved over the stored copy.

## Model routes

A sandbox uses only a gateway route selected for the turn (Magpie, BYOK, or Official where enabled). No route is `cloud_no_route`. A personal subscription route is `cloud_subscription`, including for the owner with a web sign-in. Refuse it before sandbox creation or reuse, including for side questions. Never put a provider login in a sandbox, proxy a stored subscription, or switch to another route automatically.

[Anthropic](https://code.claude.com/docs/en/legal-and-compliance#authentication-and-credential-use) rules out third-party intermediation of Claude subscription credentials. [OpenAI's Codex gateway flow](https://developers.openai.com/codex/enterprise/connect-to-a-gateway#sign-in-with-chatgpt-through-a-gateway) requires a signed-in client to supply its ChatGPT credential. It does not document a third-party cloud service substituting a stored personal sign-in for a turn token.

## Injection (after every create or resume, in this order)

Each step is a `thread.checkoutStatus.steps` entry with a stable id. **Every step is listed on every start** (TON-209): a step with nothing to do has status `skipped` and its reason in `detail` ("skipped: ton618 has no git remote (its folder is on MacBook)", "skipped: inputs unchanged", "skipped: no startup entries"). The block is also kept on the turn (`TurnRecord.setupStatus`), so every turn shows its own steps after a reload. A cloud turn never runs in a device path: its cwd is the sandbox worktree, else the project checkout, else `/workspace`. When the sandbox has no project code (no project, no git remote, an empty project), `sandbox.noCode`/`noCodeReason` say why and the agent brief says it in one line.

| # | Step id | Label | What happens |
|---|---|---|---|
| 1 | `agent_bootstrap` | Bootstrap agent | Start `ton618-daemon sandbox` with a scoped `sandbox` node token and `TON618_NODE_ID=sandbox-<id>`, and wait for it to register |
| 2 | `git_fetch` / `folder_sync` | Fetch \<repo\> / Upload folder | Clone (from template) or `git fetch` (from snapshot); credentials come from the `node.credential` helper (no token on disk), and a transient network failure (remote end hung up, early EOF, connection reset, timeout, 5xx) is retried once after a 2 s backoff with detail ending in "retried once" (TON-212; auth and not-found never retry; prebuild clone does the same). For non-git folder projects on explicit Continue in cloud, uploads a capped `tar.zst` in 16 MB resumable parts and unpacks under `/workspace/<folder>` with a sandbox-only git baseline (or uses a ≤7d server copy when the device is offline) (TON-213) |
| 3 | `git_checkout` | Switch to \<branch\> | Check out the thread's branch, creating it from the default branch when it is new (detail "new from main") |
| 3b | `local_changes` | Apply local changes | On explicit Continue in cloud for a git project, applies the device's git bundle overlay (unpushed commits + staged/unstaged/untracked ≤2 MB; never pushes temp branches to the user's remote) |
| 3c | `restore_files` | Restore files | Puts back files saved from the thread's last sandbox that are not part of the project (TON-362). Listed only when there are some |
| 4 | `env_inject` | Write project secrets | Project env vars and secrets go into a protected file outside the repos (`0600`, sourced by shells). Values are never shown. They are scrubbed before every snapshot, and a prebuild fails if the scrub can't be verified |
| 5 | `harness_config` | Configure harness | Thread harness config, MCP and instructions (detail "MCP · instructions") |
| 6 | `refresh` | Run refresh / Run setup | `initialize` from the template. From a snapshot, `refresh` runs only if the setup or lockfile inputs differ from the snapshot's (detail "skipped: inputs unchanged") |
| 7 | `startup:<name>` | Start \<entry\> | Startup entries |
| 8 | `ton_cli` | Install ton CLI | The server's `ton` CLI bundle is synced to `$HOME/.ton618/cli`, and `$HOME/.ton618/bin` goes first on the agent's PATH. It is listed only when something happened: `completed` with the bundle's short sha when it was (re)installed, `error` when the install failed (the turn runs anyway), or `skipped: this server has no ton CLI bundle` on the turn that started the sandbox (TON-347) |
| — | — | — | The conversation continues through TON-141 carry-over (server-side) |

`sandbox_request` and `sandbox_start` / `sandbox_resume` (or `sandbox_reuse`, "Use running sandbox", for a later turn on the same sandbox) come before these, then `snapshot`: "Restore snapshot <name>" (detail `a1b2c3d · 1.2 GB · 2d old`), or skipped "No snapshot yet" (building one in the background), "Snapshot unavailable (404)" (set up from scratch), or why snapshots don't apply. `agent_restart` replaces `agent_bootstrap` after a filesystem-only resume. A harness CLI that isn't in the sandbox is installed in `harness_config`; when that fails the turn ends early with `errorCode: "harness_missing"` ("OpenCode isn't available in this cloud sandbox").

**Snapshot builds** record their steps on the snapshot (`CloudSnapshot.buildSteps`, `buildRequestId`): `start_sandbox`, `clone` (detail `main @ a1b2c3d`), `initialize` (skipped without a script), `scrub`, `snapshot`, `saved` (detail `<name> · 1.2 GB`), live while building. A failed step keeps the last lines of the build log in `output`; later steps are dropped. A prebuild sandbox's detail returns the same steps as `CloudSandbox.setupSteps`. The thread that queued a build carries `sandbox.snapshotBuildId`/`snapshotBuildBranch` for its "Building a snapshot for main in the background · View" line.

**Sizes**: project environment `size` > workspace default (`PATCH /cloud/default-size`, Devices › Cloud) > `TON618_CLOUD_DEFAULT_SIZE`. A change applies to the next sandbox. Sizes carry `ratePerHourMicros` only when the operator set `TON618_CLOUD_RATE_*` (`CloudConfig.ratesSet`).

## States

| state | display | meaning |
|---|---|---|
| `requested` | starting | a turn asked; admission pending |
| `creating` | starting | provider create in flight (maybe trying several services) |
| `running` | running (or "Working" when `busy`) | live |
| `pausing` | paused | pause in flight |
| `paused` | paused | provider holds files (+ memory when `pauseMode: "full"`); deleted after the paused retention |
| `resuming` | starting | connect/resume in flight |
| `killing` | ended | kill in flight |
| `killed` | ended | terminal; `endReason` says why |
| `failed` | failed | terminal; never ran (admission or create failed) |
| (any live state) + `unavailable: true` | **unavailable** | its service is down right now; `serviceProblem` says why |

End reasons: `request`, `retention`, `idle` (idle action = kill), `max_run`, `thread_deleted`, `moved`, `template_outdated`, `lost`, `orphan`, `create_failed`, `out_of_credits`, `limit_reached`, `provider_unavailable`, `admin`, `provider_error`, `prebuild_done`, `broken_snapshot`.

Event types:
- Lifecycle: `requested`, `admission_refused`, `creating`, `created`, `create_failed`, `create_attempt_failed`, `pausing`, `paused`, `pause_refused`, `resuming`, `resumed`, `killing`, `killed`, `updated`.
- Agent and service: `agent_connected`, `agent_disconnected`, `service_unavailable`, `service_available`.
- Turns and user actions: `turn_started`, `turn_ended`, `extended`.
- Files (TON-362): `wip_pushed` (data: `branch`, `commit`), `work_saved` (`files`, `size_bytes`, `secrets`), `nothing_to_save`, `wip_failed` (`error`, `attempt`), `work_discarded`, `files_restored`, `restore_failed` (`error`).
- Prebuilds: `setup_started`, `setup_finished`, `snapshot_saved`, `snapshot_failed`, `snapshot_expired` (on the prebuild sandbox that built it; also logged with the request id).

Event `data` keys: `pause_mode`, `resume_mode`, `run_ms`, `vcpu`, `memory_mb`, `set_timeout`, `started_from`, `snapshot_ref`, `size_bytes`, `ok`, `warnings`, `error`, `retryable`, `attempt`, `status`, `duration_ms`.

## Routes (all under `/api`, JSON, errors `{code, error, message}`)

Members see their own sandboxes. Workspace owners and admins see every sandbox in the workspace. Operator routes (`/api/admin/cloud/*`) follow the billing-operator rule (`TON618_OFFICIAL_OWNER_USER_ID`, or the local owner in local auth mode) and are never open to workspace admins or turn tokens.

| Route | Who | Turn token | Returns |
|---|---|---|---|
| `GET /cloud` | member | read | `CloudConfig` |
| `GET /cloud/sandboxes?state=&threadId=&projectId=&ownerId=&kind=&from=&to=&cursor=&limit=` | member (own) / admin | read (own thread only) | `CloudSandboxPage` |
| `GET /cloud/sandboxes/{id}` | owner / admin / thread readers | own thread only | `CloudSandboxDetail` |
| `GET /cloud/sandboxes/{id}/events?cursor=&limit=` | owner / admin | own thread only | `{events, next?}` |
| `GET /cloud/sandboxes/{id}/metrics?range=15m\|1h\|6h\|24h` | owner / admin | no | `CloudSandboxMetric[]` |
| `GET /cloud/sandboxes/{id}/logs?cursor=&level=&limit=` | owner / admin | no | `CloudSandboxLogPage` |
| `POST /cloud/sandboxes/{id}/pause` | owner / admin | **no** | `CloudSandbox` |
| `POST /cloud/sandboxes/{id}/resume` | owner / admin | **no** | `CloudSandbox` |
| `POST /cloud/sandboxes/{id}/kill {discard?}` | owner / admin | **no** | `CloudSandbox` (409 `cloud_work_not_saved` when its files can't be saved; `discard` deletes them) |
| `POST /cloud/sandboxes/{id}/timeout {minutes}` (1..240) | owner / admin | **no** | `CloudSandbox` |
| `GET /threads/{id}/sandbox` | thread readers | own thread | `CloudSandbox` or 204 |
| `GET /threads/{id}/cloud-usage` | thread readers | own thread | `CloudThreadUsage` (sandbox count, runs, time, cost, newest sandbox live or ended; costs only for full viewers) |
| `GET /threads/{id}/cloud-changes` | thread readers | own thread only | `ThreadCloudChanges` (whether a downloadable change set exists, works offline) |
| `GET /threads/{id}/cloud-changes/download?format=zip\|patch` | thread readers | own thread only | ZIP (`files/`, `deleted.txt`, `changes.patch`) or unified `.patch`, works while device is offline |
| `POST /threads/{id}/cloud-changes/apply` | thread editors + device owner | **no** | `{applied, result?}` (applies pending folder change set back to device, conflicts as `<name>.cloud`) |
| `GET /projects/{id}/cloud-folder-copy` | project readers (own copies) | own thread's project only | `{copies: CloudFolderCopyInfo[]}` (≤7d retained folder copies) |
| `PATCH /cloud/default-size {size}` | workspace owners and admins | **no** | `CloudConfig` (422 `unknown_size` off the ladder; `""` = deployment default) |
| `GET /projects/{id}/cloud-snapshots` | project readers | read | `CloudProjectSnapshots` (the primary repo's snapshots, default branch first) |
| `GET /projects/{id}/cloud-snapshots/{snapshotId}/log` | project readers | read | `{log}` |
| `POST /projects/{id}/cloud-snapshots/rebuild {branch?}` (no branch = default) | project editors | **no** | `CloudSnapshot` |
| `GET /admin/cloud` | operator | **never** | `CloudAdminOverview` |
| `POST /admin/cloud/services` | operator | **never** | `CloudService` |
| `PATCH /admin/cloud/services/{id}` | operator | **never** | `CloudService` |
| `DELETE /admin/cloud/services/{id}` | operator | **never** | 204 (409 while it holds live sandboxes) |
| `POST /admin/cloud/services/reorder {ids}` | operator | **never** | `CloudService[]` |
| `POST /admin/cloud/services/{id}/test` | operator | **never** | `CloudServiceTestResult` |
| `GET /admin/cloud/sandboxes?q=&workspaceId=&serviceId=&…` | operator | **never** | `CloudSandboxPage` (cross-workspace) |
| `GET /admin/cloud/sandboxes/{id}` | operator | **never** | `CloudSandboxDetail` |

Search fields for `q`: request id, sandbox id, provider sandbox id, thread code or id, workspace id or name.

Threads:
- `POST /threads {runOn: "cloud", cloudSize?}` creates a cloud thread.
- `PATCH /threads/{id} {runOn: "cloud"}` is **Continue in cloud**. It is refused with 409 while a turn is live.
- `Thread.runOn` is `"cloud"` for cloud threads. Their `targetId` is the workspace's virtual cloud target (`kind: "cloud"`), which `GET /targets` and every device list hide.

Usage: `GET /usage/summary` returns `cloud?: CloudUsage` with `seconds`, `sandboxes`, `micros`, per-bucket `secondsSeries`/`microsSeries`, and the included machine minutes.

## Live updates

| Event | Payload | Scope |
|---|---|---|
| WS `cloud_sandbox.updated` | `{sandbox, threadId}` | the sandbox owner, workspace admins, and readers of its thread (state only) |
| WS `cloud_snapshot.updated` | `{cloudSnapshot, projectIds[], deleted?}` (`deleted` when it expired) | readers of those projects |
| WS `cloud_service.updated` | `{cloudService}` | the operator only |
| Stream `sandbox_status` on the thread | `{turnId, status, message?, sandboxId?, startedFrom?, requestId?}` | the thread |

`sandbox_status.status` is one of `requesting`, `starting`, `resuming`, `connecting`, `ready`, `failed`, `unavailable`. Reducers mirror it onto `TurnRecord.sandboxStatus` until `ready`.

`keys.ts` patches the list, detail, thread-sandbox, thread-usage and admin caches on `cloud_sandbox.updated`. The thread's live sandbox only moves forward: a newer sandbox replaces an ended one, and a late event about an older sandbox is ignored. The keep-alive heartbeat (new `expiresAt`) and the meter (run time, cost) broadcast too.

## Transcript (persisted, survives reloads)

- `thread.checkoutStatus.sandbox` is `{sandboxId, requestId, startedFrom, snapshotBranch?, snapshotCommit?, resumed?, snapshotBuilding?, snapshotUnavailable?, providerLabel?, serviceName?, size?}`. The settled line reads "Started from snapshot · main @ a1b2c3d" or "Setting up from scratch".
- `thread.checkoutStatus.steps` begins with stable ids:
  - `sandbox_request` ("Request sandbox");
  - `sandbox_start` ("Start sandbox"; detail is "E2B · default · Large" or "from snapshot · 6h old") **or** `sandbox_resume` ("Resume sandbox");
  - optionally `agent_restart` (resume on a filesystem-only endpoint).

  The checkout steps (`fetch`/`clone`, `refresh`/`initialize`) follow.
- A failed cloud start sets `TurnRecord.errorCode` to `sandbox_start_failed`, `out_of_credits`, `limit_reached` or `cloud_unavailable`, and `TurnRecord.sandboxRequestId` to the `req_…` id.

## Configuration (env)

**E2B endpoint.** These are the official E2B SDK names, with the same meaning and precedence. They seed the `default` service:

| Env | Default | Meaning |
|---|---|---|
| `E2B_API_KEY` | none (required) | Sent as `X-API-Key` |
| `E2B_DOMAIN` | `e2b.app` | Sandbox domain: `https://<port>-<id>.<domain>` when `E2B_SANDBOX_URL` is unset |
| `E2B_API_URL` | `https://api.<E2B_DOMAIN>` | Control-plane base; `http://` is allowed |
| `E2B_SANDBOX_URL` | unset | One sandbox endpoint for all envd and port traffic, routed by the `E2b-Sandbox-Id` and `E2b-Sandbox-Port` headers; `http://` is allowed |
| `E2B_MEMORY_SNAPSHOTS` | `auto` | `false` for filesystem-only endpoints (stop/start pause, filesystem snapshots) |
| `TON618_E2B_CA_FILE` | unset | Extra PEM CA |
| `TON618_E2B_TEMPLATE` | `ton618-agent` | Base template. A bare template works: bootstrap creates `/workspace`, puts the agent in (uploaded from `TON618_DOWNLOADS_DIR/daemon`, else downloaded) and installs the thread's harness CLI with npm when it isn't on PATH |
| `TON618_E2B_DESKTOP` | `auto` | Graphical desktop capability for the env-seeded service: `auto` (detect from `GET /templates/aliases/{template}`), `true`, or `false` |
| `TON618_E2B_DESKTOP_PORT` | `6080` | WebSocket VNC port inside desktop-capable templates (websockify/noVNC) |

## Capabilities and desktop contract (TON-223)

Each provider driver reports `Capabilities` (exposed on `CloudProviderInfo` in `GET /api/cloud`, `GET /api/cloud/sandboxes/{id}`, and `GET /api/admin/cloud`):

- `pty` — interactive PTY sessions through envd (gates the Shell tab). Default `true` for E2B, `false` for `fake`.
- `ports` — HTTP/WebSocket port routing (`<port>-<id>.<domain>` or `E2b-Sandbox-Port` header via `SandboxURL`). Default `true` for E2B, `false` for `fake`.
- `desktop` — on-demand XFCE + TigerVNC + websockify desktop stack inside the template (gates the Desktop tab). Default `auto` for E2B (`Check()` probes `GET /templates/aliases/{template}` for optional `{os, capabilities: {pty, desktop, ports, desktopPort}}`), overridable per service or via `TON618_E2B_DESKTOP`.
- `desktopPort` — WebSocket VNC port inside the sandbox when `desktop` is true (default `6080`).
- `template` / `os` — resolved base template alias and OS slug (e.g. `ubuntu-24.04`) when known.

On-demand desktop stack inside desktop-capable templates (never started at container boot):
- Launcher script: `/usr/local/bin/ton618-desktop {start|status|stop|resize}` (idempotent, flock-guarded; runs as `user`).
- TigerVNC (`Xtigervnc`) binds `127.0.0.1:5900` (`DISPLAY=:1`, default `1440x900`, `-SecurityTypes None -AlwaysShared -AcceptSetDesktopSize=1`) with `vncconfig` clipboard sync and XFCE4 + Google Chrome.
- `websockify` listens on `0.0.0.0:6080` (`--web=/usr/share/novnc`, canonical WebSocket path `/websockify`, `/` also accepted).
- **Security invariant:** ton618 creates every sandbox with `network.allowPublicTraffic: false`, so the E2B endpoint requires `e2b-traffic-access-token` on every non-envd port (including `:6080`). Only the ton618 server holds that token (from Create/Connect/Detail, never sent to browsers, URLs, or logs). Browsers talk only to ton618's authenticated WebSocket proxy, which injects the header upstream. Any direct request to `:6080` without a valid traffic token gets `403`.

**Policy**:

| Env | Default |
|---|---|
| `TON618_CLOUD_PROVIDER` | `e2b` when `E2B_API_KEY` is set or a service exists, else off; `fake` (local auth mode only) |
| `TON618_CLOUD_SIZES` | JSON ladder; fallback is `large` 4 vCPU / 8 GiB / 40 GiB and `xlarge` 8 / 16 / 80 |
| `TON618_CLOUD_DEFAULT_SIZE` | `large` |
| `TON618_CLOUD_HOSTNAME` | `cloud` (neutral container/VM hostname sent at create via `ton618.hostname` metadata so shell prompts show `user@cloud`, never a provider name) |
| `TON618_CLOUD_IDLE_ACTION` | `kill` (disposable) or `pause`. Either way files are saved first, and a sandbox that can't be saved is paused |
| `TON618_CLOUD_IDLE_AFTER` | `5m` (E2B's default timeout) |
| `TON618_CLOUD_TURN_TTL` | `5m` (kept alive by a heartbeat while a turn runs) |
| `TON618_CLOUD_PAUSED_RETENTION` | `168h` (paused sandboxes, including ones whose files couldn't be saved) |
| `TON618_CLOUD_MAX_RUN` | `24h` |
| `TON618_CLOUD_MAX_RUNNING` | `5` per workspace |
| `TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER` | `168h` (7 days unused, then deleted) |
| `TON618_CLOUD_FOLDER_MAX_FILES` | `20000` (non-git folder upload file count cap after ignores) |
| `TON618_CLOUD_FOLDER_MAX_BYTES` | `262144000` (250 MB uncompressed total cap after ignores) |
| `TON618_CLOUD_FOLDER_MAX_FILE_BYTES` | `26214400` (25 MB per file; larger files skipped and listed) |
| `TON618_CLOUD_RATE_VCPU_SECOND_MICROS` | E2B public rate (0.014 µ$ per vCPU-second, stored as nano-USD internally) |
| `TON618_CLOUD_RATE_GIB_SECOND_MICROS` | E2B public rate (0.0045 µ$ per GiB-second) |

**Server address seen from sandboxes**:

| Env | Default | Meaning |
|---|---|---|
| `TON618_CLOUD_AGENT_URL` | this server's `/api/cloud/agent/ton618-daemon?arch={arch}` | Where a sandbox downloads the agent when the server can't upload its own build (`TON618_DOWNLOADS_DIR/daemon`) and the template has none |
| `TON618_CLOUD_SERVER_URL` | `TON618_PUBLIC_URL` | The base URL everything inside a sandbox uses to reach the server: the agent's `/ws/nodes` dial (`ws`/`wss` to match the scheme), the turn's `TON618_API_URL` (the `ton` CLI), the model gateway and the agent download. Set it when sandboxes reach the server another way than browsers do (for example a relay on the sandbox network). `http://` is accepted, but node and turn tokens travel over that hop, so use plain http only on a private bridge between the sandbox network and the server. Without it (and without a public URL) Cloud reports "Public URL not set". |

## Network: what a sandbox must reach

Sandboxes need only these paths on `TON618_CLOUD_SERVER_URL`, all authenticated except the agent download. A relay in front of the server can be restricted to exactly this list; nothing browser-facing (the web app, `/ws/threads`, `/ws/events`, sign-in, OAuth callbacks, webhooks) is needed.

| Path | Who calls it | Auth |
|---|---|---|
| `/ws/nodes` (WebSocket upgrade) | the agent (`ton618-daemon sandbox`), for its whole life; git credentials and every command travel over it | scoped `sandbox` node token, valid only for node `sandbox-<id>` |
| `GET /api/cloud/agent/ton618-daemon?arch=` | bootstrap, only when the template has no agent; may answer `302` to the release download (`github.com`, `objects.githubusercontent.com`) | public (a release binary) |
| `/api/*` | the `ton` CLI and agents in a turn | bearer turn token (`ton_tt_…`); the turn-token allowlist applies server-side |
| `/gateway/official/*`, `/gateway/r/{routeId}/*`, `/gateway/v1/*` | the harness's model calls (provider keys never enter a sandbox) | bearer turn token of that route |

Outbound from the sandbox, besides the server: the git host of the project's repository (cloning and pushing use the agent's credential helper), and the package registries its setup scripts use.

## What an E2B-compatible endpoint must serve

| Route | Required |
|---|---|
| `GET /health` | yes |
| `POST /v2/sandboxes` (+ `Idempotency-Key`, `X-Request-Id`) | yes |
| `GET /sandboxes/{id}` | yes |
| `GET /v2/sandboxes?metadata=` | yes |
| `DELETE /sandboxes/{id}` | yes |
| `POST /sandboxes/{id}/timeout` | yes |
| `POST /v2/sandboxes/{id}/connect` | yes |
| `POST /sandboxes/{id}/pause` | no (without it, idle means kill) |
| `POST /sandboxes/{id}/snapshots`, `GET /snapshots`, `DELETE /templates/{id}` | no (without them, no project snapshot) |
| `GET /sandboxes/{id}/metrics`, `GET /v2/sandboxes/{id}/logs` | no |
| envd on port 49983: Connect-RPC `process.Process/Start` and `SendSignal`, `X-Access-Token` | yes |

The `providers/e2b/e2btest` package is a fake server that doubles as the contract suite.

Checking Cloud from your own computer (the 5-minute provider smoke, the fake provider; no tunnels, a local server can't receive sandbox connections): [LOCAL.md](./LOCAL.md).
