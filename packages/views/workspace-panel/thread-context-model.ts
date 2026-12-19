import type { Issue, PullRequestInfo } from "@galaxia/core";
import {
  extractPullRequestRefsFromText,
  resolvePullRequestRefs,
  type ExtractedPullRequestRef,
} from "../git/pr-refs";

/**
 * Issues bound to a thread: the ones assigned to it first (the first is its primary issue,
 * the one `$GALAXIA_ISSUE_CODE` names), then the ones that only link it. Input order is kept
 * within each group and duplicates are dropped.
 */
export function orderThreadIssues(issues: readonly Issue[], threadId: string): Issue[] {
  const seen = new Set<string>();
  const assigned: Issue[] = [];
  const linked: Issue[] = [];
  for (const issue of issues) {
    if (seen.has(issue.id)) continue;
    seen.add(issue.id);
    if (issue.assignedThreadId === threadId) assigned.push(issue);
    else linked.push(issue);
  }
  return [...assigned, ...linked];
}

/** Dedupe key for a pull request URL: lowercased, without query, fragment or trailing slash. */
export function pullRequestUrlKey(url: string | undefined): string {
  return (url ?? "")
    .trim()
    .replace(/[?#].*$/, "")
    .replace(/\/+$/, "")
    .toLowerCase();
}

/** GitHub PR refs from the `pr` links of the given issues (by URL, else owner/repo + number). */
export function issuePullRequestRefs(issues: readonly Issue[]): ExtractedPullRequestRef[] {
  const out: ExtractedPullRequestRef[] = [];
  for (const issue of issues) {
    for (const link of issue.links ?? []) {
      if (link.kind !== "pr") continue;
      const fromUrl = extractPullRequestRefsFromText(link.prUrl)[0];
      if (fromUrl) {
        out.push(fromUrl);
        continue;
      }
      const repo = link.repo?.trim() ?? "";
      const [owner, name, ...extra] = repo.split("/");
      if (!owner || !name || extra.length > 0 || !link.prNumber || link.prNumber <= 0) continue;
      out.push({
        owner,
        repo: name,
        fullRepo: `${owner}/${name}`,
        number: link.prNumber,
        url: `https://github.com/${owner}/${name}/pull/${link.prNumber}`,
      });
    }
  }
  return out;
}

export interface ThreadPullRequestSources {
  /** The open (or latest) PR whose head is the thread's branch. */
  branchPr?: PullRequestInfo;
  /** PR links created or reported in the thread's transcript. */
  transcriptRefs?: readonly ExtractedPullRequestRef[];
  /** Issues the thread is bound to; their `pr` links count as the thread's PRs. */
  issues?: readonly Issue[];
  /** Recent PRs of the thread's repository, used only to fill in state and title. */
  repoPRs?: readonly PullRequestInfo[];
}

/**
 * The pull requests that belong to one thread: its branch PR, the PRs its transcript opened or
 * reported, and the PRs linked to its issues, deduped by URL in that order. Other PRs of the
 * repository are never included; they only enrich the refs above with live state and titles.
 */
export function collectThreadPullRequests({
  branchPr,
  transcriptRefs = [],
  issues = [],
  repoPRs = [],
}: ThreadPullRequestSources): PullRequestInfo[] {
  const seen = new Set<string>();
  const out: PullRequestInfo[] = [];
  const add = (pr: PullRequestInfo) => {
    const key = pullRequestUrlKey(pr.url);
    if (!key || seen.has(key)) return;
    seen.add(key);
    out.push(pr);
  };
  if (branchPr) add(branchPr);
  for (const pr of resolvePullRequestRefs(transcriptRefs, repoPRs)) add(pr);
  for (const pr of resolvePullRequestRefs(issuePullRequestRefs(issues), repoPRs)) add(pr);
  return out;
}
