import { describe, expect, test } from "bun:test";
import type { GitHubIntegration } from "@ton618/core";
import { gitHubPickerState, parseRepoInput } from "./github-repository-model";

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

describe("parseRepoInput", () => {
  test("owner/repo, https and ssh", () => {
    expect(parseRepoInput("acme/api")?.cloneUrl).toBe("https://github.com/acme/api.git");
    expect(parseRepoInput("git@github.com:acme/api.git")?.fullName).toBe("acme/api");
    expect(parseRepoInput("not a repo")).toBeNull();
  });

  test("an address as it is copied from a page or a terminal", () => {
    for (const typed of ["https://github.com/acme/api", "github.com/acme/api/", "https://www.github.com/acme/api/tree/main/src?x=1#L2", "https://github.com/acme/api.git", "ssh://git@github.com/acme/api.git", " git@github.com:acme/api "]) {
      expect([typed, parseRepoInput(typed)?.fullName]).toEqual([typed, "acme/api"]);
    }
    for (const typed of ["https://gitlab.com/acme/api", "https://github.com.example.org/acme/api", "https://github.com/acme", "git@example.org:acme/api.git"]) {
      expect([typed, parseRepoInput(typed)]).toEqual([typed, null]);
    }
  });
});
