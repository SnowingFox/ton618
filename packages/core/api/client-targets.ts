import type {
  HarnessId,
} from "../protocol/blocks";
import type {
  BranchList,
  DirEntry,
  DockerAction,
  DockerContainerInfo,
  DockerTargetConfig,
  EnableBypassPermissionsResult,
  ExecutionTarget,
  GitHubRepo,
  GitHubAppPull,
  CreateGitHubPullInput,
  CreateGitHubPullResult,
  GitHeadInfo,
  GitHubStatus,
  GitStatusAndDiff,
  ProjectFileContent,
  SSHTargetConfig,
  SkillEntry,
  TargetFileEntry,
  TargetKind,
  ThreadWorktreeMode,
  WorktreeInfo,
  WorktreeList,
} from "../protocol/targets";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export interface CreateTargetInput {
  nodeId?: string;
  name: string;
  kind: TargetKind;
  defaultCwd?: string;
  ssh?: SSHTargetConfig;
  docker?: DockerTargetConfig;
  env?: Record<string, string>;
  isDefault?: boolean;
}

export interface UpdateTargetInput {
  name?: string;
  defaultCwd?: string;
  ssh?: Partial<SSHTargetConfig>;
  docker?: Partial<DockerTargetConfig>;
  env?: Record<string, string>;
  isDefault?: boolean;
}

export interface CreateBranchInput {
  cwd: string;
  name: string;
  /** Start point; defaults to the current HEAD. */
  base?: string;
}

export interface CreateWorktreeInput {
  cwd: string;
  branch: string;
  /** Start point for a new branch; defaults to the current HEAD. */
  base?: string;
  /** Create `branch` (fails if it exists). Otherwise reuse an existing branch. */
  newBranch?: boolean;
}

export interface DeleteBranchInput {
  cwd: string;
  name: string;
  /** `git branch -D`: delete even when the branch has unmerged commits. */
  force?: boolean;
}

export interface RemoveWorktreeInput {
  cwd: string;
  path: string;
  force?: boolean;
  deleteBranch?: boolean;
}

export interface SetThreadWorktreeInput {
  branch: string;
  base?: string;
  /** Create `branch` first (fails if it exists). */
  newBranch?: boolean;
  /**
   * `worktree`: run the thread in an isolated checkout for `branch` (reused if one exists).
   * `checkout`: switch the thread's current checkout to `branch` in place.
   */
  mode?: ThreadWorktreeMode;
}

export const targetClientMethods = {
  // Execution Targets
  async listTargets(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ExecutionTarget[]> {
    const data = await this.request<unknown>("/api/targets", { signal });
    return asArray<ExecutionTarget>(data);
  },

  createTarget(this: Ton618ApiTransport, input: CreateTargetInput): Promise<ExecutionTarget> {
    return this.request<ExecutionTarget>("/api/targets", {
      method: "POST",
      body: input,
    });
  },

  updateTarget(this: Ton618ApiTransport, id: string, patch: UpdateTargetInput): Promise<ExecutionTarget> {
    return this.request<ExecutionTarget>(`/api/targets/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  deleteTarget(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/targets/${enc(id)}`, {
      method: "DELETE",
    });
  },

  probeTarget(this: Ton618ApiTransport, id: string): Promise<ExecutionTarget> {
    return this.request<ExecutionTarget>(`/api/targets/${enc(id)}/probe`, {
      method: "POST",
    });
  },

  async discoverDockerContainers(
    this: Ton618ApiTransport,
    nodeId?: string,
    signal?: AbortSignal,
  ): Promise<DockerContainerInfo[]> {
    const data = await this.request<unknown>("/api/targets/discover/docker", {
      query: { nodeId },
      signal,
    });
    return asArray<DockerContainerInfo>(data);
  },

  dockerAction(this: Ton618ApiTransport, id: string, action: DockerAction): Promise<ExecutionTarget | void> {
    return this.request<ExecutionTarget | void>(
      `/api/targets/${enc(id)}/docker`,
      {
        method: "POST",
        body: { action },
      },
    );
  },

  async listTargetFiles(
    this: Ton618ApiTransport,
    id: string,
    cwd: string,
    query?: string,
    signal?: AbortSignal,
    limit?: number,
    threadId?: string,
  ): Promise<TargetFileEntry[]> {
    const data = await this.request<unknown>(`/api/targets/${enc(id)}/files`, {
      query: { cwd, q: query, limit, threadId },
      signal,
    });
    return asArray<TargetFileEntry>(data);
  },

  async listProjectFiles(this: Ton618ApiTransport, id: string, query?: string, signal?: AbortSignal): Promise<TargetFileEntry[]> {
    const data = await this.request<unknown>(`/api/projects/${enc(id)}/files`, { query: { q: query }, signal });
    return asArray<TargetFileEntry>(data);
  },

  getTargetFile(
    this: Ton618ApiTransport,
    id: string,
    cwd: string,
    filePath: string,
    signal?: AbortSignal,
    threadId?: string,
  ): Promise<ProjectFileContent> {
    return this.request<ProjectFileContent>(`/api/targets/${enc(id)}/file`, {
      query: { cwd, path: filePath, threadId },
      signal,
    });
  },

  async listTargetSkills(
    this: Ton618ApiTransport,
    id: string,
    cwd?: string,
    harness?: HarnessId,
    signal?: AbortSignal,
  ): Promise<SkillEntry[]> {
    const data = await this.request<unknown>(`/api/targets/${enc(id)}/skills`, {
      query: { cwd, harness },
      signal,
    });
    return asArray<SkillEntry>(data);
  },

  getTargetGit(
    this: Ton618ApiTransport,
    id: string,
    cwd: string,
    signal?: AbortSignal,
    threadId?: string,
  ): Promise<GitStatusAndDiff> {
    return this.request<GitStatusAndDiff>(`/api/targets/${enc(id)}/git`, {
      query: { cwd, threadId },
      signal,
    });
  },

  async listTargetDirs(
    this: Ton618ApiTransport,
    targetId: string,
    query?: string,
    limit?: number,
    signal?: AbortSignal,
  ): Promise<DirEntry[]> {
    const data = await this.request<unknown>(
      `/api/targets/${enc(targetId)}/dirs`,
      {
        query: { q: query, limit },
        signal,
      },
    );
    return asArray<DirEntry>(data);
  },

  listTargetBranches(
    this: Ton618ApiTransport,
    targetId: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<BranchList> {
    return this.request<BranchList>(`/api/targets/${enc(targetId)}/branches`, {
      query: { cwd },
      signal,
    });
  },

  enableTargetBypassPermissions(
    this: Ton618ApiTransport,
    targetId: string,
    cwd?: string,
  ): Promise<EnableBypassPermissionsResult> {
    return this.request<EnableBypassPermissionsResult>(
      `/api/targets/${enc(targetId)}/enable-bypass-permissions`,
      {
        method: "POST",
        body: cwd ? { cwd } : {},
      },
    );
  },

  getTargetHead(
    this: Ton618ApiTransport,
    targetId: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<GitHeadInfo> {
    return this.request<GitHeadInfo>(`/api/targets/${enc(targetId)}/head`, {
      query: { cwd },
      signal,
    });
  },

  listTargetWorktrees(
    this: Ton618ApiTransport,
    targetId: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<WorktreeList> {
    return this.request<WorktreeList>(
      `/api/targets/${enc(targetId)}/worktrees`,
      { query: { cwd }, signal },
    );
  },

  createTargetBranch(
    this: Ton618ApiTransport,
    targetId: string,
    input: CreateBranchInput,
  ): Promise<GitHeadInfo> {
    return this.request<GitHeadInfo>(`/api/targets/${enc(targetId)}/branches`, {
      method: "POST",
      body: input,
    });
  },

  createTargetWorktree(
    this: Ton618ApiTransport,
    targetId: string,
    input: CreateWorktreeInput,
  ): Promise<WorktreeInfo> {
    return this.request<WorktreeInfo>(
      `/api/targets/${enc(targetId)}/worktrees`,
      { method: "POST", body: input },
    );
  },

  deleteTargetBranch(this: Ton618ApiTransport, targetId: string, input: DeleteBranchInput): Promise<void> {
    return this.request<void>(`/api/targets/${enc(targetId)}/branches`, {
      method: "DELETE",
      body: input,
    });
  },

  removeTargetWorktree(
    this: Ton618ApiTransport,
    targetId: string,
    input: RemoveWorktreeInput,
  ): Promise<void> {
    return this.request<void>(`/api/targets/${enc(targetId)}/worktrees`, {
      method: "DELETE",
      body: input,
    });
  },

  // GitHub
  getGitHubStatus(this: Ton618ApiTransport, signal?: AbortSignal): Promise<GitHubStatus> {
    return this.request<GitHubStatus>("/api/github/status", { signal });
  },

  async listGitHubRepos(
    this: Ton618ApiTransport,
    query?: string,
    limit?: number,
    signal?: AbortSignal,
  ): Promise<GitHubRepo[]> {
    const data = await this.request<unknown>("/api/github/repos", {
      query: { q: query, limit },
      signal,
    });
    return asArray<GitHubRepo>(data);
  },

  /** Opens a pull request server-side through the ton618 GitHub App (no gh CLI). */
  createGitHubPull(this: Ton618ApiTransport, input: CreateGitHubPullInput): Promise<CreateGitHubPullResult> {
    return this.request<CreateGitHubPullResult>("/api/github/pulls", { method: "POST", body: input });
  },

  mergeGitHubPull(
    this: Ton618ApiTransport,
    number: number,
    input: { repo?: string; threadId?: string; projectId?: string; method?: "squash" | "merge" | "rebase" },
  ): Promise<{ merged: boolean; sha: string; repo: string; number: number }> {
    return this.request(`/api/github/pulls/${number}/merge`, { method: "POST", body: input });
  },

  updateGitHubPullBase(
    this: Ton618ApiTransport,
    number: number,
    input: { repo?: string; threadId?: string; projectId?: string; base: string },
  ): Promise<{ pullRequest: GitHubAppPull; repo: string }> {
    return this.request(`/api/github/pulls/${number}`, { method: "PATCH", body: input });
  },

  listGitHubBranches(
    this: Ton618ApiTransport,
    owner: string,
    repo: string,
    signal?: AbortSignal,
  ): Promise<BranchList> {
    return this.request<BranchList>(
      `/api/github/repos/${enc(owner)}/${enc(repo)}/branches`,
      { signal },
    );
  },
};

export type TargetClientMethods = StripThis<typeof targetClientMethods>;
