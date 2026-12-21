import { describe, expect, test } from "bun:test";
import { PR_IDENTITY_OPTIONS, accountCaption, appCoversAny, prIdentitySummary, prIdentityValue } from "./pr-identity-model";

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
    // Automatic says that a computer with an older ton CLI keeps its own git login.
    expect(prIdentitySummary("auto", true)).toContain("whose ton CLI is too old");
  });

  test("the account line follows the selected PR identity", () => {
    // App identity (picked, or Automatic with a live installation): never "as you".
    for (const [choice, covers] of [["app", false], ["app", true], ["auto", true]] as const) {
      const live = accountCaption("alice", false, choice, covers);
      const expired = accountCaption("alice", true, choice, covers);
      expect(live).toContain("App bot");
      expect(live).toContain("co-author");
      expect(expired).toContain("co-author");
      expect(`${live} ${expired}`).not.toMatch(/push(ing)? as you|pull requests as you/);
    }
    // Device logins (picked, or Automatic with nothing installed): PRs go out as the person.
    expect(accountCaption("alice", false, "device", true)).toContain("opened as you");
    expect(accountCaption("alice", false, "auto", false)).toContain("opened as you");
    expect(accountCaption("alice", true, "device", true)).toContain("Reconnect to keep opening pull requests as you");
  });

  test("an installation covers repositories only while linked and not suspended", () => {
    expect(appCoversAny([])).toBe(false);
    expect(appCoversAny([{ linked: true, suspended: true }])).toBe(false);
    expect(appCoversAny([{ linked: false, suspended: false }])).toBe(false);
    expect(appCoversAny([{ linked: true, suspended: false }])).toBe(true);
  });
});
