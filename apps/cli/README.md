# `galaxia`, the galaxia CLI

The command-line client for [galaxia](https://ton618.ai-skills.sh): inspect and drive your workspace's fleet, captains, threads, issues, outcomes, automations, pull request stacks, worktrees, devices and the embedded browser from a terminal. It covers everything in the UI, with `--ai` (plain, non-interactive) and `--json` output, so agents can use it to coordinate each other.

## Install

Requires Node.js 20.19 or newer (Bun works too).

```bash
npm i -g @galaxiaio/cli
galaxia --version
```

## Connect to a server

```bash
# Hosted galaxia or any multi-user server: sign in through the browser
galaxia login --server https://ton618.ai-skills.sh

# Scripts and CI: use an API key instead
export GALAXIA_API_URL=https://ton618.ai-skills.sh
export GALAXIA_TOKEN=ton_sk_...
```

`galaxia login` saves the server URL and a CLI session to `~/.galaxia/config.json` (mode `0600`); `galaxia logout` revokes it. On the computer running a local-mode `galaxia-server` (`http://127.0.0.1:8618`), there is nothing to set up: `galaxia` reads `~/.galaxia/local-secret` on its own.

## A few commands

```bash
galaxia status                         # server health, gateway, nodes, machines, fleet, jobs
galaxia fleet --attention              # what needs a person right now
galaxia threads list --status running
galaxia threads create --title "Fix flaky tests" --message "Run the tests and fix failures"
galaxia threads steer <threadId> "Skip the UI tests"
galaxia issues create --title "Harden auth" --priority high
galaxia prs stack                      # this branch's place in a stacked-PR stack
galaxia outcomes list                  # captains' outcomes: target, latest reading, budget
galaxia automations list               # scheduled runs and when each runs next
galaxia wake in 2h --message "Check CI" # from an agent thread: wake it again later
galaxia help --tree                    # every command
```

Every agent thread galaxia starts has `galaxia` on its `PATH` with `GALAXIA_API_URL`, `GALAXIA_THREAD_ID` and related variables set, so `galaxia threads whoami` and `me` work out of the box.

## Docs

- [Install and sign-in](https://docs-ton618.ai-skills.sh/docs/get-started/install#the-galaxia-cli)
- [CLI reference](https://docs-ton618.ai-skills.sh/docs/cli), generated from `galaxia agent-context`
- [Source](https://github.com/SnowingFox/ton618/tree/main/apps/cli) (MIT)

## Development

From a checkout of the monorepo:

```bash
bun --filter @galaxiaio/cli dev -- fleet   # run from source
bun --filter @galaxiaio/cli test
bun run build:cli                         # bundles @galaxia/core into dist/cli.js
make link-cli                             # link the build to ~/.local/bin/galaxia
```
