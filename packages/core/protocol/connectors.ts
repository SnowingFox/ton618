/** Connectors route external conversations (Lark chats, GitHub issues/PRs) into a bot thread. */

import type { HarnessId } from "./blocks";
import type { CaptainAvatar } from "./fleet";
import type { Issue } from "./issues";
import type { Thread, ThreadStatus } from "./targets";

export type ConnectorKind = "lark" | "github";

/** Whether a connector serves a single personal captain ("bot") or all Workstreams in a workspace ("workstreams"). */
export type ConnectorScope = "bot" | "workstreams";

/** Runner state: `running` (connected/polling), `starting`, `error`, `disabled`, `stopped`. */
export type ConnectorStatus =
  | "running"
  | "starting"
  | "error"
  | "disabled"
  | "stopped";

export type LarkDomain = "feishu" | "lark";

export interface LarkConnectorConfig {
  appId: string;
  /** Write-only: never returned by the server. */
  appSecret?: string;
  /** True when a secret is stored. */
  appSecretSet?: boolean;
  domain: LarkDomain;
  /** Legacy "allowed without linking" list; always empty since TON-133 (everyone links). */
  allowedUsers?: string[];
  /** QR setup: open_id of the person who created the bot. */
  installerOpenId?: string;
  /** QR setup: the bot's name in Feishu/Lark. */
  botName?: string;
  /** How the connector was made: `qr` (Feishu bot setup) or `manual` (existing app). */
  createdVia?: "qr" | "manual" | string;
  /** Who may use the bot. Unset means linked workspace members, in DMs and groups. */
  access?: LarkAccessPolicy;
  /** Single Lark group chat id (oc_…) bound to a Workstream (TON-229). */
  boundGroupId?: string;
  /** Cached display name of the bound Lark group. */
  boundGroupName?: string;
}

/** One external group chat or channel that a connector's bot belongs to. */
export interface ChatGroup {
  chatId: string;
  name: string;
  avatarUrl?: string;
  description?: string;
  /** True when this group is already bound to a Workstream on this workspace bot (1:1 rule). */
  bound?: boolean;
  /** Set when the bound Workstream is accessible to the caller. */
  boundWorkstreamId?: string;
  boundWorkstreamName?: string;
}

/** Who may use a Lark bot: every linked workspace member, or only listed people and groups. */
export type LarkAccessMode = "members" | "allowlist";

/** A bot's access policy. The server checks every message against it. */
export interface LarkAccessPolicy {
  mode: LarkAccessMode;
  /** ton618 user ids (workspace members) allowed in `allowlist` mode. */
  people: string[];
  /** Lark chat ids (oc_…) whose members are allowed in `allowlist` mode. */
  groups: string[];
  /** Whether the bot answers @-mentions in group chats. Unset means yes. */
  groupChats?: boolean;
}

export interface GitHubConnectorConfig {
  /** `owner/repo` entries. */
  repos: string[];
  /** Word that summons the bot, default `@ton618`. */
  triggerWord: string;
  /** GitHub logins allowed to trigger the bot (defaults to the server's `gh` login). */
  allowedLogins: string[];
  pollIntervalSec?: number;
}

export interface Connector {
  id: string;
  workspaceId?: string;
  kind: ConnectorKind;
  scope?: ConnectorScope;
  name: string;
  /** Bot (Captain thread) id that receives the conversations (empty for workspace workstreams bot). */
  botId: string;
  botName?: string;
  enabled: boolean;
  status: ConnectorStatus | string;
  lastError?: string;
  /** Informational note while running (e.g. ignored senders). */
  notice?: string;
  /** When a person's message first reached the connector (RFC 3339); unset while waiting. */
  firstMessageAt?: string;
  /** Whether the caller may change, pause or disconnect it (workspace owners/admins, the captain's owner). */
  canManage?: boolean;
  /** Bound managed connector agent summary metadata (enriched by GET/POST/PATCH /api/connectors). */
  agentTitle?: string;
  agentAvatar?: CaptainAvatar;
  agentRunOn?: "cloud" | "target" | string;
  agentTargetName?: string;
  agentModelKey?: string;
  agentHarness?: HarnessId;
  agentStatus?: ThreadStatus;
  conversationCount?: number;
  lark?: LarkConnectorConfig;
  github?: GitHubConnectorConfig;
  createdAt: string;
  updatedAt: string;
}

export interface ExternalConversationMeta {
  where?: string;
  title?: string;
  url?: string;
  sender?: string;
  chatId?: string;
  chatType?: string;
  rootMessageId?: string;
  replyToMessageId?: string;
  /** Lark topic (thread) id of the latest message, when it is in a topic. */
  threadId?: string;
  /** Lark open_id of the latest sender (specific to the bot's app). */
  senderOpenId?: string;
  repo?: string;
  number?: number;
  isPullRequest?: boolean;
  lastMessageId?: string;
  lastMessageText?: string;
  lastMessageAt?: string;
}

export interface ExternalConversation {
  id: string;
  connectorId: string;
  connectorKind?: ConnectorKind;
  connectorName?: string;
  botId?: string;
  /** e.g. `lark:<chat_id>[:<root_msg_id>]` or `github:<owner>/<repo>#<n>`. */
  externalKey: string;
  threadId?: string;
  meta: ExternalConversationMeta;
  /** Person (DM) or chat (group) name. */
  displayName?: string;
  /** Cached person (DM) or group chat avatar URL. */
  avatarUrl?: string;
  /** No unread dot and no needs-you notice in the captain's main chat. */
  muted?: boolean;
  /** Messages are logged but the captain does not answer them. */
  paused?: boolean;
  readAt?: string;
  /** Where the conversation's earlier history lives (the captain's main thread, before TON-75). */
  legacyThreadId?: string;
  createdAt: string;
  updatedAt: string;
}

export type IntegrationConversationKind = "dm" | "group" | "topic";
export type IntegrationConversationStatus = "running" | "needs_you" | "idle" | "paused";

/** One line of an external conversation's log. */
export interface ConversationMessage {
  id: string;
  conversationId: string;
  direction: "in" | "out";
  /** external (a person in the chat) | bot (the captain) | owner (sent from ton618) | connector (a notice). */
  senderKind: "external" | "bot" | "owner" | "connector" | string;
  senderId?: string;
  senderName?: string;
  text: string;
  externalId?: string;
  createdAt: string;
}

/** One row of a captain's Integrations view. */
export interface IntegrationConversation extends ExternalConversation {
  kind: IntegrationConversationKind;
  name: string;
  status: IntegrationConversationStatus;
  unread: boolean;
  threadCode?: string;
  threadStatus?: ThreadStatus;
  lastMessage?: ConversationMessage;
  crewCount: number;
  activeCrewCount: number;
  workingThreadCount?: number;
  completedCrewCount?: number;
  issueCount: number;
  openIssueCount?: number;
  doneIssueCount?: number;
  issuesToday: number;
  crewThreadIds?: string[];
  issueCodes?: string[];
  /** DM: the ton618 account the sender linked, a hint next to their Lark name. */
  linkedUserName?: string;
  /** AppLink that opens the chat in Feishu/Lark. */
  openUrl?: string;
}

/** One integration's counts (the Overview line). */
export interface IntegrationProviderSummary {
  kind: ConnectorKind;
  label: string;
  botName?: string;
  connectorId: string;
  status: ConnectorStatus | string;
  dms: number;
  groups: number;
  active: number;
  workingThreads?: number;
  completedThreads?: number;
  needsYou: number;
  unread: number;
  openIssues?: number;
  doneIssues?: number;
  issuesToday: number;
  /** Name/avatar scopes the bot's app lacks; unset when names resolve. */
  missingScopes?: string[];
  /** Developer console page with `missingScopes` pre-selected. */
  scopesUrl?: string;
}

/** A running or needs-you thread tied to an integration conversation. */
export interface IntegrationActiveThread {
  id: string;
  code?: string;
  title: string;
  status: ThreadStatus;
  modelKey?: string;
  lastActivityAt?: string;
  conversationId: string;
  conversationName: string;
  conversationAvatarUrl?: string;
  conversationKind: IntegrationConversationKind;
  isIntegrationThread?: boolean;
}

/** `GET /api/bots/{id}/integrations`. */
export interface BotIntegrations {
  botId: string;
  providers: IntegrationProviderSummary[];
  conversations: IntegrationConversation[];
  activeThreads?: IntegrationActiveThread[];
  /** Crew threads the conversations started whose last turn completed, newest first. */
  finishedThreads?: IntegrationActiveThread[];
  /** The caller may mute or pause conversations (owners/admins and the captain's owner). */
  canManage?: boolean;
}

/** `GET /api/connectors/conversations/{id}/detail`. */
export interface IntegrationConversationDetail {
  conversation: IntegrationConversation;
  messages: ConversationMessage[];
  thread?: Thread;
  threadPreview?: string;
  crew: Thread[];
  issues: Issue[];
}

/** `PATCH /api/connectors/conversations/{id}`. */
export interface UpdateConversationInput {
  muted?: boolean;
  paused?: boolean;
  /** Mark everything up to now as read. */
  read?: boolean;
}

export interface ConnectorTestResult {
  ok: boolean;
  message: string;
  /** Lark: the bot's name as Feishu reports it. */
  botName?: string;
  /** Lark: true when the long connection is up right now. */
  longConnection?: boolean;
}

/** Body of `POST /api/connectors/lark/register`: start a QR setup of a new Feishu/Lark bot. */
export interface LarkRegistrationInput {
  region: LarkDomain;
  /** ton618 bot (Captain thread) that answers the new Feishu bot's messages (omit for scope="workstreams"). */
  botId?: string;
  scope?: ConnectorScope;
  /** Connector name; defaults to the bot name Feishu reports. */
  name?: string;
}

export type LarkRegistrationStatus = "pending" | "success" | "error";

/** Stable failure reasons of a QR setup session. */
export type LarkRegistrationReason =
  | "expired"
  | "access_denied"
  | "cancelled"
  | "protocol_error"
  | "bot_info_failed"
  | "create_failed";

/** A QR device-flow setup session (`/api/connectors/lark/register[/{id}]`). */
export interface LarkRegistrationSession {
  sessionId: string;
  status: LarkRegistrationStatus;
  reason?: LarkRegistrationReason | string;
  message?: string;
  /** Cloud of the scanning user's tenant (may switch from feishu to lark mid-flow). */
  region: LarkDomain;
  botId: string;
  scope?: ConnectorScope;
  /** Open this URL in Feishu (QR code) or a desktop browser to authorize. */
  qrUrl: string;
  /** RFC 3339. */
  expiresAt: string;
  /** Polling interval in seconds. */
  interval: number;
  appId?: string;
  botName?: string;
  installerOpenId?: string;
  /** Developer console page of the new app. */
  consoleUrl?: string;
  /** The connector created on success (secret masked). */
  connector?: Connector;
}

export interface ConnectorReplyResult {
  ok: boolean;
  conversationId: string;
  externalMessageId?: string;
  externalIds?: string[];
  url?: string;
  /** Names an agent's reply for a retry. */
  replyId?: string;
}

export interface CreateConnectorInput {
  kind: ConnectorKind;
  scope?: ConnectorScope;
  name?: string;
  botId?: string;
  enabled?: boolean;
  lark?: Partial<LarkConnectorConfig>;
  github?: Partial<GitHubConnectorConfig>;
}

/** PATCH body: every field optional; an empty `lark.appSecret` keeps the stored secret. */
export interface UpdateConnectorInput {
  name?: string;
  botId?: string;
  enabled?: boolean;
  lark?: Partial<LarkConnectorConfig>;
  github?: Partial<GitHubConnectorConfig>;
}

export interface ListExternalConversationsParams {
  connectorId?: string;
  botId?: string;
  limit?: number;
}

/** A file sent with a reply (Lark only): base64 data, or a data: URL. */
export interface ConnectorReplyFile {
  name: string;
  data: string;
}

/** A Lark user linked to a ton618 account on one connector. */
export interface ConnectorIdentity {
  id: string;
  /** Lark open_id (specific to this bot's app). */
  externalId: string;
  userId: string;
  userName: string;
  userEmail?: string;
  createdAt: string;
}

export type LarkBindStatus = "pending" | "used" | "expired" | "linked";

/**
 * `GET /api/connectors/lark/bind/{token}`: what the account binding page may show (TON-132).
 * A non-member gets only `status` and `member: false`; a member also the cloud, the expiry and
 * their open Feishu/Lark check; bot and workspace only once they linked through this link. The
 * held message and the sender's id never reach the browser.
 */
export interface LarkBindInfo {
  status: LarkBindStatus;
  /** Whether the signed-in user is a member of the bot's workspace (and so can link). */
  member: boolean;
  cloud?: "Feishu" | "Lark" | string;
  /** RFC 3339. */
  expiresAt?: string;
  verify?: LarkBindVerify;
  botId?: string;
  botName?: string;
  workspaceName?: string;
}

export type LarkBindVerifyStatus =
  | "pending"
  | "approved"
  | "linked"
  | "mismatch"
  | "linked_elsewhere"
  | "denied"
  | "expired"
  | "used"
  | "error";

/**
 * The Feishu/Lark check behind a binding link (TON-131): the member approves a sign-in for the
 * bot's app on `verifyUrl`, and the account Lark names must be the one the link was sent to.
 * Then ("approved") the member confirms linking that Lark account to their own ton618 account.
 * `POST …/bind/{token}/verify` starts it, `POST …/verify/{id}` polls it, `…/confirm` links.
 */
export interface LarkBindVerify {
  id: string;
  status: LarkBindVerifyStatus;
  verifyUrl?: string;
  userCode?: string;
  expiresAt?: string;
  intervalMs?: number;
  /** When approved: the Lark name that approved, and the ton618 account it would run as. */
  larkName?: string;
  account?: string;
  /** When linked. */
  delivered?: boolean;
  botId?: string;
  botName?: string;
  workspaceName?: string;
  message?: string;
}

/** A chat account linked to the signed-in user (Settings › Integrations › Lark / Feishu). */
export interface ConnectorLinkedAccount {
  id: string;
  connectorId: string;
  connectorName: string;
  botId: string;
  botName: string;
  cloud: "Feishu" | "Lark" | string;
  /** The person's Lark name when they linked. */
  externalName?: string;
  createdAt: string;
  /** On unlink notices: "chat" (/unlink) or "settings". */
  via?: "chat" | "settings" | string;
}

/** A downloaded image or file of an external conversation. */
export interface ConversationFile {
  name: string;
  mimeType: string;
  data: Uint8Array;
}
