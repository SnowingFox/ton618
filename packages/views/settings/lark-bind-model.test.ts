import { describe, expect, test } from "bun:test";
import type { LarkBindInfo } from "@ton618/core";
import { larkBindBotName, larkBindView } from "./lark-bind-model";

const info: LarkBindInfo = {
  status: "pending",
  connectorName: "Feishu",
  botId: "b1",
  botName: "Atlas",
  cloud: "Feishu",
  workspaceName: "Acme",
  member: true,
  userName: "Ada",
  expiresAt: "2026-12-13T12:00:00Z",
  message: "deploy status?",
};

describe("larkBindView", () => {
  test("no token and bad tokens", () => {
    expect(larkBindView({ token: undefined, info: undefined, error: null })).toEqual({ kind: "missing" });
    expect(larkBindView({ token: "t", info: undefined, error: { message: "gone" } })).toEqual({ kind: "invalid", message: "gone" });
    expect(larkBindView({ token: "t", info: undefined, error: null })).toBeUndefined();
  });
  test("a member confirms; a non-member is told to get invited", () => {
    expect(larkBindView({ token: "t", info, error: null })?.kind).toBe("confirm");
    expect(larkBindView({ token: "t", info: { ...info, member: false }, error: null })?.kind).toBe("not_member");
  });
  test("used, expired and linked links", () => {
    expect(larkBindView({ token: "t", info: { ...info, status: "used" }, error: null })?.kind).toBe("used");
    expect(larkBindView({ token: "t", info: { ...info, status: "expired" }, error: null })?.kind).toBe("expired");
    expect(larkBindView({ token: "t", info: { ...info, status: "linked" }, error: null })?.kind).toBe("linked");
    expect(larkBindView({ token: "t", info, error: null, confirmed: { delivered: true } })).toEqual({ kind: "linked", info, delivered: true });
  });
  test("bot name falls back to the connector name", () => {
    expect(larkBindBotName({ botName: "", connectorName: "Feishu" })).toBe("Feishu");
  });
});
