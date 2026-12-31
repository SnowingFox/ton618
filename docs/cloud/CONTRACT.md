# Cloud sandboxes: shared contract (TON-201 / TON-203 server, TON-204 UI)

Read this before touching cloud code. Types live in `server/internal/protocol/cloud.go` and `packages/core/protocol/cloud.ts`, which are exact mirrors. API client methods are in `packages/core/api/client.ts` (`// Cloud sandboxes`), hooks in `packages/core/queries/cloud.ts`, and fixtures in every state in `packages/core/fixtures/cloud.ts` (`@ton618/core/fixtures/cloud`).

## Model

- **Cloud** is the user-facing name. A **cloud sandbox** is disposable compute for one thread (`kind: "thread"`) or for one project's environment prebuild (`kind: "prebuild"`). Sandbox rows are history and are never deleted.
- A **provider** is a type: `e2b`, `agent37`, or `open` for any service that speaks our HTTP protocol ([PROVIDER-PROTOCOL.md](PROVIDER-PROTOCOL.md)). `fake` exists only in local auth mode for dev and tests.
- A **service** is one configured endpoint of a provider. A provider can have several. Services are operator-only and kept in the `cloud_services` table. When `E2B_*` env is set, it seeds one read-only service named `default` (`source: "env"`). One provider account, which is an address and an API key, belongs to one entry: saving a second entry for it is refused.
- **Choosing a service on create**:
  - Services are tried in `priority` order (lower first).
  - A service is skipped when it is disabled, unhealthy (circuit open), or at `maxRunning`.
  - A retryable failure (5xx, timeout, capacity) moves on to the next service. Each failed try is a `create_attempt_failed` event.
  - Affinity: the service that holds the project snapshot is preferred when it is healthy. Any other service starts the sandbox from the template.
- **Pinned**: every later call for a sandbox (connect/resume, timeout, pause, kill, exec, snapshot) goes to the service it lives on. If that service is down, the sandbox is `unavailable` (display `"unavailable"`, never failed), and a thread whose sandbox was used waits for it (a person can end the sandbox). One whose sandbox nobody used starts a fresh one elsewhere.
- **Request id**:
  - Every sandbox gets a ton618 request id at create time: `req_` followed by 24 lowercase base32 characters, unique, stored on the row.
  - Every provider call for that sandbox sends it as `X-Request-Id`, alongside `Idempotency-Key` on create.
  - Every event stores the request id of the call that caused it. A user or admin action gets its own per-call id.
  - The provider's own request or trace id, when its response carries one, is stored as `providerRequestId`.
  - Server log lines about a sandbox include `request_id=`.
  - Users quote the request id when something goes wrong.
- **A project has one snapshot** (TON-614), keyed by the project and shared by everybody in the workspace who can use it. There is no history, there are no checkpoints, and no thread's branch gets one. Another project never starts from it or reads its log, also not one of the same repository: its setup is another. Both count in the limits below.
  - A prebuild sandbox clones the default branch as it is on the Git host, runs the setup, is scrubbed and saved. A rebuild replaces the snapshot, and only then the old one is deleted at its service; the reconciler retries failed deletes. A provider whose snapshots have a name that we choose (`SnapshotNamer`) gets it only after the name is in `pending_deletes`, so that one is deleted also when the server ends in the middle.
  - A snapshot lives on one service. Sandboxes prefer that service when it is healthy.
  - **Who starts from it**: only a sandbox for a person whose own access to the repository was just checked and found usable (`StartRequest.MayRead`). Without that question, or without a clear yes, it starts from the template. So does one that a terminal or a preview starts. The question goes to the Git host with the person's own account, so it is asked once per try to make a sandbox, right before the service makes it, and never while a turn waits for a place or for credits. A snapshot at another service than the new sandbox is not used, and the setup runs.
  - A request that comes while one is built waits with its own person and cause (`pending_*`), and takes over when it starts.
  - **When it is built** (`PlanSnapshots`, after a thread has fetched the repository): on first use; when the setup inputs of `origin/<default>` differ, at most once an hour; when `origin/<default>` has other commits and the snapshot is a day old; or by a manual Rebuild. The lockfiles are read from the checkout, so it works for every Git host. A build that failed is tried again after an hour.
  - **What it can hold.** The builder's account reads only the project's repository. The initialize script has no credentials and no project variables, so submodules and private packages that need a sign-in aren't in it. The scrub deletes the places of sign-ins (`scrubbedPlaces`, extended with `turn.AddScrubbedPlaces`), takes credentials out of the settings of git and npm, and then looks for known tokens (`hiddentoken`) in the home folders and in the settings of repositories. Whatever is left means no snapshot. Files that the repository itself holds are not searched.
  - **Git hosts** say with `Capabilities.Snapshots` whether their code may be in one. A build asks them with `AuthContext.BuildID`, and `TurnEnded` comes with that id when it is over.
  - **Limits** where the server pays from a balance (`BalanceReader`): nothing is built while the balance is low or can't be read, or with `TON618_CLOUD_SNAPSHOTS_MAX` or `TON618_CLOUD_SNAPSHOTS_MAX_GB` stored. What is stored counts in the balance that has to stay for kept disks.
  - **Expiry**: `lastUsedAt` is set whenever a sandbox starts from the snapshot. A snapshot unused for `TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER` (default 168h, i.e. 7 days) is deleted at its service and its row removed. The reconciler runs expiry with retries.
  - **Released with its project** (TON-212): when the project is deleted, or gets another repository (its repo URL changes, or another folder becomes its primary), its row is removed in the same transaction, and when its default branch has another name, before the next build. Its refs (current and still-pending) go to `cloud_snapshot_deletes`. Project deletion and primary-folder changes trigger an immediate attempt. The reconciler drains the queue in batches, retrying failures until the service confirms. A build that finishes after its row went queues its new snapshot for deletion too. A queued ref that a row holds again is dropped from the queue, not deleted.
  - **E2B named snapshots**: the stable display name is `ton618-<repo-slug>-<hash>:<branch-slug>`. Each build gets a distinct provider template (`ton618-<repo-slug>-<generation>:<branch-slug>`) so a late build or delayed delete cannot overwrite or delete a replacement.
    - Create with `POST /sandboxes/{id}/snapshots {name}`.
    - Start a sandbox with `templateID` = the snapshot id.
    - Delete with `DELETE /templates/{id}`. For a legacy template still used by another branch, delete only the released tag (`DELETE /templates/tags`), never the whole template.
  - **Evicted by the service**: lookups fall back, the row is marked `missing`, and a rebuild is queued only for the default branch.

## The sandbox is stateless

Nothing should live only in a sandbox. When something does, it is not deleted without a reason that is stored first (TON-362).

**When a sandbox ends**

- Idle means 5 minutes after the last turn. A heartbeat keeps the sandbox alive while a turn runs. A sandbox that **nobody used** (`used: false`: no turn, shell, desktop or edit in the browser) then ends or is paused, as `TON618_CLOUD_IDLE_ACTION` says. A **used** one is always paused, also at the longest run and when its thread is archived or moved or its project is deleted.
- **A use** counts before it begins, in one transaction that also checks that the sandbox runs and that no pause, wake or end of it is open. It starts the date new, also after the date: as long as the disk is there, a person goes on in it. A wake is no use: opening a thread moves no date.
- **A row is one disk for good.** Its id (`sbx_…`) is made before the provider is called and is our name for the disk, unique over all services. A failover has a row per try. Once a row has a `providerRef`, the database refuses to change it or its service. The provider's own name is not unique, so no decision uses it.
- **Permit.** A used sandbox is deleted only with a permit for this use (`useCount`) and this failed save (`failure`), stored on its row in the transaction that writes `killing`: a person ended it or deleted its thread, its date is over and its last save has a result that allows it, the last of the threads that shared it moved out right after a save proved everything on it (`moved`), a new one takes its place right after such a save (`replaced`, see `settings_version`), or the provider says that it is gone. One function checks every permit. The driver's `Kill` takes the permit as its argument, and after a crash only a stored permit is tried again. A database trigger refuses `killing`, `killed` and `failed` without one, so an older server can't do it either.
- **A shared disk after a deletion.** A deleted thread can't show who may read what it left on the disk, so nobody works there any more. The other threads move to sandboxes of their own before their next turn, each after a save of its own work. What Git ignores and running programs stay behind. The last one that leaves makes one save of the whole disk. When that proves everything, the disk ends in the same transaction, and its place at the service is free for the new sandbox. Otherwise it stays without a thread: nobody can save it any more, its date doesn't end it, and only its person can.
- **A person decides about what they saw.** Ending a used sandbox, or deleting its thread or captain, is refused with 409 `sandbox_has_work` and `details.disks: [{id, use, failure}]`. The same request with these is the decision (`?disks=id:use:failure,…` for a deletion, the body of `kill`). The transaction that deletes compares all of them again, so work that came in between is never part of it. `noSave` in `kill` says that the person was told that the work is not saved first (`savesFirst: false`). A refused deletion changes nothing: turns stop only after it has worked.
- **Date** (`keepUntil`): the last use plus the paused retention. Nothing else moves it, a failed save neither. It says how long the disk is kept at least, not when it ends.
- **Only a full save has a result.** It looks at Git and at the Drive folder in the same try. The push at the end of a turn only warns: it never decides that a sandbox may end, and the full save still runs before the date counts and before a person's End of a running sandbox.
- **Saves before an end** are tried 3 times for the work of one use, and once more shortly before the date. Without a result that last save begins again after 15 minutes, 1 hour, 4 hours and then once a day. It may wake the sandbox 10 times without a use in between; then the sandbox stays paused and needs an operator. A refusal is tried once more before the end, because the person may have repaired the reason since. A result counts only until something may have changed the work without a use: a wake, an opened preview, a pause by a person or the provider, or a pause that failed or had no clear answer. A save that runs at that moment gets no result either. Then another save looks before the end (`cloudLookAgain`), with the waits and the limit of the last saves. The date and a warning stay. Every try is reserved in the database for all servers. A save has one of these results, and only `judgeSave` says which:
  - *Saved*: there is a proof that the remote has every commit and that nothing that a person or an agent made is only in the sandbox (`cloudsync.BranchPush.Complete`), and every file in its Drive folder is in the captain's Drive. A scan that could not read everything proves nothing. The sandbox ends at its date.
  - *Refused*: no other try changes it until a person does something. That is a push that is refused because of the work or because the thread's person has no access to the repository (no account, not enough rights, 401, 403, 404), a thread without a repository, a disk that was full on 3 different days, or a file in `.drive` that nobody can copy, like a link, a file over 100 MiB or one in a thread without a captain (`not_pushed`), or some files are all that is missing (`left_out`, named in `error`): secret files, which ton618 never saves, and files that the checkout hides from Git (marked `skip-worktree` or `assume-unchanged`, or ignored only by `.git/info/exclude` or a personal ignore file). It ends at its date only when its person was warned at least 72 hours before (`warned`).
  - *Unproven* (`unproven`): the save worked, but nothing shows that it was everything. Examples are a stash, another repository inside the project, a submodule that was checked out, a folder that can't be read, and every copy of a project without Git. A submodule that was never checked out is no doubt: its folder is empty, and `.git/modules` has no repository (TON-548). It never ends by itself. Its person can end it.
  - *Waits for the person* (`waits_for_person`): the project's Git host lets only the person themself push, and this save is not theirs. Nothing is tried, so it is no failed save: no alarm, no other try, and no paused sandbox is woken for it. `error` says what the checkout knows about its work without asking the host, and the host's reason. `pushed` (`all`, `not`, `unknown`), `files` (never saved, like `.env`) and `saveReason` say the same as fields, and the page puts them into words (TON-639). An older server leaves them out. `error` keeps its words, because another text is another problem. It ends at its date only when its person had the line on the screen at least 72 hours before (`warned`), without a last save, because that one could change nothing. When the host lets ton618 push by then, the usual last save runs instead. A message, or a `save` by that person, starts the date again. A `save` by somebody else changes nothing. On a disk that several threads share this counts only when it holds for all of them. GitHub never answers this. What it says about the work is only from the last look. When the sandbox was awake since then, that look doesn't count any more: `error` changes to what is known now, and its person has to see that for 72 hours again.
  - **Names and reasons are for the sandbox's person only.** `error` of a save, `files`, `filesCount`, `saveReason`, `not_saved`, `emptied`, `doubts` and what a copy lacks go to nobody else, also not to admins, editors or agents of other people, in every answer and live update about a sandbox or its thread. They get the state: `stateReason` and `pushed`. What a thread shows to all its readers, like the error of a turn or the status after its work came back to a computer, says that something is unsaved or how many files, and never names one. Its person finds the names in Cloud history. The same holds for the trace of a turn. Two texts do name files, because whoever reads them may download the thread's changes anyway: `NOT IN THIS COPY.txt` in a downloaded copy, and the conflicts in "Cloud changes applied". No answer has more than 20 names, and `filesCount` or `<key>_count` is the number of all.
  - *No result*: it failed or could not run, or a file for Drive could not be copied now. Then the branch is pushed all the same, and `error` names the file. The sandbox stays, the operator sees it after the date, and the save runs when it can.
- **Warnings.** A failed save has a number (`failure`) until it is settled. The same reason again keeps the number, another text gets the next one, so a look at a warning counts only for what it named. The app reports with `POST …/warned {use, failure}` that the sandbox's owner had this warning on the screen, and it counts for exactly that use and failure. What the page doesn't show is never reported. Files that are never saved, like `.env`, are only shown, and only count as a warning, from 72 hours before the date. When the last look found everything pushed, nothing is shown until the date is over. Then a line asks, because nobody has asked the remote since, and the 72 hours begin when its person sees it.
- **A message during the clean-up.** The database decides which came first. When it was the use, the clean-up has no permit any more. When it was the permit, nobody uses that disk again, and until its service confirms that it is gone it holds its place. The message waits for that and then gets a fresh sandbox, also when it was the person's last place.
- **Providers never delete by a timer.** New sandboxes pause at their timeout, and paused ones have no end. A service that can pause and does not confirm this (`capabilities.keepsPaused`, from `keepsPaused` in `GET /health`) gets no new sandbox. A disk from before that has an earlier end at its provider shows that end as its date.
- **Places.** Every create has a row before the provider is called, and a failover has one per try. So has the sandbox of a connection test (`kind: "test"`). An answer that never came keeps its place until the service's list settles it. A disk whose label names a live sandbox that lives in it, or still waits for it, is never taken for one without a row, also when that sandbox belongs to another entry. A disk that no thread uses any more is `spare`: its deletion is not confirmed yet, or nobody knows whose it is. It counts against the service. Only snapshot builds and connection tests count as unused then. Any other one, also of a kind that this version doesn't know, ends only when an operator says so. Rows outlive their thread, project and workspace.
- **No room** (`error_code: sandbox_capacity_unavailable`, or a full disk in `/health`) is no outage: the service stays healthy, and a thread waits for its own sandbox. New sandboxes need 30% of the service's disk free, wakes 5%.
- When the provider refuses a pause, the sandbox runs on, counts as running, and has `pauseError`. ton618 tries again every time it is idle.
- When the provider loses a used sandbox, or removes it by its own timer before everything was saved, it has `workLost: true`, and `savedAt` says when its work was last pushed or copied.
- When only pull requests on GitHub have the work, because the branch is gone and was not merged as it is, `savedPulls` has their numbers. The thread names them after the end.
- **A wake waits for the agent's new connection.** The one from before the pause is dead, also while the server still has it, so a wake closes it. An agent that slept hears nothing of that. It notices by its clock that it didn't run for more than 3 seconds, asks the server, and connects again when there is no answer in 2 seconds. It has 8 seconds to come back, then it is started again, which takes about 7 seconds more. Programs that a pause with memory kept go on, and the project's startup entries are not started a second time.
- `pausing` and `resuming` belong to one server at a time. While its claim is open, a turn or shell waits. When it runs out, another server asks the provider and finishes the operation.
- `GET /api/health` has `cloudCopies`: this server makes or still has copies of sandbox files. The site's `/privacy` page and Settings > Usage > Sandboxes (`copies` in `GET /api/cloud`) say it to people only then.
- `GET /api/health` has `cloudNeedsOperator`: how many sandboxes `GET /api/admin/cloud/kept` lists. Those in `waiting` are not among them. A monitor can raise an alert on it.

**Copies of the files** (TON-362, off by default)

- With `TON618_CLOUD_COPIES=on` the server copies `/workspace` of a used sandbox after it was paused, once for each pause that something came before: a wake counts too, because programs may have changed files. The sandbox is started once more for it, without the programs that ran before and with ton618's agent only. For everybody it still shows as paused, and nobody gets in.
- **Whoever needs it comes first.** A message, a shell, a wake or an End stops the copy of that sandbox. A start that finds no place stops all copies. A hold on new turns does the same.
- **Only a checked copy counts.** The server lists the files itself before and after, reads the stored copy back, brings it back once into an empty folder without a network, and compares. The copy becomes the current one in the same transaction as the confirmed pause after it. When that answer is lost, the former one stays and the next pass copies again.
- **It has limits,** because we pay for it. A sandbox gets at most 4 copies in 24 hours, at least 2 hours apart, and at most 30 minutes of copy time. A service has 5 hours for all of them (`TON618_CLOUD_COPY_TIME_PER_DAY`). Every start counts, also one that failed, was stopped or found nothing new. The time that is left bounds how long a copy may work. No copy starts while a prepaid balance is below `TON618_CLOUD_BALANCE_LOW` or can't be read. The operator reads about a limit that is reached in the log and in `GET /admin/cloud/kept` (`copies`); people don't. The save before an end is no copy and has none of these limits.
- **An unchanged disk needs no new copy.** When the server's first look finds what the newest copy has, that one stays, and nothing is sent.
- **It permits no end.** A copy changes nothing about dates, warnings or what ends a sandbox.
- **It costs the person nothing.** The time that a sandbox runs for a copy is in no usage, no run time and no bill, however the copy ends. A person who takes the sandbox over pays from their own start. When the provider refuses the pause after a copy, the sandbox runs on until a later pass pauses it. It takes none of its person's places then and is shown as paused (TON-497). Whoever needs it before that takes it over like for a wake: it asks for credits, and for a place of its person. A turn waits for a place, anybody else is told that there is none. Without credits nothing changes. For the operator the seconds are in `cloud_sandboxes.copy_seconds`, and every run of the last 30 days is in `cloud_copy_runs`.
- **What is not in it:** secret files like `.env`, installed packages and caches, files over the limit, and what is outside `/workspace`. `/workspace/.drive` is not in it either: those files go to the captain's Drive. The copy names the rest (`notSaved`, `doubts`, `installed`).
- **The path decides, also in Git.** A copy never has anything of a `.git` folder as it lies there. Its Git data is built anew in an empty repository, from named starting points: branches, tags and other names, each HEAD, the stashes, and what is staged, written as a folder (`savedwork/git_data.go`). So a path leads to every content in it. The server goes the same way when it brings the copy back, and refuses a copy with an object that no path leads to.
- **A secret file in Git doesn't cost the commits.** They are all in the copy, also those that no remote has. Only the content behind a secret-looking path is left out, in every version. Such a copy is never `complete`, it names the paths (`emptied`), and the note in its ZIP has the commands to take the commits over. A name that leads to a file or a folder and not to a commit is left out and named.
- **A repository that can't be read to the end** has no Git data in the copy at all, and is named (`doubts`). Its files are there by their own names, as in a folder without Git.
- **Known limits.** A secret in a file with a harmless name is in the copy, also when Git has the same content under a secret name, and so is one in a name or in the message of a commit. Git's logs, resolved conflicts and `rerere`, settings, hooks and marks on staged files are not kept, and no commit that only a log still names. The note in the ZIP says both.
- **One copy for the whole disk.** It names every thread that ever worked there. Only somebody who can open all of them sees it or gets it, and no agent. When one of these threads or its project is deleted, the copy is deleted with it, and that disk gets no other one.
- It is kept as long as the sandbox, and 30 days after its end (`copyUntil`). A complete one stays beside a newer one that isn't.
- Only a service whose start runs nothing that somebody wrote in the sandbox gets this (`CleanStart`). Agent37 runs scripts from the home folder at every start, so its sandboxes get no copies yet.
- The folder has a file `ton618-saves`. Without it the server takes the folder for away: it stores nothing and forgets nothing. When the files are lost for good, make that file by hand; then copies without a file are forgotten.

**What is saved**

- At the end of each cloud turn the daemon makes sure the thread branch is pushed. The agent is told to commit and push before it finishes a turn.
- Before a policy end or a person's End, any uncommitted changes are committed as `WIP: …` on the **thread's own branch** and pushed. The default branch and other people's branches are never touched. This writes a `wip_pushed` event (data: `branch`, `commit`), or `wip_failed` (data: `branch`, `error`).
- **ton618's own pushes never publish a secret file.** The two pushes above (end of turn, and before a kill) use the deny list of cloud folder uploads (`cloudsync.IsSecretPath`: `.env`, keys, credential files).
  - The WIP commit leaves such files out, and the event names them in `not_saved` (at most 20 names, never content) with the full number in `not_saved_count`. That is no failure: when nothing else changed, the event is `wip_pushed` without a `commit`.
  - When a commit the remote doesn't have yet contains one, the branch is not pushed, even if a later commit deletes the file: `wip_failed` names the files. When ton618 can't tell which commits a push would publish, it doesn't push.
  - After such a refusal, or a save that failed for another reason, the sandbox has `stateReason: "not_pushed"` and `error` says why, until a push is complete. A person's End then pauses it and says so, also when files were left out or nothing proves that all is saved. Ending it again deletes it, because they know that now.
  - End on a paused sandbox does the same: ton618 wakes it, saves, and only then ends it. It is woken also when an earlier save found everything saved: the remote can have lost the branch since. The end by date does the same. A branch that is gone counts as saved when the default branch contains its commit, or when GitHub still has exactly that commit for a pull request (`refs/pull/N/head`), as after a squash merge. When it can't be woken, it stays paused, and `error` says why. Ending it again deletes it without a save.
  - What an agent or a person pushes is not affected.
- **A project without Git** is copied to the server instead, and nothing checks that copy yet, so it is *unproven*. The save names what the copy left out ("Not copied: …"): secret files, ignored files except installed packages and caches, links, files over the limit, names that can't be stored, folders that can't be read. The copy is always about the folder as it is now, so an older version of a file that was left out is not kept. The newest one is in the sandbox, which doesn't end by itself without a proof.
- The next sandbox gets everything back through injection.

## Model routes

A sandbox uses only a gateway route selected for the turn (Magpie, BYOK, or Official where enabled). No route is `cloud_no_route`. A personal subscription route is `cloud_subscription`, including for the owner with a web sign-in. Refuse it before sandbox creation or reuse, including for side questions. Never put a provider login in a sandbox, proxy a stored subscription, or switch to another route automatically.

[Anthropic](https://code.claude.com/docs/en/legal-and-compliance#authentication-and-credential-use) rules out third-party intermediation of Claude subscription credentials. [OpenAI's Codex gateway flow](https://developers.openai.com/codex/enterprise/connect-to-a-gateway#sign-in-with-chatgpt-through-a-gateway) requires a signed-in client to supply its ChatGPT credential. It does not document a third-party cloud service substituting a stored personal sign-in for a turn token.

## Injection (after every create or resume, in this order)

Each step is a `thread.checkoutStatus.steps` entry with a stable id. **Every step is listed on every start** (TON-209): a step with nothing to do has status `skipped` and its reason in `detail` ("skipped: ton618 has no git remote (its folder is on MacBook)", "skipped: inputs unchanged", "skipped: no startup entries"). The block is also kept on the turn (`TurnRecord.setupStatus`), so every turn shows its own steps after a reload. A cloud turn never runs in a device path: its cwd is the sandbox worktree, else the project checkout, else `/workspace`. When the sandbox has no project code (no project, no git remote, an empty project), `sandbox.noCode`/`noCodeReason` say why and the agent brief says it in one line.

| # | Step id | Label | What happens |
|---|---|---|---|
| 1 | `agent_bootstrap` | Bootstrap agent | Start `ton618-daemon sandbox` with a scoped `sandbox` node token and `TON618_NODE_ID=sandbox-<id>`, and wait for it to register. Where the sandbox user can't become root (`Capabilities.RootApart`, Agent37), root makes the token in the sandbox with `ton618-daemon sandbox-key`, the server stores its hash, and root starts the agent with `--key <file> --user 1000`: the agent hides its process, reads and deletes the file, and becomes the sandbox user. An agent from before `sandbox-key` gets the token in `TON618_NODE_TOKEN` |
| 2 | `git_fetch` / `folder_sync` | Fetch \<repo\> / Upload folder | Clone (from template) or `git fetch` (from snapshot); credentials come from the `node.credential` helper (no token on disk), and a transient network failure (remote end hung up, early EOF, connection reset, timeout, 5xx) is retried once after a 2 s backoff with detail ending in "retried once" (TON-212; auth and not-found never retry; prebuild clone does the same). A project without an address on the code provider never gets here: it is a folder on one computer (`Project.localFolder`, TON-534). Threads from before that rule go on. For them the step is `folder_sync`: a capped `tar.zst` in 16 MB resumable parts, unpacked under `/workspace/<folder>` with a sandbox-only git baseline (or uses a ≤7d server copy when the device is offline) (TON-213) |
| 3 | `git_checkout` | Switch to \<branch\> | Check out the thread's branch, creating it from the default branch when it is new (detail "new from main") |
| 3b | `local_changes` | Apply local changes | On explicit Continue in cloud for a git project, applies the device's git bundle overlay (unpushed commits + staged/unstaged/untracked ≤2 MB; never pushes temp branches to the user's remote) |
| 4 | `env_inject` | Write project secrets | Project env vars and secrets go into a protected file outside the repos (`0600`, sourced by shells). Values are never shown. They are scrubbed before every snapshot, and a prebuild fails if the scrub can't be verified |
| 5 | `harness_config` | Configure harness | Thread harness config, MCP and instructions (detail "MCP · instructions") |
| 6 | `refresh` | Run refresh / Run setup | `initialize` from the template. From a snapshot, `refresh` (or `initialize` without one) runs only if the setup or lockfile inputs of the checkout differ from the snapshot's (detail "skipped: inputs unchanged"). A thread works in the main checkout. Only one that joins a shared sandbox gets a worktree, and `initialize` runs there. **It stays in its folder on whatever its agent has checked out**, a branch of its own or a detached commit: nothing is switched or reset there (`ton618-thread` in the git folder says whose it is, and which branch the thread had). At the next turn, at the end of one and before a save, the thread's branch follows the checkout when that branch was made there. Somebody else's branch and the default one are never taken over or pushed. A setup that was cut off runs again at the next turn (`ton618-setup-pending` in the git folder) |
| 7 | `startup:<name>` | Start \<entry\> | Startup entries |
| 8 | `ton_cli` | Install ton CLI | The server's `ton` CLI bundle is synced to `$HOME/.ton618/cli`, and `$HOME/.ton618/bin` goes first on the agent's PATH. It is listed only when something happened: `completed` with the bundle's short sha when it was (re)installed, `error` when the install failed (the turn runs anyway), or `skipped: this server has no ton CLI bundle` on the turn that started the sandbox (TON-347) |
| — | — | — | The conversation continues through TON-141 carry-over (server-side) |

`sandbox_request` and `sandbox_start` / `sandbox_resume` (or `sandbox_reuse`, "Use running sandbox", for a later turn on the same sandbox) come before these, then `snapshot`: "Restore snapshot <name>" (detail `a1b2c3d · 1.2 GB · 2d old`), or skipped: "Snapshot unavailable" (set up from scratch), or "Snapshot" with the reason why there is none (`WhyNoSnapshot`). `agent_restart` replaces `agent_bootstrap` after a filesystem-only resume. A harness CLI that isn't in the sandbox is installed in `harness_config`; when that fails the turn ends early with `errorCode: "harness_missing"` ("OpenCode isn't available in this cloud sandbox").

**Snapshot builds** record their steps on the snapshot (`CloudSnapshot.buildSteps`, `buildRequestId`): `start_sandbox`, `clone` (detail `main @ a1b2c3d`), `initialize` (skipped without a script), `scrub`, `snapshot`, `saved` (detail `<name> · 1.2 GB`), live while building. A failed step keeps the last lines of the build log in `output`, which the API leaves out: the log has them; later steps are dropped. A prebuild sandbox's detail returns the same steps as `CloudSandbox.setupSteps`. The thread that queued a build carries `sandbox.snapshotBuildId`/`snapshotBuildBranch` for its "Building a snapshot for main in the background · View" line.

**Sizes**: project environment `size` > workspace default (`PATCH /cloud/default-size`, Settings › Usage › Sandboxes) > `TON618_CLOUD_DEFAULT_SIZE`. A change applies to the next sandbox. Sizes carry `ratePerHourMicros` only when the operator set `TON618_CLOUD_RATE_*` (`CloudConfig.ratesSet`).

## States

| state | display | meaning |
|---|---|---|
| `requested` | starting | a turn asked; admission pending |
| `creating` | starting | provider create in flight (maybe trying several services) |
| `running` | running (or "Working" when `busy`) | live |
| `pausing` | paused | pause in flight |
| `paused` | paused | provider holds files (+ memory when `pauseMode: "full"`); a used one is kept at least until `keepUntil` and ends only as described above |
| `resuming` | starting | connect/resume in flight |
| `killing` | ended | kill in flight |
| `killed` | ended | terminal; `endReason` says why |
| `failed` | failed | terminal; never ran (admission or create failed) |
| (any live state) + `unavailable: true` | **unavailable** | its service is down right now; `serviceProblem` says why |

End reasons: `request`, `retention`, `idle` (idle action = kill), `max_run`, `thread_deleted`, `moved`, `template_outdated`, `lost`, `orphan`, `create_failed`, `out_of_credits`, `limit_reached`, `provider_unavailable`, `admin`, `provider_error`, `prebuild_done`, `broken_snapshot`.

Event types:
- Lifecycle: `requested`, `admission_refused`, `creating`, `created`, `create_failed`, `create_attempt_failed`, `pausing`, `paused`, `pause_refused`, `resuming`, `resumed`, `killing`, `killed`, `updated`.
- Agent and service: `agent_connected`, `agent_disconnected`, `service_unavailable`, `service_available`.
- Turns and user actions: `turn_started`, `turn_ended`, `extended`, `wip_pushed`, `wip_failed`.
- Copies of the files: `disk_copied`, `copy_failed`.
- Prebuilds: `setup_started`, `setup_finished`, `snapshot_saved`, `snapshot_failed`, `snapshot_expired` (on the prebuild sandbox that built it; also logged with the request id).

Event `data` keys: `pause_mode`, `resume_mode`, `run_ms`, `vcpu`, `memory_mb`, `set_timeout`, `started_from`, `snapshot_ref`, `size_bytes`, `ok`, `warnings`, `error`, `retryable`, `attempt`, `status`, `duration_ms`, `not_saved`, `not_saved_count`, `pulls`, `bytes`, `complete`, `threads`, `doubts`.

## Routes (all under `/api`, JSON, errors `{code, error, message}`)

Members see their own sandboxes. Workspace owners and admins see every sandbox in the workspace. For one whose thread they can't open, `thread`, `threadId`, `error` and `stateReason` are missing, its events, metrics and logs are 404, and a search by its thread doesn't find it. A page of a search leaves such rows out and is filled with later ones; `next` is there only when another row follows that the caller may see. Behind about 2,000 left-out rows it stops looking. They still see whose it is, its project, size, state and cost, and can pause or end it. The same rule holds for the operator (`/api/admin/cloud/*`): without the right to open the thread they get ids, size, state, cost and what the service answered, and no thread, no project name and no text about the work. For a snapshot build, which has no thread, the same holds outside its workspace. Operator routes (`/api/admin/cloud/*`) follow the billing-operator rule (`TON618_OFFICIAL_OWNER_USER_ID`, or the local owner in local auth mode) and are never open to workspace admins or turn tokens.

| Route | Who | Turn token | Returns |
|---|---|---|---|
| `GET /cloud` | member | read | `CloudConfig` |
| `GET /cloud/sandboxes?state=&threadId=&projectId=&ownerId=&kind=&from=&to=&cursor=&limit=` | member (own) / admin | read (own thread only) | `CloudSandboxPage` |
| `GET /cloud/sandboxes/{id}` | owner / admin / thread readers | own thread only | `CloudSandboxDetail` |
| `GET /cloud/sandboxes/{id}/copies/{copyId}/download` | who can open every thread in it | **no** | the copy as a ZIP file. 404 for everybody else, 503 `copy_unavailable` while its file is away |
| `GET /cloud/sandboxes/{id}/events?cursor=&limit=` | owner / admin | own thread only | `{events, next?}`, the oldest first. With `before=<event id>` (0 = the newest): `{events, older?}`, the ones before it, read again with `before=<older>` |
| `GET /cloud/sandboxes/{id}/metrics?range=15m\|1h\|6h\|24h` | owner / admin | no | `CloudSandboxMetric[]` |
| `GET /cloud/sandboxes/{id}/logs?cursor=&level=&limit=` | owner / admin | no | `CloudSandboxLogPage` |
| `POST /cloud/sandboxes/{id}/pause` | owner / admin | **no** | `CloudSandbox` |
| `POST /cloud/sandboxes/{id}/resume` | owner / admin | **no** | `CloudSandbox` |
| `POST /cloud/sandboxes/{id}/kill {use, failure?, noSave?}` | owner / admin | **no** | `CloudSandbox`, or 409 `sandbox_has_work` when that is not what it is any more. With `noSave` from the web or the desktop app only, else 403 `people_only` |
| `POST /cloud/sandboxes/{id}/warned {use, failure}` | its owner only | **no** | 204: they had this warning on the screen. 409 `sandbox_changed` when it is not true any more, or was only the quiet line |
| `POST /cloud/sandboxes/{id}/timeout {minutes}` (1..240) | owner / admin | **no** | `CloudSandbox` |
| `GET /threads/{id}/sandbox` | thread readers | own thread | `CloudSandbox` or 204 |
| `GET /threads/{id}/cloud-usage` | thread readers | own thread | `CloudThreadUsage` (sandbox count, runs, time, cost, newest sandbox live or ended; costs only for full viewers) |
| `GET /threads/{id}/cloud-changes` | thread readers | own thread only | `ThreadCloudChanges` (whether a downloadable change set exists, works offline) |
| `GET /threads/{id}/cloud-changes/download?format=zip\|patch` | thread readers | own thread only | ZIP (`files/`, `deleted.txt`, `changes.patch`) or unified `.patch`, works while device is offline |
| `POST /threads/{id}/cloud-changes/apply` | thread editors + device owner | **no** | `{applied, result?}` (applies pending folder change set back to device, conflicts as `<name>.cloud`) |
| `GET /projects/{id}/cloud-folder-copy` | project readers (own copies) | own thread's project only | `{copies: CloudFolderCopyInfo[]}` (≤7d retained folder copies) |
| `PATCH /cloud/default-size {size}` | workspace owners and admins | **no** | `CloudConfig` (422 `unknown_size` off the ladder; `""` = deployment default) |
| `GET /projects/{id}/cloud-snapshots` | project readers | read | `CloudProjectSnapshots` (the primary repo's snapshot, or why there can't be one: `hostAllowsNone`) |
| `GET /projects/{id}/cloud-snapshots/{snapshotId}/log` | project readers who can read the repository with their own account | read | `{log}` |
| `POST /projects/{id}/cloud-snapshots/rebuild` (a `branch` other than the default one is refused) | project editors | **no** | `CloudSnapshot` |
| `GET /admin/cloud` | operator | **never** | `CloudAdminOverview` |
| `POST /admin/cloud/services` | operator | **never** | `CloudService` |
| `PATCH /admin/cloud/services/{id}` | operator | **never** | `CloudService` |
| `DELETE /admin/cloud/services/{id}` | operator | **never** | 204 (409 while it holds live sandboxes) |
| `POST /admin/cloud/services/reorder {ids}` | operator | **never** | `CloudService[]` |
| `POST /admin/cloud/services/{id}/test` | operator | **never** | `CloudServiceTestResult` |
| `GET /admin/cloud/sandboxes?q=&workspaceId=&serviceId=&…` | operator | **never** | `CloudSandboxPage` (cross-workspace) |
| `GET /admin/cloud/sandboxes/{id}` | operator | **never** | `CloudSandboxDetail` |
| `GET /admin/cloud/kept` | operator | **never** | `CloudKept` (`cantPause`, `cantSave`: past their date without a result of the last save, `leftovers`: no thread uses them, `waiting`: how many are past their date and wait for their person, `forPerson`: how many wait until their person pushes the work, `nearLimit`: services that keep at least four fifths of `TON618_CLOUD_MAX_KEPT_SERVICE`, `copies`: limits for copies of files that are reached) |
| `POST /admin/cloud/sandboxes/{id}/end {use, failure?}` | operator | **never** | `CloudSandbox`. Only for `leftovers` |

Search fields for `q`: request id, sandbox id, provider sandbox id, thread code or id, workspace id or name.

Threads:
- `POST /threads {runOn: "cloud", cloudSize?}` creates a cloud thread.
- `PATCH /threads/{id} {runOn: "cloud"}` is **Continue in cloud**. It is refused with 409 while a turn is live.
- **A folder on one computer has no cloud** (`Project.localFolder`: no address on the server's code provider, TON-534). Every way to start or move something there is refused with 409 `project_device_only`, `local-work` offers nothing, and a turn ends with the same code before there is a sandbox. A thread that already works in the cloud goes on there: with its sandbox, or with its files on the server, or because a person let it start without them. While its folder still waits for its upload, or nothing of it is on the server, it goes on only in the sandbox that is kept (`StartRequest.OnlyKept`) and never gets a new one. Nothing is uploaded then and nothing in that sandbox is overwritten; the agent reads that the folder isn't there. Its side threads, opening the sandbox and waking it from a preview follow the same rule. After the computer was removed, the reason says that the project has no folder on a computer any more.
- **Local work comes along only when a person asks for it.** `carryLocal: true` on `POST /threads`, `POST /workstreams` and `PATCH /threads/{id}`. `GET /projects/{id}/local-work` (people only, for the owner of the device) says what would come along, what stays, or why the device refuses: a merge or rebase under way, conflicts, a secret in an unpushed commit. Nothing is ever pushed to the person's remote for it.
- **A device announces that it can do it** (capability `cloud-sync`). One without it drops the request and never answers, so it is not asked. `local-work` says `needsUpdate` then, with the way to update in `refused`, and a create with `carryLocal` is refused with 409 `local_work_unavailable`. Every request to a device ends in time: 2 minutes to pack or unpack, 30 seconds for any other.
- **The choice is for one source.** `local-work` returns `source`, which names the person, project, device, folder and Git address. Both creates send it back as `localWorkSource`. When any of these has changed, the create is refused with 409 `local_work_changed` before anything is made.
- **A start whose code or promised local work didn't arrive stops.** `checkoutStatus` has `phase: "error"`, a `fix` (`retry`, `connect_github`, `set_git_address`, …) and `without` (`code` or `local_work`) when the thread can start anyway. `POST /threads/{id}/checkout/retry` tries again. With `{without}` it starts without that, for people only and only for what was offered. A thread without a project, and a thread whose sandbox exists start as before.
- **"Without code" holds until somebody gets the code** (`mode: "empty"` in `cloud-changes`). Until then the thread gets no snapshot of the repository, and a move to a device is refused with 409 `thread_without_code`, because there it would open the project's folder.
- **Who may start without the code.** Whoever may write in the thread. In a captain, a workstream and their crew only the owner, because there one person can be refused for who they are: `checkoutStatus.withoutUserId` names the owner, and others get 403 `owner_only`. The owner can also decide it about somebody else's message. Then the thread says so, and that person sends it again. A Git host can want that it isn't offered at all after a refusal (`githost.Integration.CodeRequired`).
- **Getting the code later:** `POST /threads/{id}/checkout/code`, for people who may write in the thread and have access to the repository (409 `no_code_to_get` when there is nothing to get). `checkoutStatus.sandbox` has `getCode` while it can be asked for, and `codeWanted` once it was. The next turn checks the access of the account that the thread's rules name, as for a new thread, and clones. Until the clone is there nothing changes, so a failed one leaves the thread as it was, with `without: "code"` as the way back. Files made before are never moved or written over: the clone goes beside them, also when one has its name (`<name>-<project id>`). The agent is told where they are, and `sandbox.earlierFiles` tells the person. They are not pushed. The sandbox counts as not completely saved while they are there.
- **Carried Git work goes back with the thread, into the folder it left only when everything is certain:** the same device, folder, branch and fingerprint as when it left, a complete last save with nothing newer in the sandbox, no file left out on either way, no other thread working there, and a daemon that announces `git-return`. Otherwise it goes into a new worktree on a branch that is free, the folder stays exactly as it is, and the thread says why.
- **How the daemon changes that folder** (`cloudsync.GitReturn`). It holds Git's own lock and looks at everything first, also whether the folders can be written. The new files are complete in `.git/ton618-return-…` before anything changes. Each old file is then moved there, not copied, and the new one is linked to its place, so no file is ever written over. Afterwards everything is checked, also what has to be gone. When a step fails, the same files go back. An undo deletes no file, and takes away only empty folders. When that isn't certain, or no answer comes, nothing is deleted: both bundles stay on the server, the thread says where the files from before are, and the next try makes a new worktree.
- **A program can have one of these files open, and goes on writing to it after it was moved.** The daemon looks at every file again before the branch and before the index change, and undoes everything when one was written to. When it sees that only at the end, the return isn't certain, and the thread names the file. The moved files are never deleted by ton618, because nobody can see a later write in time: after a complete return the ones from before stay in `.git/ton618-return-…`, and after an undone one the new files that were in the folder for a moment. The thread says where, and that they stay until the person deletes that folder.
- **A file is deleted there only when the sandbox names it as deleted** (`Summary.deleted`). One that is only missing from the bundle is a reason for the new worktree. Files that a copy doesn't take (over the size limit, links, ignored) are named and stay in the sandbox. A device that is offline gets the work before the next turn there.
- **A save that failed is never brought back, also not later.** What is stored is older then: nothing goes to the device, the thread says why, and the sandbox is kept. `cloud-changes` has the reason in `notSaved`.
- `Thread.runOn` is `"cloud"` for cloud threads. Their `targetId` is the workspace's virtual cloud target (`kind: "cloud"`), which `GET /targets` and every device list hide.

Usage: `GET /usage/summary` returns `cloud?: CloudUsage` with `seconds`, `sandboxes`, `micros`, per-bucket `secondsSeries`/`microsSeries`, and the included machine minutes.

## Live updates

| Event | Payload | Scope |
|---|---|---|
| WS `cloud_sandbox.updated` | `{sandbox, threadId}` | the sandbox owner, workspace admins, and readers of its thread (state only) |
| WS `cloud_snapshot.updated` | `{cloudSnapshot, projectIds[], deleted?}` (`deleted` when it expired) | readers of those projects |
| WS `cloud_service.updated` | `{cloudService}` | the operator only |
| Stream `sandbox_status` on the thread | `{turnId, status, message?, sandboxId?, startedFrom?, requestId?}` | the thread |

`sandbox_status.status` is one of `requesting`, `starting`, `resuming`, `connecting`, `ready`, `failed`, `unavailable`. Reducers mirror it onto `TurnRecord.sandboxStatus` until `ready`.

`keys.ts` patches the list, detail, thread-sandbox, thread-usage and admin caches on `cloud_sandbox.updated`. The thread's live sandbox only moves forward: a newer sandbox replaces an ended one, and a late event about an older sandbox is ignored. The keep-alive heartbeat (new `expiresAt`) and the meter (run time, cost) broadcast too.

## Transcript (persisted, survives reloads)

- `thread.checkoutStatus.sandbox` is `{sandboxId, requestId, startedFrom, snapshotBranch?, snapshotCommit?, resumed?, snapshotBuilding?, snapshotUnavailable?, providerLabel?, serviceName?, size?}`. The settled line reads "Started from snapshot · main @ a1b2c3d" or "Setting up from scratch".
- `thread.checkoutStatus.steps` begins with stable ids:
  - `sandbox_request` ("Request sandbox");
  - `sandbox_start` ("Start sandbox"; detail is "E2B · default · Large" or "from snapshot · 6h old") **or** `sandbox_resume` ("Resume sandbox");
  - optionally `agent_restart` (resume on a filesystem-only endpoint).

  The checkout steps (`fetch`/`clone`, `refresh`/`initialize`) follow.
- A failed cloud start sets `TurnRecord.errorCode` to `sandbox_start_failed`, `out_of_credits`, `limit_reached` or `cloud_unavailable`, and `TurnRecord.sandboxRequestId` to the `req_…` id. A turn that was stopped because nothing pays for it any more has `out_of_credits`, `member_cap` or `organization_cap`, and `errorMessage` says what helps and who can do it. `project_device_only` is no failure of the cloud: the project can't run where the thread is (also on a computer), `errorMessage` says why, and sending the message again never helps.

## Configuration (env)

**E2B endpoint.** These are the official E2B SDK names, with the same meaning and precedence. They seed the `default` service:

| Env | Default | Meaning |
|---|---|---|
| `E2B_API_KEY` | none (required) | Sent as `X-API-Key` |
| `E2B_DOMAIN` | `e2b.app` | Sandbox domain: `https://<port>-<id>.<domain>` when `E2B_SANDBOX_URL` is unset |
| `E2B_API_URL` | `https://api.<E2B_DOMAIN>` | Control-plane base; `http://` is allowed |
| `E2B_SANDBOX_URL` | unset | One sandbox endpoint for all envd and port traffic, routed by the `E2b-Sandbox-Id` and `E2b-Sandbox-Port` headers; `http://` is allowed |
| `E2B_MEMORY_SNAPSHOTS` | `auto` | `false` for filesystem-only endpoints (stop/start pause, filesystem snapshots) |
| `TON618_E2B_CA_FILE` | unset | Extra PEM CA |
| `TON618_E2B_TEMPLATE` | `ton618-agent` | Base template. A bare template works: bootstrap creates `/workspace`, puts the agent in (uploaded from `TON618_DOWNLOADS_DIR/daemon`, else downloaded) and installs the thread's harness CLI with npm when it isn't on PATH |
| `TON618_E2B_DESKTOP` | `auto` | Graphical desktop capability for the env-seeded service: `auto` (detect from `GET /templates/aliases/{template}`), `true`, or `false` |
| `TON618_E2B_DESKTOP_PORT` | `6080` | WebSocket VNC port inside desktop-capable templates (websockify/noVNC) |

## Capabilities and desktop contract (TON-223)

Each provider driver reports `Capabilities` (exposed on `CloudProviderInfo` in `GET /api/cloud`, `GET /api/cloud/sandboxes/{id}`, and `GET /api/admin/cloud`):

- `pty` — interactive PTY sessions through envd (gates the Shell tab). Default `true` for E2B, `false` for `fake`. Agent37 has no PTY of its own: there the agent runs the shell.
- `ports` — HTTP/WebSocket port routing (`<port>-<id>.<domain>` or `E2b-Sandbox-Port` header via `SandboxURL`). Default `true` for E2B, `false` for `fake`.
- `desktop` — on-demand XFCE + TigerVNC + websockify desktop stack inside the template (gates the Desktop tab). Default `auto` for E2B (`Check()` probes `GET /templates/aliases/{template}` for optional `{os, capabilities: {pty, desktop, ports, desktopPort}}`), overridable per service or via `TON618_E2B_DESKTOP`.
- **Who.** A shell and a desktop show whatever is typed or printed there, passwords too. So opening one, connecting again and watching need the right to write in the thread, and an open one is closed when that right ends, on Cloud and on devices. A shell answers everybody else with `read_only`, a desktop with 403 `read_only`. A sandbox whose thread was deleted, or that has none, is 404 for everybody, admins too.
- **How long an open one keeps the sandbox awake.** A connection alone is no use of it. Input is, output is, and so is a program in the foreground of a terminal; when nobody can say whether one runs, it counts as running.
  - Input is a key, a paste or the pointer from anybody who may write in the thread, in any tab and on any server (`cloud_screens`), and the click that opened it. What a terminal answers by itself is none, nor is a page that connects again.
  - A desktop always draws something, its clock for example. Less than 64 KiB in a minute is no output.
  - After `TON618_CLOUD_TERMINAL_IDLE` without any of them the terminal or desktop lets go. With output or a running program it does so `TON618_CLOUD_TERMINAL_UNATTENDED` after the last input. A run that nothing but terminals and desktops keeps awake ends after `TON618_CLOUD_TERMINAL_MAX_RUN`, counted from the start of the run or from the last turn in it.
  - Letting go ends nothing: the sandbox is saved and sleeps as at every other idle end. A turn keeps it as always.
  - What runs in the foreground is looked at in the last two minutes before an end. When no look happened then, for example because the server stood still, it is looked at once after it, before the terminal lets go.
  - Two minutes before, the page gets a text frame `{type: "sleeps", sleepsIn, final?, ends?}`, and one without `sleepsIn` when it stays awake after all. `final`: no input changes that. `ends`: what runs in the terminal ends with the sleep. `{type: "here"}` from the page is input that types nothing. Then the connection ends with `sandbox_sleeping`.
  - Only a connection that somebody clicked for (`asked=1`, for `POST …/desktop/start` `asked: true`) wakes a sleeping sandbox. Every other one gets `sandbox_sleeping`. It also never asks the provider for a connection that could wake it (`sandbox.AttachOnly`): our row can say running while the provider has paused it.
  - From 5 seconds before a pause can begin, input is counted as a use before it goes to the sandbox, so a save that runs doesn't permit the pause. When the pause was first, the input goes nowhere, and `sandbox_sleeping` has `unsent: true`.
  - Shells and programs go on after a sleep only where the sandbox sleeps with its memory and the provider runs the shell (`keepsShell` in the `ready` frame). A shell of our agent ends with the agent's connection.
- `desktopPort` — WebSocket VNC port inside the sandbox when `desktop` is true (default `6080`).
- `template` / `os` — resolved base template alias and OS slug (e.g. `ubuntu-24.04`) when known.

On-demand desktop stack inside desktop-capable templates (never started at container boot):
- Launcher script: `/usr/local/bin/ton618-desktop {start|status|stop|resize}` (idempotent, flock-guarded; runs as `user`).
- TigerVNC (`Xtigervnc`) binds `127.0.0.1:5900` (`DISPLAY=:1`, default `1440x900`, `-SecurityTypes None -AlwaysShared -AcceptSetDesktopSize=1`) with `vncconfig` clipboard sync and XFCE4 + Google Chrome.
- `websockify` listens on `0.0.0.0:6080` (`--web=/usr/share/novnc`, canonical WebSocket path `/websockify`, `/` also accepted).
- **Security invariant:** ton618 creates every sandbox with `network.allowPublicTraffic: false`, so the E2B endpoint requires `e2b-traffic-access-token` on every non-envd port (including `:6080`). Only the ton618 server holds that token (from Create/Connect/Detail, never sent to browsers, URLs, or logs). Browsers talk only to ton618's authenticated WebSocket proxy, which injects the header upstream. Any direct request to `:6080` without a valid traffic token gets `403`.

**A project's own base image** (TON-610): `image` in the environment. It goes only to services with `capabilities.images`, which are tried first for such a project. When none of them is free the sandbox starts from the default image, and its "Start sandbox" step says so. The same happens when the service refuses the image (`image`, or a clear refusal without a reason); that never counts against the service. A snapshot build in that case fails instead: no sandbox of the project would start from it. A snapshot has the image it was built from (`cloud_snapshots.image`), and a sandbox starts only from one of the project's image. An E2B template is no image: a project can't choose one, because template names also cover other workspaces' snapshots.

**`.ton618/setup.json`** is read from the project's branch before a cloud turn and before a rebuild, as the person who acts, at most once a minute. A changed file is a new version of the environment. The same file at another commit is none. When it can't be read, or has a mistake, the environment stays as it is, and **Sync** says why. `timeouts` limit both scripts.

**Policy**:

| Env | Default |
|---|---|
| `TON618_CLOUD_PRIVATE_PROVIDERS` | `false`: a service of the type `open` needs https and a public address, checked at every connection. `true` allows http and addresses in the server's own network, for everybody who may add a service, which is the operator |
| `TON618_CLOUD_PROVIDER` | `e2b` when `E2B_API_KEY` is set or a service exists, else off; `agent37`; `fake` (local auth mode only) |
| `TON618_CLOUD_ONLY_USERS` | unset = everybody. User ids separated by commas, `*` for everybody, or `none` for nobody: for all others Cloud is off, for their agents too (see "Agent37"). `agent37` needs it |
| `TON618_CLOUD_ONLY_USERS_FILE` | unset. A file with the same list, which is read again every 5 seconds, so a change needs no restart, and every change is one line in the log. While it is missing, empty or can't be read, the last list stays. `none` closes Cloud: running turns finish, and sandboxes are still saved, paused and ended |
| `TON618_CLOUD_MAX_RUNNING_SERVICE` | no limit: how many sandboxes run at once on the Agent37 service, over all workspaces. Its account has a memory limit of its own, which is read with the balance (see "Agent37") |
| `TON618_CLOUD_MAX_MEMORY_PERSON_GB` | no limit; `200` on Agent37, `0` = no limit. The memory of a person's running sandboxes, added up over all workspaces. Paused ones don't count |
| `TON618_CLOUD_MAX_RUNNING_PERSON` | no limit; `16` on Agent37, `0` = no limit. How many of a person's sandboxes run at once, over all workspaces. Requested, creating, running, pausing and resuming ones count, paused ones don't. One that crew share counts once, for its person. A spare one never counts, nor one that the server starts only to copy its disk; when such a start can't be put to sleep again, it counts as running, because a turn gets in without asking for a place. A copy doesn't need one of the person's places either. On Agent37 a wrong value of this or the memory limit counts as not set |
| `TON618_CLOUD_MAX_RUNNING_OWNER`, `TON618_CLOUD_MAX_KEPT_OWNER` | `3` and `5`: the same for the server's owner (`TON618_OFFICIAL_OWNER_USER_ID`), when they are more than everybody's |
| `TON618_CLOUD_FREE_MINUTES` | `0`: free Cloud time per person and calendar month (UTC), over all workspaces, in minutes of 1 vCPU / 4 GiB. In a workspace whose plan has machine minutes, those come first, then free time, then credits; in others free time comes first. 1200 are 10 hours of 2 vCPU / 4 GB. Every new turn asks billing, also on a sandbox that runs; a turn that runs already finishes. Known limit: time that is metered across the end of a month counts for the new month |
| `TON618_CLOUD_BALANCE_LOW`, `TON618_CLOUD_BALANCE_STOP` | Agent37 only: `1.50` and `0.75` USD. Below the first only the owner gets new sandboxes, below the second nobody does. When 3 days of the kept disks cost more than the second, that counts instead. People read that Cloud is full, the log says why |
| `TON618_CLOUD_SIZES` | JSON ladder; fallback is `large` 4 vCPU / 8 GiB / 40 GiB and `xlarge` 8 / 16 / 80 |
| `TON618_CLOUD_DEFAULT_SIZE` | `large` |
| `TON618_CLOUD_HOSTNAME` | `cloud` (neutral container/VM hostname sent at create via `ton618.hostname` metadata so shell prompts show `user@cloud`, never a provider name) |
| `TON618_CLOUD_IDLE_ACTION` | `kill` or `pause`: what happens to an idle sandbox that nobody used. A used one is always paused |
| `TON618_CLOUD_IDLE_AFTER` | `5m` (E2B's default timeout) |
| `TON618_CLOUD_TURN_TTL` | `5m` (kept alive by a heartbeat while a turn runs) |
| `TON618_CLOUD_PAUSED_RETENTION` | `168h`: how long a used sandbox is kept at least after its last use. The provider itself keeps it without an end |
| `TON618_CLOUD_SHARE_CREW` | `off`. `on` lets a captain's crew share a sandbox, up to the workspace's limit (Settings > Usage > Sandboxes). Only the server's operator can switch it. Off, nobody joins a sandbox, and the setting is not there. Threads that share one already go on |
| `TON618_CLOUD_MAX_RUN` | `24h`: how long a sandbox runs without a pause. Then its turns end with `run_limit_reached`, push their branch, and the sandbox is saved and paused. The next message wakes it. Turns that have not ended after 5 minutes lose it |
| `TON618_CLOUD_TERMINAL_IDLE` | `30m`: an open terminal or desktop without input, output or a running program keeps its sandbox awake for so long |
| `TON618_CLOUD_TERMINAL_UNATTENDED` | `4h`: the same with output or a running program, after the last input |
| `TON618_CLOUD_TERMINAL_MAX_RUN` | `12h`: how long a sandbox runs that only terminals and desktops keep awake |
| `TON618_CLOUD_MAX_RUN_FREE` | unset = like everybody; `2h` on Agent37. The same for a workspace that has no plan, credits or balance left, so that only free time pays |
| `TON618_CLOUD_MAX_RUNNING` | `5` per workspace, on Agent37 no limit |
| `TON618_CLOUD_MAX_KEPT` | `100` running and paused sandboxes per workspace, on Agent37 no limit. At the limit no new one starts (`kept_limit_reached`), and no kept one is deleted for it |
| `TON618_CLOUD_MAX_KEPT_PERSON` | `20`, on Agent37 no limit: running and paused sandboxes per person, over all workspaces |
| `TON618_CLOUD_COPIES` | `off`. `on` copies the files of paused sandboxes into `TON618_CLOUD_SAVES_DIR` (see "Copies of the files"). Off, no new ones are made; those that are there keep their date |
| `TON618_CLOUD_COPY_TIME_PER_DAY` | `5h`: how long the sandboxes of one service may run for copies in 24 hours, all together. At least `1m`; a copy needs 4 minutes of it to start |
| `TON618_CLOUD_SAVES_DIR` | empty: this server stores no checked saves. The folder for them, one file each. The server's backup has to leave it out, and it must not be in the folder for attachments |
| `TON618_CLOUD_SAVE_MAX_MB`, `TON618_CLOUD_SAVE_FILE_MAX_MB` | `500`, `500`: one save, and one file in it, before the compression |
| `TON618_CLOUD_SAVES_MAX_MB`, `TON618_CLOUD_SAVES_MIN_FREE_MB` | `5120`, `15360`: all saves together, with those under way at their full size, and the free disk space below which nothing new is stored |
| `TON618_CLOUD_MAX_KEPT_SERVICE` | `60` per service. At the limit nobody gets a new one there: somebody with sandboxes of their own reads that ending one helps (`kept_limit_reached`), everybody else that Cloud is full (`cloud_full`). Set it to what the host's disk holds, below the provider's own limit for paused sandboxes |
| `TON618_CLOUD_SNAPSHOT_EXPIRE_AFTER` | `168h` (7 days unused, then deleted) |
| `TON618_CLOUD_SNAPSHOTS_MAX`, `TON618_CLOUD_SNAPSHOTS_MAX_GB` | `20`, `40`: what one service that is paid from a balance stores of them, in number and in GB. The size is known only afterwards, so the last one can go beyond the GB |
| `TON618_CLOUD_FOLDER_MAX_FILES` | `20000` (non-git folder upload file count cap after ignores) |
| `TON618_CLOUD_FOLDER_MAX_BYTES` | `262144000` (250 MB uncompressed total cap after ignores) |
| `TON618_CLOUD_FOLDER_MAX_FILE_BYTES` | `26214400` (25 MB per file; larger files skipped and listed) |
| `TON618_CLOUD_RATE_VCPU_SECOND_MICROS` | E2B public rate (0.014 µ$ per vCPU-second, stored as nano-USD internally) |
| `TON618_CLOUD_RATE_GIB_SECOND_MICROS` | E2B public rate (0.0045 µ$ per GiB-second) |

**When a limit of what runs at once is reached** (memory or number, of a person, a workspace or a service):

1. The person's own sandbox that has been idle longest is saved and paused. One with a turn, an open shell, desktop or preview, a command that an agent left running, or a longer time that somebody asked for stays. So does everybody else's.
2. When all of them work, the turn waits and starts by itself, in the order of arrival. The thread's checkout status says so: step `sandbox_place_wait` and `place`: `scope` (`person`, `workspace`, `service`), `unit` (`memory` with `usedMb`, `limitMb`, `needMb`, or `count` with `used` and `limit`, "16 of 16 sandboxes running") and `until`. For a service there are no numbers. Messages sent meanwhile are stored and become the next turn.
3. Stop ends the wait. On a server without plans the turn fails with `limit_reached` after 30 minutes. With plans it waits as long as it takes.
4. The line is stored (`cloud_place_queue`). A restart, a hand-over or a hold of new turns cuts the turn, and the next server starts it again by itself in the same place. Nobody who comes later goes first.
5. `place.ahead` of the thread's setup status is how many came earlier and wait for the same.

**Plans (TON-621).** Where billing is enforced, the memory of the workspace's plan replaces `TON618_CLOUD_MAX_RUNNING`, `TON618_CLOUD_MAX_RUNNING_PERSON` and `TON618_CLOUD_MAX_MEMORY_PERSON_GB`. How many sandboxes are kept stays limited by the settings. It counts the sandboxes of threads that run or start, not snapshot builds. A size above the plan's largest is refused with `plan_size`. Without a choice, the largest size of the plan that is not above the default is used. Without credits a turn waits (`place.scope` is `credits`), idle sandboxes are saved and paused, and at `TON618_BILLING_FLOOR_USD` (default `-10`) running turns stop. Where billing is not enforced none of this applies.

**A workspace's own service.** `workspaceId` of `POST /api/admin/cloud/services` binds a service to one workspace. That workspace runs only there, with `maxRunning` of the service, outside its plan and its bill. Nobody else runs there.
4. A captain hears how many run. Its instructions name the limit. `GET /api/cloud` has `ownRunning` (`running`, `allowed`) for a person and for a captain's turn, not for other agents. The answer to a create of Cloud crew has the same `ownRunning` for the same callers, counted before that crew's own sandbox starts. Both leave it out where a person has no limit. `GET /api/cloud/memory` has `running` and `allowedRunning` for Settings > Usage > Sandboxes.

Waking a shell or a preview doesn't wait: it gets `limit_reached` at once. So does a sandbox that is larger than the whole limit. A limit of kept sandboxes of a person or a workspace never waits. The limits of kept sandboxes are checked first, those of the services too: nobody's sandbox is paused when no service could keep a new one.

**When Cloud is full** (`cloud_full`: every service keeps as many sandboxes as it may, or a provider's disk or our balance there is too low), a turn waits in the same way, with `scope` `service`. No sandbox is paused for it, because that makes no room. Whoever waits for a kept place goes before later new sandboxes, and holds up nobody who only wakes one. Everything that is no turn gets `cloud_full` at once.

`GET /api/cloud/memory` is what the caller's own sandboxes use, over all their workspaces. `service` in it, the account's memory and balance, is only there for the server's operator. `cloudPeriod` in `GET /api/usage/summary` is what the workspace's sandboxes used in the billing period, by thread and by what paid for it. Reports about sandboxes name a thread only to a person who may open it and sees its time and cost on the thread itself; all others are one line without a name, also for admins. A service, an API key and an agent get only the sums (`threadsForReader`). `GET /api/usage/sandboxes?from=&to=&tz=` is only about the caller's own sandboxes in the workspace, in any range: in total, by day, thread and size, and the most memory that ran at once. `tz` in it, in `GET /api/usage` and in `GET /api/usage/summary` is the time zone whose days are counted; `timeZone` in the answer says which one was used, UTC when the server doesn't know the one that was asked for. Without a person who reads it is 404.

**Server address seen from sandboxes**:

| Env | Default | Meaning |
|---|---|---|
| `TON618_CLOUD_AGENT_DIR` | `TON618_DOWNLOADS_DIR/daemon` | A folder with the linux agent for sandboxes only: `ton618-daemon-linux-amd64`, `ton618-daemon-checksums.txt`, `ton618-daemon-version.txt`. People's computers are never offered it: `/api/daemon/release` doesn't look there. When it is set, a sandbox whose agent is another build gets this one at its next agent start, and a sandbox that wakes with another version is given it at that wake, when no turn holds it; programs that run there go on. What failed is tried again at the next wake. An agent that the template has somewhere else than `/opt/ton618/bin` is left alone. A new build needs a new version, or sandboxes that only wake keep the earlier one |
| `TON618_CLOUD_AGENT_URL` | this server's `/api/cloud/agent/ton618-daemon?arch={arch}` | Where a sandbox downloads the agent when the server can't upload its own build (`TON618_DOWNLOADS_DIR/daemon`) and the template has none |
| `TON618_CLOUD_SERVER_URL` | `TON618_PUBLIC_URL` | The base URL everything inside a sandbox uses to reach the server: the agent's `/ws/nodes` dial (`ws`/`wss` to match the scheme), the turn's `TON618_API_URL` (the `ton` CLI), the model gateway and the agent download. Set it when sandboxes reach the server another way than browsers do (for example a relay on the sandbox network). `http://` is accepted, but node and turn tokens travel over that hop, so use plain http only on a private bridge between the sandbox network and the server. Without it (and without a public URL) Cloud reports "Public URL not set". |

### Agent37

[Agent37](https://www.agent37.com/docs/agents-api/) has an API of its own (`providers/agent37`). One service comes from the environment, named `default`.

| Variable | Default | Meaning |
|---|---|---|
| `TON618_CLOUD_PROVIDER` | | `agent37` |
| `TON618_AGENT37_API_KEY` | none (required) | It stays in the environment: not in the database, an error, a log line or a sandbox |
| `TON618_AGENT37_TEMPLATE` | `agent37-base` | Any template with bash, git, curl, Node.js and a user with id 1000 |
| `TON618_AGENT37_API_URL`, `TON618_AGENT37_EXEC_URL` | Agent37's | For a stand-in in tests |

- **Who.** It spends a prepaid balance, so without `TON618_CLOUD_ONLY_USERS` Cloud stays off. The list is checked in the sandbox service for every start, wake and snapshot build, for the thread's creator and for the person whose turn it is. Routes, events and the usage page show everybody else what they show when Cloud is off. What the server does by itself goes on: saving, pausing and ending sandboxes that are there.
- **Sizes.** Without `TON618_CLOUD_SIZES`: `small`, 2 vCPU / 4 GB / 8 GB disk. It has 2/4 (up to 12 GB disk), 4/8 (20), 4/16 (40) and 4/32 (80). Any other size turns Cloud off, with a line in the log.
- **Pause.** ton618 pauses after `TON618_CLOUD_IDLE_AFTER`, with memory. Agent37's own timer sees only what comes in, so it would stop a running turn: it is set to an hour, a held sandbox gets a sign of life every 10 minutes, and it acts only while this server is away. A paused sandbox is woken only by ton618.
- **End.** Only `Kill` with a permit deletes. No timer is set. "Gone" needs a clear `not_found` that the list confirms. When the balance is below zero, Agent37 puts everything to sleep and deletes it 30 days later; the sandbox shows that date. It keeps a copy of a deleted sandbox for 7 days.
- **Key.** The service remembers a mark of its key, not the key. With another key, nothing counts as gone and nothing new starts until its list shows one of our sandboxes: a key of another Agent37 workspace would find none of them.
- **Memory.** The account lets only so much run at once (`memory_limit_gb`: 32 GB before the first top-up, 40 after it, 200 from 50 USD). ton618 reads it with the balance about once a minute, so a top-up counts without a change of a setting.
- **Money.** Agent37 gives every sandbox a token that spends the balance on models and search. Create replaces it, and the sandbox's budget is 0.
- **Metrics.** CPU, memory and disk, about one sample a minute, from two minutes after the start. They are read only while somebody looks, at most every 30 seconds for a window of time, and that doesn't wake a paused sandbox. A paused one shows its last values.
- **Terminal.** It has none of its own, so the Shell tab uses the agent's: a shell of the sandbox user, in the same folder and with the same environment as the agent's commands. The thread's editors share one shell. Whether somebody still is one is asked again before input, a resize or a signal, at most every 2 seconds. An open tab keeps the sandbox awake as described under "Capabilities and desktop contract". The agent itself closes a shell only after 4 hours without input, unless a program runs in front of it.
  - Only a click wakes a sandbox for it. A page that is loaded again gets `sandbox_sleeping`, and `POST /api/threads/{id}/sandbox/wake` without `source: "manual"` gets 409 `nothing_to_open`.
  - `cloud_sandboxes.settings_version` says with which version of the settings a sandbox was created. It is set once, at the create. A terminal needs version 1. Below that the answer is `no_terminal`, and nothing wakes the sandbox for one. Sharing needs it too.
  - A sandbox below version 1 is replaced at the next message, when it slept with everything saved: it wakes, its commands are stopped, and one save has to prove that everything in it is saved. Only then it ends (`end_reason` `replaced`, permit `replaced`), and the turn starts in a new one. Without that proof the turn goes on in the old one, and nothing is deleted.
- **Snapshots.** A template of our Agent37 workspace, made with `POST /instances/{id}/snapshot` (`mode: filesystem`), under a new name for every build. It costs 0.08 USD per GB and month until it is deleted, which only ton618 does: when a new one has replaced it, after 7 days without use, and with the last project on its repository. Type and region stay, and the disk can only grow. A create from an unknown template and one with a smaller disk get the same 400, so the template is asked for before the snapshot counts as gone.
- **Not there yet:** desktop, port previews and logs. Opening a thread starts nothing; a message or a click on the terminal does.
- A sandbox is created with a `PATH` of system folders only, which can't be changed later. The agent adds the folders in the user's home for what it runs.
- Real run, about 20 seconds and less than a cent: `TON618_AGENT37_LIVE=1 go test ./internal/sandbox/providers/agent37/ -run Live -v -count=1`.

## Network: what a sandbox must reach

Sandboxes need only these paths on `TON618_CLOUD_SERVER_URL`, all authenticated except the agent download. A relay in front of the server can be restricted to exactly this list; nothing browser-facing (the web app, `/ws/threads`, `/ws/events`, sign-in, OAuth callbacks, webhooks) is needed.

| Path | Who calls it | Auth |
|---|---|---|
| `/ws/nodes` (WebSocket upgrade) | the agent (`ton618-daemon sandbox`), for its whole life; git credentials and every command travel over it | scoped `sandbox` node token, valid only for node `sandbox-<id>` and for the agent process that connects with it first. When a second process comes with a token that is still new, the start fails and the token is revoked |
| `GET /api/cloud/agent/ton618-daemon?arch=` | bootstrap, only when the template has no agent; may answer `302` to the release download (`github.com`, `objects.githubusercontent.com`) | public (a release binary) |
| `/api/*` | the `ton` CLI and agents in a turn | bearer turn token (`ton_tt_…`); the turn-token allowlist applies server-side |
| `/gateway/official/*`, `/gateway/r/{routeId}/*`, `/gateway/v1/*` | the harness's model calls (provider keys never enter a sandbox). A 502, 504, 520 to 527 or 530 of a model address leaves as a 503 without `Retry-After`: a proxy in front of the server would replace it, and the agent would try again only once a minute. A provider's own `Retry-After` stays. Agents follow it, so while one waits a minute or longer the thread says until when, with Stop | bearer turn token of that route |

Outbound from the sandbox, besides the server: the git host of the project's repository (cloning and pushing use the agent's credential helper), and the package registries its setup scripts use.

## What an E2B-compatible endpoint must serve

| Route | Required |
|---|---|
| `GET /health` | yes |
| `POST /v2/sandboxes` (+ `Idempotency-Key`, `X-Request-Id`) | yes |
| `GET /sandboxes/{id}` | yes |
| `GET /v2/sandboxes?metadata=` | yes |
| `DELETE /sandboxes/{id}` | yes |
| `POST /sandboxes/{id}/timeout` | yes |
| `POST /v2/sandboxes/{id}/connect` | yes |
| `POST /sandboxes/{id}/pause` | no (without it, a used sandbox runs on until its date) |
| `POST /sandboxes/{id}/snapshots`, `GET /snapshots`, `DELETE /templates/{id}` | no (without them, no project snapshot) |
| `GET /sandboxes/{id}/metrics`, `GET /v2/sandboxes/{id}/logs` | no |
| envd on port 49983: Connect-RPC `process.Process/Start` and `SendSignal`, `X-Access-Token` | yes |

The `providers/e2b/e2btest` package is a fake server that doubles as the contract suite.

Checking Cloud from your own computer (the 5-minute provider smoke, the fake provider; no tunnels, a local server can't receive sandbox connections): [LOCAL.md](./LOCAL.md).
