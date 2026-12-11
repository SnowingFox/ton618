/** Connectors route external conversations (Lark chats, GitHub issues/PRs) into a bot thread. */

export type ConnectorKind = "lark" | "github";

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
  /** open_id (ou_…), union_id, user_id or email of people allowed to talk to the bot. */
  allowedUsers: string[];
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
  name: string;
  /** Bot (Captain thread) id that receives the conversations. */
  botId: string;
  botName?: string;
  enabled: boolean;
  status: ConnectorStatus | string;
  lastError?: string;
  /** Informational note while running (e.g. ignored senders). */
  notice?: string;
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
  createdAt: string;
  updatedAt: string;
}

export interface ConnectorTestResult {
  ok: boolean;
  message: string;
}

export interface ConnectorReplyResult {
  ok: boolean;
  conversationId: string;
  externalMessageId?: string;
  externalIds?: string[];
  url?: string;
}

export interface CreateConnectorInput {
  kind: ConnectorKind;
  name?: string;
  botId: string;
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
