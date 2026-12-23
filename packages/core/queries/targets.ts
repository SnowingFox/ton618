import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type {
  CreateBranchInput,
  CreateTargetInput,
  CreateWorktreeInput,
  DeleteBranchInput,
  RemoveWorktreeInput,
  UpdateTargetInput,
} from "../api/client";
import {
  useApi,
} from "../platform/context";
import type {
  HarnessId,
} from "../protocol/blocks";
import type {
  BranchList,
  DirEntry,
  DockerAction,
  DockerContainerInfo,
  EnableBypassPermissionsResult,
  ExecutionTarget,
  GitHeadInfo,
  GitHubRepo,
  GitHubStatus,
  GitStatusAndDiff,
  ProjectFileContent,
  SkillEntry,
  TargetFileEntry,
  WorktreeInfo,
  WorktreeList,
} from "../protocol/targets";
import {
  queryKeys,
} from "./keys";
import {
  type QueryOptionOverrides,
  combineEnabled,
} from "./query-options";

export function useTargets(
  options?: QueryOptionOverrides<
    ExecutionTarget[],
    typeof queryKeys.targets.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.all,
    queryFn: ({ signal }) => api.listTargets(signal),
  });
}

export function useTargetFiles(
  targetId: string | undefined,
  cwd: string | undefined,
  query?: string,
  options?: QueryOptionOverrides<
    TargetFileEntry[],
    ReturnType<typeof queryKeys.targets.files>
  > & { limit?: number; threadId?: string },
) {
  const api = useApi();
  const limit = options?.limit;
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.files(targetId ?? "", cwd ?? "", query, limit, options?.threadId),
    queryFn: ({ signal }) =>
      api.listTargetFiles(targetId!, cwd!, query, signal, limit, options?.threadId),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useTargetFile(
  targetId: string | undefined,
  cwd: string | undefined,
  filePath: string | undefined,
  options?: QueryOptionOverrides<
    ProjectFileContent,
    ReturnType<typeof queryKeys.targets.file>
  > & { threadId?: string },
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.file(targetId ?? "", cwd ?? "", filePath ?? "", options?.threadId),
    queryFn: ({ signal }) =>
      api.getTargetFile(targetId!, cwd!, filePath!, signal, options?.threadId),
    enabled: combineEnabled(
      Boolean(targetId && cwd && filePath),
      options?.enabled,
    ),
  });
}

export function useTargetSkills(
  targetId: string | undefined,
  cwd: string | undefined,
  harness?: HarnessId,
  options?: QueryOptionOverrides<
    SkillEntry[],
    ReturnType<typeof queryKeys.targets.skills>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: queryKeys.targets.skills(targetId ?? "", cwd, harness),
    queryFn: ({ signal }) =>
      api.listTargetSkills(targetId!, cwd, harness, signal),
    enabled: combineEnabled(Boolean(targetId), options?.enabled),
  });
}

export function useTargetGit(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    GitStatusAndDiff,
    ReturnType<typeof queryKeys.targets.git>
  > & { threadId?: string },
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.git(targetId ?? "", cwd ?? "", options?.threadId),
    queryFn: ({ signal }) => api.getTargetGit(targetId!, cwd!, signal, options?.threadId),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useTargetDirs(
  targetId: string | undefined,
  query?: string,
  limit?: number,
  options?: QueryOptionOverrides<
    DirEntry[],
    ReturnType<typeof queryKeys.targets.dirs>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.dirs(targetId ?? "", query, limit),
    queryFn: ({ signal }) =>
      api.listTargetDirs(targetId!, query, limit, signal),
    enabled: combineEnabled(Boolean(targetId), options?.enabled),
  });
}

export function useTargetBranches(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    BranchList,
    ReturnType<typeof queryKeys.targets.branches>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.branches(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.listTargetBranches(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

/** Where `cwd` sits in git (repo / worktree / branch). `isRepo: false` for plain folders. */
export function useTargetHead(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    GitHeadInfo,
    ReturnType<typeof queryKeys.targets.head>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.targets.head(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.getTargetHead(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useTargetWorktrees(
  targetId: string | undefined,
  cwd: string | undefined,
  options?: QueryOptionOverrides<
    WorktreeList,
    ReturnType<typeof queryKeys.targets.worktrees>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.targets.worktrees(targetId ?? "", cwd ?? ""),
    queryFn: ({ signal }) => api.listTargetWorktrees(targetId!, cwd!, signal),
    enabled: combineEnabled(Boolean(targetId && cwd), options?.enabled),
  });
}

export function useGitHubStatus(
  options?: QueryOptionOverrides<
    GitHubStatus,
    ReturnType<typeof queryKeys.github.status>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.github.status(),
    queryFn: ({ signal }) => api.getGitHubStatus(signal),
  });
}

export function useGitHubRepos(
  query?: string,
  limit?: number,
  options?: QueryOptionOverrides<
    GitHubRepo[],
    ReturnType<typeof queryKeys.github.repos>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.github.repos(query, limit),
    queryFn: ({ signal }) => api.listGitHubRepos(query, limit, signal),
  });
}

export function useGitHubBranches(
  owner: string | undefined,
  repo: string | undefined,
  options?: QueryOptionOverrides<
    BranchList,
    ReturnType<typeof queryKeys.github.branches>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.github.branches(owner ?? "", repo ?? ""),
    queryFn: ({ signal }) => api.listGitHubBranches(owner!, repo!, signal),
    enabled: combineEnabled(Boolean(owner && repo), options?.enabled),
  });
}

export function useDiscoverDocker(
  nodeId?: string,
  options?: QueryOptionOverrides<
    DockerContainerInfo[],
    ReturnType<typeof queryKeys.targets.discoverDocker>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.targets.discoverDocker(nodeId),
    queryFn: ({ signal }) => api.discoverDockerContainers(nodeId, signal),
  });
}

export function useCreateTargetBranch() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    GitHeadInfo,
    Error,
    { targetId: string; input: CreateBranchInput }
  >({
    mutationFn: ({ targetId, input }) => api.createTargetBranch(targetId, input),
    onSuccess: (_head, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
    },
  });
}

export function useCreateTargetWorktree() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    WorktreeInfo,
    Error,
    { targetId: string; input: CreateWorktreeInput }
  >({
    mutationFn: ({ targetId, input }) =>
      api.createTargetWorktree(targetId, input),
    onSuccess: (_wt, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
    },
  });
}

export function useDeleteTargetBranch() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { targetId: string; input: DeleteBranchInput }>({
    mutationFn: ({ targetId, input }) => api.deleteTargetBranch(targetId, input),
    onSuccess: (_v, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
    },
  });
}

export function useRemoveTargetWorktree() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { targetId: string; input: RemoveWorktreeInput }
  >({
    mutationFn: ({ targetId, input }) =>
      api.removeTargetWorktree(targetId, input),
    onSuccess: (_v, { targetId }) => {
      void queryClient.invalidateQueries({ queryKey: ["targets", targetId] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useCreateTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ExecutionTarget, Error, CreateTargetInput>({
    mutationFn: (input) => api.createTarget(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdateTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ExecutionTarget,
    Error,
    { id: string; patch: UpdateTargetInput }
  >({
    mutationFn: ({ id, patch }) => api.updateTarget(id, patch),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useDeleteTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteTarget(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useProbeTarget() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ExecutionTarget, Error, string>({
    mutationFn: (id) => api.probeTarget(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useDockerAction() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ExecutionTarget | void,
    Error,
    { id: string; action: DockerAction }
  >({
    mutationFn: ({ id, action }) => api.dockerAction(id, action),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({
        queryKey: ["targets", "discover", "docker"],
      });
    },
  });
}

export function useEnableTargetBypassPermissions() {
  const api = useApi();
  return useMutation<
    EnableBypassPermissionsResult,
    Error,
    { targetId: string; cwd?: string }
  >({
    mutationFn: ({ targetId, cwd }) =>
      api.enableTargetBypassPermissions(targetId, cwd),
  });
}
