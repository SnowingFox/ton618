import { describe, expect, test } from "bun:test";
import { linkedAccountNotice } from "./linked-account-notices";

describe("linkedAccountNotice", () => {
  test("linked names the Lark person and the bot", () => {
    const n = linkedAccountNotice("connector.account_linked", { cloud: "Feishu", connectorName: "Atlas", botName: "Ops", externalName: "Ada" });
    expect(n.title).toBe("Feishu account linked");
    expect(n.description).toBe("Ada on Feishu now talks to Atlas as you. Not you? Unlink it in Settings.");
  });
  test("linked without a name", () => {
    expect(linkedAccountNotice("connector.account_linked", { cloud: "Lark", connectorName: "", botName: "Ops" }).description).toStartWith(
      "A Lark account now talks to Ops as you.",
    );
  });
  test("unlinked from chat or settings", () => {
    expect(linkedAccountNotice("connector.account_unlinked", { cloud: "Feishu", connectorName: "Atlas", botName: "", via: "chat" }).description).toBe(
      "Unlinked from Atlas with /unlink.",
    );
    expect(linkedAccountNotice("connector.account_unlinked", undefined)).toEqual({ title: "Feishu account unlinked", description: "Unlinked from a bot." });
  });
});
