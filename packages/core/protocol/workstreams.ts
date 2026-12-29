import type { IssueAsk, IssuePriority, IssueStatus } from "./issues";
import type { CaptainCard } from "./fleet";
import type { FirstMessage } from "./first-message";
import type { WorkPause } from "./billing-limits";
import type { MessageSource, TurnAttachment, TurnIntent, TurnReplyRef } from "./targets";

/**
 * Workstreams (TON-228) and Managed Connector Agents (TON-605):
 * - `""`: regular sidebar Captain
 * - `"workstream"`: team captain (Workstream)
 * - `"connector"`: managed connector agent decoupled from regular sidebar Captains
 */
export type CaptainKind = "" | "workstream" | "connector";

/** How a captain's conversation is drawn: transcript (default) or chat (workstreams). */
export type ChatLayout = "" | "chat";

export interface WorkstreamConfig {
  /** What the workstream is for; also the creator's first message. */
  goal?: string;
  /** The template it was created from ("custom" for now). */
  template?: string;
  /** Selected runtime for new workstreams. Empty keeps legacy Cloud behavior. */
  runOn?: "cloud" | "target";
}

export type ReactionActorKind = "user" | "bot";

/** A persisted emoji reaction on one message bubble of a turn (TON-232, TON-242, TON-317). */
export interface TurnReaction {
  turnId: string;
  threadId: string;
  messageKey: string;
  actorKind?: ReactionActorKind;
  userId?: string;
  botId?: string;
  userName?: string;
  emoji: string;
  createdAt: string;
  updatedAt: string;
}

/** A message that starts its turn later: after another member's turn, or after an update. */
export interface QueuedMessage {
  id: string;
  threadId: string;
  senderUserId: string;
  message: string;
  attachments?: TurnAttachment[];
  source?: MessageSource;
  intent?: TurnIntent;
  replyTo?: TurnReplyRef;
  createdAt: string;
  /** It asks for a plan, and is one when its turn starts (TON-535). */
  planMode?: boolean;
  /** It waits because an operator holds new turns while an update is installed (TON-386). */
  held?: boolean;
  /** It waits for credits or a spending cap, and starts by itself once there is room (TON-621). */
  paused?: WorkPause;
  /** Why it could not start afterwards. It stays until its sender withdraws it. */
  startError?: string;
  /**
   * The turn it waited behind when a server stop or crash cut that turn, and nobody knows whether its
   * agent has ended (TON-374). It starts when a person sends it.
   */
  afterCut?: string;
  /** Only in the answer to a sent message: it waits for other messages to a captain, or for the thread's next turn (TON-471). */
  waits?: "window" | "next_turn";
}

export interface WorkstreamMember {
  userId: string;
  name: string;
  email?: string;
  avatarUrl?: string;
  /** The workstream's creator. */
  owner?: boolean;
  /** When they last sent it a message (RFC 3339). */
  lastMessageAt?: string;
}

export interface WorkstreamTrackingIssue {
  id: string;
  code: string;
  status: IssueStatus;
  priority: IssuePriority;
  subIssueCounts?: { done: number; total: number };
  assigneeUserId?: string;
  creatorUserId?: string;
  activeAsk?: IssueAsk;
  needsYou?: boolean;
  prCount?: number;
  updatedAt: string;
}

export interface WorkstreamCard extends CaptainCard {
  issue?: WorkstreamTrackingIssue;
  /** Open Outcomes, including those on legacy Workstreams without an issue. */
  outcomesCount?: number;
  members: WorkstreamMember[];
  chat?: WorkstreamChatBinding;
}

/** The one chat group bound to a workstream (TON-229 fills it). */
export interface WorkstreamChatBinding {
  /** This server can bind a chat group. */
  available: boolean;
  provider?: "lark" | "slack" | string;
  name?: string;
  connectorId?: string;
  externalChatId?: string;
  botName?: string;
  status?: string;
}

export interface PutWorkstreamChatBindingInput {
  connectorId?: string;
  externalChatId: string;
  externalChatName?: string;
}

export interface WorkstreamDetail extends WorkstreamCard {
  goal?: string;
  /** The caller may invite and remove members (owner, workspace owners/admins). */
  canManageMembers?: boolean;
  /** Cloud is on, when the workstream is configured for Cloud. */
  cloudAvailable: boolean;
  /** Create only: the goal's first turn couldn't start (the workstream exists; fix and resend). */
  startError?: string;
  /** Create only: what became of the goal as its first message. */
  firstMessage?: FirstMessage;
}

export interface CreateWorkstreamInput {
  name: string;
  avatar?: import("./fleet").CaptainAvatar;
  goal?: string;
  template?: "custom";
  memberUserIds?: string[];
  projectId?: string;
  harness?: import("./blocks").HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: string;
  /** The crew's model; omitted = the same as the orchestrator. */
  agentModel?: {
    harness?: import("./blocks").HarnessId;
    modelKey?: string;
    routeId?: string;
    effort?: string;
  };
  targetId?: string;
  machineId?: string;
  runOn?: "cloud" | "target";
  /** Bring local work into the cloud, as for a thread (TON-372). */
  carryLocal?: boolean;
  localWorkSource?: string;
}

/** A send to a workstream while another member's turn runs: it waits (202 `{queued}`). */
export interface QueuedSendResponse {
  queued: QueuedMessage;
}

export function isWorkstream(thread: { isCaptain?: boolean; captainKind?: string } | null | undefined): boolean {
  return Boolean(thread?.isCaptain && thread.captainKind === "workstream");
}

export function isConnectorAgent(thread: { isCaptain?: boolean; captainKind?: string } | null | undefined): boolean {
  return Boolean(thread?.isCaptain && thread.captainKind === "connector");
}

/** Matches server `protocol.UsesChatLayout`: every captain (personal & workstream) uses chat layout. */
export function usesChatLayout(
  thread:
    | { isCaptain?: boolean; captainKind?: string; botConfig?: { chatLayout?: string } }
    | null
    | undefined,
): boolean {
  return Boolean(thread?.isCaptain);
}

/** Error codes of the workstream rules. */
export const WORKSTREAM_CLOUD_ONLY = "workstream_cloud_only";

