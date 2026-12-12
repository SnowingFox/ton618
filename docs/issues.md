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
