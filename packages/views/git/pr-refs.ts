import type {
  BackgroundTask,
  ChatBlock,
  PullRequestInfo,
  PullRequestState,
  ToolCallBlock,
} from "@ton618/core";

export interface ExtractedPullRequestRef {
  owner: string;
  repo: string;
  fullRepo: string;
  number: number;
  url: string;
}

const GITHUB_PR_URL_RE =
  /https?:\/\/github\.com\/([A-Za-z0-9._-]+)\/([A-Za-z0-9._-]+)\/pull\/(\d+)(?:[/?#][^\s)"'<>`\]}]*)?/gi;

function prKey(fullRepo: string, number: number): string {
  return `${fullRepo.toLowerCase()}#${number}`;
}

function prStateRank(state: PullRequestState): number {
  switch (state) {
    case "open":
      return 0;
    case "draft":
      return 1;
    case "merged":
      return 2;
    case "closed":
      return 3;
    default:
      return 4;
  }
}

/** Extract unique GitHub PR URLs from arbitrary text (tool output, markdown, etc.). */
export function extractPullRequestRefsFromText(
  text: string | undefined,
): ExtractedPullRequestRef[] {
  if (!text || !text.includes("github.com/")) return [];
  const seen = new Set<string>();
  const out: ExtractedPullRequestRef[] = [];
  GITHUB_PR_URL_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = GITHUB_PR_URL_RE.exec(text)) !== null) {
    const owner = match[1];
    const repo = match[2];
    const num = Number.parseInt(match[3] ?? "", 10);
    if (!owner || !repo || !Number.isFinite(num) || num <= 0) continue;
    const fullRepo = `${owner}/${repo}`;
    const key = prKey(fullRepo, num);
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      owner,
      repo,
      fullRepo,
      number: num,
      url: `https://github.com/${owner}/${repo}/pull/${num}`,
    });
  }
  return out;
}

function collectFromStrings(
  sources: Iterable<string | undefined>,
): ExtractedPullRequestRef[] {
  const seen = new Set<string>();
  const out: ExtractedPullRequestRef[] = [];
  for (const src of sources) {
    for (const ref of extractPullRequestRefsFromText(src)) {
      const key = prKey(ref.fullRepo, ref.number);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(ref);
    }
  }
  return out;
}

/** Extract GitHub PR links opened or reported by a subagent (steps, output, messages). */
export function extractPullRequestRefsFromTask(
  task: BackgroundTask,
  toolCall?: ToolCallBlock,
): ExtractedPullRequestRef[] {
  const sources: Array<string | undefined> = [
    task.output,
    (task as unknown as { summary?: string }).summary,
  ];
  if (toolCall && typeof toolCall.output === "string") {
    sources.push(toolCall.output);
  }
  for (const step of task.steps ?? []) {
    if (typeof step.output === "string") sources.push(step.output);
    if (typeof step.content === "string") sources.push(step.content);
  }
  for (const msg of task.messages ?? []) {
    if (msg.direction === "from_subagent") sources.push(msg.text);
  }
  return collectFromStrings(sources);
}

const blockPrRefCache = new WeakMap<ChatBlock, ExtractedPullRequestRef[]>();

function extractPullRequestRefsFromSingleBlock(
  blk: ChatBlock,
): ExtractedPullRequestRef[] {
  const cached = blockPrRefCache.get(blk);
  if (cached) return cached;
  const sources: Array<string | undefined> = [];
  if (blk.kind === "text") {
    sources.push(blk.content);
  } else if (blk.kind === "tool_call") {
    if (typeof blk.output === "string") sources.push(blk.output);
  } else if (blk.kind === "task") {
    sources.push(blk.task.output);
    sources.push((blk.task as unknown as { summary?: string }).summary);
    for (const step of blk.task.steps ?? []) {
      if (typeof step.output === "string") sources.push(step.output);
      if (typeof step.content === "string") sources.push(step.content);
    }
  }
  const refs = collectFromStrings(sources);
  blockPrRefCache.set(blk, refs);
  return refs;
}

/** Extract GitHub PR links created or reported in a thread's transcript blocks. */
export function extractPullRequestRefsFromBlocks(
  blocks: readonly ChatBlock[],
): ExtractedPullRequestRef[] {
  const seen = new Set<string>();
  const out: ExtractedPullRequestRef[] = [];
  for (const blk of blocks) {
    for (const ref of extractPullRequestRefsFromSingleBlock(blk)) {
      const key = prKey(ref.fullRepo, ref.number);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(ref);
    }
  }
  return out;
}

/**
 * Enrich extracted URL refs against live repo PR metadata from the server so
 * badges show accurate state (`open` / `draft` / `merged` / `closed`) and title.
 */
export function resolvePullRequestRefs(
  refs: readonly ExtractedPullRequestRef[],
  repoPRs?: readonly PullRequestInfo[],
): PullRequestInfo[] {
  if (refs.length === 0) return [];
  const byKey = new Map<string, PullRequestInfo>();
  for (const pr of repoPRs ?? []) {
    if (pr.fullRepo && pr.number) {
      byKey.set(prKey(pr.fullRepo, pr.number), pr);
    }
  }
  return refs.map((ref) => {
    const live = byKey.get(prKey(ref.fullRepo, ref.number));
    if (live) return live;
    return {
      number: ref.number,
      repo: ref.repo,
      fullRepo: ref.fullRepo,
      url: ref.url,
      state: "open",
    };
  });
}

function isDefaultBranch(branch: string | undefined): boolean {
  const low = (branch ?? "").trim().toLowerCase();
  return !low || low === "main" || low === "master" || low === "head";
}

/** Pick the best PR matching a branch name (ignoring default branches). */
export function findPRForBranch(
  prs: readonly PullRequestInfo[] | undefined,
  branch: string | undefined,
): PullRequestInfo | undefined {
  if (!prs || prs.length === 0 || isDefaultBranch(branch)) return undefined;
  const target = branch!.trim();
  let best: PullRequestInfo | undefined;
  for (const pr of prs) {
    if (pr.headBranch !== target) continue;
    if (!best) {
      best = pr;
      continue;
    }
    const ri = prStateRank(pr.state);
    const rj = prStateRank(best.state);
    if (ri < rj || (ri === rj && pr.number > best.number)) {
      best = pr;
    }
  }
  return best;
}

/** Format a PR label in Capy style (`repo#137`, or `#137` in compact spaces). */
export function formatPRLabel(pr: PullRequestInfo, compact = false): string {
  if (compact || !pr.repo) return `#${pr.number}`;
  return `${pr.repo}#${pr.number}`;
}
