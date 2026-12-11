# Jobs system — background jobs

## What it owns

`server/internal/jobs` runs the two long-running server-side operations that must not block an
HTTP request: installing a coding CLI harness onto an execution target, and provisioning a cloud
devbox container on a host node. It keeps an in-memory ring of `protocol.BackgroundJob` records,
streams command output into capped log slices, re-probes the target after a successful install,
and fans lifecycle events (`job.started|progress|completed|failed`) out through the realtime hub.
It owns no persistence of its own: targets go through the `Store` interface, jobs themselves are
ephemeral.

## Entry points

- `server/internal/jobs/manager.go:80` — `NewManager`, wired in `server/cmd/ton618-server/main.go:109` with the store, node hub, realtime hub and workspace id.
- `server/internal/jobs/manager.go:106` — `List`, newest-first snapshots served by `GET /api/jobs`.
- `server/internal/jobs/manager.go:131` — `Wait`, blocks on a job's `done` channel until it finishes or the context expires.
- `server/internal/jobs/manager.go:166` — `StartHarnessInstall`, resolves the target's node, registers the job and launches the goroutine.
- `server/internal/jobs/manager.go:326` — `StartCloudDevboxProvision`, picks an online host node and starts devbox provisioning.
- `server/internal/jobs/manager.go:209` — `runHarnessInstall`, runs the installer script with `execTarget.ExecStream` and re-probes harnesses on success.
- `server/internal/api/handlers_jobs_gateway.go:14` — `handleListJobs`, `GET /api/jobs`, returns `[]` when no manager is configured.
- `server/internal/api/handlers_jobs_gateway.go:22` — `handleInstallTargetHarness`, `POST /api/targets/{id}/harnesses/{harness}/install`, 202 + job.
- `server/internal/api/handlers_jobs_gateway.go:51` — `handleProvisionCloudDevbox`, `POST /api/targets/cloud`, 202 + job.

## Invariants

- Every registered job is created in `running` status with `Progress: 10`, and only `completeJob` / `failJob` move it to a terminal status while stamping `CompletedAt`.
- `List`/`Get`/`Wait` always hand out deep copies; `cloneJob` clones `Logs` so callers can never mutate manager state (`manager.go:845`).
- `entry.done` is closed exactly once, by each `run*` goroutine's `defer close(entry.done)`; nothing removed from the map can still be waited on.
- Logs are bounded: at most `maxJobLogLines` (40) lines, each truncated to 400 characters, so a chatty installer cannot grow memory without limit.
- All job mutations and broadcasts happen under `m.mu`; the broadcast itself runs after unlocking, on a snapshot.
- A job's goroutine derives its context from `m.rootCtx` with a 10-minute timeout, so `Close` cancels in-flight work at shutdown.

## Sharp edges

- Ring eviction can drop a running job: at `maxRetainedJobs` the loop takes the first non-running entry but falls back to index 0 when all are running, so an active job disappears from `List` while its goroutine still writes (`manager.go:721-731`).
- Handler error mapping matches on substrings (`"offline"`, `"no online host node"`, `"unsupported harness"`) instead of typed errors, so rewording an error in the manager silently turns a 400/503 into a 500 (`handlers_jobs_gateway.go:39-43`, `:69`).
- Jobs are memory-only: a server restart loses all history and any client polling `GET /api/jobs` sees an empty array, while the orphaned node-side process keeps running.
- Log truncation is lossy in both directions — the 400-character cut and the 40-line tail drop earlier context, so late failure diagnosis often lacks the first error (`manager.go:831`).
- Progress is advisory: values are set stage-by-stage in the `run*` functions, not enforced monotonic, and consumers that assume 0..100 ordering can regress on early log lines.
