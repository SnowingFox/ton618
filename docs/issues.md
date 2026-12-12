# Native Issues

ton618 includes a built-in issue tracker for coordinating humans, bots, and crew threads. Native issues live in the ton618 control plane (distinct from GitHub Issues) and are referenced by short project codes such as `TON-12`, full UUIDs, or unique ID prefixes.

## Issue lifecycle

Issues move through a standard status flow:

```text
todo -> in_progress -> in_review -> done
                  \-> needs_you (blocked on owner)
                  \-> cancelled
```

- `todo` — filed and ready to be picked up.
- `in_progress` — actively worked on (automatically set when a crew thread starts with `ton threads create --crew --issue <code>`).
- `needs_you` — waiting on the owner for a decision, approval, or credentials (aliases: `needs-you`, `blocked`).
- `in_review` — pull request opened and awaiting review (automatically set by `ton prs create --issue <code>`).
- `done` / `cancelled` — completed or dropped.

```bash
ton issues create --title "Add OAuth PKCE" --priority high --due 2026-12-20
ton issues list --status open --root
ton issues update TON-12 --status in_progress --assign me
ton issues update TON-12 --status done
```

## Sub-issues

Break larger pieces of work into direct child issues with `--parent`:

```bash
ton issues create --title "Write token tests" --parent TON-12
ton issues list --parent TON-12
ton issues list --root            # only top-level issues
ton issues update TON-13 --parent none   # promote back to root
```

`ton issues show <code|id>` displays each sub-issue along with a completion tally (`done/total`).

## Thread and PR links

Connect issues to the threads executing them and the pull requests delivering them:

```bash
ton issues link TON-12 --thread me
ton issues link TON-12 --pr https://github.com/org/repo/pull/42
ton issues link TON-12 --repo org/repo --pr-number 42
ton issues unlink TON-12 <linkId>
```

When you start a crew thread with `ton threads create --crew --issue TON-12` or open a PR with `ton prs create --issue TON-12`, ton618 creates the link automatically.

## Activity events

Inspect the chronological audit trail of status transitions, assignments, links, and comments with `ton issues events`:

```bash
ton issues events TON-12
ton issues events TON-12 --filter comments
ton issues events TON-12 --filter agents --json
```

`--filter` accepts `all` (default), `comments`, or `agents` (bot, thread, and system actors).

## Importing from GitHub

Pull existing GitHub Issues from a project's repository into ton618 with `import-github`:

```bash
ton issues import-github --project ton618 --state open
ton issues import-github --project ton618 --state all --numbers 14,15,22
```

Imported issues keep a link back to their original GitHub issue number and URL and can be assigned to bots and crew threads like any native issue.

## Review workflow (stacked PRs)

When a change spans multiple logical steps, split it into a stack of small, focused pull requests—**one layer per PR**—each branched from the previous layer and linked to its corresponding issue:

```bash
# Layer 1 targets the integration branch
ton prs create --base main --title "Part 1: core schema" --issue TON-10 --ready

# Layer 2 stacks on Layer 1's PR number (or branch name)
ton prs create --stack-on 42 --title "Part 2: API handlers" --issue TON-11 --ready

# Inspect the stack bottom-up (1/N .. N/N)
ton prs stack
```

Follow a **bottom-up review and merge** order:

1. Review and merge Layer 1 (`1/N`) first so reviewers only inspect each layer's incremental diff.
2. **Base re-targeting:** once the bottom PR merges, GitHub automatically re-targets Layer 2's base branch onto the parent base (or re-target it manually if needed).
3. Run `ton prs restack --dry-run` to preview the rebase plan and `ton prs restack --push` to rebase remaining child branches bottom-up and force-push with lease.
4. Repeat upward until the top of the stack merges and every linked issue transitions from `in_review` to `done`.
