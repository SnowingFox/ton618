import type {
  Connector,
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
] as const;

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

/** Copy for a failed QR setup session (or a lost one: `reason` "session_lost"). */
export function registrationErrorView(
  session: Pick<LarkRegistrationSession, "reason" | "message" | "region"> | undefined,
  lost = false,
): RegistrationErrorView {
  const cloud = larkRegionLabel(session?.region);
  if (lost) {
    return {
      title: "This setup session is gone",
      detail: "The server restarted or the session was closed. Start again with a fresh code.",
      retryLabel: "Scan again",
    };
  }
  switch (session?.reason) {
    case "expired":
      return { title: "QR code expired", detail: "Codes last an hour. Generate a new one and scan it.", retryLabel: "Scan again" };
    case "access_denied":
      return { title: `Cancelled in ${cloud}`, detail: "Nothing was created. Try again when you're ready.", retryLabel: "Try again" };
    case "bot_info_failed":
      return {
        title: "Bot created, but it is not answering yet",
        detail: session.message,
        retryLabel: "Retry",
      };
    case "create_failed":
      return { title: "Bot created, but the connector could not be saved", detail: session.message, retryLabel: "Retry" };
    case "cancelled":
      return { title: "Setup cancelled", retryLabel: "Start again" };
    default:
      return { title: `${cloud} returned an error`, detail: session?.message, retryLabel: "Retry" };
  }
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
  return connectors.filter((c) => c.kind === "lark" && c.botId === botId);
}
