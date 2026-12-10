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
