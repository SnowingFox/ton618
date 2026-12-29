import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import type {
  ApproveCliAuthInput,
  ChangePasswordInput,
  CreateWorkspaceInput,
  CreateWorkspaceInvitationInput,
  CreateWorkspaceInviteLinkInput,
  ImportMCPServersInput,
  ImportWorkspaceSkillsInput,
  PasswordLoginInput,
  UpdateWorkspaceInput,
  UpdateWorkspaceSkillInput,
  VerifyEmailOtpInput,
} from "../api/client";
import type { AuthMe } from "../protocol/auth";
import { useApi, useCore, usePlatform } from "../platform/context";
import type {
  EmailOtpStartResult,
  EmailOtpVerifyResult,
  LocalDiscoveryResult,
  OnboardingCompleteInput,
  InviteLinkInfo,
  WorkspaceInvitation,
  WorkspaceInviteLink,
  WorkspaceMember,
  WorkspaceSkill,
} from "../protocol/auth";
import type { MCPServer, User, Workspace } from "../protocol/providers";
import { useWorkspaceStore } from "../stores/workspace-store";
import { retryCacheClear } from "./cache-clear";
import { queryKeys } from "./keys";
import { announceInvite } from "./only-viewer-cache";
import {
  resetClientStateForAuthChange,
  resetClientStateForWorkspaceSwitch,
} from "./session-isolation";

function extractUserId(user: unknown): string | undefined {
  if (!user || typeof user !== "object") return undefined;
  const id = (user as { id?: unknown }).id;
  return typeof id === "string" && id.trim() ? id.trim() : undefined;
}

export {
  useCheckoutCredits,
  useCheckoutPlan,
  useCreateBillingPortal,
} from "./admin";

type Overrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

function combineEnabled<TData, TQueryKey extends QueryKey>(
  required: boolean,
  userEnabled: Overrides<TData, TQueryKey>["enabled"],
): Overrides<TData, TQueryKey>["enabled"] {
  if (!required) {
    return false;
  }
  if (typeof userEnabled === "function") {
    return (query) => required && userEnabled(query);
  }
  return userEnabled ?? true;
}

export const workspaceKeys = {
  all: ["workspaces"] as const,
  members: (workspaceId: string) => ["workspaces", workspaceId, "members"] as const,
  invitations: (workspaceId: string) =>
    ["workspaces", workspaceId, "invitations"] as const,
  pendingInvitations: ["invitations", "pending"] as const,
  inviteLinks: (workspaceId: string) =>
    ["workspaces", workspaceId, "invite-links"] as const,
  skills: ["skills"] as const,
};

// ==================== Email OTP, CLI auth & Onboarding ====================

export function useStartEmailOtp() {
  const api = useApi();
  return useMutation<EmailOtpStartResult, Error, string>({
    mutationFn: (email) => api.startEmailOtp(email),
  });
}

export function useVerifyEmailOtp() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<EmailOtpVerifyResult, Error, VerifyEmailOtpInput>({
    onMutate: () => retryCacheClear(api),
    mutationFn: (input) => api.verifyEmailOtp(input),
    onSuccess: (res) => {
      resetClientStateForAuthChange({
        queryClient,
        workspaceWs,
        nextSession: {
          csrfToken: res.csrfToken,
          workspaceId: res.workspaceId,
          userId: extractUserId(res.user),
        },
      });
    },
  });
}

/** Username + password sign-in (TON618_PASSWORD_SIGNIN servers only, testing). */
export function usePasswordLogin() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<EmailOtpVerifyResult, Error, PasswordLoginInput>({
    onMutate: () => retryCacheClear(api),
    mutationFn: (input) => api.passwordLogin(input),
    onSuccess: (res) => {
      resetClientStateForAuthChange({
        queryClient,
        workspaceWs,
        nextSession: {
          csrfToken: res.csrfToken,
          workspaceId: res.workspaceId,
          userId: extractUserId(res.user),
        },
      });
    },
  });
}

/** Change the signed-in user's password; ends their other sessions. */
export function useChangePassword() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ ok: boolean; revokedSessions: number }, Error, ChangePasswordInput>({
    mutationFn: (input) => api.changePassword(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });
}

export function useApproveCliAuth() {
  const api = useApi();
  return useMutation<{ redirectUrl: string }, Error, ApproveCliAuthInput>({
    mutationFn: (input) => api.approveCliAuth(input),
  });
}

/** `beforeMove` runs right before the finished workspace is opened, when that is another one than now. */
export function useCompleteOnboarding({ beforeMove }: { beforeMove?: (workspaceId: string) => void } = {}) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    { ok: boolean; user: User; workspace: Workspace },
    Error,
    OnboardingCompleteInput,
    { reader: number }
  >({
    mutationFn: (input) => api.completeOnboarding(input),
    onMutate: () => ({ reader: useWorkspaceStore.getState().scopeRevision }),
    onSuccess: (res, _input, { reader }) => {
      // Somebody else is reading by now: this answer is about the person before.
      const { scopeRevision, activeWorkspaceId } = useWorkspaceStore.getState();
      if (scopeRevision !== reader) return;
      if (res.workspace?.id) {
        if (res.workspace.id !== activeWorkspaceId) beforeMove?.(res.workspace.id);
        useWorkspaceStore.getState().setActiveWorkspaceId(res.workspace.id);
      }
      // Synchronously update cached auth.me so AuthGate never bounces back to /onboarding
      // before the background refetch completes.
      queryClient.setQueryData<Record<string, unknown> | undefined>(
        queryKeys.auth.me(),
        (prev) => {
          if (!prev) return prev;
          return {
            ...prev,
            name: res.user?.name || prev.name,
            avatarUrl: res.user?.avatarUrl ?? prev.avatarUrl,
            onboardedAt: res.user?.onboardedAt || new Date().toISOString(),
            activeWorkspaceId: res.workspace?.id || prev.activeWorkspaceId,
          };
        },
      );
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.preferences.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

// ==================== Workspaces ====================

export function useWorkspaces(
  options?: Overrides<Workspace[], typeof workspaceKeys.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: workspaceKeys.all,
    queryFn: ({ signal }) => api.listWorkspaces(signal),
  });
}

export function useCreateWorkspace() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<Workspace, Error, CreateWorkspaceInput>({
    mutationFn: (input) => api.createWorkspace(input),
    onSuccess: (ws) => {
      resetClientStateForWorkspaceSwitch({
        queryClient,
        workspaceWs,
        nextWorkspaceId: ws.id,
      });
    },
  });
}

export function useUpdateWorkspace() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Workspace, Error, { id: string; input: UpdateWorkspaceInput }>({
    mutationFn: ({ id, input }) => api.updateWorkspace(id, input),
    onSuccess: (updated) => {
      queryClient.setQueryData<Workspace[]>(workspaceKeys.all, (prev) =>
        Array.isArray(prev)
          ? prev.map((w) => (w.id === updated.id ? { ...w, ...updated } : w))
          : prev,
      );
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.billing.account() });
    },
  });
}

/** A picture as the new logo, or null to take it away. */
export function useSetWorkspaceLogo() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Workspace, Error, { id: string; picture: string | null }>({
    mutationFn: ({ id, picture }) => api.setWorkspaceLogo(id, picture),
    onSuccess: (updated) => {
      queryClient.setQueryData<Workspace[]>(workspaceKeys.all, (prev) =>
        Array.isArray(prev) ? prev.map((w) => (w.id === updated.id ? { ...w, ...updated, logoUrl: updated.logoUrl } : w)) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Deletes an organization and goes to another one of the person. */
export function useDeleteWorkspace() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { id: string; name: string; next: string }>({
    mutationFn: ({ id, name }) => api.deleteWorkspace(id, name),
    onSuccess: (_, { id, next }) => {
      queryClient.setQueryData<Workspace[]>(workspaceKeys.all, (prev) => (Array.isArray(prev) ? prev.filter((w) => w.id !== id) : prev));
      resetClientStateForWorkspaceSwitch({ queryClient, workspaceWs, nextWorkspaceId: next });
    },
  });
}

/** The person's own name or picture; null takes the picture away. */
export function useUpdateOwnProfile() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<User, Error, { name: string } | { picture: string | null }>({
    mutationFn: (input) => ("name" in input ? api.updateOwnProfile(input) : api.setOwnPicture(input.picture)),
    onSuccess: (user) => {
      queryClient.setQueryData<AuthMe | undefined>(queryKeys.auth.me(), (prev) =>
        prev ? { ...prev, name: user.name, avatarUrl: user.avatarUrl } : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
    },
  });
}

export function useSwitchWorkspace() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<Workspace, Error, string>({
    mutationFn: (workspaceId) => api.switchWorkspace(workspaceId),
    onSuccess: (ws) => {
      resetClientStateForWorkspaceSwitch({
        queryClient,
        workspaceWs,
        nextWorkspaceId: ws.id,
      });
    },
  });
}

// ==================== Workspace Members ====================

export function useWorkspaceMembers(
  workspaceId: string | undefined,
  options?: Overrides<WorkspaceMember[], ReturnType<typeof workspaceKeys.members>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: workspaceKeys.members(workspaceId ?? ""),
    queryFn: ({ signal }) => api.listWorkspaceMembers(workspaceId!, signal),
    enabled: combineEnabled(Boolean(workspaceId), options?.enabled),
  });
}

export function useUpdateWorkspaceMember() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    { userId: string; role: string },
    Error,
    { workspaceId: string; userId: string; role: "owner" | "admin" | "member" }
  >({
    mutationFn: ({ workspaceId, userId, role }) =>
      api.updateWorkspaceMember(workspaceId, userId, role),
    onSuccess: (_res, { workspaceId }) => {
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.members(workspaceId),
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
    },
  });
}

export function useRemoveWorkspaceMember() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { workspaceId: string; userId: string }>({
    mutationFn: ({ workspaceId, userId }) =>
      api.removeWorkspaceMember(workspaceId, userId),
    onSuccess: (_void, { workspaceId, userId }) => {
      queryClient.setQueryData<WorkspaceMember[]>(
        workspaceKeys.members(workspaceId),
        (prev) =>
          Array.isArray(prev) ? prev.filter((m) => m.userId !== userId) : prev,
      );
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.members(workspaceId),
      });
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
    },
  });
}

// ==================== Workspace Invitations ====================

export function useWorkspaceInvitations(
  workspaceId: string | undefined,
  options?: Overrides<
    WorkspaceInvitation[],
    ReturnType<typeof workspaceKeys.invitations>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: workspaceKeys.invitations(workspaceId ?? ""),
    queryFn: ({ signal }) => api.listWorkspaceInvitations(workspaceId!, signal),
    enabled: combineEnabled(Boolean(workspaceId), options?.enabled),
  });
}

export function useCreateWorkspaceInvitation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    WorkspaceInvitation,
    Error,
    { workspaceId: string; input: CreateWorkspaceInvitationInput }
  >({
    mutationFn: ({ workspaceId, input }) =>
      api.createWorkspaceInvitation(workspaceId, input),
    onSettled: () => announceInvite(queryClient),
    onSuccess: (_inv, { workspaceId }) => {
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.invitations(workspaceId),
      });
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
    },
  });
}

export function useRevokeWorkspaceInvitation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { workspaceId: string; invId: string }>({
    mutationFn: ({ workspaceId, invId }) =>
      api.revokeWorkspaceInvitation(workspaceId, invId),
    onSuccess: (_void, { workspaceId, invId }) => {
      queryClient.setQueryData<WorkspaceInvitation[]>(
        workspaceKeys.invitations(workspaceId),
        (prev) =>
          Array.isArray(prev) ? prev.filter((inv) => inv.id !== invId) : prev,
      );
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.invitations(workspaceId),
      });
    },
  });
}

export function usePendingInvitations(
  options?: Overrides<
    WorkspaceInvitation[],
    typeof workspaceKeys.pendingInvitations
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: workspaceKeys.pendingInvitations,
    queryFn: ({ signal }) => api.listPendingInvitations(signal),
  });
}

export function useAcceptInvitation() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<WorkspaceInvitation, Error, string>({
    mutationFn: (id) => api.acceptInvitation(id),
    onSuccess: (inv) => {
      resetClientStateForWorkspaceSwitch({
        queryClient,
        workspaceWs,
        nextWorkspaceId: inv.workspaceId,
      });
    },
  });
}

export function useDeclineInvitation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.declineInvitation(id),
    onSuccess: (_void, id) => {
      queryClient.setQueryData<WorkspaceInvitation[]>(
        workspaceKeys.pendingInvitations,
        (prev) =>
          Array.isArray(prev) ? prev.filter((inv) => inv.id !== id) : prev,
      );
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.pendingInvitations,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
    },
  });
}

// ==================== Invite links (TON-197) ====================

/** The workspace's live invite links (admins only). */
export function useWorkspaceInviteLinks(
  workspaceId: string | undefined,
  options?: Overrides<
    WorkspaceInviteLink[],
    ReturnType<typeof workspaceKeys.inviteLinks>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: workspaceKeys.inviteLinks(workspaceId ?? ""),
    queryFn: ({ signal }) => api.listWorkspaceInviteLinks(workspaceId!, signal),
    enabled: combineEnabled(Boolean(workspaceId), options?.enabled),
  });
}

export function useCreateWorkspaceInviteLink() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    WorkspaceInviteLink,
    Error,
    { workspaceId: string; input: CreateWorkspaceInviteLinkInput }
  >({
    mutationFn: ({ workspaceId, input }) =>
      api.createWorkspaceInviteLink(workspaceId, input),
    onSettled: () => announceInvite(queryClient),
    onSuccess: (link, { workspaceId }) => {
      queryClient.setQueryData<WorkspaceInviteLink[]>(
        workspaceKeys.inviteLinks(workspaceId),
        (prev) =>
          Array.isArray(prev)
            ? [link, ...prev.filter((l) => l.id !== link.id)]
            : prev,
      );
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.inviteLinks(workspaceId),
      });
      // A personal workspace becomes a team when someone is invited.
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all, exact: true });
    },
  });
}

export function useRevokeWorkspaceInviteLink() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { workspaceId: string; linkId: string }>({
    mutationFn: ({ workspaceId, linkId }) =>
      api.revokeWorkspaceInviteLink(workspaceId, linkId),
    onSuccess: (_void, { workspaceId, linkId }) => {
      queryClient.setQueryData<WorkspaceInviteLink[]>(
        workspaceKeys.inviteLinks(workspaceId),
        (prev) =>
          Array.isArray(prev) ? prev.filter((l) => l.id !== linkId) : prev,
      );
      void queryClient.invalidateQueries({
        queryKey: workspaceKeys.inviteLinks(workspaceId),
      });
    },
  });
}

/** A short, non-reversible cache key for an invite token (FNV-1a), so the token itself never
 * lands in a query key, devtool or cache dump while two links still get separate entries. */
export function inviteTokenCacheKey(token: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < token.length; i++) {
    h ^= token.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h.toString(36);
}

/** What an invite link opens (workspace, inviter, role). */
export function useInviteLinkInfo(token: string | undefined) {
  const api = useApi();
  return useQuery<InviteLinkInfo, Error>({
    queryKey: ["invite-links", "lookup", token ? inviteTokenCacheKey(token) : ""],
    queryFn: ({ signal }) => api.lookupInviteLink(token!, signal),
    enabled: Boolean(token),
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  });
}

export function useAcceptInviteLink() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<InviteLinkInfo, Error, string>({
    mutationFn: (token) => api.acceptInviteLink(token),
    onSuccess: (info) => {
      queryClient.removeQueries({ queryKey: ["invite-links", "lookup"] });
      resetClientStateForWorkspaceSwitch({
        queryClient,
        workspaceWs,
        nextWorkspaceId: info.workspaceId,
      });
    },
  });
}

// ==================== Workspace Skills & Local Import ====================

export function useWorkspaceSkills(
  options?: Overrides<WorkspaceSkill[], typeof workspaceKeys.skills>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: workspaceKeys.skills,
    queryFn: ({ signal }) => api.listWorkspaceSkills(signal),
  });
}

export function useDiscoverLocalSkillsAndMCP() {
  const api = useApi();
  const platform = usePlatform();
  return useMutation<LocalDiscoveryResult, Error, void>({
    mutationFn: async () => {
      if (platform.scanLocalSkillsAndMCP) {
        const local = await platform.scanLocalSkillsAndMCP();
        if (local) return local;
      }
      return api.discoverLocalSkillsAndMCP();
    },
  });
}

export function useImportWorkspaceSkills() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    { imported: number; skills: WorkspaceSkill[] },
    Error,
    ImportWorkspaceSkillsInput
  >({
    mutationFn: (input) => api.importWorkspaceSkills(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.skills });
    },
  });
}

export function useUpdateWorkspaceSkill() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    WorkspaceSkill,
    Error,
    { id: string; input: UpdateWorkspaceSkillInput }
  >({
    mutationFn: ({ id, input }) => api.updateWorkspaceSkill(id, input),
    onSuccess: (updated) => {
      queryClient.setQueryData<WorkspaceSkill[]>(workspaceKeys.skills, (prev) =>
        Array.isArray(prev)
          ? prev.map((sk) => (sk.id === updated.id ? updated : sk))
          : prev,
      );
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.skills });
    },
  });
}

export function useDeleteWorkspaceSkill() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteWorkspaceSkill(id),
    onSuccess: (_void, id) => {
      queryClient.setQueryData<WorkspaceSkill[]>(workspaceKeys.skills, (prev) =>
        Array.isArray(prev) ? prev.filter((sk) => sk.id !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.skills });
    },
  });
}

export function useImportMCPServers() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    { imported: number; servers: MCPServer[] },
    Error,
    ImportMCPServersInput
  >({
    mutationFn: (input) => api.importMCPServers(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.mcpServers.all });
    },
  });
}
