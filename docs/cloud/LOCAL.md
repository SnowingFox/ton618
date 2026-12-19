# Checking Cloud from your own computer

The agent in each Cloud sandbox connects back to the server at `/ws/nodes`. **A local dev server cannot receive those connections.** For a real end-to-end check, use a staging server on a host the sandboxes can reach, with its own database, a real E2B endpoint and a model route you own.

From your computer you can check two things:

- the provider layer against a real endpoint, with no inbound connection (section 1);
- the server's Cloud code paths with the `fake` provider, which runs every "sandbox" on this computer (section 2).

## What you need

- For the provider check only: the endpoint's `E2B_*` variables in a file outside the repo (mode 0600), for example `~/.galaxia/secrets/e2b.env`:
  - `E2B_API_KEY`, `E2B_DOMAIN`, and optionally `E2B_API_URL`, `E2B_SANDBOX_URL`, `E2B_MEMORY_SNAPSHOTS`.
- For anything that starts a server: a throwaway one, with its own port, its own `HOME` and its own database. Never point it at your everyday server or its database.

## 1. Provider-level check (no tunnel needed)

```sh
set -a; . ~/.galaxia/secrets/e2b.env; set +a
scripts/cloud-smoke.sh
```

This takes about 5 minutes. It exercises the driver against the endpoint (create, exec, files, named snapshots, timeout kill, pause/resume, list, orphan check), then the real state machine on a throwaway database (create, a turn, idle pause, resume, snapshot, a new sandbox from it, retention kill, orphan check). It prints request ids, never the endpoint or the key, and exits non-zero on any failure. If this passes, the endpoint and the provider code are fine.

## 2. The fake provider

`GALAXIA_CLOUD_PROVIDER=fake` (local auth mode only) exercises the server side of Cloud without an endpoint: the composer's Cloud option, the Setup environment steps, `galaxia cloud list` and `galaxia cloud show <id>`, idle pause and resume.

> **Warning: the `fake` provider runs harnesses on this computer.** It starts each "sandbox" as a directory under `~/.galaxia/fake-sandboxes` and runs the agent, git and the harness CLI as your user. A real `claude`, `codex` or `opencode` on PATH answers with your own login and spends your subscription or keys. For anything but unit tests:
>
> - run the server with its own `HOME` (a temp dir), so nothing reads your `~/.claude`, `~/.codex` or keychain-backed login;
> - set `GALAXIA_FAKE_SANDBOX_PATH` to a directory of stub CLIs (plus `/usr/bin:/bin`). Sandbox processes then see only that PATH and get `HOME`, `CLAUDE_CONFIG_DIR` and `CODEX_HOME` inside the sandbox dir;
> - check with a turn that runs `command -v claude codex opencode` and resolves only to your stubs.
>
> Real end-to-end turns belong on a staging server with a real E2B endpoint and a route you own.

## 3. Clean up

Stop the throwaway server and drop its database when you're done. Sandboxes the smoke script started end on their own at the idle timeout, and the next start's orphan check kills any left in its scope.
