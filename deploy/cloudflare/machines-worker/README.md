# ton618 machines worker (Cloudflare Containers)

A Worker plus Durable Objects that run ton618 cloud machines on
[Cloudflare Containers](https://developers.cloudflare.com/containers/). The ton618 server
drives it through the Go provider in `server/internal/machines/providers/cloudflare`, which
is registered only when `TON618_CF_WORKER_URL` and `TON618_CF_TOKEN` are set.

```
ton618-server ──HTTPS + Bearer──▶ Worker (src/router.ts)
                                   ├─ MachineSandbox DO "<machineId>" ── ctx.container (ton618-daemon machine)
                                   └─ Registry DO "index" (machine list)
container: ton618-daemon machine ──wss──▶ ton618-server /ws/nodes   (never through the worker)
```

- **One `MachineSandbox` Durable Object per machine**, addressed with `getByName(machineId)`.
  Its SQLite storage keeps the generation, the latest snapshot (id, size, expiry, whether the
  machine took it), the image, instance size, daemon env (holds the node token; never returned
  by the API), caller labels, `keepAliveUntil`, `lastActivity`, state and the last stop reason.
- **`durable_object` scheduling policy.** The DO chooses image or snapshot and instance size
  at `ctx.container.start()`. Snapshots only exist under this policy.
- **Keep-alive.** The daemon talks to ton618 directly, so the Durable Object sees no traffic
  and Cloudflare would stop the container shortly after the DO goes idle. After each start the
  DO sets `setInactivityTimeout(KEEPALIVE_WINDOW_MS)` (default 10 min, max 6 h) and an alarm
  every 60 s that re-arms it while `keepAliveUntil` is in the future. The constructor re-arms
  it too, because a restarted DO (deploy, eviction) loses both the timeout and `monitor()`.
  Leases are owned by the ton618 controller, which renews them through `/keepalive`. When a
  lease lapses and 2 more minutes pass with no renewal, the worker snapshots the container
  and stops it itself (`stopReason: keepalive_expired`). That way an unreachable controller
  never loses files.
- **Stop reasons.** `monitor()` records exits (`exited` with an exit code; non-zero means
  `failed`). A stop that happened while the DO was out of memory shows up as
  `stopped_unobserved`. Stops the worker makes itself record `stop_requested`,
  `keepalive_expired` and so on.
- **Fencing.** Every mutating call carries the generation. Older generations get `409
  stale_generation`. A start for the generation that is already running is an idempotent
  no-op. A newer generation replaces whatever is still running.

## HTTP API

Every route needs `Authorization: Bearer $TON618_CF_TOKEN`. Errors are
`{code, error, message}`, the same envelope as the ton618 server. Times are RFC 3339 (inputs
also accept epoch milliseconds).

| Route | Body | Result |
|---|---|---|
| `GET /v1/health` | | `{ok, version, snapshotDeletion}` |
| `POST /v1/machines/:id/start` | `{generation, image? \| snapshotId? \| resume?, instance?, env?, labels?, entrypoint?, enableInternet?, keepAliveUntil?}` | `{started, machine}` |
| `POST /v1/machines/:id/keepalive` | `{until, generation?}` | machine |
| `POST /v1/machines/:id/snapshot` | `{name?, generation?}` | `{snapshotId, name, sizeBytes, expiresAt}` |
| `POST /v1/machines/:id/stop` | `{snapshot, snapshotName?, reuseSnapshotWithinMs?, generation?}` | `{alreadyStopped, machine, snapshot?}` |
| `POST /v1/machines/:id/exec` | `{argv, timeoutMs?, cwd?, generation?}` | `{exitCode, stdout, stderr, timedOut, truncated}` |
| `GET /v1/machines/:id` | | machine: `{running, state, generation, snapshotId, snapshotOwned, labels (from inspect), stopReason, exitCode, keepAliveUntil, ...}` |
| `DELETE /v1/machines/:id[?generation=N]` | | `{deleted, snapshotId?}`: destroys the container and forgets the machine. A snapshot the machine took is returned for cleanup, not deleted |
| `GET /v1/machines` | | `{machines: [{machineId, generation, state, snapshotId?, updatedAt}]}` from the `Registry` DO |
| `DELETE /v1/snapshots/:id` | | Deletes through the Cloudflare REST API. Without `CF_API_TOKEN` + `CF_ACCOUNT_ID` it returns `501 snapshot_deletion_unavailable`, and snapshots expire 30 days after their last restore |

Start details:

- **Filesystem source:** `snapshotId`, else `image`, else (with `resume`) the stored snapshot
  or image, else `DEFAULT_IMAGE`.
- **`image`:** a key of `ctx.container.images` (`machine`) or a registry reference
  (`cloudflare/debian-trixie`, `registry.cloudflare.com/...`).
- **`instance`:** a named type (`lite` … `standard-4`) or `{vcpu, memoryMib, diskMb}`. The
  default is `{1, 4096, 20000}`.
- **`resume`:** reuses the stored env, labels, instance and entrypoint for fields the request
  leaves out. With nothing stored it returns 404, so the caller must send a full start.
- **Entrypoint:** defaults to `DEFAULT_ENTRYPOINT` (`/opt/ton618/bin/ton618-daemon machine`).
- **`enableInternet`:** defaults to true.
- **Labels:** the worker always adds `ton618.machine` and `ton618.gen`, leaving 8 caller
  labels under Cloudflare's limit of 10.
- **Limits:** env and label limits are validated up front (16 000 bytes per variable,
  640 000 total; label names 1–16 bytes, values ≤ 64 bytes).

`exec` is for debugging and health checks only. ton618 runs commands through the daemon
tunnel. Output is capped at 1 MiB per stream, and the provider never retries it.

## What a Cloudflare machine is (and is not)

| | Cloudflare | Notes |
|---|---|---|
| Disk | ≤ 20 GB, gone when the container stops | ton618 sizes promise 64 GB; Cloudflare machines get 20 GB |
| Sleep | snapshot + destroy | `snapshotContainer()` saves the writable root filesystem only: no memory, no processes, nothing under `/run` or mounts. The entrypoint runs again on restore |
| Snapshot lifetime | 30 days after creation or the last restore | Tied to the image it was taken from: after an image update, old snapshots cannot start the new image |
| Sizes | `small` (1 vCPU, 4 GiB), `medium` (2 vCPU, 8 GiB) | `large` and up exceed the 12 GiB / 4 vCPU per-instance account limit |
| Lifecycle | managed: the instance stops when the DO is idle past the inactivity timeout | The worker keeps it alive while the controller's lease lasts |

## Outbound traffic and credentials

Containers start with `enableInternet: true` and no outbound interception. Cloudflare's
sandbox guides intercept `github.com` with `interceptOutboundHttps()` to inject a token held
by the Worker. ton618 does not need that:

- The machine never holds provider keys or GitHub tokens.
- Git uses `ton618-daemon credential`, a credential helper that asks the ton618 server's
  credential broker over the daemon's own WebSocket (`node.credential`).
- Model calls go to the ton618 gateway with a turn token.

Credentials therefore stay in the control plane, are scoped per grant and audited there, and
work the same on Docker and Cloudflare. Interception would also require the container to
trust Cloudflare's CA, and it is limited to 64 hostnames per container.

## Deploy

Prerequisites:

- A Cloudflare account with Containers (Workers Paid).
- Docker running locally: the deploy builds the machine image for `linux/amd64`.
- A machine image Dockerfile at `container/machine/Dockerfile` (`wrangler.jsonc`). The repo's
  `deploy/machines/` image was retired with the docker provider (TON-207); this worker is frozen
  with the operator-only machines, so bring your own image until machines are deleted. Without
  it, `wrangler deploy` stops at the missing Dockerfile.

```sh
cd deploy/cloudflare/machines-worker
npm install
npx wrangler login                  # or export CLOUDFLARE_API_TOKEN / CLOUDFLARE_ACCOUNT_ID

# Secrets. TON618_CF_TOKEN is required; any long random string, shared with the ton618 server.
openssl rand -hex 32 | npx wrangler secret put TON618_CF_TOKEN
# Optional: let the worker delete snapshots (token needs Containers Write).
npx wrangler secret put CF_API_TOKEN
# and set CF_ACCOUNT_ID (plus CF_SNAPSHOT_JURISDICTION for eu/fedramp registries) under "vars"

npm run deploy                      # = wrangler deploy --config wrangler.jsonc
```

Then point the ton618 server at it:

```sh
export TON618_CF_WORKER_URL=https://ton618-machines.<subdomain>.workers.dev
export TON618_CF_TOKEN=<the same token>
export TON618_CF_IMAGE=machine      # image name in wrangler.jsonc (default "machine")
# Daemons inside Cloudflare must reach the server over the public internet:
export TON618_PUBLIC_URL=https://ton618.example.com   # → wss://ton618.example.com/ws/nodes
```

About `cf` (the Cloudflare CLI, v0.8.0 here): `cf dev`/`cf deploy` read only
`cloudflare.config.ts`. In this Wrangler project, `cf dev` runs Wrangler with the new-config
flag and stops with
`Error: cloudflare.config.ts is required when --experimental-new-config is enabled.`
The container schema bundled in cf 0.8.0 also only knows the `regional | moon | default`
scheduling policies, not `durable_object`. This project therefore stays on Wrangler
(≥ 4.141; pinned `^4.173.0`), where `npx wrangler dev` / `npx wrangler deploy` work. Use
`cf` for account tasks, for example `cf containers snapshots list` on newer cf releases.

## Local development

Containers run on local Docker. `wrangler.local.jsonc` builds a tiny smoke image
(`container/dev/Dockerfile`, `FROM node:22-bookworm`, main process `sleep infinity`), so no
ton618 daemon image is needed.

```sh
cp .dev.vars.example .dev.vars      # TON618_CF_TOKEN=...
npm run dev                         # wrangler dev --config wrangler.local.jsonc --port 8787
```

Local caveats (Colima on Apple silicon):

- **Platform.** Wrangler always builds dev images for `linux/amd64`, so the base image's amd64
  variant must be present or pullable. Colima runs it through qemu binfmt.
- **Docker Hub.** Wrangler also pulls the egress sidecar `cloudflare/proxy-everything` from
  Docker Hub. When Docker Hub is unreachable (pulls fail with `EOF`), use the GCR mirror:
  ```sh
  docker pull --platform linux/amd64 mirror.gcr.io/library/node:22-bookworm
  docker tag mirror.gcr.io/library/node:22-bookworm node:22-bookworm   # only if the tag is missing
  export MINIFLARE_CONTAINER_EGRESS_IMAGE="mirror.gcr.io/cloudflare/proxy-everything@sha256:0ef6716c52430096900b150d84a3302057d6cd2319dae7987128c85d0733e3c8"
  ```
- **Docker socket.** With several Docker contexts, set
  `DOCKER_HOST=unix://$HOME/.colima/default/docker.sock`.
- **Snapshots work locally.** workerd emulates `snapshotContainer()` with Docker images and
  volumes, and restore brings files back.
- **Snapshot deletion does not.** `DELETE /v1/snapshots/:id` returns 501 unless
  `CF_API_TOKEN`/`CF_ACCOUNT_ID` are set, and with them it calls the real Cloudflare API.
- **Reaching the dev server.** A local ton618 server is reachable from local containers at
  `host.docker.internal`:
  `TON618_MACHINE_SERVER_WS=ws://host.docker.internal:<port>/ws/nodes`.
- **Daemon image.** To run the real daemon locally, point `images.machine.dockerfile` in
  `wrangler.local.jsonc` at your own machine Dockerfile (the repo's `deploy/machines/` image was
  retired in TON-207) and drop `DEFAULT_ENTRYPOINT`.

Smoke test (token from `.dev.vars`):

```sh
T=$(grep TON618_CF_TOKEN .dev.vars | cut -d= -f2); B=http://127.0.0.1:8787
curl -H "Authorization: Bearer $T" -X POST $B/v1/machines/demo/start -d '{"generation":1,"instance":"basic"}'
curl -H "Authorization: Bearer $T" -X POST $B/v1/machines/demo/exec  -d '{"argv":["uname","-a"]}'
curl -H "Authorization: Bearer $T" -X POST $B/v1/machines/demo/stop  -d '{"snapshot":true}'
curl -H "Authorization: Bearer $T" $B/v1/machines/demo
curl -H "Authorization: Bearer $T" -X DELETE $B/v1/machines/demo
```

Wrangler labels everything it creates with `dev.workerd.session`. Stopping `wrangler dev`
removes the containers. Snapshot images and volumes outlive the session; remove them with
`docker image rm` / `docker volume rm` when you are done.

## Tests

```sh
npm run typecheck     # tsc --noEmit
npm test              # vitest: router, auth, validation, Durable Object logic on a fake ctx.container
```

Go provider: `cd server && go test -race ./internal/machines/providers/cloudflare/`. It runs
against an httptest fake of this API.
