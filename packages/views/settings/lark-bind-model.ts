import type { LarkBindInfo, LarkBindVerify } from "@galaxia/core";

/**
 * What the /lark/bind page shows. A link is linked only after Feishu/Lark confirms that the
 * person at the browser is the one the link was sent to (TON-131):
 *   check → (opened Feishu) waiting → confirm → linked, or a short refusal.
 */
export type LarkBindView =
  | { kind: "missing" }
  | { kind: "invalid"; message: string }
  | { kind: "not_member" }
  | { kind: "used" }
  | { kind: "expired" }
  /** A member, before the Feishu/Lark check: one button that starts it. */
  | { kind: "check"; cloud: string; retry?: LarkBindRetry }
  /** The check is open: approve in Feishu/Lark, the page follows by itself. */
  | { kind: "waiting"; cloud: string; verify: LarkBindVerify }
  /** Feishu/Lark named the link's sender: the member confirms linking it to their account. */
  | { kind: "confirm"; cloud: string; verify: LarkBindVerify }
  | { kind: "linked"; cloud: string; botId?: string; botName?: string; delivered: boolean };

/** Why the last check didn't link, shown above the button to try again. */
export type LarkBindRetry = "mismatch" | "linked_elsewhere" | "denied" | "expired" | "error";

export function larkBindView(params: {
  token: string | undefined;
  info: LarkBindInfo | undefined;
  error: { message: string } | null | undefined;
  /** The check started or polled on this page (newer than info.verify). */
  verify?: LarkBindVerify;
}): LarkBindView | undefined {
  const { token, info, error } = params;
  if (!token) return { kind: "missing" };
  if (error && !info) return { kind: "invalid", message: error.message };
  if (!info) return undefined; // loading
  const cloud = info.cloud || "Feishu";
  const verify = params.verify ?? info.verify;
  if (verify?.status === "linked") {
    return { kind: "linked", cloud, botId: verify.botId, botName: verify.botName, delivered: Boolean(verify.delivered) };
  }
  if (verify?.status === "used") return { kind: "used" };
  switch (info.status) {
    case "linked":
      return { kind: "linked", cloud, botId: info.botId, botName: info.botName, delivered: false };
    case "used":
      return { kind: "used" };
    case "expired":
      return { kind: "expired" };
  }
  if (!info.member) return { kind: "not_member" };
  if (verify?.status === "pending" && verify.verifyUrl) return { kind: "waiting", cloud, verify };
  if (verify?.status === "approved") return { kind: "confirm", cloud, verify };
  if (verify && verify.status !== "pending") return { kind: "check", cloud, retry: verify.status as LarkBindRetry };
  return { kind: "check", cloud };
}

/** The bot's display name on the page. */
export function larkBindBotName(view: { botName?: string }): string {
  return view.botName?.trim() || "the bot";
}

/** One line under the heading when a check didn't link. */
export function larkBindRetryText(retry: LarkBindRetry, cloud: string): string {
  switch (retry) {
    case "mismatch":
      return `That ${cloud} account isn't the one this link was sent to. Only the person who got the link can use it.`;
    case "linked_elsewhere":
      return "This chat account is already linked to another galaxia account. Send /unlink to the bot first, then message it again.";
    case "denied":
      return `You cancelled in ${cloud}.`;
    case "expired":
      return "That took too long.";
    default:
      return `Couldn't confirm with ${cloud}.`;
  }
}
