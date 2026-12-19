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
  /https?:\/\/(?:www\.)?github\.com\/([A-Za-z0-9._-]+)\/([A-Za-z0-9._-]+)\/pull\/(\d+)(?:[/?#][^\s)"'<>`\]}]*)?/gi;
const GITLAB_MR_URL_RE =
  /https?:\/\/([A-Za-z0-9._-]+(?::\d+)?)\/([A-Za-z0-9._-]+(?:\/[A-Za-z0-9._-]+)+)\/-\/merge_requests\/(\d+)(?:[/?#][^\s)"'<>`\]}]*)?/gi;

function hostFromUrl(url: string | undefined): string {
  if (!url) return "github.com";
  const m = /^https?:\/\/([^/\s]+)/i.exec(url.trim());
  const h = (m?.[1] ?? "github.com").toLowerCase();
  return h === "www.github.com" ? "github.com" : h;
}

function prKey(fullRepo: string, number: number, hostOrUrl?: string): string {
  const host = hostOrUrl?.includes("://")
    ? hostFromUrl(hostOrUrl)
    : (hostOrUrl?.toLowerCase() || "github.com");
  return `${host}/${fullRepo.toLowerCase()}#${number}`;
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

/** Extract unique GitHub PR and GitLab MR URLs from arbitrary text (tool output, markdown, etc.). */
export function extractPullRequestRefsFromText(
  text: string | undefined,
): ExtractedPullRequestRef[] {
  if (!text || (!text.includes("github.com/") && !text.includes("/-/merge_requests/"))) return [];
  const seen = new Set<string>();
  const out: ExtractedPullRequestRef[] = [];
  if (text.includes("github.com/")) {
    GITHUB_PR_URL_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = GITHUB_PR_URL_RE.exec(text)) !== null) {
      const owner = match[1];
      const repo = match[2];
      const num = Number.parseInt(match[3] ?? "", 10);
      if (!owner || !repo || !Number.isFinite(num) || num <= 0) continue;
      const fullRepo = `${owner}/${repo}`;
      const key = prKey(fullRepo, num, "github.com");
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
  }
  if (text.includes("/-/merge_requests/")) {
    GITLAB_MR_URL_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = GITLAB_MR_URL_RE.exec(text)) !== null) {
      const host = match[1]?.toLowerCase();
      const fullRepo = match[2];
      const num = Number.parseInt(match[3] ?? "", 10);
      if (!host || host === "github.com" || !fullRepo || !Number.isFinite(num) || num <= 0) continue;
      const parts = fullRepo.split("/");
      const repo = parts[parts.length - 1];
      const owner = parts.slice(0, -1).join("/");
      if (!owner || !repo) continue;
      const key = prKey(fullRepo, num, host);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({
        owner,
        repo,
        fullRepo,
        number: num,
        url: `https://${host}/${fullRepo}/-/merge_requests/${num}`,
      });
    }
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
      const key = prKey(ref.fullRepo, ref.number, ref.url);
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
      const key = prKey(ref.fullRepo, ref.number, ref.url);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(ref);
    }
  }
  return out;
}

/** A tool call that opens a pull request: `gh pr create`, `ton prs create`, a create-PR MCP tool. */
const CREATE_PR_CALL_RE =
  /\bgh\s+pr\s+create\b|\bton\s+prs?\s+create\b|\bhub\s+pull-request\b|create_pull_request|pull_request_create/i;
/** Output of a PR-creating command, for subagent steps that do not record the command. */
const CREATED_PR_OUTPUT_RE = /\bcreated\s+(?:draft\s+)?(?:pr|pull\s+request)\b/i;

function stringifyValue(value: unknown): string | undefined {
  if (typeof value === "string") return value;
  if (value == null) return undefined;
  try {
    return JSON.stringify(value);
  } catch {
    return undefined;
  }
}

const createdPrRefCache = new WeakMap<ChatBlock, ExtractedPullRequestRef[]>();

function extractCreatedPullRequestRefsFromBlock(blk: ChatBlock): ExtractedPullRequestRef[] {
  const cached = createdPrRefCache.get(blk);
  if (cached) return cached;
  const sources: Array<string | undefined> = [];
  if (blk.kind === "tool_call") {
    if (CREATE_PR_CALL_RE.test(`${blk.toolName} ${stringifyValue(blk.input) ?? ""}`)) {
      sources.push(stringifyValue(blk.output));
    }
  } else if (blk.kind === "task") {
    for (const step of blk.task.steps ?? []) {
      if (step.kind !== "tool_call" || typeof step.output !== "string") continue;
      const call = `${step.toolName ?? ""} ${step.title ?? ""} ${step.content ?? ""}`;
      if (CREATE_PR_CALL_RE.test(call) || CREATED_PR_OUTPUT_RE.test(step.output)) {
        sources.push(step.output);
      }
    }
  }
  const refs = collectFromStrings(sources);
  createdPrRefCache.set(blk, refs);
  return refs;
}

/**
 * GitHub PR links a thread opened itself: the output of PR-creating tool calls in its transcript,
 * including its subagents'. Unlike `extractPullRequestRefsFromBlocks`, URLs that only appear in
 * listings (`ton prs list`, `gh pr list`) or in prose are ignored.
 */
export function extractCreatedPullRequestRefsFromBlocks(
  blocks: readonly ChatBlock[],
): ExtractedPullRequestRef[] {
  const seen = new Set<string>();
  const out: ExtractedPullRequestRef[] = [];
  for (const blk of blocks) {
    for (const ref of extractCreatedPullRequestRefsFromBlock(blk)) {
      const key = prKey(ref.fullRepo, ref.number, ref.url);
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
      byKey.set(prKey(pr.fullRepo, pr.number, pr.host || pr.url), pr);
    }
  }
  return refs.map((ref) => {
    const live = byKey.get(prKey(ref.fullRepo, ref.number, ref.url));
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

/** Format a PR/MR label (`repo#137` for PRs, `repo!19` for GitLab MRs; `#137` / `!19` when compact). */
export function formatPRLabel(pr: PullRequestInfo, compact = false): string {
  const sigil = pr.kind === "mr" || pr.hostKind === "gitlab" ? "!" : "#";
  if (compact || !pr.repo) return `${sigil}${pr.number}`;
  return `${pr.repo}${sigil}${pr.number}`;
}
