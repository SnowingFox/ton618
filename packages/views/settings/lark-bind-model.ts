import type { LarkBindInfo } from "@ton618/core";

/** What the /lark/bind page shows, from the link info and the confirm result. */
export type LarkBindView =
  | { kind: "missing" }
  | { kind: "invalid"; message: string }
  | { kind: "confirm"; info: LarkBindInfo }
  | { kind: "not_member"; info: LarkBindInfo }
  | { kind: "used"; info: LarkBindInfo }
  | { kind: "expired"; info: LarkBindInfo }
  | { kind: "linked"; info: LarkBindInfo; delivered: boolean };

export function larkBindView(params: {
  token: string | undefined;
  info: LarkBindInfo | undefined;
  error: { message: string } | null | undefined;
  confirmed?: { delivered: boolean };
}): LarkBindView | undefined {
  const { token, info, error, confirmed } = params;
  if (!token) return { kind: "missing" };
  if (error && !info) return { kind: "invalid", message: error.message };
  if (!info) return undefined; // loading
  if (confirmed) return { kind: "linked", info, delivered: confirmed.delivered };
  switch (info.status) {
    case "linked":
      return { kind: "linked", info, delivered: false };
    case "used":
      return { kind: "used", info };
    case "expired":
      return { kind: "expired", info };
  }
  if (!info.member) return { kind: "not_member", info };
  return { kind: "confirm", info };
}

/** The bot's display name on the page. */
export function larkBindBotName(info: Pick<LarkBindInfo, "botName" | "connectorName">): string {
  return info.botName || info.connectorName || "the bot";
}
