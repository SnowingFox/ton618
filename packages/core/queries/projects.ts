import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useEffect } from "react";
import type {
  CreateProjectInput,
  ProjectGitUrlProbeResult,
  UpdateProjectInput,
  AddProjectFoldersInput,
  AddProjectLocationInput,
} from "../api/client";
import {
  useApi,
} from "../platform/context";
import type { ProjectDeletion } from "../protocol/project-deletion";
import type { MemberProject, ProjectFolderCheck } from "../protocol/project-git";
import type {
  Project,
  ProjectFileContent,
  ProjectOverview,
  ProjectPullRequestsResponse,
  TargetFileEntry,
} from "../protocol/targets";
import { useCanChangeWorkspaceConfig } from "./github";
import {
  queryKeys,
} from "./keys";
import { sameScope } from "./reader-scope";
import {
  type QueryOptionOverrides,
  combineEnabled,
} from "./query-options";

export function useProjects(
  options?: QueryOptionOverrides<Project[], typeof queryKeys.projects.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.all,
    queryFn: ({ signal }) => api.listProjects(signal),
  });
}

/**
 * Other people's personal projects, for workspace admins (TON-408). Never part of `useProjects`, and
 * gone at once for somebody who isn't an admin any more.
 */
export function useMemberProjects(): { projects: MemberProject[]; loading: boolean } {
  const api = useApi();
  const queryClient = useQueryClient();
  const { canChange: admin } = useCanChangeWorkspaceConfig();
  const query = useQuery({
    queryKey: queryKeys.projects.members,
    queryFn: ({ signal }) => api.listMemberProjects(signal),
    enabled: admin,
  });
  const refused = (query.error as { status?: number } | null)?.status === 403;
  useEffect(() => {
    if (!admin) queryClient.removeQueries({ queryKey: queryKeys.projects.members });
  }, [admin, queryClient]);
  // The role changed and this app doesn't know yet: ask for it, not for the list again.
  useEffect(() => {
    if (refused) void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
  }, [refused, queryClient]);
  return { projects: admin && !refused ? (query.data ?? []) : [], loading: admin && query.isLoading };
}

export function useProject(
  id: string | undefined,
  options?: QueryOptionOverrides<
    Project,
    ReturnType<typeof queryKeys.projects.detail>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.detail(id ?? ""),
    queryFn: ({ signal }) => api.getProject(id!, signal),
    enabled: combineEnabled(Boolean(id), options?.enabled),
  });
}

export function useProjectOverview(
  id: string | undefined,
  opts?: { commitLimit?: number; summaryOnly?: boolean },
  options?: QueryOptionOverrides<
    ProjectOverview,
    ReturnType<typeof queryKeys.projects.overview>
  >,
) {
  const api = useApi();
  const commitLimit = opts?.commitLimit ?? 20;
  const summaryOnly = opts?.summaryOnly ?? false;
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.overview(id ?? "", commitLimit, summaryOnly),
    queryFn: ({ signal }) =>
      api.getProjectOverview(id!, { commitLimit, summaryOnly }, signal),
    enabled: combineEnabled(Boolean(id), options?.enabled),
  });
}

export function useProjectFile(
  id: string | undefined,
  filePath: string | undefined,
  options?: QueryOptionOverrides<
    ProjectFileContent,
    ReturnType<typeof queryKeys.projects.file>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.file(id ?? "", filePath ?? ""),
    queryFn: ({ signal }) => api.getProjectFile(id!, filePath!, signal),
    enabled: combineEnabled(Boolean(id && filePath), options?.enabled),
  });
}

/** A project's files: its target's checkout, or (cloud project / offline device) its GitHub repo. */
export function useProjectFiles(
  id: string | undefined,
  query?: string,
  options?: QueryOptionOverrides<
    TargetFileEntry[],
    ReturnType<typeof queryKeys.projects.files>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.projects.files(id ?? "", query),
    queryFn: ({ signal }) => api.listProjectFiles(id!, query, signal),
    enabled: combineEnabled(Boolean(id), options?.enabled),
  });
}

export function useProjectPRs(
  projectId: string | undefined,
  options?: QueryOptionOverrides<
    ProjectPullRequestsResponse,
    ReturnType<typeof queryKeys.projects.prs>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.projects.prs(projectId ?? ""),
    queryFn: ({ signal }) => api.listProjectPRs(projectId!, false, signal),
    enabled: combineEnabled(Boolean(projectId), options?.enabled),
  });
}

/** What adding folders would make: who sees it, where it runs, and why. Undefined: don't ask. */
export function useProjectFolderCheck(picked: { targetId: string; folders: string[] } | undefined) {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.projectFolderCheck(picked?.targetId ?? "", picked?.folders ?? []),
    queryFn: ({ signal }) => api.checkProjectFolder(picked!, signal),
    enabled: Boolean(picked),
    staleTime: 0,
    gcTime: 0, // access changes on the Git host, so every dialog asks again
    // Back from giving the account access in another window.
    refetchOnWindowFocus: (query) => query.state.data?.check.ok === false,
    retry: false,
  });
}

/** The project's Git address, whether the cloud can clone it now, and the folder's own origin. */
export function useProjectGitAddress(project: Pick<Project, "id" | "repoUrl">) {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.projectGitAddress(project.id, project.repoUrl ?? ""),
    queryFn: ({ signal }) => api.getProjectGitAddress(project.id, signal),
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

/** Puts a just-created project in the cached list so pickers can show it as selected
 * before the refetch lands (TON-139). */
export function upsertProjectInList(
  list: readonly Project[] | undefined,
  project: Project,
): Project[] | undefined {
  if (!list) return undefined;
  return list.some((p) => p.id === project.id)
    ? list.map((p) => (p.id === project.id ? project : p))
    : [...list, project];
}

/** Puts a project that was just created into the lists, whoever created it. */
export function useAddCreatedProject(): (project: Project) => void {
  const queryClient = useQueryClient();
  return useCallback(
    (project) => {
      queryClient.setQueryData<Project[] | undefined>(queryKeys.projects.all, (list) => upsertProjectInList(list, project));
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
    [queryClient],
  );
}

export function useCreateProject() {
  const api = useApi();
  const queryClient = useQueryClient();
  const addCreated = useAddCreatedProject();
  // An answer that comes when another person or workspace is here must not get into their lists.
  return useMutation<Project, Error, CreateProjectInput, () => boolean>({
    mutationFn: (input) => api.createProject(input),
    onMutate: sameScope,
    onError: (error, input, sameReader) => {
      if (!sameReader?.()) return;
      // Another answer than the one the person read: show it, they decide again (TON-369).
      const now = (error as { details?: { folderCheck?: ProjectFolderCheck } }).details?.folderCheck;
      if (now) queryClient.setQueryData(queryKeys.projectFolderCheck(input.targetId, input.folders ?? [input.cwd]), now);
    },
    onSuccess: (project, _input, sameReader) => {
      if (sameReader()) addCreated(project);
    },
  });
}

export type ProbeProjectGitUrlInput =
  | string
  | { repoUrl: string; signal?: AbortSignal };

/** Live server-side reachability & credential probe for a Git URL during project creation. */
export function useProbeProjectGitUrl() {
  const api = useApi();
  return useMutation<ProjectGitUrlProbeResult, Error, ProbeProjectGitUrlInput>({
    mutationFn: (input) =>
      typeof input === "string"
        ? api.probeProjectGitUrl(input)
        : api.probeProjectGitUrl(input.repoUrl, input.signal),
  });
}

export function useUpdateProject() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, { id: string; patch: UpdateProjectInput }>(
    {
      mutationFn: ({ id, patch }) => api.updateProject(id, patch),
      onSuccess: () => {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.projects.all,
        });
        void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      },
    },
  );
}

/** The project also lives on one more of my machines (TON-161). */
export function useAddProjectLocation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, { projectId: string } & AddProjectLocationInput>({
    mutationFn: ({ projectId, ...input }) => api.addProjectLocation(projectId, input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Forget where the project lives on one machine (files are never touched). */
export function useRemoveProjectLocation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Project, Error, { projectId: string; targetId: string }>({
    mutationFn: ({ projectId, targetId }) => api.removeProjectLocation(projectId, targetId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Project folders (TON-194): add, remove, make primary, locate on a machine. */
export function useProjectFolderActions() {
  const api = useApi();
  const queryClient = useQueryClient();
  const settle = (project: Project, _input: unknown, sameReader: () => boolean) => {
    if (!sameReader()) return;
    queryClient.setQueryData(queryKeys.projects.detail(project.id), project);
    void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
    void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
  };
  const add = useMutation<Project, Error, { projectId: string } & AddProjectFoldersInput, () => boolean>({
    onMutate: sameScope,
    mutationFn: ({ projectId, ...input }) => api.addProjectFolders(projectId, input),
    onSuccess: settle,
  });
  const remove = useMutation<Project, Error, { projectId: string; folderId: string }, () => boolean>({
    onMutate: sameScope,
    mutationFn: ({ projectId, folderId }) => api.removeProjectFolder(projectId, folderId),
    onSuccess: settle,
  });
  const setPrimary = useMutation<Project, Error, { projectId: string; folderId: string; targetId?: string }, () => boolean>({
    onMutate: sameScope,
    mutationFn: ({ projectId, folderId, targetId }) => api.setPrimaryProjectFolder(projectId, folderId, targetId),
    onSuccess: settle,
  });
  const locate = useMutation<Project, Error, { projectId: string; folderId: string; targetId: string; path: string }, () => boolean>({
    onMutate: sameScope,
    mutationFn: ({ projectId, folderId, targetId, path }) => api.putProjectFolderPath(projectId, folderId, targetId, path),
    onSuccess: settle,
  });
  return { add, remove, setPrimary, locate };
}

/** Whether this person may delete the project now, and what goes with it (TON-526). The server decides again when it deletes. */
export function useProjectDeletion(id: string, enabled: boolean) {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.projects.deletion(id),
    queryFn: ({ signal }) => api.getProjectDeletion(id, signal),
    enabled,
    staleTime: 0,
    retry: false,
  });
}

export function useDeleteProject() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { id: string; save?: boolean }>({
    mutationFn: ({ id, save }) => api.deleteProject(id, { save }),
    onError: async (err, { id }) => {
      const queryKey = queryKeys.projects.deletion(id);
      if ((err as { code?: string }).code === "project_in_use") {
        await queryClient.cancelQueries({ queryKey }); // a read from before the refusal must not undo it
        queryClient.setQueryData<ProjectDeletion>(queryKey, { allowed: false, reason: err.message, issues: 0, automations: 0 });
      }
      void queryClient.invalidateQueries({ queryKey });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}
