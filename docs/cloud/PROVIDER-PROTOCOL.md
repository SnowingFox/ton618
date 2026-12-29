# Open sandbox provider protocol (`ton618.sandbox/1`)

Any service that answers these HTTP calls can run ton618's Cloud sandboxes (TON-610). The driver is `server/internal/sandbox/providers/open`, the reference provider is `sandbox/docker-provider`, and the conformance check is `TestLiveProvider` (see the end).

**Who does what.** The provider owns the machine: create, pause, resume, delete, snapshots, and running one command. ton618 owns everything inside: it puts its agent into the sandbox with `exec`, and the agent connects out to ton618 by itself. So a provider builds no terminal, no file API and no port routing.

**Transport.** JSON over HTTPS, `Authorization: Bearer <key>`. ton618 follows no redirect, and it connects only to public addresses unless the operator sets `TON618_CLOUD_PRIVATE_PROVIDERS=true`. A connector for private networks can carry the same calls later. It isn't built yet.

| Header | Meaning |
|---|---|
| `X-Request-Id` | ton618's id for the work. Put it in your log |
| `Idempotency-Key` | On `POST /v1/sandboxes` and `POST /v1/snapshots`. The same key again returns the same object and makes no second one |
| `X-Provider-Request-Id` | In your answer, optional: your own id for the request |

## Calls

| Call | Body | Answer |
|---|---|---|
| `GET /v1/capabilities` | | see below |
| `POST /v1/sandboxes` | `vcpu`, `memoryMb`, `diskMb`, `timeoutSeconds`, `metadata`, `hostname`, `env` (never secrets), and `image` or `snapshotId` | `{"sandbox": …}` |
| `GET /v1/sandboxes?scope=&cursor=` | | `{"sandboxes": […], "nextCursor": "…"}`: all whose `metadata["ton618.scope"]` is `scope`, paused ones too. An incomplete list must be an error |
| `GET /v1/sandboxes/{id}` | | `{"sandbox": …}` |
| `DELETE /v1/sandboxes/{id}` | | 200 once the sandbox and its disk are gone |
| `POST /v1/sandboxes/{id}/pause` | `{}` | `{"sandbox": …}` with `state: "paused"`. Paused already is a success |
| `POST /v1/sandboxes/{id}/resume` | `timeoutSeconds` | `{"sandbox": …}`. Running already is a success |
| `POST /v1/sandboxes/{id}/renew` | `timeoutSeconds` from now | `{"sandbox": …}`. It never starts a paused one: 409 `conflict` |
| `POST /v1/sandboxes/{id}/exec` | `command` (a list, no shell), `user` (`root` or `sandbox`), `userEnv`, `env`, `cwd`, `background`, `timeoutSeconds` | `{"exitCode": 0, "stdout": "", "stderr": "", "pid": 0}` |
| `PUT /v1/sandboxes/{id}/files?path=&user=` | the file, as it is | 200 once the whole file is in its place. Folders are made. Only with the capability `files` |
| `POST /v1/snapshots` | `sandboxId`, `name` | `{"snapshot": {"id", "sizeBytes", "createdAt"}}` |
| `GET /v1/snapshots` | | `{"snapshots": [{"id"}]}`. For people; ton618 doesn't call it |
| `DELETE /v1/snapshots/{id}` | | 200 |
| `GET /v1/operations/{id}` | | `{"operation": …}` |

A sandbox is `id`, `state` (`starting`, `running`, `pausing`, `paused`, `gone`), `image`, `vcpu`, `memoryMb`, `diskMb`, `startedAt`, `expiresAt`, `pausedAt`, `deletesAt`, `pauseMode` (`full` with memory, else `filesystem`) and `metadata`. Times are RFC 3339. A create or a resume may answer with `starting`: ton618 then asks `GET /v1/sandboxes/{id}` until it is `running`, and only then sends the first `exec`.

**Long work.** Any call may answer `202 {"operation": {"id", "status": "pending"}}`. ton618 then asks `GET /v1/operations/{id}` until `status` is `succeeded`, with the normal answer in `result`, or `failed`, with an `error`.

**Time.** A question (`GET`) has 30 seconds, a create 3 minutes, and a create with a project's own `image` 12 minutes, because you may have to pull it. After that ton618 stops waiting and finds the sandbox in the list later.

## Capabilities

```json
{
  "protocol": "ton618.sandbox/1",
  "pause": true,
  "keepsPaused": true,
  "memoryPause": false,
  "snapshots": true,
  "images": true,
  "files": true,
  "rootApart": false,
  "isolation": "container",
  "maxRunSeconds": 0,
  "defaultImage": "registry.example.com/base:1",
  "diskFreePercent": 71.5
}
```

- `pause` and `keepsPaused` are required. `keepsPaused` promises that no timer of yours ever deletes a paused sandbox. Without both, the service gets no sandbox.
- `snapshots`: without it every sandbox sets its project up from the start.
- `images`: a create may name an `image` other than your default one. Say `false` when you would refuse every other image. A project's own base image goes only to such services.
- `diskFreePercent`: how much of the disk that holds the sandboxes is free. When little is left, ton618 starts no new sandbox there. Leave it out when you can't tell.
- `files`: ton618 uploads its agent, and a sandbox that wakes gets a newer one. Without it a new sandbox downloads the agent from ton618 and keeps that one.
- `rootApart`: the user `sandbox` can't become root, also not with `sudo`. Then ton618 gives the sandbox a terminal, and the agent's key stays with root.
- `isolation`: `microvm`, `gvisor` or `container`.

## Errors

`{"error": {"code": "…", "message": "…", "reason": "…"}}`

| `code` | Meaning for ton618 |
|---|---|
| `not_found` | It is gone. **Say this only when you are sure**: the thread's work then counts as lost. A 404 without this code proves nothing, and ton618 asks again |
| `image` | You can't start the image of this create: there is none, you have no access, or its registry doesn't answer. ton618 asks once more without `image`, and the thread says why. Don't answer `retry` for it: that counts against you, and after some of them ton618 sends you no sandbox for two minutes, for no project |
| `no_room` | You work, but have no place now. `reason`: `disk`, `memory`, `cpu` or `count`. A turn waits or goes to another service |
| `conflict` | It is changing its state, or it isn't running |
| `unsupported` | You don't have this call |
| `retry` | Try again later. 429 and 5xx mean the same |

401 and 403 mean a wrong key. A 5xx or a lost answer to a create leaves open whether there is a sandbox. ton618 finds it in the list later.

## What a sandbox must be

- Linux with `/bin/bash`, `git`, `curl` or `wget`, `python3` (the Drive folder of a captain needs it), and coreutils. The agent CLIs are in the image, or `npm` is, to install them. User id 1000 exists, with its home in `/home/user`. That is `sandbox` in `exec`.
- Everything on the disk survives a pause, not only `/workspace`.
- It can reach ton618 on port 443, and it can't reach other sandboxes or your own network.
- **When `timeoutSeconds` is over, pause it. Never delete it.** That is the net for the time when ton618 is away, so no machine runs up a bill.
- `env` of an `exec` can hold the agent's key. Keep it out of logs and process arguments.
- Only `DELETE` deletes. ton618 sends it with a stored permit only (CONTRACT.md, "Permit").

## Try yours

The check makes one or two sandboxes with a new scope, which it prints, and leaves them for you to delete:

```bash
cd server
TON618_OPEN_PROVIDER_URL=https://… TON618_OPEN_PROVIDER_KEY=… go test ./internal/sandbox/providers/open -run TestLiveProvider -v
```

Then open `/admin/cloud` in the app as the server operator, choose **Add service → Custom provider**, and press **Test connection**.
