import { describe, expect, test } from "bun:test";
import type { GitHubInstallation } from "@ton618/core";
import {
  installationScope,
  parseManifestCallback,
  signInErrorMessage,
  sortInstallations,
  submitManifestForm,
} from "./github-model";

const inst = (over: Partial<GitHubInstallation>): GitHubInstallation => ({
  id: 1,
  account: "acme",
  accountId: 9,
  accountType: "Organization",
  repositorySelection: "selected",
  repositories: [],
  ...over,
});

describe("github settings model", () => {
  test("parseManifestCallback needs code and state", () => {
    expect(parseManifestCallback("?code=abc&state=s1")).toEqual({ code: "abc", state: "s1" });
    expect("error" in parseManifestCallback("?code=abc")).toBe(true);
    expect("error" in parseManifestCallback("")).toBe(true);
  });

  test("submitManifestForm posts the manifest field to GitHub", () => {
    const submitted: Array<{ action: string; method: string; fields: Record<string, string> }> = [];
    const appended: unknown[] = [];
    const makeEl = (tag: string) => {
      const el: Record<string, unknown> & { children: Array<Record<string, string>> } = { tag, style: {}, children: [] };
      el.appendChild = (c: Record<string, string>) => el.children.push(c);
      el.submit = () =>
        submitted.push({
          action: el.action as string,
          method: el.method as string,
          fields: Object.fromEntries(el.children.map((c) => [c.name, c.value])),
        });
      return el;
    };
    const doc = { createElement: makeEl, body: { appendChild: (e: unknown) => appended.push(e) } } as unknown as Document;
    submitManifestForm(
      { postUrl: "https://github.com/settings/apps/new?state=s1", manifest: '{"name":"ton618-x"}', state: "s1", baseUrl: "http://localhost:5178" },
      doc,
    );
    expect(appended).toHaveLength(1);
    expect(submitted).toEqual([
      { action: "https://github.com/settings/apps/new?state=s1", method: "post", fields: { manifest: '{"name":"ton618-x"}' } },
    ]);
  });

  test("signInErrorMessage explains refusals", () => {
    expect(signInErrorMessage(null)).toBeNull();
    expect(signInErrorMessage("not_invited")).toContain("TON618_GITHUB_ALLOWED");
    expect(signInErrorMessage("exchange_failed")).toBe("Sign-in failed (exchange failed). Try again.");
    expect(signInErrorMessage("github_signin_off")).toContain("GitHub sign-in is turned off");
  });

  test("installations read and sort stably", () => {
    expect(installationScope(inst({ repositorySelection: "all" }))).toBe("all repositories");
    expect(installationScope(inst({ repositories: ["acme/api"] }))).toBe("1 repository");
    expect(installationScope(inst({ suspendedAt: "2026-12-01T00:00:00Z" }))).toBe("suspended");
    const sorted = sortInstallations([inst({ id: 3, account: "zeta" }), inst({ id: 2, account: "Acme" }), inst({ id: 1, account: "acme" })]);
    expect(sorted.map((i) => i.id)).toEqual([1, 2, 3]);
  });
});

describe("auth gate", () => {
  test("isUnauthorized recognises the server's 401", async () => {
    const { isUnauthorized } = await import("./auth-gate");
    expect(isUnauthorized({ status: 401 })).toBe(true);
    expect(isUnauthorized({ code: "unauthorized", status: 0 })).toBe(true);
    expect(isUnauthorized({ status: 403 })).toBe(false);
    expect(isUnauthorized(null)).toBe(false);
  });
});
