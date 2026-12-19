import type { ConnectorLinkedAccount } from "@galaxia/core";

/**
 * The toast a member gets when a chat account is linked to, or unlinked from, their galaxia
 * account (TON-131): short, names the bot and the Lark person when known.
 */
export function linkedAccountNotice(
  type: "connector.account_linked" | "connector.account_unlinked",
  a: Pick<ConnectorLinkedAccount, "cloud" | "connectorName" | "botName" | "externalName" | "via"> | undefined,
): { title: string; description: string } {
  const cloud = a?.cloud || "Feishu";
  const bot = a?.connectorName?.trim() || a?.botName?.trim() || "a bot";
  const who = a?.externalName?.trim();
  if (type === "connector.account_linked") {
    return {
      title: `${cloud} account linked`,
      description: `${who ? `${who} on ${cloud}` : `A ${cloud} account`} now talks to ${bot} as you. Not you? Unlink it in Settings.`,
    };
  }
  return {
    title: `${cloud} account unlinked`,
    description: a?.via === "chat" ? `Unlinked from ${bot} with /unlink.` : `Unlinked from ${bot}.`,
  };
}
