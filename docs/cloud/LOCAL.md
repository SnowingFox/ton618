# Checking Cloud from your own computer

Cloud sandboxes run on an E2B-compatible endpoint somewhere else, and the agent inside each sandbox dials back to the ton618 server at `/ws/nodes`. **A server on your own computer cannot receive those connections.** Sandboxes never reach a local dev server, and we do not tunnel one to make them: Cloud is not set up with cloudflared or any other tunnel, and a tunnel to a local server would also hand its loopback trust (local auth mode) to the internet.

From your computer you can check two things:

- the provider layer against a real endpoint, with no inbound connection (section 1);
- the server's Cloud code paths with the `fake` provider, which runs every "sandbox" on this computer (section 2).

For real end-to-end checks (a sandbox that connects back, runs a turn, pauses, resumes and snapshots), use a server the sandboxes can reach: a staging instance on a reachable host with its own database, a real E2B endpoint and a model route you own.

## What you need

- The endpoint's `E2B_*` variables in a file outside the repo (mode 0600), for example `~/.ton618/secrets/e2b.env`:
  - `E2B_API_KEY`, `E2B_DOMAIN`, and optionally `E2B_API_URL`, `E2B_SANDBOX_URL`, `E2B_MEMORY_SNAPSHOTS`.
- For anything that starts a server: a throwaway one, with its own port, its own `HOME` and its own database. Never point it at your everyday server or its database.

## 1. Provider-level check (no tunnel needed)

```sh
set -a; . ~/.ton618/secrets/e2b.env; set +a
scripts/cloud-smoke.sh
```

This takes about 5 minutes. It exercises the driver against the endpoint (create, exec, files, named snapshots, timeout kill, pause/resume, list, orphan check), then the real state machine on a throwaway database (create, a turn, idle pause, resume, snapshot, a new sandbox from it, retention kill, orphan check). It prints request ids, never the endpoint or the key, and exits non-zero on any failure. If this passes, the endpoint and the provider code are fine.

## 2. The fake provider

`TON618_CLOUD_PROVIDER=fake` (local auth mode only) exercises the server side of Cloud without an endpoint: the composer's Cloud option, the Setup environment steps, `ton cloud list` and `ton cloud show <id>`, idle pause and resume.

> **Warning: the `fake` provider runs harnesses on this computer.** It starts each "sandbox" as a directory under `~/.ton618/fake-sandboxes` and runs the agent, git and the harness CLI as your user. A real `claude`, `codex` or `opencode` on PATH answers with your own login and spends your subscription or keys. For anything but unit tests:
>
> - run the server with its own `HOME` (a temp dir), so nothing reads your `~/.claude`, `~/.codex` or keychain-backed login;
> - set `TON618_FAKE_SANDBOX_PATH` to a directory of stub CLIs (plus `/usr/bin:/bin`). Sandbox processes then see only that PATH and get `HOME`, `CLAUDE_CONFIG_DIR` and `CODEX_HOME` inside the sandbox dir;
> - check with a turn that runs `command -v claude codex opencode` and resolves only to your stubs.
>
> Real end-to-end turns belong on a staging server with a real E2B endpoint and a route you own.

## 3. Clean up

Stop the throwaway server and drop its database when you're done. Sandboxes the smoke script started end on their own at the idle timeout, and the next start's orphan check kills any left in its scope.
