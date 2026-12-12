# Contributing to ton618

Thank you for contributing to ton618! Keep changes focused, follow the UI and architecture conventions in [CLAUDE.md](CLAUDE.md), and run the workspace checks before opening a pull request:

```bash
make test        # go test -race ./... and bun tests
make typecheck   # TypeScript across the workspace
```

## Stacked PRs and review order

When a feature or multi-part fix naturally decomposes into sequential steps, prefer a **stacked PR chain** over one large pull request so humans and agent reviewers can inspect each change in isolation.

1. **One layer per PR.** Branch each layer from the previous layer branch and keep it to one logical concern (e.g., docs/schema first, implementation next, follow-up wiring on top). Link each PR to its native ton618 issue (`--issue <code>`).
2. **Open the stack with `ton prs create`.** Target the integration branch for Layer 1, then stack subsequent layers on the previous PR number:
   ```bash
   ton prs create --base main --title "Part 1: ..." --issue TON-10 --ready
   ton prs create --stack-on <pr-1> --title "Part 2: ..." --issue TON-11 --ready
   ton prs stack   # view the stack bottom-up (1/N .. N/N)
   ```
3. **Review and merge bottom-up.** Always review, approve, and merge starting from Layer 1 (`1/N`) upward. Do not merge a child PR while its parent PR is still open.
4. **Base re-targeting and restacking.** When Layer 1 merges into the integration branch, GitHub automatically re-targets Layer 2's base branch to that integration branch (verify the base if the parent branch was not deleted). Rebase the remaining stack bottom-up with:
   ```bash
   ton prs restack --dry-run   # preview git rebase steps
   ton prs restack --push      # rebase and force-push with lease
   ```
5. **Keep issues in sync.** `ton prs create --issue <code>` links the PR and moves the issue to `in_review`; once a layer merges, mark its issue `done`. See [docs/issues.md](docs/issues.md) for the full issue and review workflow.
