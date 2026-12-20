import type {
  Connector,
  LarkAccessPolicy,
  LarkDomain,
  LarkRegistrationSession,
} from "@ton618/core";

/** Feishu/Lark scopes the connector needs (manual setup lists them; QR setup pre-fills them). */
export const LARK_REQUIRED_SCOPES = [
  "im:message.p2p_msg:readonly",
  "im:message.group_at_msg:readonly",
  "im:message:readonly",
  "im:message:send_as_bot",
  "im:resource",
  "im:message.reactions:write_only",
  "contact:user.base:readonly",
  "contact:user.basic_profile:readonly",
  "im:chat:readonly",
] as const;

/** Scopes for people's and groups' names and avatars (added in TON-90; older bots lack them). */
export const LARK_PROFILE_SCOPES = [
  "contact:user.base:readonly",
  "contact:user.basic_profile:readonly",
  "im:chat:readonly",
] as const;

/** Developer-console page that pre-selects `scopes` for the app; the owner confirms and publishes. */
export function larkScopeGrantUrl(
  region: LarkDomain | string | undefined,
  appId: string,
  scopes: readonly string[] = LARK_PROFILE_SCOPES,
): string {
  return `${larkConsoleUrl(region, appId)}/auth?q=${scopes.join(",")}&op_from=openapi&token_type=tenant`;
}

/**
 * Only captains (bots) can be connected to Lark: one Feishu/Lark bot binds to one captain, the
 * way an external chat bot binds to one agent. Plain threads, crew threads and subagents never
 * show the Messaging card, and the server refuses to bind them (422 not_a_captain).
 *
 * `thread` is the page's thread (may be a crew thread opened on a bot route), `isCaptainCard`
 * is whether the captains list has this id. Returns "loading" while neither is known, so the
 * Setup tab can keep the card's footprint instead of popping it in.
 */
export function larkMessagingCardState(
  thread: { isCaptain?: boolean; captainId?: string } | undefined,
  isCaptainCard: boolean,
  captainsLoading: boolean,
): "show" | "hide" | "loading" {
  if (thread) return thread.isCaptain ? "show" : "hide";
  if (isCaptainCard) return "show";
  return captainsLoading ? "loading" : "hide";
}

export const LARK_MESSAGE_EVENT = "im.message.receive_v1";

export function larkRegionLabel(region: LarkDomain | string | undefined): string {
  return region === "lark" ? "Lark" : "Feishu";
}

/** Developer console host: open.feishu.cn or open.larksuite.com. */
export function larkOpenHost(region: LarkDomain | string | undefined): string {
  return region === "lark" ? "https://open.larksuite.com" : "https://open.feishu.cn";
}

/** Developer console list of apps (where custom apps are created). */
export function larkConsoleAppsUrl(region: LarkDomain | string | undefined): string {
  return `${larkOpenHost(region)}/app`;
}

/** Developer console page of one app. */
export function larkConsoleUrl(region: LarkDomain | string | undefined, appId: string): string {
  return `${larkOpenHost(region)}/app/${encodeURIComponent(appId)}`;
}

/** AppLink that opens a chat with the app's bot in the Feishu/Lark client. */
export function larkBotChatUrl(region: LarkDomain | string | undefined, appId: string): string {
  const host = region === "lark" ? "https://applink.larksuite.com" : "https://applink.feishu.cn";
  return `${host}/client/bot/open?appId=${encodeURIComponent(appId)}`;
}

/** AppLink that opens a chat (DM or group) in the Feishu/Lark client. */
export function larkChatUrl(region: LarkDomain | string | undefined, chatId: string): string {
  const host = region === "lark" ? "https://applink.larksuite.com" : "https://applink.feishu.cn";
  return `${host}/client/chat/open?openChatId=${encodeURIComponent(chatId)}`;
}

/** Milliseconds until `expiresAt` (RFC 3339), never negative. */
export function remainingMs(expiresAt: string | undefined, now: number): number {
  if (!expiresAt) return 0;
  const end = Date.parse(expiresAt);
  if (!Number.isFinite(end)) return 0;
  return Math.max(0, end - now);
}

export interface RegistrationErrorView {
  title: string;
  detail?: string;
  /** Label of the action that starts a new session. */
  retryLabel: string;
}

/** One-line copy for a failed QR setup session (or a lost one: the server no longer knows it). */
export function registrationErrorView(
  session: Pick<LarkRegistrationSession, "reason" | "message" | "region"> | undefined,
  lost = false,
): RegistrationErrorView {
  const cloud = larkRegionLabel(session?.region);
  const retryLabel = "Try again";
  if (lost) return { title: "This code is no longer valid", retryLabel };
  switch (session?.reason) {
    case "expired":
      return { title: "The code expired", retryLabel };
    case "access_denied":
      return { title: `Cancelled in ${cloud}`, retryLabel };
    case "bot_info_failed":
      return { title: "Bot created, but not answering yet", detail: session.message, retryLabel };
    case "create_failed":
      return { title: "Bot created, but not saved", detail: session.message, retryLabel };
    case "cancelled":
      return { title: "Setup cancelled", retryLabel };
    default:
      return { title: `${cloud} returned an error`, detail: session?.message, retryLabel };
  }
}

/**
 * Live status of a pending QR session: `waiting` until Feishu hands over the new app, then
 * `authorizing` while the server checks the bot and saves the connector (the session carries
 * the app id from that point, still pending).
 */
export function larkScanStatus(session: Pick<LarkRegistrationSession, "status" | "appId"> | undefined): "waiting" | "authorizing" {
  return session?.status === "pending" && session.appId ? "authorizing" : "waiting";
}

/** What the captain picker says about a captain's Lark state. */
export function captainLarkSummary(connectors: readonly Connector[], botId: string): string {
  const mine = botLarkConnectors(connectors, botId);
  if (mine.length === 0) return "Not connected";
  if (mine.length > 1) return `${mine.length} bots connected`;
  const c = mine[0]!;
  return `${larkConnectionView(larkConnectionPhase(c)).label} · ${c.lark?.botName || c.name}`;
}

export type IntegrationTone = "ok" | "off" | "error" | "busy";

/** Aggregate status pill of the Lark integration page. */
export function larkIntegrationStatus(connectors: readonly Connector[]): {
  tone: IntegrationTone;
  label: string;
} {
  const lark = connectors.filter((c) => c.kind === "lark");
  const enabled = lark.filter((c) => c.enabled);
  if (lark.length === 0) return { tone: "off", label: "Not connected" };
  if (enabled.length === 0) return { tone: "off", label: "Disabled" };
  if (enabled.some((c) => c.status === "error")) return { tone: "error", label: "Needs attention" };
  const running = enabled.filter((c) => c.status === "running").length;
  if (running > 0) {
    return { tone: "ok", label: running === 1 ? "Connected" : `${running} bots connected` };
  }
  return { tone: "busy", label: "Connecting" };
}

/**
 * Where a bot's Lark/Feishu connection stands, as shown on the bot's Messaging section:
 * `connecting` (long connection opening), `waiting` (connected, no message yet), `connected`
 * (a person's message has reached it), `error`, or `disabled`.
 */
export type LarkConnectionPhase = "connecting" | "waiting" | "connected" | "error" | "disabled";

export function larkConnectionPhase(c: Pick<Connector, "enabled" | "status" | "firstMessageAt">): LarkConnectionPhase {
  if (!c.enabled) return "disabled";
  if (c.status === "error") return "error";
  if (c.status !== "running") return "connecting";
  return c.firstMessageAt ? "connected" : "waiting";
}

export function larkConnectionView(phase: LarkConnectionPhase): { tone: IntegrationTone; label: string } {
  switch (phase) {
    case "connected":
      return { tone: "ok", label: "Connected" };
    case "waiting":
      return { tone: "busy", label: "Waiting for first message" };
    case "connecting":
      return { tone: "busy", label: "Connecting" };
    case "error":
      return { tone: "error", label: "Needs attention" };
    default:
      return { tone: "off", label: "Disabled" };
  }
}

/** The Lark connectors routed to one bot, oldest first. */
export function botLarkConnectors(connectors: readonly Connector[], botId: string): Connector[] {
  return connectors.filter((c) => c.kind === "lark" && c.scope !== "workstreams" && c.botId === botId);
}

/** The workspace's single Lark bot shared by all Workstreams (TON-242). */
export function workstreamsLarkConnector(connectors: readonly Connector[]): Connector | undefined {
  return connectors.find((c) => c.kind === "lark" && c.scope === "workstreams");
}

/**
 * Where a QR setup stands, as the dialog and the captain's Lark pane show it:
 * `idle` (not started), `starting` (asking the server for a code), `waiting` (QR shown, the
 * server polls Feishu), `success` (bot created and connector saved), or a terminal failure:
 * `expired`, `denied` (cancelled in Feishu) or `error` (anything else, including a lost session).
 */
export type LarkQrPhase = "idle" | "starting" | "waiting" | "success" | "expired" | "denied" | "error";

export function larkQrPhase(input: {
  started: boolean;
  beginError?: unknown;
  session?: Pick<LarkRegistrationSession, "status" | "reason" | "expiresAt">;
  /** The server no longer knows the session (404: restart, cancelled elsewhere). */
  lost?: boolean;
  /** Now (ms); a pending session past its expiry reads as expired before the server says so. */
  now?: number;
}): LarkQrPhase {
  if (!input.started) return "idle";
  if (input.beginError) return "error";
  if (input.lost) return "error";
  const s = input.session;
  if (!s) return "starting";
  switch (s.status) {
    case "success":
      return "success";
    case "error":
      if (s.reason === "expired") return "expired";
      if (s.reason === "access_denied") return "denied";
      return "error";
    default:
      if (input.now !== undefined && s.expiresAt && remainingMs(s.expiresAt, input.now) === 0) return "expired";
      return "waiting";
  }
}

/** One-line "how to reach it" copy for a connected bot. */
export function larkReachCopy(botName: string | undefined): string {
  const name = botName?.trim() || "the bot";
  return `DM ${name}, or @${name} in a group`;
}

/** A bot's access policy with defaults filled in (members, group chats on). */
export function effectiveLarkAccess(c: Pick<Connector, "lark"> | undefined): Required<LarkAccessPolicy> {
  const a = c?.lark?.access;
  return {
    mode: a?.mode === "allowlist" ? "allowlist" : "members",
    people: a?.people ?? [],
    groups: a?.groups ?? [],
    groupChats: a?.groupChats ?? true,
  };
}

/** One line under the bot that says who can use it. */
export function larkAccessSummary(access: Required<LarkAccessPolicy>): string {
  const where = access.groupChats ? "" : " · direct messages only";
  if (access.mode === "members") return `Linked workspace members${where}`;
  const parts: string[] = [];
  if (access.people.length) parts.push(`${access.people.length} ${access.people.length === 1 ? "person" : "people"}`);
  if (access.groups.length) parts.push(`${access.groups.length} ${access.groups.length === 1 ? "group" : "groups"}`);
  return `${parts.length ? parts.join(", ") : "Nobody yet"}${where}`;
}

/** Splits pasted chat ids (commas, spaces or lines) into unique `oc_…` ids; `invalid` holds the rest. */
export function parseLarkGroupIds(text: string): { ids: string[]; invalid: string[] } {
  const ids: string[] = [];
  const invalid: string[] = [];
  for (const raw of text.split(/[\s,]+/)) {
    const id = raw.trim();
    if (!id) continue;
    if (!/^oc_[A-Za-z0-9]+$/.test(id)) invalid.push(id);
    else if (!ids.includes(id)) ids.push(id);
  }
  return { ids, invalid };
}
