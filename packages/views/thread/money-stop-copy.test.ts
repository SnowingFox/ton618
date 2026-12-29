import { describe, expect, test } from "bun:test";
import { moneyStopCopy, type MoneyStopFacts } from "./money-stop-copy";
import { turnErrorCopy } from "./turn-error-model";

const ada = { userId: "a", name: "Ada" };
const bo = { userId: "b", name: "Bo" };
const now = Date.parse("2026-12-30T10:00:00Z");
const copy = (code: string, more: Partial<MoneyStopFacts> = {}) => moneyStopCopy({ code, now, ...more });
/** What the server writes for a sandbox that nothing pays for any more (cloud_run_limit.go). */
const STOPPED = "A personal spending cap is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised, or on Jan 1. Ada or Bo can raise it.";
/** What billing answers a refused model call (caps.go). */
const REFUSED = "This workspace has reached its spending cap. New work waits until Jan 1, or until an owner or admin raises it";

describe("credits and spending caps (TON-618)", () => {
  test("each says what is used up, who can change it, and when it goes on by itself", () => {
    const more = { raisedBy: [ada, bo], resetsAt: "2027-01-01T00:00:00Z" };
    const rows: [string, string, string][] = [
      ["out_of_credits", "The workspace's credits are used up", "Ada or Bo can add credits. There are new ones on Jan 1."],
      ["model_out_of_credits", "Official models need credits", "Ada or Bo can add credits. There are new ones on Jan 1."],
      ["member_cap", "A personal spending cap is reached", "Ada or Bo can raise it. It starts again on Jan 1."],
      ["organization_cap", "The workspace's spending cap is reached", "Ada or Bo can raise it. It starts again on Jan 1."],
    ];
    for (const [code, title, text] of rows) expect([code, copy(code, more).title, copy(code, more).text]).toEqual([code, title, text]);
    expect(copy("out_of_credits").text).toBe("An owner or admin can add credits.");
    expect(copy("member_cap", { raisedBy: [{ userId: "x", name: "" }] }).text).toBe("An owner or admin can raise it.");
  });

  test("only who can do it gets the button; the others can still take another model", () => {
    const labels = (code: string, canManage: boolean) => copy(code, { canManage }).fixes.map((f) => f.label);
    expect(labels("member_cap", true)).toEqual(["Raise the cap", "Use a different model"]);
    expect(labels("organization_cap", false)).toEqual(["Use a different model"]);
    expect(labels("model_out_of_credits", true)).toEqual(["Add credits", "Use a different model"]);
    expect([labels("out_of_credits", true), labels("out_of_credits", false)]).toEqual([["Add credits"], []]);
  });

  test("a stopped sandbox: Continue instead of Retry, another model doesn't help, and nothing is said twice", () => {
    const c = copy("member_cap", { message: STOPPED, canManage: true });
    expect(c.text).toBe("Ada or Bo can raise it. It starts again on Jan 1. The files are kept.");
    expect([c.retry, c.fixes.map((f) => f.label), c.details]).toEqual(["continue", ["Raise the cap"], []]);
    const credits = copy("out_of_credits", { message: "The credits of this workspace are used up, so the agent stopped. The files are kept. Send a message to continue after a top-up." });
    expect([credits.text, credits.retry]).toEqual(["An owner or admin can add credits. The files are kept.", "continue"]);
  });

  test("a refused model call keeps the server's sentence in the details, and a cap offers Continue", () => {
    const c = copy("organization_cap", { message: REFUSED, requestId: "req_1" });
    expect([c.retry, copy("member_cap").retry, copy("model_out_of_credits").retry]).toEqual(["continue", "continue", "quiet"]);
    expect(c.details).toEqual([{ label: "Message", value: REFUSED }, { label: "Request ID", value: "req_1" }]);
    expect(copy("out_of_credits", { message: "Out of credits" }).details).toEqual([]);
  });

  test("after the new month has begun it says so", () => {
    expect(copy("member_cap", { resetsAt: "2027-01-01T00:00:00Z", now: Date.parse("2027-01-01T00:01:00Z") }).text).toBe("A new month has begun, so it can go on.");
  });

  test("the card of a turn uses it", () => {
    expect(turnErrorCopy({ code: "organization_cap", raisedBy: [ada], kind: "unknown", now }).title).toBe("The workspace's spending cap is reached");
  });
});
