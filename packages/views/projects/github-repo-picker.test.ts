import { describe, expect, test } from "bun:test";
import type { GitHubIntegration } from "@galaxia/core";
import { gitHubPickerState, groupReposByOwner, parseRepoInput } from "./github-repo-picker";

const base: GitHubIntegration = {
  appConfigured: true,
  account: null,
  installations: [],
  needsUserAuth: true,
  canManage: false,
};
const inst = {
  id: 1,
  account: "acme",
  accountType: "Organization",
  repositorySelection: "all",
  repositoryCount: 0,
  suspended: false,
  manageUrl: "https://github.com/organizations/acme/settings/installations/1",
  linked: true,
  updatedAt: "",
};

describe("gitHubPickerState", () => {
  test("never asks for a CLI: unconfigured, connect, install, ready", () => {
    expect(gitHubPickerState(undefined, true)).toEqual({ kind: "loading" });
    expect(gitHubPickerState({ ...base, appConfigured: false }, false).kind).toBe("unavailable");
    expect(gitHubPickerState(base, false)).toEqual({ kind: "connect", reconnect: false });
    expect(
      gitHubPickerState({ ...base, account: { login: "octo", connected: false } }, false),
    ).toEqual({ kind: "connect", reconnect: true });
    expect(
      gitHubPickerState({ ...base, account: { login: "octo", connected: true } }, false),
    ).toEqual({ kind: "install", login: "octo" });
    expect(gitHubPickerState({ ...base, installations: [inst] }, false)).toEqual({ kind: "ready" });
    // A suspended installation alone is not usable.
    expect(
      gitHubPickerState({ ...base, account: { login: "o", connected: true }, installations: [{ ...inst, suspended: true }] }, false).kind,
    ).toBe("install");
  });
});

describe("groupReposByOwner", () => {
  test("the signed-in account first, then alphabetical; order within a group kept", () => {
    const groups = groupReposByOwner(
      [{ owner: "zeta" }, { owner: "octo", n: 1 }, { owner: "acme" }, { owner: "octo", n: 2 }] as Array<{ owner: string; n?: number }>,
      "Octo",
    );
    expect(groups.map((g) => g.owner)).toEqual(["octo", "acme", "zeta"]);
    expect(groups[0]!.repos.map((r) => r.n)).toEqual([1, 2]);
  });
});

describe("parseRepoInput", () => {
  test("owner/repo, https and ssh", () => {
    expect(parseRepoInput("acme/api")?.cloneUrl).toBe("https://github.com/acme/api.git");
    expect(parseRepoInput("git@github.com:acme/api.git")?.fullName).toBe("acme/api");
    expect(parseRepoInput("not a repo")).toBeNull();
  });
});
