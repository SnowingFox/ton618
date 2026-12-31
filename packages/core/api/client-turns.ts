import type {
  QueuedSendResponse,
} from "../protocol/workstreams";
import type {
  ApprovalDecision,
  EffortLevel,
  HarnessId,
  PlanDecision,
  QuestionAnswers,
} from "../protocol/blocks";
import type {
  BtwAnswer,
  BtwQuestionInput,
  RewindTurnInput,
  RewindTurnResult,
  SteerReceipt,
} from "../protocol/fleet";
import type {
  CheckoutWithout,
  PermissionMode,
  ThreadCheckoutStatus,
  TurnAttachment,
  TurnIntent,
  TurnReaction,
  TurnRecord,
  TurnReplyRef,
} from "../protocol/targets";
import type { ThreadChat } from "../protocol/thread-chat";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  toWireAttachments,
  resolveAttachmentDataUrls,
} from "./client-transport";

export interface SendTurnInput {
  message: string;
  attachments?: TurnAttachment[];
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  /** Sent as a command (TON-176); the message text stays what the harness reads. */
  intent?: TurnIntent;
  /** Earlier message in the same thread this turn replies to (TON-316). */
  replyTo?: TurnReplyRef;
}

/**
 * POST /threads/{id}/turns answered with 202 when a live turn on the thread accepted the
 * message as a steer (e.g. Claude waiting on background subagents) instead of starting a turn.
 */
export interface SteeredTurnResponse extends SteerReceipt {
  steered: true;
}

/** Either the newly started turn, or a steer receipt when the message joined a live turn. */
export type SendTurnResult = TurnRecord | SteeredTurnResponse | QueuedSendResponse;

/**
 * The running turn doesn't take the message (TON-228, TON-381): it waits on the server, visible to
 * everyone in the thread, and is sent when that turn ends.
 */
export function isQueuedSendResponse(res: SendTurnResult | SteerReceipt | undefined): res is QueuedSendResponse {
  return Boolean(res && (res as QueuedSendResponse).queued && typeof (res as QueuedSendResponse).queued.id === "string");
}

/** Body of POST /api/threads/{id}/messages (agent-to-thread message). */
export interface TellThreadInput {
  message: string;
  /** From crew to its own captain: the whole job is finished, so the captain's owner hears about it (TON-357). */
  done?: boolean;
  /** One-way: it never starts a turn, the thread reads it with its next one (TON-471). Text only. */
  noReply?: boolean;
  /** Urgent: an idle captain gets it at once instead of together with other messages. */
  now?: boolean;
  attachments?: TurnAttachment[];
  /** Files of the sender's captain's Drive, by path (TON-428). */
  drive?: string[];
  /** Messages to hand over in full: a ref of `getThreadChat`, or `<thread>:<ref>` (TON-428). */
  quotes?: string[];
}

export function isSteeredTurnResponse(
  res: SendTurnResult | undefined,
): res is SteeredTurnResponse {
  return Boolean(res && (res as SteeredTurnResponse).steered === true);
}

export interface EditTurnInput {
  message: string;
  attachments?: TurnAttachment[];
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  /** Keeps an edited command a command (TON-176). */
  intent?: TurnIntent;
  /** Earlier message in the same thread this turn replies to (TON-316). */
  replyTo?: TurnReplyRef;
}

/** Without it a page asks by itself: the thread's settings, and a turn in which the agent has worked stays (409 `turn_has_more`). */
export interface RetryTurnInput extends Pick<EditTurnInput, "harness" | "modelKey" | "routeId" | "effort" | "fastMode"> {
  /** A person has clicked Retry: what the agent did in the turn goes. */
  dropWork: true;
}

export interface DecidePlanInput {
  decision: PlanDecision;
  markdown?: string;
  feedback?: string;
  permissionMode?: PermissionMode;
}

export interface AnswerQuestionInput {
  answers?: QuestionAnswers;
  skipped?: boolean;
}

export type { TurnReaction };

export interface TurnReactionsResponse {
  reactions: TurnReaction[]; viewerEmoji?: string; viewerEmojis?: string[];
}

export const turnClientMethods = {
  // Turns & Thread Controls
  /** Start a turn, or steer the live one when the thread already has a running turn. */
  async sendTurn(this: Ton618ApiTransport, threadId: string, input: SendTurnInput): Promise<SendTurnResult> {
    const res = await this.request<SendTurnResult>(`/api/threads/${enc(threadId)}/turns`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
    if (!isSteeredTurnResponse(res) && !isQueuedSendResponse(res)) {
      resolveAttachmentDataUrls(this.baseUrl, [res], undefined);
    }
    return res;
  },

  listTurnReactions(this: Ton618ApiTransport, threadId: string, turnId: string, signal?: AbortSignal): Promise<TurnReactionsResponse> {
    return this.request<TurnReactionsResponse>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/reactions`,
      { signal },
    );
  },

  setTurnReaction(
    this: Ton618ApiTransport,
    threadId: string,
    turnId: string,
    emoji: string | null,
    opts?: { messageKey?: string; toggle?: boolean },
  ): Promise<TurnReactionsResponse> {
    return this.request<TurnReactionsResponse>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/reactions`,
      { method: "PUT", body: { emoji: emoji ?? "", messageKey: opts?.messageKey, toggle: opts?.toggle } },
    );
  },

  /** Marks the captain's own running turn as one its owner should read, whoever opened it (TON-357). */
  markTurnForOwner(this: Ton618ApiTransport, captainId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(captainId)}/for-owner`, { method: "POST" });
  },

  /** A captain's reply to one of its crew, resolved with the caller's crew access (TON-349). */

  /** The bytes of an attachment stored on a thread. */
  async fetchThreadAttachment(this: Ton618ApiTransport, threadId: string, attachmentId: string): Promise<Uint8Array> {
    const token = this.getAuthToken?.();
    const response = await this.fetchImpl(this.buildUrl(`/api/threads/${enc(threadId)}/attachments/${enc(attachmentId)}`), {
      headers: { ...this.defaultHeaders, ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      credentials: "include",
    });
    if (!response.ok) throw new Error(`Failed to read attachment (${response.status})`);
    return new Uint8Array(await response.arrayBuffer());
  },

  /** The conversation of a thread, every message in full, without the work between (TON-428). */
  getThreadChat(
    this: Ton618ApiTransport,
    threadId: string,
    query: { turns?: number; before?: number; turn?: string; from?: string; ref?: string; preview?: boolean } = {},
    signal?: AbortSignal,
  ): Promise<ThreadChat> {
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) if (v) q.set(k, String(v));
    return this.request<ThreadChat>(`/api/threads/${enc(threadId)}/chat${q.size ? `?${q}` : ""}`, { signal });
  },

  /**
   * Message another thread as the calling agent thread (not the owner): steers its live turn,
   * or starts a turn when it is idle. Only agent threads may call this (400 `no_sender` otherwise).
   */
  tellThread(this: Ton618ApiTransport, threadId: string, input: TellThreadInput): Promise<SendTurnResult> {
    return this.request<SendTurnResult>(`/api/threads/${enc(threadId)}/messages`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  },

  async editTurn(
    this: Ton618ApiTransport,
    threadId: string,
    turnId: string,
    input: EditTurnInput,
  ): Promise<TurnRecord> {
    const res = await this.request<TurnRecord>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/edit`,
      {
        method: "POST",
        body: input.attachments
          ? { ...input, attachments: toWireAttachments(input.attachments) }
          : input,
      },
    );
    resolveAttachmentDataUrls(this.baseUrl, [res], undefined);
    return res;
  },

  /**
   * Runs a failed turn again in its place, with all messages that were added to it (TON-551), only while it is the thread's
   * last: 409 `not_last_turn` otherwise, and nothing is changed. An edit takes away whatever came after the turn, so nothing
   * may send one by itself (TON-535).
   */
  retryLastTurn(this: Ton618ApiTransport, threadId: string, turnId: string, input?: RetryTurnInput): Promise<TurnRecord> {
    return this.request<TurnRecord>(`/api/threads/${enc(threadId)}/turns/${enc(turnId)}/retry`, { method: "POST", ...(input ? { body: input } : {}) });
  },

  cancelTurn(this: Ton618ApiTransport, threadId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(threadId)}/cancel`, {
      method: "POST",
    });
  },

  /** Re-run a thread whose project checkout failed. `without`: the person starts it without what is missing (TON-372). */
  retryCheckout(this: Ton618ApiTransport, threadId: string, without?: CheckoutWithout): Promise<TurnRecord | undefined> {
    return this.request<TurnRecord | undefined>(
      `/api/threads/${enc(threadId)}/checkout/retry`,
      { method: "POST", ...(without ? { body: { without } } : {}) },
    );
  },

  /** The next turn of a cloud thread that was started without its project's code gets it (TON-545). */
  getThreadCode(this: Ton618ApiTransport, threadId: string): Promise<{ checkoutStatus?: ThreadCheckoutStatus | null }> {
    return this.request(`/api/threads/${enc(threadId)}/checkout/code`, { method: "POST" });
  },

  /**
   * Steer the running turn; resolves with a receipt (older servers return nothing), or with the
   * queued message when that turn takes none.
   */
  steerTurn(
    this: Ton618ApiTransport,
    threadId: string,
    text: string,
    attachments?: TurnAttachment[],
    intent?: TurnIntent,
    replyTo?: TurnReplyRef,
  ): Promise<SteerReceipt | QueuedSendResponse | undefined> {
    return this.request<SteerReceipt | QueuedSendResponse | undefined>(
      `/api/threads/${enc(threadId)}/steer`,
      {
        method: "POST",
        body: {
          text,
          ...(attachments?.length ? { attachments: toWireAttachments(attachments) } : {}),
          ...(intent ? { intent } : {}),
          ...(replyTo ? { replyTo } : {}),
        },
      },
    );
  },

  /** Withdraw a queued steer message before the harness consumes it (used for edit/remove). */
  cancelSteer(this: Ton618ApiTransport, threadId: string, steerId: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/steers/${enc(steerId)}`,
      { method: "DELETE" },
    );
  },

  /** Rewind the conversation to just before `turnId`. */
  rewindTurn(
    this: Ton618ApiTransport,
    threadId: string,
    turnId: string,
    input: RewindTurnInput = {},
  ): Promise<RewindTurnResult> {
    return this.request<RewindTurnResult>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/rewind`,
      { method: "POST", body: input },
    );
  },

  /** Take back a message that was stopped before the agent read it. It works once; 409 when an agent has it. */
  takeBackMessage(this: Ton618ApiTransport, threadId: string, turnId: string): Promise<RewindTurnResult> {
    return this.request<RewindTurnResult>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/take-back`,
      { method: "POST" },
    );
  },

  /** Ask a side-chat question without affecting the main conversation (server `/btw` endpoint). */
  askBtw(this: Ton618ApiTransport, threadId: string, input: BtwQuestionInput): Promise<BtwAnswer> {
    return this.request<BtwAnswer>(`/api/threads/${enc(threadId)}/btw`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  },

  compactThread(this: Ton618ApiTransport, threadId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(threadId)}/compact`, {
      method: "POST",
    });
  },

  // Plans, Approvals & Questions
  decidePlan(
    this: Ton618ApiTransport,
    threadId: string,
    planId: string,
    input: DecidePlanInput,
  ): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/plans/${enc(planId)}/decide`,
      {
        method: "POST",
        body: input,
      },
    );
  },

  decideApproval(
    this: Ton618ApiTransport,
    threadId: string,
    approvalId: string,
    decision: ApprovalDecision,
  ): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/approvals/${enc(approvalId)}/decide`,
      {
        method: "POST",
        body: { decision },
      },
    );
  },

  answerQuestion(
    this: Ton618ApiTransport,
    threadId: string,
    questionId: string,
    input: AnswerQuestionInput,
  ): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/questions/${enc(questionId)}/answer`,
      {
        method: "POST",
        body: input,
      },
    );
  },

  stopTask(this: Ton618ApiTransport, threadId: string, taskId: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/tasks/${enc(taskId)}/stop`,
      {
        method: "POST",
      },
    );
  },

  resumeTask(this: Ton618ApiTransport, threadId: string, taskId: string, message?: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/tasks/${enc(taskId)}/resume`,
      {
        method: "POST",
        body: message ? { message } : {},
      },
    );
  },
};

export type TurnClientMethods = StripThis<typeof turnClientMethods>;
