import { describe, expect, test } from "bun:test";
import type { Connector } from "@ton618/core";
import {
  botLarkConnectors,
  larkBotChatUrl,
  larkConnectionPhase,
  larkConnectionView,
  larkConsoleUrl,
  larkIntegrationStatus,
  larkMessagingCardState,
  registrationErrorView,
  remainingMs,
} from "./lark-integration-model";

function lark(partial: Partial<Connector>): Connector {
  return {
    id: "c",
    kind: "lark",
    name: "Feishu",
    botId: "b",
    enabled: true,
    status: "running",
    lark: { appId: "cli_x", domain: "feishu", allowedUsers: [] },
    createdAt: "",
    updatedAt: "",
    ...partial,
  };
}

describe("lark integration model", () => {
  test("the Messaging card is captain-only", () => {
    expect(larkMessagingCardState({ isCaptain: true }, true, false)).toBe("show");
    // A crew thread opened on a bot route, a plain thread, a subagent's parent thread: hidden.
    expect(larkMessagingCardState({ captainId: "cap" }, false, false)).toBe("hide");
    expect(larkMessagingCardState({}, false, false)).toBe("hide");
    // The thread prop wins over a stale captains list.
    expect(larkMessagingCardState({ isCaptain: false }, true, false)).toBe("hide");
    // Without the thread, the captains list decides; while it loads keep the footprint.
    expect(larkMessagingCardState(undefined, true, true)).toBe("show");
    expect(larkMessagingCardState(undefined, false, true)).toBe("loading");
    expect(larkMessagingCardState(undefined, false, false)).toBe("hide");
  });

  test("console and chat links follow the region", () => {
    expect(larkConsoleUrl("feishu", "cli_a")).toBe("https://open.feishu.cn/app/cli_a");
    expect(larkConsoleUrl("lark", "cli_a")).toBe("https://open.larksuite.com/app/cli_a");
    expect(larkBotChatUrl("lark", "cli_a")).toBe("https://applink.larksuite.com/client/bot/open?appId=cli_a");
  });

  test("remainingMs clamps at zero and tolerates bad input", () => {
    const now = Date.parse("2026-12-11T10:00:00Z");
    expect(remainingMs("2026-12-11T10:01:05Z", now)).toBe(65_000);
    expect(remainingMs("2026-12-11T09:00:00Z", now)).toBe(0);
    expect(remainingMs("not a date", now)).toBe(0);
    expect(remainingMs(undefined, now)).toBe(0);
  });

  test("error copy per reason", () => {
    expect(registrationErrorView({ reason: "expired", region: "feishu" }).retryLabel).toBe("Scan again");
    expect(registrationErrorView({ reason: "access_denied", region: "lark" }).title).toBe("Cancelled in Lark");
    expect(registrationErrorView({ reason: "protocol_error", message: "boom", region: "feishu" }).detail).toBe("boom");
    expect(registrationErrorView(undefined, true).title).toContain("gone");
  });

  test("aggregate status", () => {
    expect(larkIntegrationStatus([])).toEqual({ tone: "off", label: "Not connected" });
    expect(larkIntegrationStatus([lark({ enabled: false })]).label).toBe("Disabled");
    expect(larkIntegrationStatus([lark({}), lark({ id: "d", status: "error" })]).tone).toBe("error");
    expect(larkIntegrationStatus([lark({}), lark({ id: "d" })]).label).toBe("2 bots connected");
    expect(larkIntegrationStatus([lark({ status: "starting" })]).label).toBe("Connecting");
    expect(larkIntegrationStatus([lark({ kind: "github" })]).label).toBe("Not connected");
  });
});

describe("larkConnectionPhase", () => {
  const base = { enabled: true, status: "running", firstMessageAt: undefined as string | undefined };
  test("waits for the first message once the long connection is up", () => {
    expect(larkConnectionPhase(base)).toBe("waiting");
    expect(larkConnectionView("waiting").label).toBe("Waiting for first message");
  });
  test("connected only after a message arrived", () => {
    expect(larkConnectionPhase({ ...base, firstMessageAt: "2026-12-13T10:00:00Z" })).toBe("connected");
  });
  test("disabled, error and connecting win over the first message", () => {
    expect(larkConnectionPhase({ ...base, enabled: false, firstMessageAt: "x" })).toBe("disabled");
    expect(larkConnectionPhase({ ...base, status: "error", firstMessageAt: "x" })).toBe("error");
    expect(larkConnectionPhase({ ...base, status: "starting" })).toBe("connecting");
  });
  test("botLarkConnectors keeps only this bot's Lark connectors", () => {
    const mk = (id: string, kind: "lark" | "github", botId: string) =>
      ({ id, kind, botId, name: id, enabled: true, status: "running", createdAt: "", updatedAt: "" }) as Connector;
    expect(botLarkConnectors([mk("a", "lark", "b1"), mk("b", "github", "b1"), mk("c", "lark", "b2")], "b1").map((c) => c.id)).toEqual(["a"]);
  });
});
