import type { GitHubIntegration, GitHubRepo } from "@ton618/core";

/** Parse `owner/repo`, an https clone URL, or an ssh clone URL into a repo stub. */
export function parseRepoInput(raw: string): GitHubRepo | null {
  const text = raw.trim();
  if (!text) return null;
  const patterns = [
    // Also the address of a page inside the repository.
    /^(?:https?:\/\/)?(?:www\.)?github\.com\/([\w.-]+)\/([\w.-]+?)(?:\.git)?(?:[/?#].*)?$/i,
    /^(?:ssh:\/\/)?git@github\.com[:/]([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i,
    /^([\w.-]+)\/([\w.-]+)$/,
  ];
  for (const re of patterns) {
    const m = re.exec(text);
    if (m) {
      const owner = m[1]!;
      const name = m[2]!.replace(/\.git$/i, "");
      return {
        name,
        owner,
        fullName: `${owner}/${name}`,
        private: false,
        cloneUrl: `https://github.com/${owner}/${name}.git`,
        htmlUrl: `https://github.com/${owner}/${name}`,
      };
    }
  }
  return null;
}

/** What the GitHub tab can do right now (pure; see GitHubTab). */
export type GitHubPickerState =
  | { kind: "loading" }
  | { kind: "unavailable"; problem?: string }
  | { kind: "connect"; reconnect: boolean }
  | { kind: "install"; login?: string }
  | { kind: "ready" };

export function gitHubPickerState(
  data: GitHubIntegration | undefined,
  loading: boolean,
): GitHubPickerState {
  if (loading && !data) return { kind: "loading" };
  if (!data || !data.appConfigured) return { kind: "unavailable", problem: data?.configProblem };
  const live = data.installations.filter((i) => !i.suspended);
  if (live.length > 0) return { kind: "ready" };
  if (!data.account || !data.account.connected) {
    return { kind: "connect", reconnect: Boolean(data.account && !data.account.connected) };
  }
  return { kind: "install", login: data.account.login };
}
