import type {
  CloudAdminOverview,
  CloudDiskUse,
  CloudEndSeen,
  CloudKept,
  CloudApplyResult,
  CloudConfig,
  CloudDesktopSession,
  CloudFolderCopyInfo,
  ProjectLocalWork,
  CloudSandboxUsage,
  CloudSandboxUsageQuery,
  CloudThreadUsage,
  ThreadCloudChanges,
  CloudMetricsRange,
  CloudService,
  CloudServiceInput,
  CloudServiceTestResult,
  ListAdminCloudSandboxesParams,
  CloudProjectSnapshots,
  CloudSnapshot,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxEvent,
  CloudSandboxLogPage,
  CloudSandboxMetric,
  CloudSandboxPage,
  ListCloudSandboxesParams,
} from "../protocol/cloud";
import type { CloudMemory } from "../protocol/cloud-memory";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export const cloudClientMethods = {
  // Cloud sandboxes (TON-203). docs/cloud/CONTRACT.md
  getCloudConfig(this: Ton618ApiTransport, signal?: AbortSignal): Promise<CloudConfig> {
    return this.request<CloudConfig>("/api/cloud", { signal });
  },

  /** The workspace's default sandbox size (owners/admins; "" = the deployment default). */
  setCloudDefaultSize(this: Ton618ApiTransport, size: string): Promise<CloudConfig> {
    return this.request<CloudConfig>("/api/cloud/default-size", { method: "PATCH", body: { size } });
  },

  /** How many crew may work in one sandbox (owners/admins; 0 = unset, TON-430). */
  setCrewPerSandbox(this: Ton618ApiTransport, crew: number): Promise<CloudConfig> {
    return this.request<CloudConfig>("/api/cloud/crew-per-sandbox", { method: "PATCH", body: { crew } });
  },

  /** Every sandbox the thread used and its newest one, live or ended (TON-209). */
  getThreadCloudUsage(this: Ton618ApiTransport, threadId: string, signal?: AbortSignal): Promise<CloudThreadUsage> {
    return this.request<CloudThreadUsage>(`/api/threads/${enc(threadId)}/cloud-usage`, { signal });
  },

  getCloudMemory(this: Ton618ApiTransport, signal?: AbortSignal): Promise<CloudMemory> {
    return this.request<CloudMemory>("/api/cloud/memory", { signal });
  },

  getSandboxUsage(this: Ton618ApiTransport, query: CloudSandboxUsageQuery, signal?: AbortSignal): Promise<CloudSandboxUsage> {
    return this.request<CloudSandboxUsage>("/api/usage/sandboxes", { query: { ...query }, signal });
  },

  async listCloudSandboxes(this: Ton618ApiTransport, params?: ListCloudSandboxesParams, signal?: AbortSignal): Promise<CloudSandboxPage> {
    const data = await this.request<CloudSandboxPage | null>("/api/cloud/sandboxes", {
      query: params
        ? {
            state: params.state?.length ? params.state.join(",") : undefined,
            threadId: params.threadId,
            projectId: params.projectId,
            ownerId: params.ownerId,
            kind: params.kind,
            from: params.from,
            to: params.to,
            cursor: params.cursor,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return { sandboxes: asArray<CloudSandbox>(data?.sandboxes), next: data?.next || undefined };
  },

  getCloudSandbox(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<CloudSandboxDetail> {
    return this.request<CloudSandboxDetail>(`/api/cloud/sandboxes/${enc(id)}`, { signal });
  },

  /** A copy of its files as a ZIP file, for a plain link. */
  diskCopyUrl(this: Ton618ApiTransport, sandboxId: string, copyId: string): string {
    return this.buildUrl(`/api/cloud/sandboxes/${enc(sandboxId)}/copies/${enc(copyId)}/download`);
  },

  async listCloudSandboxEvents(
    this: Ton618ApiTransport,
    id: string,
    params?: { cursor?: string; limit?: number },
    signal?: AbortSignal,
  ): Promise<{ events: CloudSandboxEvent[]; next?: string }> {
    const data = await this.request<{ events?: CloudSandboxEvent[]; next?: string } | null>(
      `/api/cloud/sandboxes/${enc(id)}/events`,
      { query: { cursor: params?.cursor, limit: params?.limit }, signal },
    );
    return { events: asArray<CloudSandboxEvent>(data?.events), next: data?.next || undefined };
  },

  /** The events before the one with the id `before`, the oldest first. */
  async listOlderCloudSandboxEvents(this: Ton618ApiTransport, id: string, before: string, signal?: AbortSignal): Promise<{ events: CloudSandboxEvent[]; older?: string }> {
    const data = await this.request<{ events?: CloudSandboxEvent[]; older?: string } | null>(`/api/cloud/sandboxes/${enc(id)}/events`, { query: { before }, signal });
    return { events: asArray<CloudSandboxEvent>(data?.events), older: data?.older || undefined };
  },

  async getCloudSandboxMetrics(this: Ton618ApiTransport, id: string, range: CloudMetricsRange = "1h", signal?: AbortSignal): Promise<CloudSandboxMetric[]> {
    const data = await this.request<unknown>(`/api/cloud/sandboxes/${enc(id)}/metrics`, { query: { range }, signal });
    return asArray<CloudSandboxMetric>(data);
  },

  async getCloudSandboxLogs(
    this: Ton618ApiTransport,
    id: string,
    params?: { cursor?: string; level?: string; limit?: number },
    signal?: AbortSignal,
  ): Promise<CloudSandboxLogPage> {
    const data = await this.request<CloudSandboxLogPage | null>(`/api/cloud/sandboxes/${enc(id)}/logs`, {
      query: { cursor: params?.cursor, level: params?.level, limit: params?.limit },
      signal,
    });
    return { lines: asArray(data?.lines), next: data?.next || undefined };
  },

  pauseCloudSandbox(this: Ton618ApiTransport, id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/pause`, { method: "POST", body: {} });
  },

  resumeCloudSandbox(this: Ton618ApiTransport, id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/resume`, { method: "POST", body: {} });
  },

  /** Pauses it and starts it again, without its programs where the service can do that. Refused while a turn runs in it. */
  restartCloudSandbox(this: Ton618ApiTransport, id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/restart`, { method: "POST", body: {} });
  },

  /** Saves the work of everybody in it and pauses it. Refused while a turn runs in it, or with what can't be saved. */
  saveCloudSandbox(this: Ton618ApiTransport, id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/save`, { method: "POST", body: {} });
  },

  /** `seen`: what the person decided about. Refused with `sandbox_has_work` when that has changed. */
  killCloudSandbox(this: Ton618ApiTransport, id: string, seen?: CloudEndSeen): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/kill`, { method: "POST", body: seen ?? {} });
  },

  /** The app showed the sandbox's person this warning that work in it is not saved. */
  cloudSandboxWarned(this: Ton618ApiTransport, seen: CloudDiskUse): Promise<void> {
    return this.request<void>(`/api/cloud/sandboxes/${enc(seen.id)}/warned`, { method: "POST", body: seen });
  },

  /** Operator: ends a disk that no thread uses any more. */
  endCloudLeftover(this: Ton618ApiTransport, seen: CloudDiskUse): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/admin/cloud/sandboxes/${enc(seen.id)}/end`, { method: "POST", body: seen });
  },

  /** Extend a running sandbox: its idle timer restarts `minutes` from now (1..240, default 60). */
  extendCloudSandbox(this: Ton618ApiTransport, id: string, minutes = 60): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/timeout`, { method: "POST", body: { minutes } });
  },

  /** The thread's live sandbox, or null (204) when it has none. */
  async getThreadSandbox(this: Ton618ApiTransport, threadId: string, signal?: AbortSignal): Promise<CloudSandbox | null> {
    const data = await this.request<CloudSandbox | null | undefined>(`/api/threads/${enc(threadId)}/sandbox`, { signal });
    return data && typeof data === "object" && "id" in data ? data : null;
  },

  /** GET /api/threads/{id}/cloud-changes (TON-213): metadata for downloadable cloud changes. */
  getThreadCloudChanges(this: Ton618ApiTransport, threadId: string, signal?: AbortSignal): Promise<ThreadCloudChanges> {
    return this.request<ThreadCloudChanges>(`/api/threads/${enc(threadId)}/cloud-changes`, { signal });
  },

  /** GET /api/threads/{id}/cloud-changes/download?format=zip|patch (TON-213, works offline). */
  async downloadThreadCloudChanges(
    this: Ton618ApiTransport,
    threadId: string,
    format: "zip" | "patch" = "zip",
  ): Promise<{ blob: Blob; filename: string }> {
    const path = `/api/threads/${enc(threadId)}/cloud-changes/download?format=${encodeURIComponent(format)}`;
    const response = await this.requestRaw(path);
    const cd = response.headers.get("Content-Disposition") ?? "";
    const m = /filename="?([^";]+)"?/i.exec(cd);
    const filename = m?.[1]?.trim() || `cloud-changes.${format}`;
    return { blob: await response.blob(), filename };
  },

  /** POST /api/threads/{id}/cloud-changes/apply (TON-213): apply pending cloud changes to device. */
  applyThreadCloudChanges(this: Ton618ApiTransport, threadId: string): Promise<{ applied: boolean; result?: CloudApplyResult }> {
    return this.request<{ applied: boolean; result?: CloudApplyResult }>(
      `/api/threads/${enc(threadId)}/cloud-changes/apply`,
      { method: "POST" },
    );
  },

  /** GET /api/projects/{id}/cloud-folder-copy (TON-213). */
  async getProjectCloudFolderCopies(this: Ton618ApiTransport, projectId: string, signal?: AbortSignal): Promise<CloudFolderCopyInfo[]> {
    const data = await this.request<{ copies?: CloudFolderCopyInfo[] }>(
      `/api/projects/${enc(projectId)}/cloud-folder-copy`,
      { signal },
    );
    return asArray<CloudFolderCopyInfo>(data?.copies);
  },

  /** GET /api/projects/{id}/local-work (TON-372). */
  getProjectLocalWork(this: Ton618ApiTransport, projectId: string, signal?: AbortSignal): Promise<ProjectLocalWork> {
    return this.request<ProjectLocalWork>(`/api/projects/${enc(projectId)}/local-work`, { signal });
  },

  /** Wake a paused sandbox or start a fresh cloud sandbox for an interactive tab (TON-224/225). */
  wakeThreadSandbox(this: Ton618ApiTransport, threadId: string, source: "manual" | "auto" = "manual"): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/threads/${enc(threadId)}/sandbox/wake`, { method: "POST", body: { source } });
  },

  /** Start (or attach read-only to) the sandbox's on-demand XFCE/VNC desktop stack (TON-225). */
  startCloudSandboxDesktop(
    this: Ton618ApiTransport,
    id: string,
    /** asked: somebody clicked for it. Without that it wakes nothing. */
    opts?: { width?: number; height?: number; asked?: boolean },
  ): Promise<CloudDesktopSession> {
    return this.request<CloudDesktopSession>(`/api/cloud/sandboxes/${enc(id)}/desktop/start`, {
      method: "POST",
      body: opts ?? {},
    });
  },

  /** Resize a running cloud machine's remote desktop to match the pane dimensions (TON-225). */
  resizeCloudSandboxDesktop(
    this: Ton618ApiTransport,
    id: string,
    width: number,
    height: number,
  ): Promise<CloudDesktopSession> {
    return this.request<CloudDesktopSession>(`/api/cloud/sandboxes/${enc(id)}/desktop/resize`, {
      method: "POST",
      body: { width, height },
    });
  },

  getProjectCloudSnapshots(this: Ton618ApiTransport, projectId: string, signal?: AbortSignal): Promise<CloudProjectSnapshots> {
    return this.request<CloudProjectSnapshots>(`/api/projects/${enc(projectId)}/cloud-snapshots`, { signal });
  },

  /** Rebuild a branch's snapshot (no branch = the default branch). */
  rebuildCloudSnapshot(this: Ton618ApiTransport, projectId: string, branch?: string): Promise<CloudSnapshot> {
    return this.request<CloudSnapshot>(`/api/projects/${enc(projectId)}/cloud-snapshots/rebuild`, {
      method: "POST",
      body: branch ? { branch } : {},
    });
  },

  async getCloudSnapshotLog(this: Ton618ApiTransport, projectId: string, snapshotId: string, signal?: AbortSignal): Promise<string> {
    const data = await this.request<{ log?: string } | null>(
      `/api/projects/${enc(projectId)}/cloud-snapshots/${enc(snapshotId)}/log`,
      { signal },
    );
    return data?.log ?? "";
  },

  // Cloud providers and services (operator only): /api/admin/cloud/*
  getAdminCloud(this: Ton618ApiTransport, signal?: AbortSignal): Promise<CloudAdminOverview> {
    return this.request<CloudAdminOverview>("/api/admin/cloud", { signal });
  },

  createCloudService(this: Ton618ApiTransport, input: CloudServiceInput): Promise<CloudService> {
    return this.request<CloudService>("/api/admin/cloud/services", { method: "POST", body: input });
  },

  updateCloudService(this: Ton618ApiTransport, id: string, patch: CloudServiceInput): Promise<CloudService> {
    return this.request<CloudService>(`/api/admin/cloud/services/${enc(id)}`, { method: "PATCH", body: patch });
  },

  deleteCloudService(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/admin/cloud/services/${enc(id)}`, { method: "DELETE" });
  },

  /** New priority order, first = tried first. */
  async reorderCloudServices(this: Ton618ApiTransport, ids: string[]): Promise<CloudService[]> {
    const data = await this.request<unknown>("/api/admin/cloud/services/reorder", { method: "POST", body: { ids } });
    return asArray<CloudService>(data);
  },

  testCloudService(this: Ton618ApiTransport, id: string): Promise<CloudServiceTestResult> {
    return this.request<CloudServiceTestResult>(`/api/admin/cloud/services/${enc(id)}/test`, { method: "POST", body: {} });
  },

  getCloudKept(this: Ton618ApiTransport, signal?: AbortSignal): Promise<CloudKept> {
    return this.request<CloudKept>("/api/admin/cloud/kept", { signal });
  },

  async listAdminCloudSandboxes(this: Ton618ApiTransport, params?: ListAdminCloudSandboxesParams, signal?: AbortSignal): Promise<CloudSandboxPage> {
    const data = await this.request<CloudSandboxPage | null>("/api/admin/cloud/sandboxes", {
      query: params
        ? {
            q: params.q,
            workspaceId: params.workspaceId,
            serviceId: params.serviceId,
            state: params.state?.length ? params.state.join(",") : undefined,
            threadId: params.threadId,
            projectId: params.projectId,
            ownerId: params.ownerId,
            kind: params.kind,
            from: params.from,
            to: params.to,
            cursor: params.cursor,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return { sandboxes: asArray<CloudSandbox>(data?.sandboxes), next: data?.next || undefined };
  },

  /** Operator view of any sandbox (cross-workspace), same shape as the member detail. */
  getAdminCloudSandbox(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<CloudSandboxDetail> {
    return this.request<CloudSandboxDetail>(`/api/admin/cloud/sandboxes/${enc(id)}`, { signal });
  },
};

export type CloudClientMethods = StripThis<typeof cloudClientMethods>;
