# `ton` — Ton618 CLI

Command-line interface for inspecting and orchestrating Ton618 workspaces, fleets, captains, threads, background tasks, execution targets, and telemetry.

Designed for both interactive terminal users and autonomous **Captains** (`--ai` / `--json`).

## Quick Start

```bash
# Workspace overview (health, gateway, nodes, fleet, jobs)
ton status

# Live fleet status (counters, captains, threads, active tasks, stale detection)
ton fleet
ton fleet --attention
ton fleet --stale

# Thread inspection & coordination (supports short UUID prefixes)
ton threads list --status running
ton threads show abe88bb5
ton threads create --crew --title "Fix tests" --message "Run go test and fix failures"
ton threads send abe88bb5 "Summarize your changes"
ton threads steer abe88bb5 "Skip UI tests"
ton threads watch abe88bb5 --wait-timeout 180
ton threads cancel abe88bb5

# Interactive gates (approvals, questions, plans)
ton threads approve <id> <approvalId> approve
ton threads answer <id> <questionId> --answer q1="Option 1"
ton threads plan <id> <planId> approve

# Captains, crew, background tasks & server jobs
ton captains list
ton captains crew
ton captains recruit <threadId>
ton tasks list
ton tasks stop <threadId> <taskId>
ton jobs

# Infrastructure & telemetry
ton targets list
ton targets git local-target --cwd /path/to/repo
ton projects list
ton nodes
ton gateway
ton models
ton providers discover
ton quotas
ton usage --range 7d
```

## Worktrees & self-awareness

Every agent thread ton618 launches gets these environment variables, so `ton` run by the agent knows who and where it is:

| Variable | Meaning |
|---|---|
| `TON618_API_URL` | Server the CLI talks to |
| `TON618_THREAD_ID` | The thread itself (`me` in thread commands) |
| `TON618_TARGET_ID` | Execution target the thread runs on |
| `TON618_PROJECT_ID` | Project, if any |
| `TON618_WORKTREE_PATH` | Linked worktree the thread runs in, if any |
| `TON618_BRANCH` | Thread branch, if any |
| `TON618_CAPTAIN_ID` | Captain: itself. Crew: their captain |

`me` resolves to `$TON618_THREAD_ID` first, then to the captain (`--captain` / `$TON618_CAPTAIN_ID`).

```bash
ton threads whoami                 # id, title, status, role, target, project, cwd, branch, worktree, captain
ton threads git me                 # branch, effective cwd, worktree, dirty / ahead / behind

ton wt current                     # this thread's git position (outside a thread: $PWD via local git)
ton wt list                        # worktrees of the repo + which threads run in each (BRANCH PATH HEAD FLAGS THREADS)
ton wt create feat/login --base main   # isolated worktree for feat/login; the thread moves into it
ton wt create feat/x --no-switch   # only add the worktree
ton wt switch fix/typo             # switch the thread's checkout in place (or join that branch's worktree)
ton wt rm feat/login [--force]     # remove a linked worktree (never the main one); the branch is kept

# From a captain or a plain terminal, pick the context explicitly
ton wt create feat/api --thread 2e12067d
ton wt list --project ton618
ton wt list --target local-target --cwd ~/dev/repo
```

Moving a thread takes effect from its next turn. An agent that moves itself mid-turn should `cd` to the printed path for the rest of the turn. `ton threads list`, `ton fleet`, and `ton captains crew` show where each thread works (branch and worktree).

## Configuration

| Flag | Environment Variable | Default |
|---|---|---|
| `--api-url <url>` | `TON618_API_URL` | `http://127.0.0.1:8618` |
| `--token <token>` | `TON618_TOKEN` | _(none)_ |
| `--captain <id>` | `TON618_CAPTAIN_ID` | _(none)_ |

Optional defaults can also be placed in `~/.ton618/config.json`:

```json
{
  "apiUrl": "http://127.0.0.1:8618"
}
```

## Development

```bash
bun --filter @ton618/cli dev -- fleet
bun --filter @ton618/cli typecheck
bun --filter @ton618/cli test
bun --filter @ton618/cli build
```
