import type {
  CreateGitHostPullInput,
  CreateGitHostPullResult,
  GitHostDetectResult,
  GitHostToken,
  ReadGitHostPullResult,
  SaveGitHostTokenInput,
  SaveGitHostTokenResult,
  TestGitHostTokenResult,
} from "../protocol/integrations";
import type {
  CreateGitHubPullInput,
  CreateGitHubPullResult,
  GitHubAppPull,
  GitHubPushCredential,
  GitHubPushIdentity,
} from "../protocol/targets";

export type GitHostsRequestFn = <T>(
  path: string,
  options?: {
    method?: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE";
    body?: unknown;
    signal?: AbortSignal;
  },
) => Promise<T>;

const enc = (segment: string): string => encodeURIComponent(segment);

export interface GitHostsApi {
  listTokens(signal?: AbortSignal): Promise<GitHostToken[]>;
  saveToken(input: SaveGitHostTokenInput): Promise<SaveGitHostTokenResult>;
  updateToken(id: string, input: { allowSandbox: boolean }): Promise<GitHostToken>;
  deleteToken(id: string): Promise<void>;
  testToken(id: string): Promise<TestGitHostTokenResult>;
  detect(input: { repoUrl: string; probe?: boolean }): Promise<GitHostDetectResult>;
  createPull(input: CreateGitHostPullInput): Promise<CreateGitHostPullResult>;
  /** A pull request with its files, their diffs and its checks. `repo` is an address or owner/name on GitHub. */
  readPull(
    number: number,
    input?: { repo?: string; projectId?: string; stat?: boolean; file?: string },
    signal?: AbortSignal,
  ): Promise<ReadGitHostPullResult>;
  createGitHubPull(input: CreateGitHubPullInput): Promise<CreateGitHubPullResult>;
  /** Whose account and commit identity Git work uses for the caller (no secrets). */
  getGitHubPushIdentity(repo?: string, signal?: AbortSignal): Promise<GitHubPushIdentity>;
  /**
   * `ton git-credential`: the acting person's own access to the turn's one repository. `repo` is
   * owner/name on GitHub, the https address elsewhere. Never log the answer.
   */
  createGitHubPushCredential(input: { repo: string; action?: "write" | "read" }, signal?: AbortSignal): Promise<GitHubPushCredential>;
  mergeGitHubPull(
    number: number,
    input: { repo?: string; threadId?: string; projectId?: string; method?: "squash" | "merge" | "rebase" },
  ): Promise<{ merged: boolean; sha: string; repo: string; number: number }>;
  updateGitHubPullBase(
    number: number,
    input: { repo?: string; threadId?: string; projectId?: string; base: string },
  ): Promise<{ pullRequest: GitHubAppPull; repo: string }>;
}

export function createGitHostsApi(req: GitHostsRequestFn): GitHostsApi {
  return {
    async listTokens(signal) {
      const data = await req<unknown>("/api/git-hosts/tokens", { signal });
      return Array.isArray(data) ? (data as GitHostToken[]) : [];
    },
    saveToken(input) {
      return req<SaveGitHostTokenResult>("/api/git-hosts/tokens", { method: "POST", body: input });
    },
    deleteToken(id) {
      return req<void>(`/api/git-hosts/tokens/${enc(id)}`, { method: "DELETE" });
    },
    updateToken(id, input) {
      return req<GitHostToken>(`/api/git-hosts/tokens/${enc(id)}`, { method: "PATCH", body: input });
    },
    testToken(id) {
      return req<TestGitHostTokenResult>(`/api/git-hosts/tokens/${enc(id)}/test`, { method: "POST", body: {} });
    },
    detect(input) {
      return req<GitHostDetectResult>("/api/git-hosts/detect", { method: "POST", body: input });
    },
    createPull(input) {
      return req<CreateGitHostPullResult>("/api/git-hosts/pulls", { method: "POST", body: input });
    },
    readPull(number, input = {}, signal) {
      const q = new URLSearchParams();
      if (input.repo) q.set("repo", input.repo);
      if (input.projectId) q.set("projectId", input.projectId);
      if (input.stat) q.set("stat", "1");
      if (input.file) q.set("file", input.file);
      const query = q.toString();
      return req<ReadGitHostPullResult>(`/api/git-hosts/pulls/${number}${query ? `?${query}` : ""}`, { signal });
    },
    createGitHubPull(input) {
      return req<CreateGitHubPullResult>("/api/github/pulls", { method: "POST", body: input });
    },
    createGitHubPushCredential(input, signal) {
      return req<GitHubPushCredential>("/api/github/credential", { method: "POST", body: input, signal });
    },
    getGitHubPushIdentity(repo, signal) {
      const q = repo ? `?repo=${enc(repo)}` : "";
      return req<GitHubPushIdentity>(`/api/github/identity${q}`, { signal });
    },
    mergeGitHubPull(number, input) {
      return req(`/api/github/pulls/${number}/merge`, { method: "POST", body: input });
    },
    updateGitHubPullBase(number, input) {
      return req(`/api/github/pulls/${number}`, { method: "PATCH", body: input });
    },
  };
}
