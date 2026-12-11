# target: where commands run

Two layers decide where a thread's agent, git, and file commands execute. Keep them apart.

## ExecutionTarget: the environment

`ExecutionTarget` (target.go) is the environment commands run in, as seen by the node that
hosts it:

| kind     | implementation  | runs commands via                            |
|----------|-----------------|----------------------------------------------|
| `local`  | `LocalTarget`   | `sh -c` on the node's own machine            |
| `ssh`    | `SSHTarget`     | `ssh` (ControlMaster) from the node to a host |
| `docker` | `DockerTarget`  | `docker exec` from the node into a container |
| (remote) | `remoteExecutionTarget` (node/remote_node.go) | the daemon tunnel; the daemon then runs one of the three kinds above |

The interface is small: `ExecOnce`, `ExecStream`, `CheckHealth`, `ProbeHarnesses`, plus the
file, branch and worktree helpers. `Factory.Build` turns a persisted
`protocol.ExecutionTarget` row into an implementation.

`GitOps` (gitops.go) implements every git and worktree operation (`GitHead`, `ListWorktrees`,
`BranchExists`, `CreateBranch`, `SwitchBranch`, `CreateWorktree`, `RemoveWorktree`,
`GitStatusSummary`) on top of **`ExecOnce` only**. That is why the same code works on a
local checkout, over SSH, in a container, and through a remote daemon. `target.Git(t)` returns
the target's own `GitOps`, or builds one from `t.ExecOnce`.

## NodeRuntime: the machine that hosts targets

`node.NodeRuntime` (node/node.go) is a machine or daemon that can build and run targets:

- `EmbeddedLocalNode`: in-process, the ton618 server's own machine (`local-node`).
  `TON618_EMBEDDED_LOCAL_NODE=false` disables it, e.g. for a cloud server with no workspace.
- `RemoteDaemonNode`: a `ton618-daemon` connected over `/ws/nodes`. Every exec, file read and
  HTTP proxy call goes through the tunnel.

`NodeHub` holds the connected nodes. Cloud and local targets coexist: each target row has a
`node_id`, and a laptop, a cloud VM and a CN devbox are all just nodes. A local devbox running
`ton618-daemon` is another node; its `local` targets are "local" to the devbox, not to the
server.

## Resolving a target's node

Use `node.ResolveTargetNode(hub, target)` (or `Server.resolveTargetNode` /
`execTargetFor` in the api package). Do not call `DefaultNode()` yourself.

| target `node_id` | kind           | resolves to                                            |
|------------------|----------------|--------------------------------------------------------|
| set, connected   | any            | that node                                              |
| set, not connected / unknown | any | `ErrNodeUnavailable` → HTTP 503 `node_unavailable`     |
| empty            | `local`        | the embedded local node, else `ErrNodeUnavailable`     |
| empty            | `ssh`/`docker` | the default node (embedded first, else any daemon)     |

The last row is deliberate. A legacy ssh/docker target with no node is run by the server
process itself, acting as the control machine that holds the SSH config and docker socket.
That is correct when the server runs on the user's machine. On a cloud server, give such
targets an explicit `node_id`.

`node.ResolveNode(hub, id)` is the same rule for explicit `?nodeId=` query params: empty means
the default node, and an unknown id is unavailable.

## Rules

1. **Never touch the server's filesystem for a target path.** Paths in a target row, a
   thread's `cwd` or `worktreePath` are paths *on the target*. Go through `ExecOnce` / `GitOps`
   / `NodeRuntime.ReadFile`. The only exception is the embedded node's own `local` target
   (gitwatch checks `kind == local && rt.Info().Embedded` before reading `.git` directly).
2. **Worktree roots are per target kind and expanded by the target's shell**
   (`WorktreeRootForKind`):
   - `local` on the embedded node: `TON618_WORKTREE_ROOT`, default `~/.ton618/worktrees`.
   - `ssh` and daemon-hosted targets: `~/.ton618/worktrees` on that host.
   - `docker`: `/tmp/ton618-worktrees` inside the container.

   The layout is `<root>/<repo>/<sanitized-branch>[-N]`. The server never pre-expands `~`.
3. **Unreachable node → 503, no silent local fallback.** If the node is down, the request
   fails with `node_unavailable`. Running the command on the server's machine instead would
   read the wrong repository, or create a worktree on the wrong host.
4. **One branch per checkout.** Git refuses to check a branch out twice. Re-point a thread to
   the worktree that already has the branch (see `handleSetThreadWorktree`); don't fight git.
5. **Never pull a checkout out from under a running agent.** Worktree removal checks
   `DB.ListThreadIDsInDir` (uncapped, filtered by target and effective cwd) against active
   turns, and answers 409 `worktree_in_use`. Checkout-in-place answers 409 `thread_running`.

## Known gaps

- `turn.Coordinator.resolveNode` (owned by the turn package) still falls back to the default
  node when a target's `node_id` is unknown. It should switch to `node.ResolveTargetNode`.
- `jobs.StartCloudDevboxProvision` provisions on the default node by design. It has no
  target yet.
- Targets created through `DB.CreateTarget` with no node get `local-node`. If the embedded
  node is disabled, those targets are unavailable (503) until they are reassigned to a daemon
  node.
