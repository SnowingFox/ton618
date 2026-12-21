import { describe, expect, test } from "bun:test";
import { PR_IDENTITY_OPTIONS, prIdentitySummary, prIdentityValue } from "./pr-identity-model";

describe("PR identity model", () => {
  test("stored values map to picker choices", () => {
    expect(prIdentityValue("app")).toBe("app");
    expect(prIdentityValue("device")).toBe("device");
    expect(prIdentityValue("")).toBe("auto");
    expect(prIdentityValue(undefined)).toBe("auto");
    expect(prIdentityValue("bogus")).toBe("auto");
    expect(PR_IDENTITY_OPTIONS.map((o) => o.value)).toEqual(["auto", "app", "device"]);
  });

  test("the summary says what happens now", () => {
    expect(prIdentitySummary("auto", true, "acme-ton[bot]")).toContain("The App bot (acme-ton[bot]) for repositories the App covers");
    expect(prIdentitySummary("auto", false)).toContain("computer's own git login until the App covers a repository");
    expect(prIdentitySummary("app", true)).toContain("Always the App bot");
    expect(prIdentitySummary("device", true)).toContain("Cloud sandboxes still use the App");
  });
});
