import type { UndeliveredMessages } from "../protocol/undelivered-messages";
import type {
  CreateWorkstreamInput,
  WorkstreamCard,
  WorkstreamDetail,
} from "../protocol/workstreams";
import type {
  BotFileContent,
  BotFilesResponse,
  BotPullRequestsResponse,
  BotStackResponse,
  BotSoul,
  CaptainCard,
  CreateCaptainInput,
  FleetSummary,
  UpdateCaptainInput,
} from "../protocol/fleet";
import type {
  Thread,
} from "../protocol/targets";
import type {
  BrowserCommand,
  BrowserHostStatus,
  BrowserTab,
  OpenBrowserTabInput,
} from "../protocol/browser";
import type { FirstMessage } from "../protocol/first-message";
import { deletionQuery, type DeletionChoice } from "./disks-in-use";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export const captainClientMethods = {
  // Workstreams (TON-228): team captains
  async listWorkstreams(this: Ton618ApiTransport, signal?: AbortSignal): Promise<WorkstreamCard[]> {
    const data = await this.request<unknown>("/api/workstreams", { signal });
    return asArray<WorkstreamCard>(data);
  },

  getWorkstream(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>(`/api/workstreams/${enc(id)}`, { signal });
  },

  createWorkstream(this: Ton618ApiTransport, input: CreateWorkstreamInput): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>("/api/workstreams", { method: "POST", body: input });
  },

  updateWorkstream(this: Ton618ApiTransport, id: string, patch: { goal?: string }): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>(`/api/workstreams/${enc(id)}`, { method: "PATCH", body: patch });
  },

  setWorkstreamMembers(this: Ton618ApiTransport, id: string, userIds: string[]): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>(`/api/workstreams/${enc(id)}/members`, {
      method: "PUT",
      body: { userIds },
    });
  },

  async leaveWorkstream(this: Ton618ApiTransport, id: string): Promise<void> {
    await this.request<unknown>(`/api/workstreams/${enc(id)}/members/me`, { method: "DELETE" });
  },

  /** Withdraw a queued workstream message (the sender's own; owners/admins any). */
  async withdrawQueuedMessage(this: Ton618ApiTransport, threadId: string, queuedId: string): Promise<void> {
    await this.request<unknown>(`/api/threads/${enc(threadId)}/queue/${enc(queuedId)}`, { method: "DELETE" });
  },

  /** Start the messages that wait behind the cut turn `turnId`. */
  async sendAfterCut(this: Ton618ApiTransport, threadId: string, turnId: string): Promise<void> {
    await this.request<unknown>(`/api/threads/${enc(threadId)}/queue/send-after-cut`, { method: "POST", body: { turnId } });
  },

  // Captains & fleet supervision
  async listCaptains(
    this: Ton618ApiTransport,
    signal?: AbortSignal,
    kind?: "connector" | "regular" | "workstream" | "all",
  ): Promise<CaptainCard[]> {
    const data = await this.request<unknown>("/api/captains", {
      query: kind ? { kind } : undefined,
      signal,
    });
    return asArray<CaptainCard>(data);
  },

  async listConnectorAgents(this: Ton618ApiTransport, signal?: AbortSignal): Promise<CaptainCard[]> {
    const data = await this.request<unknown>("/api/bots", {
      query: { kind: "connector" },
      signal,
    });
    return asArray<CaptainCard>(data);
  },

  createCaptain(this: Ton618ApiTransport, input: CreateCaptainInput): Promise<CaptainCard> {
    return this.request<CaptainCard>("/api/captains", {
      method: "POST",
      body: input,
    });
  },

  updateCaptain(this: Ton618ApiTransport, id: string, patch: UpdateCaptainInput): Promise<CaptainCard & UndeliveredMessages> {
    return this.request<CaptainCard & UndeliveredMessages>(`/api/captains/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  async listCaptainCrew(
    this: Ton618ApiTransport,
    captainId: string,
    includeArchived = false,
    signal?: AbortSignal,
    includeUsage = false,
  ): Promise<Thread[]> {
    const data = await this.request<unknown>(
      `/api/captains/${enc(captainId)}/crew`,
      {
        query: {
          archived: includeArchived ? "true" : undefined,
          usage: includeUsage ? "true" : undefined,
        },
        signal,
      },
    );
    return asArray<Thread>(data);
  },

  recruitCaptainCrew(this: Ton618ApiTransport, captainId: string, threadId: string): Promise<Thread> {
    return this.request<Thread>(`/api/captains/${enc(captainId)}/crew`, {
      method: "POST",
      body: { threadId },
    });
  },

  releaseCaptainCrew(this: Ton618ApiTransport, captainId: string, threadId: string): Promise<UndeliveredMessages | undefined> {
    return this.request<UndeliveredMessages | undefined>(
      `/api/captains/${enc(captainId)}/crew/${enc(threadId)}`,
      { method: "DELETE" },
    );
  },

  getFleetSummary(this: Ton618ApiTransport, signal?: AbortSignal): Promise<FleetSummary> {
    return this.request<FleetSummary>("/api/fleet/summary", { signal });
  },

  // Bots (Captains with a home folder; /api/bots aliases /api/captains)
  async listBots(this: Ton618ApiTransport, signal?: AbortSignal): Promise<CaptainCard[]> {
    const data = await this.request<unknown>("/api/bots", { signal });
    return asArray<CaptainCard>(data);
  },

  getBot(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<CaptainCard> {
    return this.request<CaptainCard>(`/api/bots/${enc(id)}`, { signal });
  },

  createBot(this: Ton618ApiTransport, input: CreateCaptainInput): Promise<CaptainCard & { firstMessage?: FirstMessage }> {
    return this.request<CaptainCard & { firstMessage?: FirstMessage }>("/api/bots", {
      method: "POST",
      body: input,
    });
  },

  updateBot(this: Ton618ApiTransport, id: string, patch: UpdateCaptainInput): Promise<CaptainCard & UndeliveredMessages> {
    return this.request<CaptainCard & UndeliveredMessages>(`/api/bots/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  /** Refused with `sandbox_has_work` while its cloud sandbox has work, unless `disks` names exactly what it answered with. */
  deleteBot(this: Ton618ApiTransport, botId: string, options?: DeletionChoice): Promise<UndeliveredMessages | undefined> {
    return this.request<UndeliveredMessages | undefined>(`/api/bots/${enc(botId)}`, {
      method: "DELETE",
      query: deletionQuery(options),
    });
  },

  getBotPRs(
    this: Ton618ApiTransport,
    botId: string,
    refresh = false,
    signal?: AbortSignal,
    /** Only what the server knows already, at once (`stale` when that is old or not everything). */
    known = false,
  ): Promise<BotPullRequestsResponse> {
    return this.request<BotPullRequestsResponse>(
      `/api/bots/${enc(botId)}/prs`,
      {
        query: { refresh: refresh ? "1" : undefined, known: known ? "1" : undefined },
        signal,
      },
    );
  },

  /** Stacked-diff layers of a bot's live crew (parent, ahead/behind, needs restack). */
  getBotStack(this: Ton618ApiTransport, botId: string, signal?: AbortSignal): Promise<BotStackResponse> {
    return this.request<BotStackResponse>(`/api/bots/${enc(botId)}/stack`, { signal });
  },

  listBotFiles(
    this: Ton618ApiTransport,
    botId: string,
    signal?: AbortSignal,
  ): Promise<BotFilesResponse> {
    return this.request<BotFilesResponse>(`/api/bots/${enc(botId)}/files`, {
      signal,
    });
  },

  getBotFile(
    this: Ton618ApiTransport,
    botId: string,
    path: string,
    signal?: AbortSignal,
  ): Promise<BotFileContent> {
    return this.request<BotFileContent>(`/api/bots/${enc(botId)}/file`, {
      query: { path },
      signal,
    });
  },

  /** Create or replace a file inside the bot's home folder. `by` is the editing thread id, if any. */
  saveBotFile(
    this: Ton618ApiTransport,
    botId: string,
    path: string,
    content: string,
    by?: string,
  ): Promise<BotFileContent> {
    return this.request<BotFileContent>(`/api/bots/${enc(botId)}/file`, {
      method: "PUT",
      body: { path, content, by },
    });
  },

  getBotSoul(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<BotSoul> {
    return this.request<BotSoul>(`/api/bots/${enc(id)}/soul`, { signal });
  },

  /** Replace SOUL.md. `by` is the thread making the edit ($TON618_THREAD_ID), if any. */
  setBotSoul(this: Ton618ApiTransport, id: string, soul: string, by?: string): Promise<BotSoul> {
    return this.request<BotSoul>(`/api/bots/${enc(id)}/soul`, {
      method: "PUT",
      body: { soul, by },
    });
  },

  // Desktop browser (runs in the ton618 desktop app; 503 browser_host_unavailable without it)
  getBrowserStatus(
    this: Ton618ApiTransport,
    threadId?: string,
    signal?: AbortSignal,
  ): Promise<BrowserHostStatus> {
    return this.request<BrowserHostStatus>("/api/browser/status", {
      query: { threadId },
      signal,
    });
  },

  async listBrowserTabs(
    this: Ton618ApiTransport,
    threadId?: string,
    signal?: AbortSignal,
  ): Promise<BrowserTab[]> {
    const data = await this.request<unknown>("/api/browser/tabs", {
      query: { threadId },
      signal,
    });
    return asArray<BrowserTab>(data);
  },

  openBrowserTab(this: Ton618ApiTransport, input: OpenBrowserTabInput): Promise<BrowserTab> {
    return this.request<BrowserTab>("/api/browser/tabs", {
      method: "POST",
      body: input,
    });
  },

  /** Run one command on a tab; the result shape depends on the command (see protocol/browser). */
  execBrowserCommand<T = unknown>(
    this: Ton618ApiTransport,
    tabId: string,
    command: BrowserCommand,
    args?: Record<string, unknown>,
    options?: { timeoutMs?: number; signal?: AbortSignal },
  ): Promise<T> {
    return this.request<T>(`/api/browser/tabs/${enc(tabId)}/exec`, {
      method: "POST",
      body: {
        command,
        ...(args ? { args } : {}),
        ...(options?.timeoutMs ? { timeoutMs: options.timeoutMs } : {}),
      },
      signal: options?.signal,
    });
  },

  closeBrowserTab(this: Ton618ApiTransport, tabId: string): Promise<void> {
    return this.request<void>(`/api/browser/tabs/${enc(tabId)}`, {
      method: "DELETE",
    });
  },
};

export type CaptainClientMethods = Omit<StripThis<typeof captainClientMethods>, "execBrowserCommand"> & {
  execBrowserCommand<T = unknown>(
    tabId: string,
    command: BrowserCommand,
    args?: Record<string, unknown>,
    options?: { timeoutMs?: number; signal?: AbortSignal },
  ): Promise<T>;
};
