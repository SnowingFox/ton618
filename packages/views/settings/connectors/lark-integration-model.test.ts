import { describe, expect, test } from "bun:test";
import type { Connector } from "@ton618/core";
import {
  LARK_PROFILE_SCOPES,
  LARK_REQUIRED_SCOPES,
  botLarkConnectors,
  effectiveLarkAccess,
  larkAccessSummary,
  larkBotChatUrl,
  larkChatUrl,
  larkScopeGrantUrl,
  parseLarkGroupIds,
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
  test("the Messaging card is connector-agent-only (TON-606)", () => {
    expect(larkMessagingCardState({ isCaptain: true, captainKind: "connector" }, true, false)).toBe("show");
    // Regular captains, workstreams, crew threads, plain threads: hidden.
    expect(larkMessagingCardState({ isCaptain: true }, false, false)).toBe("hide");
    expect(larkMessagingCardState({ isCaptain: true, captainKind: "" }, true, false)).toBe("hide");
    expect(larkMessagingCardState({ isCaptain: true, captainKind: "workstream" }, false, false)).toBe("hide");
    expect(larkMessagingCardState({ captainId: "cap" }, false, false)).toBe("hide");
    expect(larkMessagingCardState({}, false, false)).toBe("hide");
    // The thread prop wins over a stale captains list.
    expect(larkMessagingCardState({ isCaptain: false }, true, false)).toBe("hide");
    // Without the thread, the connector card flag decides; while loading keep the footprint.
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
    expect(registrationErrorView({ reason: "expired", region: "feishu" }).title).toBe("The code expired");
    expect(registrationErrorView({ reason: "expired", region: "feishu" }).retryLabel).toBe("Try again");
    expect(registrationErrorView({ reason: "access_denied", region: "lark" }).title).toBe("Cancelled in Lark");
    expect(registrationErrorView({ reason: "protocol_error", message: "boom", region: "feishu" }).detail).toBe("boom");
    expect(registrationErrorView(undefined, true).title).toContain("no longer valid");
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

import { captainLarkSummary, larkQrPhase, larkReachCopy, larkScanStatus } from "./lark-integration-model";

describe("larkQrPhase (TON-72)", () => {
  const pending = { status: "pending" as const, expiresAt: "2026-12-14T12:00:00Z" };
  const now = Date.parse("2026-12-14T11:50:00Z");
  test("idle until started, starting until the session arrives", () => {
    expect(larkQrPhase({ started: false })).toBe("idle");
    expect(larkQrPhase({ started: true })).toBe("starting");
  });
  test("pending is waiting, and flips to success on completion", () => {
    expect(larkQrPhase({ started: true, session: pending, now })).toBe("waiting");
    expect(larkQrPhase({ started: true, session: { ...pending, status: "success" }, now })).toBe("success");
  });
  test("expired, denied and other errors are distinct", () => {
    expect(larkQrPhase({ started: true, session: { ...pending, status: "error", reason: "expired" } })).toBe("expired");
    expect(larkQrPhase({ started: true, session: { ...pending, status: "error", reason: "access_denied" } })).toBe("denied");
    expect(larkQrPhase({ started: true, session: { ...pending, status: "error", reason: "create_failed" } })).toBe("error");
    expect(larkQrPhase({ started: true, session: { ...pending, status: "error", reason: "protocol_error" } })).toBe("error");
  });
  test("a pending session past its expiry reads as expired", () => {
    expect(larkQrPhase({ started: true, session: pending, now: Date.parse("2026-12-14T12:00:01Z") })).toBe("expired");
  });
  test("begin failures and lost sessions are errors, even with stale data", () => {
    expect(larkQrPhase({ started: true, beginError: new Error("x") })).toBe("error");
    expect(larkQrPhase({ started: true, session: pending, lost: true })).toBe("error");
  });
  test("reach copy names the bot", () => {
    expect(larkReachCopy("ton618 · TON 618")).toBe("DM ton618 · TON 618, or @ton618 · TON 618 in a group");
    expect(larkReachCopy(undefined)).toBe("DM the bot, or @the bot in a group");
  });
  test("scan status flips to authorizing once the app exists", () => {
    expect(larkScanStatus(undefined)).toBe("waiting");
    expect(larkScanStatus({ status: "pending" })).toBe("waiting");
    expect(larkScanStatus({ status: "pending", appId: "cli_x" })).toBe("authorizing");
    expect(larkScanStatus({ status: "success", appId: "cli_x" })).toBe("waiting");
  });
  test("captain picker summary", () => {
    const c = (id: string, botId: string, extra: Partial<Connector> = {}) =>
      ({ id, kind: "lark", botId, name: id, enabled: true, status: "running", firstMessageAt: "x", createdAt: "", updatedAt: "",
        lark: { appId: "cli", domain: "feishu", allowedUsers: [], botName: `bot-${id}` }, ...extra }) as Connector;
    expect(captainLarkSummary([], "b1")).toBe("Not connected");
    expect(captainLarkSummary([c("a", "b1")], "b1")).toBe("Connected · bot-a");
    expect(captainLarkSummary([c("a", "b1", { enabled: false })], "b1")).toBe("Disabled · bot-a");
    expect(captainLarkSummary([c("a", "b1"), c("b", "b1")], "b1")).toBe("2 bots connected");
  });
});

describe("TON-90: names, links and access", () => {
  test("QR setup asks for names and group names", () => {
    for (const scope of ["contact:user.base:readonly", "contact:user.basic_profile:readonly", "im:chat:readonly"]) {
      expect(LARK_REQUIRED_SCOPES).toContain(scope as (typeof LARK_REQUIRED_SCOPES)[number]);
      expect(LARK_PROFILE_SCOPES).toContain(scope as (typeof LARK_PROFILE_SCOPES)[number]);
    }
  });

  test("scope grant and chat links", () => {
    expect(larkScopeGrantUrl("feishu", "cli_x")).toBe(
      "https://open.feishu.cn/app/cli_x/auth?q=contact:user.base:readonly,contact:user.basic_profile:readonly,im:chat:readonly&op_from=openapi&token_type=tenant",
    );
    expect(larkScopeGrantUrl("lark", "cli_x", ["im:chat:readonly"])).toBe(
      "https://open.larksuite.com/app/cli_x/auth?q=im:chat:readonly&op_from=openapi&token_type=tenant",
    );
    expect(larkChatUrl("feishu", "oc_1")).toBe("https://applink.feishu.cn/client/chat/open?openChatId=oc_1");
    expect(larkChatUrl("lark", "oc_1")).toBe("https://applink.larksuite.com/client/chat/open?openChatId=oc_1");
  });

  test("access defaults to linked members in DMs and groups", () => {
    const a = effectiveLarkAccess(lark({}));
    expect(a).toEqual({ mode: "members", people: [], groups: [], groupChats: true });
    expect(larkAccessSummary(a)).toBe("Linked workspace members");
    expect(larkAccessSummary({ ...a, groupChats: false })).toBe("Linked workspace members · direct messages only");
  });

  test("allowlist summary counts people and groups", () => {
    const base = effectiveLarkAccess(lark({ lark: { appId: "cli", domain: "feishu", allowedUsers: [], access: { mode: "allowlist", people: ["u1"], groups: [] } } }));
    expect(larkAccessSummary(base)).toBe("1 person");
    expect(larkAccessSummary({ ...base, people: ["u1", "u2"], groups: ["oc_1"] })).toBe("2 people, 1 group");
    expect(larkAccessSummary({ ...base, people: [] })).toBe("Nobody yet");
  });

  test("group ids are parsed from pasted text", () => {
    expect(parseLarkGroupIds("oc_a1, oc_b2\noc_a1  nope")).toEqual({ ids: ["oc_a1", "oc_b2"], invalid: ["nope"] });
    expect(parseLarkGroupIds("  ")).toEqual({ ids: [], invalid: [] });
  });
});
