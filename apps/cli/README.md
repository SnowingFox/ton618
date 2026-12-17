# `ton`, the ton618 CLI

The command-line client for [ton618](https://ton618.ai-skills.sh): inspect and drive your workspace's fleet, captains, threads, issues, outcomes, automations, pull request stacks, worktrees, devices and the embedded browser from a terminal. It covers everything in the UI, with `--ai` (plain, non-interactive) and `--json` output, so agents can use it to coordinate each other.

## Install

Requires Node.js 20.19 or newer (Bun works too).

```bash
npm i -g @ton618io/cli
ton --version
```

## Connect to a server

```bash
# Hosted ton618 or any multi-user server: sign in through the browser
ton login --server https://ton618.ai-skills.sh

# Scripts and CI: use an API key instead
export TON618_API_URL=https://ton618.ai-skills.sh
export TON618_TOKEN=ton_sk_...
```

`ton login` saves the server URL and a CLI session to `~/.ton618/config.json` (mode `0600`); `ton logout` revokes it. On the computer running a local-mode `ton618-server` (`http://127.0.0.1:8618`), there is nothing to set up: `ton` reads `~/.ton618/local-secret` on its own.

## A few commands

```bash
ton status                         # server health, gateway, nodes, machines, fleet, jobs
ton fleet --attention              # what needs a person right now
ton threads list --status running
ton threads create --title "Fix flaky tests" --message "Run the tests and fix failures"
ton threads steer <threadId> "Skip the UI tests"
ton issues create --title "Harden auth" --priority high
ton prs stack                      # this branch's place in a stacked-PR stack
ton outcomes list                  # captains' outcomes: target, latest reading, budget
ton automations list               # scheduled runs and when each runs next
ton wake in 2h --message "Check CI" # from an agent thread: wake it again later
ton help --tree                    # every command
```

Every agent thread ton618 starts has `ton` on its `PATH` with `TON618_API_URL`, `TON618_THREAD_ID` and related variables set, so `ton threads whoami` and `me` work out of the box.

## Docs

- [Install and sign-in](https://docs-ton618.ai-skills.sh/docs/get-started/install#the-ton-cli)
- [CLI reference](https://docs-ton618.ai-skills.sh/docs/cli), generated from `ton agent-context`
- [Source](https://github.com/SnowingFox/ton618/tree/main/apps/cli) (MIT)

## Development

From a checkout of the monorepo:

```bash
bun --filter @ton618io/cli dev -- fleet   # run from source
bun --filter @ton618io/cli test
bun run build:cli                         # bundles @ton618/core into dist/cli.js
make link-cli                             # link the build to ~/.local/bin/ton
```
