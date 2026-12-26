# Git Host Compatibility Research & Prototype (`TON-230`)

> **From the past.** GitLab, self-hosted GitLab and saved Git tokens were removed in December 2026 (TON-534). A server works with one code provider now, `TON618_CODE_PROVIDER`; see [Self-hosting](../apps/docs/content/docs/get-started/self-host.mdx).

**Status:** Research report + working draft prototype (not deployed)  
**Scope:** Keep **GitHub** first-class via the platform GitHub App; add a pluggable git-host abstraction supporting **GitLab.com** and **self-hosted GitLab-compatible hosts** over native Git HTTPS + a sealed per-user OAuth or Personal Access Token (acting user for all writes; optional explicit creator opt-in `share_creator_git_token` for read-only clones/fetches/MR listing) for clone/fetch/push and Merge Request list/create/merge/retarget.

---

## 1. Executive Summary & Architectural Decision

| Dimension | GitHub (`github.com`) | GitLab.com & Self-Hosted GitLab-Compatible | Plain / Unknown HTTPS Git |
| :--- | :--- | :--- | :--- |
| **Tier** | **First-class** (unchanged) | **Supported via `githost` abstraction** | Clone / fetch / push fallback |
| **Server Auth Model** | Platform GitHub App (short-lived 1h single-repo installation tokens + user OAuth for PR attribution) | Sealed per-user token (`pat` or `oauth`) stored in `user_git_host_tokens`: **writes** strictly require the acting user's own token; **reads/clones** use the acting user's token and fall back to the project creator only with explicit opt-in (`share_creator_git_token = true`) | Optional sealed per-user HTTPS token (`host_kind = "git"`) or target's own credentials |
| **Git Transport** | Native `git` over HTTPS (`username=x-access-token`) | Native `git` over HTTPS (`username=oauth2` or configured `git_username`) | Native `git` over HTTPS or SSH |
| **REST API** | GitHub REST v3 (`api.github.com`) | GitLab REST API v4 (`https://<host>/api/v4`) | None (`ErrHostUnsupported`) |
| **Nested Subgroups** | N/A (2 segments: `owner/repo`) | Full support (`group/sub1/sub2/repo`, URL-encoded with `%2F`) | Full path preserved |
| **Cloud Sandboxes** | `ton618-daemon credential` → `grants.CredentialBroker` | `ton618-daemon credential` → `brokerNonGitHubCredential` (strictly pinned to the thread's project repo) | Same repo-pinned HTTPS credential broker when a token is saved |

**Why this split?**
1. **GitHub App stays strictly superior for GitHub.com**: short-lived (1h) installation tokens scoped to a single repository, zero long-lived static PATs on the server, workspace-wide repo discovery, and native webhook support.
2. **Self-hosted GitLab-compatible hosts cannot assume a central pre-registered App**: every self-hosted instance has its own domain, admin boundary, and often no appetite to register a server-wide OAuth application per ton618 deployment. Native `git` over HTTPS + a per-user sealed PAT or OAuth2 token works immediately on `gitlab.com`, GitLab CE/EE, and custom GitLab-compatible hosts without admin setup on the git host.
3. **Zero tokens on disk in sandboxes or devices**: device clones use an in-process stdin-only credential helper (`-c credential.helper=`); cloud sandboxes already set `credential.useHttpPath = true` and `credential.helper = "ton618-daemon credential"`, so extending the server-side `node.credential` handler makes `git clone`, `git fetch`, and `git push` inside sandboxes work natively without writing `.netrc` or embedding tokens in remote URLs.

---

## 2. Audit of Pre-Existing `github.com` Coupling in the Repository

Before building the prototype, we audited every reference to `github.com`, `RepoSlugFromURL`, `parseGitHubRepoFromURL`, and credential brokering across Go and TypeScript:

| Layer | File | Pre-Existing Assumption | Prototype Status |
| :--- | :--- | :--- | :--- |
| **DB Schema** | `server/internal/db/repo_projects.go` | `projects` had no `created_by_user_id`; non-GitHub project operations had no creator to look up tokens for | **Fixed** (`073_git_host_tokens.sql` adds `projects.created_by_user_id` and `user_git_host_tokens`) |
| **URL & Path Parsing** | `server/internal/protocol/project_checkout.go`, `protocol/cloud.go`, `node/credential.go` | `RepoOwnerAndName` & `RepoFromCredentialPath` kept only 2 path segments, truncating GitLab nested subgroups (`group/sub/repo`) | **Fixed** (`RepoFullPath`, `FullRepoPathFromCredentialPath`, `githost.ParseURL`) |
| **Device Clone Helper** | `server/internal/target/clone_progress.go`, `target/dirs_branches.go` | Hardcoded `username=x-access-token` in one-shot credential helper (fails for GitLab OAuth2 tokens) | **Fixed** (`CloneRequest.Username`, `CloneRepoWithCredential`) |
| **Turn Checkout Auth** | `server/internal/turn/project_checkout.go` | `CloneTokenSource(ctx, wsID, repoURL)` only received `repoURL` (no project creator) and returned token without username | **Fixed** (`ProjectCloneTokenSource`, `CloneAuth.Username`) |
| **Sandbox Credential Broker** | `server/internal/api/node_frames.go:300` | Rejected any `req.Host != "github.com"` with `no connector for <host>` | **Fixed** (`brokerNonGitHubCredential` with exact project-repo pinning) |
| **Cloud Project Creation** | `server/internal/api/handlers_projects.go:177` | Rejected cloud projects unless `githubapp.RepoSlugFromURL(repoURL) != ""` | **Fixed** (accepts `gitlab.com` and self-hosted hosts with saved tokens; canonicalizes to HTTPS) |
| **PR / MR API** | `server/internal/api/handlers_prs.go`, `handlers_github_app_repo.go` | Project/thread/bot PR listing and PR create/merge/retarget only spoke to `githubapp.Platform` or `gh` CLI | **Fixed** (`nonGitHubProjectMRs`, `/api/git-hosts/pulls*`, GitLab MR URL matching) |
| **CLI** | `apps/cli/src/commands/prs.ts`, `issues.ts` | `ton prs create` only parsed `github.com` and fell back to `gh`; `parseGitHubPRUrl` ignored `/-/merge_requests/` | **Fixed** (routes non-GitHub remotes to `POST /api/git-hosts/pulls`, parses GitLab MR URLs) |
| **Web UI** | `packages/views/git/pr-refs.ts`, `projects/new-project-model.ts`, `new-project-dialog.tsx`, `settings/integrations/` | Extracted only `github.com/.../pull/N`; Git URL flow only allowed machines (not Cloud); no token settings UI | **Fixed** (GitLab MR ref extraction + `!IID` labels, host detection badge + Cloud option, Settings → Integrations → GitLab & Self-Hosted Git) |
| **Snapshot Lockfiles** | `server/internal/api/cloud_runon.go:214` | `lockfileBlobs` calls `api.github.com/repos/.../git/trees` | **Deferred** (gracefully returns `ok=false`, falling back to full setup; Phase 2 will add GitLab `/repository/tree`) |
| **Cloud Project Overview** | `server/internal/api/handlers_projects_overview.go:83` | Cloud README/commits/files preview only calls `githubapp` | **Deferred** (Phase 2: implement `RepoCommits`/`RepoFile`/`RepoTree` on `GitLabProvider`) |
| **Git Commit Identity** | `server/internal/api/node_frames.go:370` (`brokerGitIdentity`) | Resolves commit `user.name`/`user.email` only from GitHub accounts | **Deferred** (Phase 2: return `user_git_host_tokens.account_login`/`account_email` for non-GitHub threads) |

---

## 3. Git Host Abstraction (`server/internal/githost/`)

The prototype introduces `server/internal/githost/` with clean, testable interfaces:

- **`HostKind`**:
  - `HostGitHub` (`"github"`) — `github.com`, backed by `GitHubProvider` wrapping `*githubapp.Platform`.
  - `HostGitLab` (`"gitlab"`) — `gitlab.com` and self-hosted GitLab-compatible hosts, backed by `GitLabProvider` (REST API v4 + native HTTPS git).
  - `HostGeneric` (`"git"`) — plain HTTPS git hosts where a user saved a token for clone/fetch/push only (`GenericGitProvider`; MR operations return `ErrHostUnsupported`).
- **`Provider` interface** (`provider.go`):
  - `GitCredentials(ctx, ref, auth) (GitCredential, error)`
  - `RepoInfo(ctx, ref, auth) (RepoInfo, error)`
  - `ListChangeRequests(ctx, ref, auth, opts) ([]ChangeRequest, error)`
  - `CreateChangeRequest(ctx, ref, auth, in) (ChangeRequest, error)`
  - `MergeChangeRequest(ctx, ref, auth, number, method) (string, error)`
  - `UpdateChangeRequestBase(ctx, ref, auth, number, baseRef) (ChangeRequest, error)`
- **`Registry`** (`registry.go`):
  - Parses any Git URL into a `RepoRef`, consults saved per-user host records to classify custom domains, and dispatches to the right `Provider`.

---

## 4. Detecting Host Type from the Git URL

Host classification uses a deterministic **3-layer resolution pipeline**:

1. **Layer 1 — Static URL Parsing (`githost.ParseURL` + `DetectHostKind`)**:
   - Accepts `https://host[:port]/path`, `ssh://[user@]host[:port]/path`, and SCP-like `[user@]host:path`.
   - Rejects embedded credentials (`https://user:pass@...`), queries/fragments, `file://`, `http://`, local paths, `..` traversal, and git transport helpers (`ext::`).
   - Strips SSH custom ports (e.g. `ssh://git@gitlab.example.org:2222/team/sub/repo.git` → canonical HTTPS host `gitlab.example.org`) while preserving custom HTTPS ports (`https://gitlab.example.org:8443/...`).
   - Preserves arbitrary subgroup depth (`group/sub1/sub2/repo` → `Owner = "group/sub1/sub2"`, `Name = "repo"`), and strips GitLab web suffixes (`/-/tree/...`, `/-/merge_requests/...`) if pasted from a browser.
   - Static rules:
     - `github.com`, `www.github.com` → `github`
     - `gitlab.com`, `www.gitlab.com`, `gitlab.*`, `gitlab-*`, `*.gitlab.*`, `*.gitlab-*` → `gitlab`
     - Everything else → `git` (unknown until Layer 2 or Layer 3).
2. **Layer 2 — Saved Per-User Host Classification**:
   - Self-hosted GitLab-compatible instances frequently use neutral hostnames such as `code.example.org` or `git.example.net`.
   - Once a user stores a sealed token for `code.example.org` with `host_kind = "gitlab"`, `Registry.Resolve` automatically upgrades `code.example.org` to `HostGitLab` with `apiBaseUrl = https://code.example.org/api/v4`.
3. **Layer 3 — On-Demand Active Probe (`GitLabProvider.ProbeHost`)**:
   - When adding a host or testing a Git URL via `POST /api/git-hosts/detect` (`probe: true`), the server queries `GET https://<host>/api/v4/version` through `DialPolicy`.
   - Verified behavior:
     - Authenticated GitLab returns `200 OK` with `{"version":"...","revision":"..."}`.
     - Unauthenticated GitLab (confirmed live against `gitlab.com`) returns `401 Unauthorized` with `{"message":"401 Unauthorized"}` and `gitlab-*` / `x-gitlab-*` response headers — sufficient to identify a GitLab-compatible API v4 host without exposing any secret.

---

## 5. Authentication, Sealing & Security Boundaries

### 5.1 Native Git over HTTPS Credentials

| Host / Token Type | HTTPS Git Username | REST API Auth Header | Notes |
| :--- | :--- | :--- | :--- |
| GitHub App Installation / OAuth | `x-access-token` | `Authorization: Bearer <token>` | Scoped to 1 repository; 1h TTL |
| GitLab OAuth2 Access Token | `oauth2` *(required)* | `Authorization: Bearer <token>` | `x-access-token` is rejected by GitLab for OAuth2 |
| GitLab PAT / Project / Group Token | `oauth2` *(default)* or `git_username` | `PRIVATE-TOKEN: <token>` | `PRIVATE-TOKEN` works on all GitLab versions and GitLab-compatible forks; optional `git_username` covers custom forks that check the HTTP Basic username |

### 5.2 Sealed Per-User Storage (`073_git_host_tokens.sql`)

- Table `user_git_host_tokens` has `UNIQUE (user_id, host)` and stores ONLY ciphertext (`access_token_enc BYTEA NOT NULL`, `refresh_token_enc BYTEA`).
- Ciphertext is sealed using `grants.SecretBox` (AES-256-GCM) with row- and field-specific AAD:
  - `user_git_host_token:<user_id>:<host>:access_token`
  - `user_git_host_token:<user_id>:<host>:refresh_token`
  Copying ciphertext from one user/host row to another fails decryption (`ErrSecretsUnavailable`), verified in `TestUserGitHostTokensSealedAtRest`.
- **Fail-closed:** if no `SecretSealer` is configured on the server, `SaveUserGitHostToken` refuses to write (`503 secrets_unavailable`) rather than storing plaintext.
- **Write-only API:** `/api/git-hosts/tokens` responses only return `tokenHint` (e.g. `glpat-…1234`), `accountLogin`, `scopes`, and timestamps — never plaintext tokens.
- **Strict caller isolation:**
  - `/api/git-hosts/tokens*` and `/api/git-hosts/detect` require an interactive human session (`requireGitHostSession`, denying ALL API keys — read-only and full-access — as well as turn tokens and node tokens) and are hidden on the untrusted machine listener (`404`).
  - Users can only list, test, or delete their own token rows (`WHERE id = $1 AND user_id = $2`).
- **Upstream error redaction:** `GitLabProvider` maps non-2xx HTTP status codes to fixed local messages and redacts secrets from transport errors before constructing `APIError`, HTTP responses, or audit entries, so a hostile or misconfigured self-hosted server can never echo `PRIVATE-TOKEN` or `Authorization: Bearer` back to clients or logs.

### 5.3 Project Creator Policy, Side Threads & Sandbox Containment

- `projects.created_by_user_id` records the user who added the project; `projects.share_creator_git_token` (default `FALSE`) is an explicit, creator-only opt-in for read-only sharing.
- **Token resolution policy (`AuthContext.CandidateUserIDs`):**
  - **Writes (`MR create`, `MR merge`, `MR retarget`, sandbox `git push`):** ALWAYS require the **acting user's own** sealed token (`[ActingUserID]` only). Another workspace member can never mutate a remote using the project creator's personal token.
  - **Reads & clones (`MR list`, device checkout, sandbox `git clone`/`git fetch`):** Try `ActingUserID` first; fall back to `ProjectCreatorUserID` **only** when the project creator explicitly enabled `share_creator_git_token = true` (and remains a verified workspace member via `IsWorkspaceMember`) or in single-user local mode.
- **Cloud sandbox containment (`brokerNonGitHubCredential`):**
  - **Explicit action allowlist (fail closed):** only `"read"` or `"write"` git commands detected by the daemon are admitted; empty or unknown actions (including direct non-git invocations of `ton618-daemon credential get`) are rejected.
  - **Side threads:** checked via `isSideThreadRequest` *before* parent resolution; strictly read-only (`"write"` or non-`"read"` rejected).
  - **Exact repository pinning:** the requested `(host, repoPath)` MUST match the thread's `project.RepoURL`.
  - **Account-wide token guard (`allow_sandbox`):** account-wide PATs and OAuth2 tokens default to `allow_sandbox = false` and are **refused** by the sandbox credential broker (`ErrSandboxTokenNotAllowed`) so untrusted sandbox code cannot extract a reusable multi-repo credential. Single-project GitLab **Project Access Tokens** (auto-detected via `GET /api/v4/user` returning `bot: true` and `project_<id>_bot_*`) or tokens explicitly opted into `allowSandbox: true` by their owner are eligible for sandbox use.
  - **Phase 2 roadmap:** replace the credential-returning helper for non-GitHub hosts with a server-side Git Smart-HTTP proxy so sandboxes never receive raw token material at all.

---

## 6. REST API Differences: GitHub v3 vs GitLab v4

| Capability | GitHub REST v3 | GitLab REST v4 | Handled in Prototype |
| :--- | :--- | :--- | :--- |
| **Repo Identifier** | `/repos/{owner}/{repo}` | `/api/v4/projects/{url.PathEscape(fullPath)}` (`%2F` **must** stay encoded on wire) | `url.PathEscape(ref.RepoPath)` — verified against live nested subgroup `gitlab-org/editor-extensions/gitlab-lsp` |
| **CR Number** | `number` | `iid` (project-scoped; `id` is global DB PK!) | Mapped `iid` → `ChangeRequest.Number` |
| **Open State** | `open` | `opened` (query `?state=opened`) | Bidirectional state mapper (`mapStateToGitLab`, `toChangeRequest`) |
| **Draft Flag** | `"draft": true` on `POST /pulls` | No boolean on `POST`; prefix `"Draft: "` on `title` | Auto-prefixes `"Draft: "` when `in.Draft == true` |
| **Duplicate Open PR/MR** | HTTP `422 Unprocessable Entity` | HTTP `409 Conflict` | Queries `?state=opened&source_branch=<head>` → `*ErrChangeRequestExists` |
| **CI / Checks State** | `GET /commits/{sha}/check-runs` | `GET /merge_requests/{iid}/pipelines?per_page=1` (`head_pipeline` omitted on list) | Parallel best-effort fetch for up to 10 open MRs; maps `success`/`failed`/`canceled`/`running`/`pending` |
| **Merge Method** | `PUT .../merge` (`squash`/`merge`/`rebase`) | `PUT .../merge_requests/{iid}/merge` (`{"squash": true/false}`) | Maps `squash` → `squash:true`, `merge`/`rebase` → `squash:false` |
| **Retarget Base** | `PATCH /pulls/{n}` (`{"base": ...}`) | `PUT /merge_requests/{iid}` (`{"target_branch": ...}`) | Implemented in `UpdateChangeRequestBase` |
| **Web URL** | `https://github.com/o/r/pull/42` | `https://<host>/g[/sub]/r/-/merge_requests/19` | Parsed in Go (`githost.ParseChangeRequestURL`), CLI (`issues.ts`), and Web (`pr-refs.ts`, formatted as `repo!19`) |

### Forward-Compatibility Notes for Other Hosts

- **GitHub Enterprise Server (GHES):** uses GitHub REST v3 at `https://<host>/api/v3` and supports GitHub Apps (per-instance) or PATs (`username=x-access-token`). Can be added later as a `HostGitHubEnterprise` mode on `GitHubProvider` with configurable `APIBaseURL`/`WebBaseURL`.
- **Gitea / Forgejo:** exposes a GitHub-like REST API at `https://<host>/api/v1` (`Authorization: token <pat>`) and standard HTTPS Basic git auth. Fits cleanly as a future `GiteaProvider` implementing `githost.Provider`.
- **Bitbucket Cloud / Data Center:** uses distinct REST APIs (`/2.0/repositories/{workspace}/{slug}/pullrequests` on Cloud, `/rest/api/1.0/...` on Data Center) and `x-token-auth` (Cloud OAuth) or HTTP access tokens. Fits cleanly behind `githost.Provider` without changing callers.

---

## 7. Networking, SSRF & Self-Hosted Deployment Posture

Self-hosted GitLab-compatible hosts introduce a critical tension between **multi-tenant SSRF protection** and **private corporate networks**:

1. **Public multi-tenant default (`DialPolicy{}`):**
   - Uses `netguard.NewTransport()`, which validates resolved IPs at dial time (`net.Dialer.Control`) after DNS resolution and disables env proxies.
   - Blocks loopback (`127.0.0.0/8`, `::1`), RFC1918 private networks (`10/8`, `172.16/12`, `192.168/16`), CGNAT (`100.64/10`), and link-local / cloud metadata (`169.254.169.254`, `fe80::/10`).
   - Refuses cross-host HTTP redirects so a malicious host cannot redirect an authenticated call to another origin (stealing the token) or pivot into an internal address.
2. **Private-network self-hosted deployments (`TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS`):**
   - Operators deploying ton618 inside a private VPC can explicitly allowlist their git host(s), e.g.:
     ```sh
     TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS="git.example.org,.scm.example.net"
     ```
   - Allowlisted hosts may resolve to RFC1918 / ULA / CGNAT addresses, while **loopback and link-local/cloud metadata addresses remain unconditionally blocked** (verified in `TestDialPolicyBlocksPrivateByDefaultAndAllowsAllowlisted`).
3. **Additional Self-Hosted Considerations (for production rollout):**
   - **Private TLS CAs:** self-hosted instances signed by a custom root CA need that CA injected into both `ton618-server` (`SSL_CERT_FILE`) and cloud sandbox templates (`/etc/ssl/certs` + `git config --system http.sslCAInfo`).
   - **Sandbox Egress:** cloud sandboxes only need HTTPS (443) reachability to the git host and ton618's server URL (`TON618_CLOUD_SERVER_URL`). No SSH keys or SSH port 22 egress are required.

---

## 8. Verification Evidence (Public Hosts & Automated Tests)

All live checks were run exclusively against **public repositories** on `github.com` and `gitlab.com` with **zero owner tokens**:

1. **Live `gitlab.com` API v4 & Git HTTPS verification (`TON618_TEST_PUBLIC_GIT_HOSTS=1 go test -v ./internal/githost/...`):**
   - `gitlab.com/gitlab-org/gitlab-test`: `RepoInfo` returned `default_branch="master"`, `private=false`; `ListChangeRequests` parsed MRs (`kind="mr"`, `iid`, `draft`, `web_url`).
   - `gitlab.com/gitlab-org/editor-extensions/gitlab-lsp` (3-segment nested subgroup): `RepoInfo` verified `%2F` path encoding on the wire (`gitlab-org%2Feditor-extensions%2Fgitlab-lsp`), returning `default_branch="main"`.
   - `ProbeHost("gitlab.com")`: verified unauthenticated `401` detection of GitLab API v4.
   - `git ls-remote https://gitlab.com/gitlab-org/gitlab-test.git HEAD`, `git ls-remote https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp.git HEAD`, and `git ls-remote https://github.com/octocat/Hello-World.git HEAD` all resolved cleanly over native HTTPS git.
2. **Automated unit & integration tests (throwaway Postgres DB via `./scripts/go-test.sh`):**
   - `internal/db`: `TestUserGitHostTokensSealedAtRest` (fail-closed without sealer, AES-256-GCM sealing, raw DB non-plaintext check, per-user isolation, cross-user AAD tampering rejection) & `TestProjectCreatedByUserID`.
   - `internal/githost`: `TestParseURLAndHostDetection`, `TestParseURLRejectsUnsafeInputs`, `TestParseChangeRequestURL`, `TestGitLabProviderEndToEnd` (verify, probe, `%2F` subgroup encoding, PAT vs OAuth headers, draft `"Draft: "` prefix, `409` duplicate MR → `ErrChangeRequestExists`, merge, retarget, expired token skipping), `TestDialPolicyBlocksPrivateByDefaultAndAllowsAllowlisted`, `TestDialPolicyRefusesCrossHostRedirects`.
   - `internal/target`: `TestCloneRepoWithTokenKeepsTokenOutOfArgvAndConfig` (verified both `username=x-access-token` and `username=oauth2`, stdin-only secret).
   - `internal/api`: `TestGitHostAbstractionEndToEnd` (rejects `github.com` on `/api/git-hosts/tokens`, API-key 403 denial, hostile upstream redaction, per-user isolation, URL detection, cloud GitLab project creation, creator-only `shareCreatorGitToken` opt-in & per-user MR cache partitioning proving teammates never see cached private MRs or borrow creator tokens for writes, sandbox `brokerCredential` exact repo match, side-thread read-only & fail-closed action checks, `allow_sandbox` gate, turn token allow/deny rules, machine listener 404 checks), `TestCloudSideThreads` (GitHub broker strict read/write allowlist), & `TestCloudProjectFromGitHubViaApp` (GitHub regression check).
   - TypeScript & CLI (`bun run typecheck`, `bun run test`, `bun --filter @ton618/web build`): GitLab MR ref extraction & `!IID` formatting (`pr-refs.test.ts`), host detection (`new-project-model.test.ts`), and `ton prs create` routing non-GitHub remotes to `/api/git-hosts/pulls` (`prs.test.ts`).

---

## 9. Phased Rollout Plan (Post-Prototype)

Before promoting this draft prototype to production:

1. **Interactive GitLab OAuth2 Flow + Token Refresh:** add optional `TON618_GITLAB_CLIENT_ID`/`SECRET` (and per-host OAuth config) with PKCE + cookie binding (mirroring `oauth_binding.go`) and automatic `refresh_token` rotation before the 2-hour GitLab OAuth2 access token expires.
2. **Server-Side Git Smart-HTTP Proxy for Sandboxes:** replace the credential-returning helper for non-GitHub hosts with a server-side Git Smart-HTTP proxy so untrusted sandboxes never receive raw token material even for project-scoped tokens, and expose the `shareCreatorGitToken` toggle in Project Settings UI.
3. **GitLab Repo Picker & Cloud Preview Parity:** add `GET /api/git-hosts/repos` (listing `/api/v4/projects?membership=true`), GitLab Repository Tree support in `lockfileBlobs` (so GitLab cloud projects benefit from snapshot caching), and README/commits/file preview in `handlers_projects_overview.go`.
4. **Commit Identity Parity:** extend `brokerGitIdentity` (`node.git_identity`) to attribute commits on GitLab/self-hosted sandboxes using the user's verified `account_login` and `account_email` from `user_git_host_tokens`.
5. **Custom CA Support for Self-Hosted Hosts:** document and wire an optional CA bundle path into `githost.DialPolicy` and cloud sandbox bootstrap scripts for private-CA GitLab instances.
