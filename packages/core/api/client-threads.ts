import type { UndeliveredMessages } from "../protocol/undelivered-messages";
import type {
  EffortLevel,
  HarnessId,
} from "../protocol/blocks";
import type {
  BackgroundJob,
  RelatedThreads,
  ThreadActivity,
  ThreadContextUsage,
} from "../protocol/fleet";
import type {
  PermissionMode,
  ProjectPullRequestsResponse,
  Thread,
  ThreadDetail,
  ThreadGitInfo,
  ThreadHistoryPage,
  ThreadPullRequestsResponse,
  ThreadStatus,
  ThreadWorktreeResult,
  TurnAttachment,
  TurnRecord,
} from "../protocol/targets";
import {
  getActiveWorkspaceId,
  getCsrfToken,
} from "../stores/workspace-store";
import {
  notifyApiRequestListeners,
} from "./request-listeners";
import type { CrewSandbox } from "../protocol/cloud";
import type { FirstMessage } from "../protocol/first-message";
import type { CloudRunning } from "../protocol/cloud-memory";
import { deletionQuery, type DeletionChoice } from "./disks-in-use";
import {
  type Ton618ApiTransport,
  type StripThis,
  Ton618ApiError,
  enc,
  asArray,
  toWireAttachments,
  resolveAttachmentDataUrls,
} from "./client-transport";
import type {
  SetThreadWorktreeInput,
} from "./client-targets";

export interface GetThreadOptions {
  limitTurns?: number;
  compactAttachments?: boolean;
  /**
   * Also return the top-level `tasks` list. It repeats the task carried by each task
   * block (a large share of a big window), so the web app derives tasks from blocks.
   */
  includeTasks?: boolean;
  /** With `limitTurns`: also return what still waits or runs in older turns, and how many blocks and tasks there are. */
  includeOpen?: boolean;
  /** Only the beginning of long outputs of finished commands (`outputBytes` is then set); `getToolOutput` has the rest. */
  shortOutput?: boolean;
}

export interface GetThreadHistoryParams {
  beforeTurnIndex: number;
  limit?: number;
  compactAttachments?: boolean;
  shortOutput?: boolean;
}

export interface ListThreadsParams {
  projectId?: string;
  targetId?: string;
  status?: ThreadStatus;
  /** true includes archived threads; "only" lists archived threads only. */
  archived?: boolean | "only";
  /**
   * "me" (or a user id): only threads that user created or may edit (TON-161). Never widens
   * visibility: another member's private threads stay hidden.
   */
  participant?: string;
  /** With `participant`: "creator" keeps only threads that user created (the sidebar). */
  participantRole?: "creator";
  captainId?: string;
  isCaptain?: boolean;
  /** Threads automation runs started (TON-168): hidden unless "shown"; "only" lists just them. */
  automations?: "shown" | "only";
  /** One automation's run threads. */
  automationId?: string;
  q?: string;
  limit?: number;
  offset?: number;
}

/** Body of POST /api/threads/{id}/side-threads (TON-163). The harness is always the parent's. */
export interface CreateSideThreadInput {
  message?: string;
  attachments?: TurnAttachment[];
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
}

export interface CreateThreadInput {
  projectId?: string;
  targetId?: string;
  /** Run on this cloud machine (woken on send when asleep). */
  machineId?: string;
  /** "cloud" runs the thread in a cloud sandbox (TON-203); "target" on targetId. */
  runOn?: "cloud" | "target";
  /** Explicit opt-in (TON-213): upload local folder / git overlay on first cloud turn. */
  carryLocal?: boolean;
  /** With carryLocal: ProjectLocalWork.source of the work the person agreed to. 409 local_work_changed when it is another one now. */
  localWorkSource?: string;
  /** Size id from the Cloud size ladder (GET /api/cloud); default: the project's or "large". */
  cloudSize?: string;
  /** @deprecated cloud machines (operator-only). */
  machineSize?: string;
  machineProvider?: string;
  visibility?: "workspace" | "private";
  cwd?: string;
  branch?: string;
  baseBranch?: string;
  createWorktree?: boolean;
  issueId?: string;
  /** Link the new crew thread to this step of its captain's flow (FL-n + step key). */
  flowId?: string;
  flowStep?: string;
  /** The outcome (OC-n) this crew works for when it is not on the plan flow (TON-185). */
  outcomeId?: string;
  title?: string;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  isCaptain?: boolean;
  captainId?: string;
  captainDescription?: string;
  initialMessage?: string;
  attachments?: TurnAttachment[];
  /** Files of the captain's Drive, and chat messages, handed over with the message (TON-428). */
  drive?: string[];
  quotes?: string[];
  /** Cloud crew: "new" (default), "share", or the crew thread (TH-n) whose sandbox it works in (TON-430). */
  sandbox?: string;
}

/** A created thread; `crewSandbox` answers `sandbox`. `ownRunning` of Cloud crew counts what ran before its own sandbox. */
export type CreatedThread = Thread & { crewSandbox?: CrewSandbox; ownRunning?: CloudRunning; firstMessage?: FirstMessage };

export interface UpdateThreadInput {
  title?: string;
  /** General access; the creator and workspace owners/admins only. */
  visibility?: "workspace" | "private";
  /** Replaces the thread's editors (workspace member ids); the creator and owners/admins only. */
  editorUserIds?: string[];
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  isCaptain?: boolean;
  captainId?: string;
  captainDescription?: string;
  pinned?: boolean;
  archived?: boolean;
  /** Re-point the thread. Validated on the server (must exist on the target). */
  cwd?: string;
  branch?: string;
  /** Linked worktree the thread runs in; "" clears it. */
  worktreePath?: string;
  /** Switch runtime to a target (local / SSH host) or a cloud machine. */
  targetId?: string;
  machineId?: string;
  /** "Continue in cloud" (TON-203): the next turn runs in a cloud sandbox. Refused while a turn is live. */
  runOn?: "cloud";
  /** Explicit handoff toggle (TON-213): carry local folder / git commits & edits into Cloud. */
  carryLocal?: boolean;
}

/** Response returned by `POST /api/attachments/upload`. */
export interface UploadedAttachmentResponse {
  id: string;
  blobId: string;
  kind: "image" | "file";
  name: string;
  mimeType: string;
  size: number;
  url?: string;
  sha256?: string;
}

export interface UploadAttachmentOptions {
  name?: string;
  kind?: "image" | "file";
  mimeType?: string;
  onProgress?: (fraction: number) => void;
  signal?: AbortSignal;
  /** Injectable XHR factory for unit tests. */
  createXHR?: () => XMLHttpRequest;
}

export const threadClientMethods = {
  // Threads
  async listThreads(
    this: Ton618ApiTransport,
    params?: ListThreadsParams,
    signal?: AbortSignal,
  ): Promise<Thread[]> {
    const data = await this.request<unknown>("/api/threads", {
      query: params
        ? {
            projectId: params.projectId,
            targetId: params.targetId,
            status: params.status,
            archived: params.archived,
            participant: params.participant,
            role: params.participantRole,
            captainId: params.captainId,
            isCaptain: params.isCaptain,
            automations: params.automations,
            automationId: params.automationId,
            q: params.q,
            limit: params.limit,
            offset: params.offset,
          }
        : undefined,
      signal,
    });
    return asArray<Thread>(data);
  },

  createThread(this: Ton618ApiTransport, input: CreateThreadInput): Promise<CreatedThread> {
    return this.request<CreatedThread>("/api/threads", {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  },

  /** Side threads of a thread (TON-163), newest activity first. */
  async listSideThreads(this: Ton618ApiTransport, threadId: string, signal?: AbortSignal): Promise<Thread[]> {
    const data = await this.request<unknown>(`/api/threads/${enc(threadId)}/side-threads`, { signal });
    return asArray<Thread>(data);
  },

  /** Open a side thread of `threadId`, optionally with its first message (TON-163). */
  createSideThread(this: Ton618ApiTransport, threadId: string, input: CreateSideThreadInput = {}): Promise<Thread> {
    return this.request<Thread>(`/api/threads/${enc(threadId)}/side-threads`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  },

  async getThread(
    this: Ton618ApiTransport,
    id: string,
    signal?: AbortSignal,
    opts?: GetThreadOptions,
  ): Promise<ThreadDetail> {
    const query: Record<string, string | number | boolean | undefined> = {};
    if (opts?.limitTurns !== undefined && opts.limitTurns > 0) {
      query.limitTurns = opts.limitTurns;
    }
    if (opts?.compactAttachments !== undefined) {
      query.compactAttachments = opts.compactAttachments ? "1" : "0";
    }
    if (opts?.includeTasks) {
      query.includeTasks = "1";
    }
    if (opts?.includeOpen) {
      query.includeOpen = "1";
    }
    if (opts?.shortOutput) {
      query.shortOutput = "1";
    }
    const detail = await this.request<ThreadDetail>(`/api/threads/${enc(id)}`, {
      signal,
      query,
    });
    resolveAttachmentDataUrls(this.baseUrl, detail.turns, detail.blocks);
    return detail;
  },

  /** All that a tool call printed. */
  async getToolOutput(this: Ton618ApiTransport, threadId: string, turnId: string, blockId: string, signal?: AbortSignal): Promise<unknown> {
    const path = `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/blocks/${enc(blockId)}/output`;
    return (await this.request<{ output?: unknown }>(path, { signal })).output;
  },

  async getThreadHistory(
    this: Ton618ApiTransport,
    id: string,
    params: GetThreadHistoryParams,
    signal?: AbortSignal,
  ): Promise<ThreadHistoryPage> {
    const query: Record<string, string | number | boolean | undefined> = {
      beforeTurnIndex: params.beforeTurnIndex,
      limit: params.limit,
    };
    if (params.compactAttachments !== undefined) {
      query.compactAttachments = params.compactAttachments ? "1" : "0";
    }
    if (params.shortOutput) {
      query.shortOutput = "1";
    }
    const page = await this.request<ThreadHistoryPage>(
      `/api/threads/${enc(id)}/history`,
      { signal, query },
    );
    resolveAttachmentDataUrls(this.baseUrl, page.turns, page.blocks);
    return page;
  },

  updateThread(this: Ton618ApiTransport, id: string, patch: UpdateThreadInput): Promise<Thread & UndeliveredMessages> {
    return this.request<Thread & UndeliveredMessages>(`/api/threads/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  /** The caller's personal read state (TON-170): unread=true is "Mark as unread". */
  setThreadUnread(this: Ton618ApiTransport, id: string, unread: boolean): Promise<{ id: string; unread: boolean }> {
    return this.request<{ id: string; unread: boolean }>(
      `/api/threads/${enc(id)}/${unread ? "unread" : "read"}`,
      { method: "POST" },
    );
  },

  /** Refused with `sandbox_has_work` while its cloud sandbox has work, unless `disks` names exactly what it answered with. */
  deleteThread(this: Ton618ApiTransport, id: string, options?: DeletionChoice): Promise<UndeliveredMessages | undefined> {
    return this.request<UndeliveredMessages | undefined>(`/api/threads/${enc(id)}`, {
      method: "DELETE",
      query: deletionQuery(options),
    });
  },

  getThreadGit(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<ThreadGitInfo> {
    return this.request<ThreadGitInfo>(`/api/threads/${enc(id)}/git`, {
      signal,
    });
  },

  getThreadPRs(
    this: Ton618ApiTransport,
    id: string,
    refresh = false,
    signal?: AbortSignal,
  ): Promise<ThreadPullRequestsResponse> {
    const qs = refresh ? "?refresh=1" : "";
    return this.request<ThreadPullRequestsResponse>(
      `/api/threads/${enc(id)}/prs${qs}`,
      { signal },
    );
  },

  listProjectPRs(
    this: Ton618ApiTransport,
    id: string,
    refresh = false,
    signal?: AbortSignal,
  ): Promise<ProjectPullRequestsResponse> {
    const qs = refresh ? "?refresh=1" : "";
    return this.request<ProjectPullRequestsResponse>(
      `/api/projects/${enc(id)}/prs${qs}`,
      { signal },
    );
  },

  setThreadWorktree(
    this: Ton618ApiTransport,
    id: string,
    input: SetThreadWorktreeInput,
  ): Promise<ThreadWorktreeResult> {
    return this.request<ThreadWorktreeResult>(
      `/api/threads/${enc(id)}/worktree`,
      { method: "POST", body: input },
    );
  },

  // Composer Attachment Uploads (streaming multipart upload via XHR with real progress + abort)
  uploadAttachment(
    this: Ton618ApiTransport,
    file: Blob,
    options: UploadAttachmentOptions = {},
  ): Promise<UploadedAttachmentResponse> {
    const { name, kind, mimeType, onProgress, signal, createXHR } = options;

    const makeAbortError = () => {
      const err = new Error("Attachment upload aborted");
      err.name = "AbortError";
      return err;
    };

    if (signal?.aborted) {
      return Promise.reject(makeAbortError());
    }

    const url = this.buildUrl("/api/attachments/upload");
    const form = new FormData();
    // Send lightweight metadata fields BEFORE `file` so the server's streaming MultipartReader
    // reads them before piping file bytes straight to blobstore.
    if (kind) form.append("kind", kind);
    const filename =
      name || (typeof File !== "undefined" && file instanceof File ? file.name : "") || "attachment";
    if (filename) form.append("name", filename);
    const resolvedMime = mimeType || file.type;
    if (resolvedMime) form.append("mimeType", resolvedMime);
    form.append("file", file, filename);

    const headers: Record<string, string> = {
      Accept: "application/json",
      "X-Requested-With": "XMLHttpRequest",
      ...this.defaultHeaders,
    };
    // Never set Content-Type manually for FormData — the browser generates the multipart boundary.
    delete headers["Content-Type"];
    delete headers["content-type"];

    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const csrfToken = getCsrfToken();
    if (csrfToken) headers["X-Ton618-CSRF"] = csrfToken;

    const resolveUploadedUrl = (res: UploadedAttachmentResponse): UploadedAttachmentResponse => {
      if (this.baseUrl && res.url && res.url.startsWith("/api/")) {
        return { ...res, url: `${this.baseUrl}${res.url}` };
      }
      return res;
    };

    const xhrFactory =
      createXHR ??
      (typeof XMLHttpRequest !== "undefined" ? () => new XMLHttpRequest() : undefined);

    if (xhrFactory) {
      return new Promise<UploadedAttachmentResponse>((resolve, reject) => {
        const xhr = xhrFactory();
        let settled = false;
        const startedAt = Date.now();

        const cleanup = () => {
          signal?.removeEventListener("abort", handleAbort);
        };
        const finishError = (err: Error, failure?: "aborted" | "network", status: number | null = null) => {
          if (settled) return;
          settled = true;
          cleanup();
          notifyApiRequestListeners({
            method: "POST",
            path: "/api/attachments/upload",
            status,
            failure,
            startedAt,
            durationMs: Date.now() - startedAt,
          });
          reject(err);
        };
        const handleAbort = () => {
          try {
            xhr.abort();
          } catch {
            // Ignore abort errors on already-closed XHR.
          }
          finishError(makeAbortError(), "aborted", null);
        };

        signal?.addEventListener("abort", handleAbort, { once: true });

        xhr.open("POST", url, true);
        try {
          xhr.withCredentials = true;
        } catch {
          // Ignore in non-browser/stubbed XHR implementations.
        }
        for (const [k, v] of Object.entries(headers)) {
          xhr.setRequestHeader(k, v);
        }

        if (xhr.upload) {
          xhr.upload.onprogress = (ev: ProgressEvent) => {
            if (ev.lengthComputable && ev.total > 0) {
              onProgress?.(Math.min(1, Math.max(0, ev.loaded / ev.total)));
            }
          };
        }

        xhr.onload = () => {
          if (settled) return;
          settled = true;
          cleanup();
          notifyApiRequestListeners({
            method: "POST",
            path: "/api/attachments/upload",
            status: xhr.status,
            startedAt,
            durationMs: Date.now() - startedAt,
          });
          const text = typeof xhr.responseText === "string" ? xhr.responseText : "";
          if (xhr.status >= 200 && xhr.status < 300) {
            try {
              const parsed = JSON.parse(text) as UploadedAttachmentResponse;
              onProgress?.(1);
              resolve(resolveUploadedUrl(parsed));
            } catch {
              reject(new Ton618ApiError("Invalid upload response from server", { status: xhr.status }));
            }
            return;
          }
          let code: string | undefined = xhr.status === 413 ? "payload_too_large" : undefined;
          let message =
            xhr.status === 413
              ? "File exceeds the 95 MB upload limit."
              : `Upload failed (${xhr.status})`;
          let details: unknown;
          try {
            if (text) {
              const parsed = JSON.parse(text) as Record<string, unknown>;
              details = parsed;
              if (typeof parsed.code === "string") code = parsed.code;
              if (typeof parsed.error === "string") message = parsed.error;
              else if (typeof parsed.message === "string") message = parsed.message;
            }
          } catch {
            // Non-JSON error body (e.g. raw Cloudflare 413/502 HTML page) — keep clean message & code.
          }
          reject(new Ton618ApiError(message, { status: xhr.status, code, details }));
        };

        xhr.onerror = () => {
          finishError(new Error("Upload failed — check your connection."), "network", null);
        };

        xhr.onabort = () => {
          finishError(makeAbortError(), "aborted", null);
        };

        xhr.send(form);
      });
    }

    // Fallback for non-browser runtimes without XMLHttpRequest (e.g. Bun/Node CLI).
    return (async () => {
      const response = await this.fetchImpl(url, {
        method: "POST",
        headers,
        body: form,
        signal,
      });
      if (!response.ok) {
        let code: string | undefined = response.status === 413 ? "payload_too_large" : undefined;
        let message =
          response.status === 413
            ? "File exceeds the 95 MB upload limit."
            : `Upload failed (${response.status})`;
        try {
          const text = await response.text();
          if (text) {
            const parsed = JSON.parse(text) as Record<string, unknown>;
            if (typeof parsed.code === "string") code = parsed.code;
            if (typeof parsed.error === "string") message = parsed.error;
            else if (typeof parsed.message === "string") message = parsed.message;
          }
        } catch {
          // Non-JSON error body (e.g. raw Cloudflare 413/502 HTML page) — keep clean message & code.
        }
        throw new Ton618ApiError(message, { status: response.status, code });
      }
      const parsed = (await response.json()) as UploadedAttachmentResponse;
      onProgress?.(1);
      return resolveUploadedUrl(parsed);
    })();
  },

  /** Delete an unattached draft upload when the user removes it before sending. */
  deleteUploadedAttachment(this: Ton618ApiTransport, blobId: string): Promise<void> {
    return this.request<void>(`/api/attachments/${enc(blobId)}`, {
      method: "DELETE",
    });
  },

  /** What a thread is doing now (`ton threads peek`); `idOrCode` may be a code like TH-12. */
  getThreadActivity(
    this: Ton618ApiTransport,
    idOrCode: string,
    signal?: AbortSignal,
  ): Promise<ThreadActivity> {
    return this.request<ThreadActivity>(
      `/api/threads/${enc(idOrCode)}/activity`,
      { signal },
    );
  },

  /** Threads related to `idOrCode` (captain, fellow crew, same/parent/child issues, same branch). */
  getRelatedThreads(
    this: Ton618ApiTransport,
    idOrCode: string,
    params?: { limit?: number },
    signal?: AbortSignal,
  ): Promise<RelatedThreads> {
    return this.request<RelatedThreads>(
      `/api/threads/${enc(idOrCode)}/related`,
      { query: { limit: params?.limit }, signal },
    );
  },

  // Context window usage
  getThreadContext(
    this: Ton618ApiTransport,
    threadId: string,
    signal?: AbortSignal,
  ): Promise<ThreadContextUsage> {
    return this.request<ThreadContextUsage>(
      `/api/threads/${enc(threadId)}/context`,
      { signal },
    );
  },

  // Background jobs (harness install)
  async listJobs(this: Ton618ApiTransport, signal?: AbortSignal): Promise<BackgroundJob[]> {
    const data = await this.request<unknown>("/api/jobs", { signal });
    return asArray<BackgroundJob>(data);
  },

  installHarness(this: Ton618ApiTransport, targetId: string, harness: HarnessId): Promise<BackgroundJob> {
    return this.request<BackgroundJob>(
      `/api/targets/${enc(targetId)}/harnesses/${enc(harness)}/install`,
      { method: "POST" },
    );
  },
};

export type ThreadClientMethods = StripThis<typeof threadClientMethods>;
