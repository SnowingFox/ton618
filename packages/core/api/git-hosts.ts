import type {
  CreateGitHostPullInput,
  CreateGitHostPullResult,
  GitHostDetectResult,
  GitHostToken,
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
  deleteToken(id: string): Promise<void>;
  testToken(id: string): Promise<TestGitHostTokenResult>;
  detect(input: { repoUrl: string; probe?: boolean }): Promise<GitHostDetectResult>;
  createPull(input: CreateGitHostPullInput): Promise<CreateGitHostPullResult>;
  createGitHubPull(input: CreateGitHubPullInput): Promise<CreateGitHubPullResult>;
  /** How agents push to a GitHub repository in this workspace (TON-348; no secrets). */
  getGitHubPushIdentity(repo?: string, signal?: AbortSignal): Promise<GitHubPushIdentity>;
  /** `ton git-credential`: a short-lived push token for the turn's own repository. Never log it. */
  createGitHubPushCredential(input: { repo: string; action?: "write" | "read" }): Promise<GitHubPushCredential>;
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
    testToken(id) {
      return req<TestGitHostTokenResult>(`/api/git-hosts/tokens/${enc(id)}/test`, { method: "POST", body: {} });
    },
    detect(input) {
      return req<GitHostDetectResult>("/api/git-hosts/detect", { method: "POST", body: input });
    },
    createPull(input) {
      return req<CreateGitHostPullResult>("/api/git-hosts/pulls", { method: "POST", body: input });
    },
    createGitHubPull(input) {
      return req<CreateGitHubPullResult>("/api/github/pulls", { method: "POST", body: input });
    },
    createGitHubPushCredential(input) {
      return req<GitHubPushCredential>("/api/github/credential", { method: "POST", body: input });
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
