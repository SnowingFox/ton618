import { describe, expect, test } from "bun:test";
import type { LarkBindInfo, LarkBindVerify } from "@galaxia/core";
import { larkBindBotName, larkBindRetryText, larkBindView } from "./lark-bind-model";

const info: LarkBindInfo = { status: "pending", member: true, cloud: "Feishu", expiresAt: "2026-12-13T12:00:00Z" };
const pending: LarkBindVerify = { id: "v1", status: "pending", verifyUrl: "https://accounts.feishu.cn/v", userCode: "AB-CD" };

describe("larkBindView", () => {
  test("no token and bad tokens", () => {
    expect(larkBindView({ token: undefined, info: undefined, error: null })).toEqual({ kind: "missing" });
    expect(larkBindView({ token: "t", info: undefined, error: { message: "gone" } })).toEqual({ kind: "invalid", message: "gone" });
    expect(larkBindView({ token: "t", info: undefined, error: null })).toBeUndefined();
  });
  test("a member checks with Feishu first; a non-member is told to get invited", () => {
    expect(larkBindView({ token: "t", info, error: null })).toEqual({ kind: "check", cloud: "Feishu" });
    expect(larkBindView({ token: "t", info: { status: "pending", member: false }, error: null })).toEqual({ kind: "not_member" });
  });
  test("an open check waits for the approval, also after a reload", () => {
    expect(larkBindView({ token: "t", info, error: null, verify: pending })?.kind).toBe("waiting");
    expect(larkBindView({ token: "t", info: { ...info, verify: pending }, error: null })?.kind).toBe("waiting");
  });
  test("an approved check asks the member to confirm, also after a reload", () => {
    const approved: LarkBindVerify = { id: "v1", status: "approved", larkName: "Ada", account: "ada@x.io" };
    expect(larkBindView({ token: "t", info, error: null, verify: approved })).toEqual({ kind: "confirm", cloud: "Feishu", verify: approved });
    expect(larkBindView({ token: "t", info: { ...info, verify: approved }, error: null })?.kind).toBe("confirm");
  });
  test("a check that didn't link offers to try again with the reason", () => {
    for (const status of ["mismatch", "linked_elsewhere", "denied", "expired", "error"] as const) {
      expect(larkBindView({ token: "t", info, error: null, verify: { id: "v", status } })).toEqual({ kind: "check", cloud: "Feishu", retry: status });
    }
  });
  test("linked through the check, or already", () => {
    expect(larkBindView({ token: "t", info, error: null, verify: { id: "v", status: "linked", botId: "b1", botName: "Atlas", delivered: true } })).toEqual({
      kind: "linked",
      cloud: "Feishu",
      botId: "b1",
      botName: "Atlas",
      delivered: true,
    });
    expect(larkBindView({ token: "t", info: { ...info, status: "linked", botId: "b1" }, error: null })?.kind).toBe("linked");
  });
  test("used and expired links", () => {
    expect(larkBindView({ token: "t", info: { ...info, status: "used" }, error: null })).toEqual({ kind: "used" });
    expect(larkBindView({ token: "t", info: { ...info, status: "expired" }, error: null })).toEqual({ kind: "expired" });
    expect(larkBindView({ token: "t", info, error: null, verify: { id: "v", status: "used" } })).toEqual({ kind: "used" });
  });
  test("copy", () => {
    expect(larkBindBotName({ botName: "" })).toBe("the bot");
    expect(larkBindBotName({ botName: "Atlas" })).toBe("Atlas");
    expect(larkBindRetryText("mismatch", "Lark")).toContain("isn't the one this link was sent to");
    expect(larkBindRetryText("linked_elsewhere", "Feishu")).toContain("/unlink");
  });
});
