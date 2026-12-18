# Running a local server against a remote E2B endpoint

Cloud sandboxes run on an E2B-compatible endpoint somewhere else, but the agent inside each sandbox dials back to the ton618 server at `/ws/nodes`. A server on your own computer is not reachable from there, so a local setup needs one narrow way in.

**Rule: expose only `/ws/nodes` (and the agent download), never the rest of the local API.** Do not put the whole local server behind a public quick tunnel. Your local server trusts loopback callers in local auth mode, so exposing it would hand that trust to the internet.

> **Warning: the `fake` provider runs harnesses on this computer.** `TON618_CLOUD_PROVIDER=fake` (local auth mode only) starts each "sandbox" as a directory under `~/.ton618/fake-sandboxes` and runs the agent, git and the harness CLI as your user. A real `claude`, `codex` or `opencode` on PATH answers with your own login and spends your subscription or keys. For anything but unit tests:
>
> - run the server with its own `HOME` (a temp dir), so nothing reads your `~/.claude`, `~/.codex` or keychain-backed login;
> - set `TON618_FAKE_SANDBOX_PATH` to a directory of stub CLIs (plus `/usr/bin:/bin`). Sandbox processes then see only that PATH and get `HOME`, `CLAUDE_CONFIG_DIR` and `CODEX_HOME` inside the sandbox dir;
> - check with a turn that runs `command -v claude codex opencode` and resolves only to your stubs.
>
> Real end-to-end turns belong on a staging server with a real E2B endpoint and a route you own.

## What you need

- The endpoint's `E2B_*` variables in a file outside the repo (mode 0600), for example `~/.ton618/secrets/e2b.env`:
  - `E2B_API_KEY`, `E2B_DOMAIN`, and optionally `E2B_API_URL`, `E2B_SANDBOX_URL`, `E2B_MEMORY_SNAPSHOTS`.
- A throwaway server: its own port, its own `HOME` and its own database. Never point this at your everyday server or its database.
- An outbound tunnel you control (for example a cloudflared named tunnel, or an SSH reverse tunnel to a host you own) with a path-restricted proxy in front of the local server.

## 1. Provider-level check (no tunnel needed)

```sh
set -a; . ~/.ton618/secrets/e2b.env; set +a
scripts/cloud-smoke.sh
```

This takes about 5 minutes. It exercises the driver against the endpoint (create, exec, files, named snapshots, timeout kill, pause/resume, list, orphan check), then the real state machine on a throwaway database (create, a turn, idle pause, resume, snapshot, a new sandbox from it, retention kill, orphan check). It prints request ids, never the endpoint or the key, and exits non-zero on any failure. If this passes, the endpoint and the provider code are fine.

## 2. Path-restricted proxy in front of the local server

Run a small reverse proxy on another local port. It forwards only:

| Path | Why |
|---|---|
| `/ws/nodes` (WebSocket upgrade) | the agent inside each sandbox; authenticated by a scoped sandbox node token |
| `/api/cloud/agent/ton618-daemon` | only used when the server can't upload the agent itself |

Everything else gets `404`. Example with Caddy:

```caddy
:18700 {
	@agent path /ws/nodes /api/cloud/agent/ton618-daemon
	handle @agent {
		reverse_proxy 127.0.0.1:18618
	}
	handle {
		respond 404
	}
}
```

Point your outbound tunnel at `:18700` (the proxy), never at the server port. Node tokens are still required on `/ws/nodes`; the proxy only narrows what is reachable.

A full cloud turn also needs `/api/*` (the `ton` CLI with turn tokens) and `/gateway/*` (model calls with turn tokens). Add them only on a tunnel you trust, and only if you need the agent's CLI and gateway routes. Both require bearer turn tokens, but they are the same API your browser uses.

## 3. A throwaway server pointed at the tunnel

```sh
export HOME=/tmp/ton618-cloud-home && mkdir -p "$HOME"
set -a; . ~/.ton618/secrets/e2b.env; set +a
TON618_ADDR=127.0.0.1:18618 \
DATABASE_URL=postgres://ton618:ton618@127.0.0.1:5438/ton618_cloud_dev?sslmode=disable \
TON618_CLOUD_PROVIDER=e2b \
TON618_E2B_TEMPLATE=base \
TON618_CLOUD_SERVER_URL=https://<your-tunnel-hostname> \
TON618_DOWNLOADS_DIR=$HOME/downloads \
  server/bin/ton618-server
```

- `TON618_CLOUD_SERVER_URL` is what sandboxes use to reach the server. With it unset (and no `TON618_PUBLIC_URL`), Cloud reports "sandboxes can't reach this server" and turns refuse to start a sandbox.
- `TON618_DOWNLOADS_DIR/daemon` should hold `ton618-daemon-linux-amd64` (and `-arm64`) with `ton618-daemon-checksums.txt` (`make release-daemon`), so the server uploads its own agent build into sandboxes whose template has none.
- Use a database name of your own. The live `ton618` database is never touched.

Then open the throwaway server, pick **Cloud** in the composer of a project with a repository, and send a message. The Setup environment block shows the request id; `ton cloud list` and `ton cloud show <id>` show the lifecycle.

## 4. Clean up

Stop the throwaway server and the proxy. Sandboxes end on their own at the idle timeout, and the next server start's orphan check kills any left in its scope. Drop the throwaway database when you're done.
