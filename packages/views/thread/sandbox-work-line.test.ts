import { describe, expect, test } from "bun:test";
import type { CloudSandbox } from "@ton618/core";
import { copyHint, endedWorkLine, workLine } from "./sandbox-work-line-model";

const inDays = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString();
const KEPT: Partial<CloudSandbox> = { state: "paused", stateReason: "not_pushed", pushed: "not", saveReason: "commits on this branch contain .env", keepUntil: inDays(6) };
const line = (more: Partial<CloudSandbox>) => workLine({ ...KEPT, ...more } as CloudSandbox);
const waits = (more: Partial<CloudSandbox> = {}) => line({ stateReason: "waits_for_person", saveReason: "Only you can push there", ...more });

describe("work that is only in a sandbox (TON-639)", () => {
  test("nothing is said when everything is pushed, however near the date is", () => {
    for (const keepUntil of [inDays(6), inDays(2), undefined]) expect(waits({ pushed: "all", keepUntil })).toBeNull();
    for (const stateReason of [undefined, "unproven", "something new"]) expect(line({ stateReason })).toBeNull();
    for (const state of ["killed", "failed", "killing"] as const) expect(line({ state })).toBeNull();
  });
  test("nobody has asked the remote since, so once the date is over a line asks, and only then can the sandbox end", () => {
    expect(waits({ pushed: "all", keepUntil: inDays(-1) })).toMatchObject({ text: "Can't tell if everything is still pushed. It can be deleted soon.", action: "Save" });
  });
  test("a failed Save moves the date, but its question stays until it is settled", () => {
    const later = { state: "paused", stateReason: "waits_for_person", pushed: "all", saveReason: "Only you can push", keepUntil: "2027-01-08T12:00:00Z" } as const;
    const now = Date.parse("2027-01-01T12:00:00Z");
    expect(workLine(later, now)).toBeNull();
    expect(workLine(later, now, true)).toMatchObject({ text: "Can't tell if everything is still pushed.", action: "Save" });
    expect(workLine({ ...later, stateReason: undefined }, now, true)).toBeNull();
  });
  test("a push that failed: one sentence, one button, and the reason in the tooltip", () => {
    const { text, hint, action } = line({})!;
    expect([text, action]).toEqual(["Couldn't push the work in this sandbox.", "Try again"]);
    expect(hint).toMatch(/^Commits on this branch contain \.env\. The sandbox is kept at least until \w{3} \d+, \d\d:\d\d\. A message in this thread keeps it longer\.$/);
  });
  test("a push that failed before the update has its reason in the error", () => {
    expect(line({ saveReason: undefined, error: "Not pushed: the network is away" })!.hint).toStartWith("Not pushed: the network is away. ");
    expect(line({ saveReason: undefined, error: undefined })!.hint).toStartWith("The sandbox is kept "); // other readers don't get it
  });
  test("the name ton618 stays small", () => {
    expect(line({ stateReason: "left_out", files: [".env"], keepUntil: inDays(2) })!.hint).toStartWith("ton618 never pushes files like these.");
  });
  test("work that waits for its person", () => {
    expect([waits()!.text, waits()!.action]).toEqual(["Work in this sandbox isn't pushed.", "Save"]);
    for (const pushed of ["unknown", undefined] as const) expect(waits({ pushed })!.text).toBe("Can't tell if everything is pushed."); // an older server says nothing
    expect(waits()!.hint).toStartWith("Only you can push there. ");
  });
  test("in the last 72 hours the line has the date", () => {
    expect(waits({ keepUntil: inDays(3.1) })!.text).toBe("Work in this sandbox isn't pushed.");
    expect(waits({ keepUntil: inDays(2.9) })!.text).toMatch(/^Work in this sandbox isn't pushed\. It can be deleted from \w{3} \d+, \d\d:\d\d\.$/);
    for (const keepUntil of [inDays(-1)]) expect(line({ keepUntil })!.text).toBe("Couldn't push the work in this sandbox. It can be deleted soon.");
  });
  test("files that are never saved are named only near the date, and nothing can be pressed for them", () => {
    for (const about of [{ stateReason: "left_out" }, { stateReason: "waits_for_person" }]) {
      const left = (files: string[], keepUntil: string) => line({ ...about, pushed: "all", files, keepUntil });
      expect(left([".env"], inDays(6))).toBeNull();
      expect(left([".env"], inDays(2))!.text).toStartWith("Only here: .env. It can be deleted from ");
      expect(left(["a", "b", "c", "d", "e"], inDays(2))!.text).toStartWith("Only here: a, b, c and 2 more.");
      expect(left([".env"], inDays(2))!.action).toBeUndefined();
    }
    expect(line({ stateReason: "left_out", pushed: undefined, keepUntil: inDays(2) })!.text).toStartWith("Some files are only here."); // a sandbox from before
  });
  test("the number of all files is said when only some names came", () => {
    const files = Array.from({ length: 20 }, (_, i) => `f${i}`);
    expect(line({ stateReason: "left_out", files, filesCount: 5000, keepUntil: inDays(2) })!.text).toStartWith("Only here: f0, f1, f2 and 4997 more.");
  });
  test("a sandbox from before the update names its files, and other readers get no names", () => {
    expect(line({ stateReason: "left_out", files: undefined, error: "Not saved: .env and 2 more", keepUntil: inDays(2) })!.text).toStartWith("Only here: .env and 2 more.");
    expect(line({ stateReason: "left_out", files: undefined, error: undefined, keepUntil: inDays(2) })!.text).toStartWith("Some files are only here.");
  });
  test("nothing can be pressed while the service is away", () => {
    expect(line({ unavailable: true })).toMatchObject({ text: "Couldn't push the work in this sandbox.", action: undefined });
    expect(waits({ unavailable: true })!.action).toBeUndefined();
  });
  test("the copy that goes back to a device: two sentences, and what helps", () => {
    expect(copyHint("the sandbox couldn't be reached")).toBe("The sandbox couldn't be reached. A message in this thread saves it again.");
    expect(copyHint("Folder is 600 MB after ignores (cap 500 MB)")).toBe("Folder is 600 MB after ignores (cap 500 MB). It is saved again once the folder is smaller.");
  });
  test("a sandbox that has ended says that its work wasn't pushed", () => {
    const ended = (more: Partial<CloudSandbox>) => endedWorkLine({ ...KEPT, state: "killed", ...more } as CloudSandbox);
    expect(ended({})).toEqual({ text: "It ended with work that wasn't pushed.", hint: "Commits on this branch contain .env." });
    expect(ended({ stateReason: "waits_for_person", pushed: "unknown" })!.text).toBe("It ended, and nobody could tell if everything was pushed.");
    expect(ended({ stateReason: "waits_for_person", pushed: "all" })).toBeNull();
    expect(ended({ stateReason: "left_out", files: [".env"] })!.text).toBe("It ended with files that are never pushed: .env.");
    expect(ended({ stateReason: "left_out", files: undefined, error: "Not saved: .env" })!.text).toBe("It ended with files that are never pushed: .env.");
    expect(ended({ saveReason: undefined, error: undefined })!.hint).toBe(""); // other readers
    expect(ended({ stateReason: undefined })).toBeNull();
  });
});
