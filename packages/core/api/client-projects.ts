import type {
  HarnessId,
} from "../protocol/blocks";
import type {
  Project,
  ProjectFileContent,
  ProjectOverview,
} from "../protocol/targets";
import type { MemberProject, ProjectFolderCheck, ProjectGitAddress, ProjectScope } from "../protocol/project-git";
import type {
  Environment,
  EnvironmentVersion,
  Prebuild,
  UpdateEnvironmentInput,
} from "../protocol/machines";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export interface CreateProjectInput {
  name: string;
  slug?: string;
  description?: string;
  targetId: string;
  cwd: string;
  repoUrl?: string;
  clone?: boolean;
  defaultBranch?: string;
  defaultHarness?: HarnessId;
  defaultModelKey?: string;
  defaultRouteId?: string;
  setupScript?: string;
  instructions?: string;
  color?: string;
  issuePrefix?: string;
  /**
   * A new, empty folder on a device (`targetId` must be a device): created and git-initialized
   * there, at `~/.ton618/workbench/<name>` unless `cwd` is given (TON-161).
   */
  empty?: boolean;
  /**
   * Several existing folders on `targetId`, in order (TON-194): the first is the primary (the
   * thread working directory, used as `cwd` when it is empty), the rest are extra folders. At
   * most MAX_PROJECT_FOLDERS (422 past it).
   */
  folders?: string[];
  /**
   * Who it is for (TON-408). 409 `project_access_changed` with the `folderCheck` when a folder can't be
   * a workspace project. Without a scope it is the workspace's when it can be.
   */
  scope?: ProjectScope;
  /** The dialog couldn't check the folders. The project is personal then. */
  notChecked?: boolean;
}

/** POST /api/projects/{id}/folders: more folders that exist on one machine, in order (TON-194). */
export interface AddProjectFoldersInput {
  targetId: string;
  folders: { path: string; name?: string }[];
}

/** POST /api/projects/{id}/locations: the project also lives on this machine (TON-161). */
export interface AddProjectLocationInput {
  targetId: string;
  /** Folder on that machine; defaults to the workbench clone path for a repository project. */
  path?: string;
  /** Clone the project's repository there when the folder is missing. */
  clone?: boolean;
}

export interface UpdateProjectInput {
  name?: string;
  description?: string;
  targetId?: string;
  cwd?: string;
  /** The Git address; "" clears it. 422 `git_address_unusable` when the cloud can't clone it for you. */
  repoUrl?: string;
  defaultBranch?: string;
  defaultHarness?: HarnessId;
  defaultModelKey?: string;
  defaultRouteId?: string;
  setupScript?: string;
  instructions?: string;
  color?: string;
  issuePrefix?: string;
  archived?: boolean;
  /** Sidebar position (lower first). Projects never reorder on activity. */
  sortOrder?: number;
  /** Shows a project only you see to the whole workspace. There is no way back. */
  shared?: true;
}

/** POST /api/projects/probe-git-url: live server-side reachability & auth probe for a Git URL. */
export type ProjectGitUrlProbeStatus =
  | "ok"
  | "auth_required"
  | "blocked_host"
  | "not_found"
  | "network_error"
  | "unsupported_ssh";

export type ProjectGitUrlProbeHostKind = "github" | "gitlab" | "generic";

export interface ProjectGitUrlProbeResult {
  status: ProjectGitUrlProbeStatus;
  host: string;
  hostKind: ProjectGitUrlProbeHostKind;
  repoName: string;
  repoPath?: string;
  httpsUrl?: string;
  defaultBranch?: string;
  hasSavedToken: boolean;
  tokenAllowsSandbox?: boolean;
  cloudReady?: boolean;
  allowlistEligible?: boolean;
  accountLogin?: string;
  message: string;
}

/** POST /api/environments/{id}/prebuilds (`test` builds don't become current). */
export interface StartPrebuildInput {
  test?: boolean;
}

export const projectClientMethods = {
  // Projects
  async listProjects(this: Ton618ApiTransport, signal?: AbortSignal): Promise<Project[]> {
    const data = await this.request<unknown>("/api/projects", { signal });
    return asArray<Project>(data);
  },

  /** Admins only: that other people's personal projects exist, and nothing from inside them. */
  async listMemberProjects(this: Ton618ApiTransport, signal?: AbortSignal): Promise<MemberProject[]> {
    return asArray<MemberProject>(await this.request<unknown>("/api/projects/members", { signal }));
  },

  getProject(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(id)}`, { signal });
  },

  checkProjectFolder(this: Ton618ApiTransport, input: { targetId: string; folders: string[] }, signal?: AbortSignal): Promise<ProjectFolderCheck> {
    return this.request<ProjectFolderCheck>("/api/projects/check-folder", { method: "POST", body: input, signal });
  },

  getProjectGitAddress(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<ProjectGitAddress> {
    return this.request<ProjectGitAddress>(`/api/projects/${enc(id)}/git-address`, { signal });
  },

  getProjectOverview(
    this: Ton618ApiTransport,
    id: string,
    opts?: { commitLimit?: number; summaryOnly?: boolean },
    signal?: AbortSignal,
  ): Promise<ProjectOverview> {
    return this.request<ProjectOverview>(
      `/api/projects/${enc(id)}/overview`,
      {
        query: {
          commitLimit: opts?.commitLimit,
          summaryOnly: opts?.summaryOnly ? "true" : undefined,
        },
        signal,
      },
    );
  },

  getProjectFile(
    this: Ton618ApiTransport,
    id: string,
    filePath: string,
    signal?: AbortSignal,
  ): Promise<ProjectFileContent> {
    return this.request<ProjectFileContent>(`/api/projects/${enc(id)}/file`, {
      query: { path: filePath },
      signal,
    });
  },

  createProject(this: Ton618ApiTransport, input: CreateProjectInput): Promise<Project> {
    return this.request<Project>("/api/projects", {
      method: "POST",
      body: input,
    });
  },

  probeProjectGitUrl(
    this: Ton618ApiTransport,
    repoUrl: string,
    signal?: AbortSignal,
  ): Promise<ProjectGitUrlProbeResult> {
    return this.request<ProjectGitUrlProbeResult>("/api/projects/probe-git-url", {
      method: "POST",
      body: { repoUrl },
      signal,
    });
  },

  updateProject(this: Ton618ApiTransport, id: string, patch: UpdateProjectInput): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  addProjectLocation(this: Ton618ApiTransport, projectId: string, input: AddProjectLocationInput): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/locations`, {
      method: "POST",
      body: input,
    });
  },

  removeProjectLocation(this: Ton618ApiTransport, projectId: string, targetId: string): Promise<Project> {
    return this.request<Project>(
      `/api/projects/${enc(projectId)}/locations/${enc(targetId)}`,
      { method: "DELETE" },
    );
  },

  addProjectFolders(this: Ton618ApiTransport, projectId: string, input: AddProjectFoldersInput): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/folders`, {
      method: "POST",
      body: input,
    });
  },

  removeProjectFolder(this: Ton618ApiTransport, projectId: string, folderId: string): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/folders/${enc(folderId)}`, {
      method: "DELETE",
    });
  },

  setPrimaryProjectFolder(this: Ton618ApiTransport, projectId: string, folderId: string, targetId?: string): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/folders/${enc(folderId)}/primary`, {
      method: "POST",
      body: targetId ? { targetId } : {},
    });
  },

  putProjectFolderPath(this: Ton618ApiTransport, projectId: string, folderId: string, targetId: string, path: string): Promise<Project> {
    return this.request<Project>(
      `/api/projects/${enc(projectId)}/folders/${enc(folderId)}/paths/${enc(targetId)}`,
      { method: "PUT", body: { path } },
    );
  },

  deleteProjectFolderPath(this: Ton618ApiTransport, projectId: string, folderId: string, targetId: string): Promise<Project> {
    return this.request<Project>(
      `/api/projects/${enc(projectId)}/folders/${enc(folderId)}/paths/${enc(targetId)}`,
      { method: "DELETE" },
    );
  },

  deleteProject(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/projects/${enc(id)}`, {
      method: "DELETE",
    });
  },

  // Environments & prebuilds
  getProjectEnvironment(
    this: Ton618ApiTransport,
    projectId: string,
    signal?: AbortSignal,
  ): Promise<Environment> {
    return this.request<Environment>(
      `/api/projects/${enc(projectId)}/environment`,
      { signal },
    );
  },

  updateProjectEnvironment(
    this: Ton618ApiTransport,
    projectId: string,
    input: UpdateEnvironmentInput,
  ): Promise<Environment> {
    return this.request<Environment>(
      `/api/projects/${enc(projectId)}/environment`,
      { method: "PUT", body: input },
    );
  },

  async listEnvironmentVersions(
    this: Ton618ApiTransport,
    environmentId: string,
    signal?: AbortSignal,
  ): Promise<EnvironmentVersion[]> {
    const data = await this.request<unknown>(
      `/api/environments/${enc(environmentId)}/versions`,
      { signal },
    );
    return asArray<EnvironmentVersion>(data);
  },

  rollbackEnvironment(this: Ton618ApiTransport, environmentId: string, version: number): Promise<Environment> {
    return this.request<Environment>(
      `/api/environments/${enc(environmentId)}/rollback`,
      { method: "POST", body: { version } },
    );
  },

  /** Re-read `.ton618/setup.json` from the repository's default branch. */
  syncEnvironmentRepo(this: Ton618ApiTransport, environmentId: string): Promise<Environment> {
    return this.request<Environment>(
      `/api/environments/${enc(environmentId)}/sync-repo`,
      { method: "POST" },
    );
  },

  async listPrebuilds(
    this: Ton618ApiTransport,
    environmentId: string,
    signal?: AbortSignal,
  ): Promise<Prebuild[]> {
    const data = await this.request<unknown>(
      `/api/environments/${enc(environmentId)}/prebuilds`,
      { signal },
    );
    return asArray<Prebuild>(data);
  },

  startPrebuild(
    this: Ton618ApiTransport,
    environmentId: string,
    input: StartPrebuildInput = {},
  ): Promise<Prebuild> {
    return this.request<Prebuild>(
      `/api/environments/${enc(environmentId)}/prebuilds`,
      { method: "POST", body: input },
    );
  },

  /** One prebuild, including its build log. */
  getPrebuild(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<Prebuild> {
    return this.request<Prebuild>(`/api/prebuilds/${enc(id)}`, { signal });
  },
};

export type ProjectClientMethods = StripThis<typeof projectClientMethods>;
