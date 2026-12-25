import { describe, expect, test } from "bun:test";
import { copyLimitText } from "./copy-limit-text";

describe("limits for copies of files, for an operator", () => {
  test("each reason has its sentence", () => {
    expect(copyLimitText({ serviceName: "Main", reason: "balance" })).toBe("Main makes no copies of files, because its balance is low.");
    expect(copyLimitText({ serviceName: "Main", reason: "service_day", usedSeconds: 17900, limitSeconds: 18000 })).toBe(
      "Main has used up its time for copies of files in the last 24 hours (5h 0m 0s).",
    );
    expect(copyLimitText({ serviceName: "Main", reason: "sandbox_day", sandboxes: 1 })).toBe("1 sandbox on Main gets no more copies of its files today.");
    expect(copyLimitText({ serviceName: "Main", reason: "sandbox_day", sandboxes: 3 })).toBe("3 sandboxes on Main get no more copies of their files today.");
  });

  test("a reason from a newer server still says something", () => {
    expect(copyLimitText({ serviceName: "Main", reason: "something_new" })).toBe("Main makes no copies of files now.");
  });
});
