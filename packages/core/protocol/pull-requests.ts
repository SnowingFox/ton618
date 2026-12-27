export type PullRequestState = "open" | "draft" | "merged" | "closed";

export interface PullRequestInfo {
  number: number;
  repo?: string;
  fullRepo?: string;
  hostKind?: "github" | "gitlab" | (string & {});
  host?: string;
  kind?: "pr" | "mr" | (string & {});
  title?: string;
  url: string;
  state: PullRequestState;
  isDraft?: boolean;
  headBranch?: string;
  baseBranch?: string;
  reviewDecision?: string;
  additions?: number;
  deletions?: number;
  updatedAt?: string;
  /** RFC 3339: when a merged PR/MR was merged. */
  mergedAt?: string;
  /** RFC 3339: when a closed (or merged) PR/MR was closed. */
  closedAt?: string;
  stackId?: string;
  stackPosition?: number;
  stackSize?: number;
  stackParentNumber?: number;
  checksState?: "passing" | "failing" | "pending" | "none" | string;
  matchedThreadIds?: string[];
  /** Bot issues this PR/MR is linked to (bot PR scoping). */
  matchedIssueCodes?: string[];
}

export interface ProjectPullRequestsResponse {
  projectId: string;
  repo?: string;
  pullRequests: PullRequestInfo[];
  /** Repositories whose Git host gave no answer in time: nobody knows what is there. */
  missing?: string[];
}

export interface ThreadPullRequestsResponse {
  threadId: string;
  branch?: string;
  repo?: string;
  branchPr?: PullRequestInfo;
  pullRequests: PullRequestInfo[];
  /** Repositories whose Git host gave no answer in time: nobody knows what is there. */
  missing?: string[];
}
