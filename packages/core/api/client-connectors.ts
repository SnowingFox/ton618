import type {
  PutWorkstreamChatBindingInput,
  WorkstreamChatBinding,
} from "../protocol/workstreams";
import type {
  ChatGroup,
  Connector,
  ConnectorIdentity,
  ConnectorReplyFile,
  ConnectorReplyResult,
  ConversationFile,
  LarkBindInfo,
  LarkBindVerify,
  ConnectorLinkedAccount,
  ConnectorTestResult,
  CreateConnectorInput,
  ExternalConversation,
  BotIntegrations,
  IntegrationConversationDetail,
  UpdateConversationInput,
  LarkRegistrationInput,
  LarkRegistrationSession,
  ListExternalConversationsParams,
  UpdateConnectorInput,
} from "../protocol/connectors";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export const connectorClientMethods = {
  // Connectors (Lark, GitHub) routing external conversations into bots
  async listConnectors(this: Ton618ApiTransport, signal?: AbortSignal): Promise<Connector[]> {
    const data = await this.request<unknown>("/api/connectors", { signal });
    return asArray<Connector>(data);
  },

  getConnector(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<Connector> {
    return this.request<Connector>(`/api/connectors/${enc(id)}`, { signal });
  },

  createConnector(this: Ton618ApiTransport, input: CreateConnectorInput): Promise<Connector> {
    return this.request<Connector>("/api/connectors", {
      method: "POST",
      body: input,
    });
  },

  updateConnector(this: Ton618ApiTransport, id: string, patch: UpdateConnectorInput): Promise<Connector> {
    return this.request<Connector>(`/api/connectors/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  deleteConnector(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/connectors/${enc(id)}`, {
      method: "DELETE",
    });
  },

  testConnector(this: Ton618ApiTransport, id: string): Promise<ConnectorTestResult> {
    return this.request<ConnectorTestResult>(
      `/api/connectors/${enc(id)}/test`,
      { method: "POST" },
    );
  },

  /** Start a QR (device-flow) setup of a new Feishu/Lark bot routed to `input.botId`. */
  beginLarkRegistration(
    this: Ton618ApiTransport,
    input: LarkRegistrationInput,
  ): Promise<LarkRegistrationSession> {
    return this.request<LarkRegistrationSession>("/api/connectors/lark/register", {
      method: "POST",
      body: input,
    });
  },

  /** Poll a QR setup session (404 once it is unknown, cancelled or someone else's). */
  getLarkRegistration(
    this: Ton618ApiTransport,
    sessionId: string,
    signal?: AbortSignal,
  ): Promise<LarkRegistrationSession> {
    return this.request<LarkRegistrationSession>(
      `/api/connectors/lark/register/${enc(sessionId)}`,
      { signal },
    );
  },

  /** Stop polling a QR setup session. */
  cancelLarkRegistration(this: Ton618ApiTransport, sessionId: string): Promise<void> {
    return this.request<void>(
      `/api/connectors/lark/register/${enc(sessionId)}`,
      { method: "DELETE" },
    );
  },

  async listExternalConversations(
    this: Ton618ApiTransport,
    params: ListExternalConversationsParams = {},
    signal?: AbortSignal,
  ): Promise<ExternalConversation[]> {
    const data = await this.request<unknown>("/api/connectors/conversations", {
      query: {
        connectorId: params.connectorId,
        botId: params.botId,
        limit: params.limit,
      },
      signal,
    });
    return asArray<ExternalConversation>(data);
  },

  /**
   * Send a reply into an external conversation (Lark chat, GitHub issue/PR) through its
   * connector. `files` (Lark only) go out as inline images or file messages.
   */
  replyExternalConversation(
    this: Ton618ApiTransport,
    conversationId: string,
    text: string,
    files?: ConnectorReplyFile[],
  ): Promise<ConnectorReplyResult> {
    return this.request<ConnectorReplyResult>(
      `/api/connectors/conversations/${enc(conversationId)}/reply`,
      { method: "POST", body: files && files.length > 0 ? { text, files } : { text } },
    );
  },

  /** Send what is missing of a stored reply (`replyId`); nothing goes out when it is complete. */
  retryExternalConversationReply(
    this: Ton618ApiTransport,
    conversationId: string,
    replyId: string,
  ): Promise<ConnectorReplyResult> {
    return this.request<ConnectorReplyResult>(
      `/api/connectors/conversations/${enc(conversationId)}/reply`,
      { method: "POST", body: { retry: replyId } },
    );
  },

  /** A captain's integration conversations (Lark DMs, groups, topics) with per-provider counts. */
  getBotIntegrations(this: Ton618ApiTransport, botId: string, signal?: AbortSignal): Promise<BotIntegrations> {
    return this.request<BotIntegrations>(`/api/bots/${enc(botId)}/integrations`, { signal });
  },

  /** One integration conversation: its message log, thread, crew threads and issues. */
  getConversationDetail(
    this: Ton618ApiTransport,
    conversationId: string,
    signal?: AbortSignal,
  ): Promise<IntegrationConversationDetail> {
    return this.request<IntegrationConversationDetail>(
      `/api/connectors/conversations/${enc(conversationId)}/detail`,
      { signal },
    );
  },

  /** Mute, pause or mark an integration conversation read. */
  updateConversation(
    this: Ton618ApiTransport,
    conversationId: string,
    patch: UpdateConversationInput,
  ): Promise<ExternalConversation> {
    return this.request<ExternalConversation>(
      `/api/connectors/conversations/${enc(conversationId)}`,
      { method: "PATCH", body: patch },
    );
  },

  /** Download an image or file a Lark user sent (`key` is its image_key / file_key). */
  async getConversationFile(
    this: Ton618ApiTransport,
    conversationId: string,
    key: string,
    messageId?: string,
  ): Promise<ConversationFile> {
    const qs = messageId ? `?messageId=${enc(messageId)}` : "";
    const res = await this.requestRaw(
      `/api/connectors/conversations/${enc(conversationId)}/files/${enc(key)}${qs}`,
    );
    const rawName = res.headers.get("X-File-Name") ?? key;
    let name = rawName;
    try {
      name = decodeURIComponent(rawName);
    } catch {
      // keep the raw header value
    }
    return {
      name,
      mimeType: res.headers.get("Content-Type") ?? "application/octet-stream",
      data: new Uint8Array(await res.arrayBuffer()),
    };
  },

  /** Lark users linked to ton618 accounts on a connector. */
  async listConnectorIdentities(this: Ton618ApiTransport, connectorId: string, signal?: AbortSignal): Promise<ConnectorIdentity[]> {
    const data = await this.request<unknown>(`/api/connectors/${enc(connectorId)}/identities`, { signal });
    return asArray<ConnectorIdentity>(data);
  },

  /** External group chats / channels a connector's bot belongs to (for Workstream group binding). */
  async listConnectorGroups(this: Ton618ApiTransport, connectorId: string, signal?: AbortSignal): Promise<ChatGroup[]> {
    const data = await this.request<unknown>(`/api/connectors/${enc(connectorId)}/groups`, { signal });
    return asArray<ChatGroup>(data);
  },

  /** Gets the single external chat group bound to a Workstream. */
  getWorkstreamChatBinding(this: Ton618ApiTransport, workstreamId: string, signal?: AbortSignal): Promise<WorkstreamChatBinding> {
    return this.request<WorkstreamChatBinding>(`/api/workstreams/${enc(workstreamId)}/chat-binding`, { signal });
  },

  /** Binds a Workstream to one external chat group (Lark oc_…). */
  putWorkstreamChatBinding(
    this: Ton618ApiTransport,
    workstreamId: string,
    input: PutWorkstreamChatBindingInput,
  ): Promise<WorkstreamChatBinding> {
    return this.request<WorkstreamChatBinding>(`/api/workstreams/${enc(workstreamId)}/chat-binding`, {
      method: "PUT",
      body: input,
    });
  },

  /** Unbinds a Workstream's external chat group. */
  deleteWorkstreamChatBinding(this: Ton618ApiTransport, workstreamId: string): Promise<void> {
    return this.request<void>(`/api/workstreams/${enc(workstreamId)}/chat-binding`, {
      method: "DELETE",
    });
  },

  unlinkConnectorIdentity(this: Ton618ApiTransport, connectorId: string, identityId: string): Promise<void> {
    return this.request<void>(
      `/api/connectors/${enc(connectorId)}/identities/${enc(identityId)}`,
      { method: "DELETE" },
    );
  },

  /** The account binding link a Lark user got from a bot. */
  getLarkBind(this: Ton618ApiTransport, token: string, signal?: AbortSignal): Promise<LarkBindInfo> {
    return this.request<LarkBindInfo>(`/api/connectors/lark/bind/${enc(token)}`, { signal });
  },

  /** Start (or resume) the Feishu/Lark check of a binding link. */
  startLarkBindVerify(this: Ton618ApiTransport, token: string): Promise<LarkBindVerify> {
    return this.request<LarkBindVerify>(`/api/connectors/lark/bind/${enc(token)}/verify`, { method: "POST" });
  },

  /** Poll the check; it links once Feishu/Lark confirms the account the link was sent to. */
  pollLarkBindVerify(this: Ton618ApiTransport, token: string, id: string): Promise<LarkBindVerify> {
    return this.request<LarkBindVerify>(`/api/connectors/lark/bind/${enc(token)}/verify/${enc(id)}`, {
      method: "POST",
    });
  },

  /** Link the Lark account the check approved to the signed-in user. */
  confirmLarkBindVerify(this: Ton618ApiTransport, token: string, id: string): Promise<LarkBindVerify> {
    return this.request<LarkBindVerify>(`/api/connectors/lark/bind/${enc(token)}/verify/${enc(id)}/confirm`, {
      method: "POST",
    });
  },

  /** Chat accounts linked to the signed-in user in the current workspace. */
  async listMyLinkedAccounts(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ConnectorLinkedAccount[]> {
    const data = await this.request<unknown>("/api/connectors/lark/linked-accounts", { signal });
    return asArray<ConnectorLinkedAccount>(data);
  },

  unlinkMyLinkedAccount(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/connectors/lark/linked-accounts/${enc(id)}`, { method: "DELETE" });
  },
};

export type ConnectorClientMethods = StripThis<typeof connectorClientMethods>;
