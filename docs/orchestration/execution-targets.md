# execution-targets

Where a thread's agent, git, and file commands actually run.

## What it owns

`server/internal/target` turns a persisted `protocol.ExecutionTarget` row into a runnable
environment — `local`, `ssh`, or `docker` — hosted by an embedded node or a remote daemon. It owns
the `ExecutionTarget` interface, the `GitOps` branch/worktree layer that sits on `ExecOnce` alone,
and the shell quoting and env assembly shared by every transport. Node resolution and API wiring
live outside the package.

## Entry points

- `server/internal/target/target.go:102` — `ExecutionTarget`: `ExecOnce`, `ExecStream`, `CheckHealth`, `ProbeHarnesses`, file/branch/worktree helpers.
- `server/internal/target/target.go:28` — `ExecRequest`/`ExecResult` wire shape: command, args, cwd, env, stdin, timeout, shell flag.
- `server/internal/target/target.go:127` — `BuildShellCommand` composes PATH, cwd, env prefix and argv into one POSIX line.
- `server/internal/target/local.go:132` — `ExecOnce` runs `sh -c` in its own process group; `buildCmd` at :117.
- `server/internal/target/ssh.go:43` — `NewSSHTarget` validates host and control dir; `ExecOnce` at :229 shells out to `ssh` with ControlMaster.
- `server/internal/target/docker.go:28` — `NewDockerTarget`; `buildExecCmd` at :67 runs `docker exec -i` with `-w` and `-e`.
- `server/internal/target/gitops.go:79` — `NewGitOps`; `Git(t)` at :37 reuses a target's `GitOps` or wraps its `ExecOnce`.
- `server/internal/target/gitops.go:638` — `EnsureWorktree` creates or reuses the branch worktree; `CreateWorktree` at :503.

## Invariants

- Every git operation goes through `ExecOnce` (gitops.go:113); nothing inspects the server's `.git` for a non-local target.
- Paths in a request (`cwd`, worktree path, diff) are paths on the target, never on the server.
- Worktree roots are per kind and never pre-expanded: `WorktreeRootForKind` (gitops.go:53) expands `~` in the target's own shell.
- A non-zero exit is data (`ExecResult.ExitCode`), not an error; `ExecOnce` errors only on start failure or timeout/cancel (local.go:162).
- An unreachable node fails `node_unavailable` (503); there is no silent local fallback.
- A branch is checked out at most once; re-pointing reuses the existing worktree instead of forcing git.

## Sharp edges

- `ssh.go:98` — a control dir whose expanded path exceeds 90 bytes is a construction error, so deep `ControlDir`s break SSH targets on macOS.
- `target.go:138` — env keys failing `isValidEnvKey` are silently dropped; a typo'd variable runs the command without it.
- `local.go:110` — an empty `Cwd` silently falls back to `WorkDir`, so a missing directory runs in the wrong place instead of erroring.
- `docker.go:49` — the docker worktree root is container-local; feeding it the server's `TON618_WORKTREE_ROOT` points at a path that does not exist inside the container.
- `local.go:250` — `extractExitCode` returns -1 for non-`ExitError`, collapsing signal death and start failure into one code.
- `gitops.go:503` — `CreateWorktree` takes `newBranch`; passing `true` for an existing branch surfaces a raw git error rather than rejoining the worktree.

## Related

- `server/internal/target/README.md` — the two-layer target/node model and the known gaps.
- `server/internal/node` — `NodeRuntime`, the node hub, and `ResolveTargetNode`.
