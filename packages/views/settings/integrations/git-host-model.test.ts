import { describe, expect, test } from "bun:test";
import { blockedHost, detectTypedHost, tokenExpiry, tokenReach } from "./git-host-model";

describe("GitLab settings model", () => {
  test("what a token can do follows its scopes", () => {
    expect(tokenReach({ scopes: ["api"] })).toBe("Clone, push and merge requests");
    expect(tokenReach({ scopes: ["read_repository", "write_repository"] })).toContain("Clone and push");
    expect(tokenReach({ scopes: ["read_repository", "write_repository"] })).toContain("need the api scope");
    expect(tokenReach({ scopes: ["read_api"] })).toBe("Clone only");
    expect(tokenReach({ scopes: ["read_user"] })).toContain("needs read_repository");
    expect(tokenReach({ scopes: [] })).toBe("");
  });

  test("expiry: a date, a warning in the last two weeks, or expired; never a guess", () => {
    const now = Date.parse("2026-12-22T12:00:00Z");
    expect(tokenExpiry(undefined, now)).toEqual({ state: "none", label: "" });
    expect(tokenExpiry("2027-03-01T00:00:00Z", now)).toEqual({ state: "ok", label: "Expires Mar 1, 2027" });
    expect(tokenExpiry("2026-12-25T12:00:00Z", now)).toEqual({ state: "soon", label: "Expires in 3 days" });
    expect(tokenExpiry("2026-12-23T00:00:00Z", now)).toEqual({ state: "soon", label: "Expires in 1 day" });
    expect(tokenExpiry("2026-12-22T11:59:00Z", now).state).toBe("expired");
  });

  test("a host is recognized as a name or inside an address", () => {
    expect(detectTypedHost("gitlab.example.com")?.host).toBe("gitlab.example.com");
    expect(detectTypedHost("https://gitlab.com/group/app.git")?.kind).toBe("gitlab");
    expect(detectTypedHost("github.com")?.kind).toBe("github");
    expect(detectTypedHost("  ")).toBeNull();
  });

  test("a blocked host says whether the operator can allow it", () => {
    expect(blockedHost({ code: "blocked_host", message: "x", details: { allowlistEligible: false } })).toEqual({ allowlistEligible: false });
    expect(blockedHost({ message: "set TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS" })).toEqual({ allowlistEligible: true });
    expect(blockedHost({ code: "invalid_token", message: "401" })).toBeNull();
  });
});
