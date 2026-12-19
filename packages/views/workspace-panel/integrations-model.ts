import type {
  ConversationMessage,
  IntegrationActiveThread,
  IntegrationConversation,
  IntegrationProviderSummary,
  BotIntegrations,
  Issue,
  PullRequestInfo,
} from "@galaxia/core";

/**
 * Sub-views of a connection, in order: Progress first and selected by default (TON-90), then
 * what is finished, then the conversations themselves.
 */
export const INTEGRATION_VIEWS = ["Progress", "Finished", "Conversations"] as const;
export type IntegrationView = (typeof INTEGRATION_VIEWS)[number];
export const DEFAULT_INTEGRATION_VIEW: IntegrationView = INTEGRATION_VIEWS[0];

/**
 * The quiet second line of a conversation row: what is running and the issues, else for a DM
 * the galaxia account the person linked (a hint; the row itself shows their Lark name).
 */
export function conversationSubtitle(
  c: Pick<IntegrationConversation, "kind" | "workingThreadCount" | "activeCrewCount" | "issueCount" | "linkedUserName">,
): string {
  const meta = conversationMetaLine(c);
  if (meta) return meta;
  const linked = c.linkedUserName?.trim();
  return c.kind === "dm" && linked ? `Linked to ${linked}` : "";
}

/** Filter chips of the Integrations view. */
export type IntegrationFilter = "all" | "dms" | "groups" | "needs_you";

export const INTEGRATION_FILTERS: readonly { id: IntegrationFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "dms", label: "DMs" },
  { id: "groups", label: "Groups" },
  { id: "needs_you", label: "Needs you" },
];

/** Groups include topics (a topic is a thread inside a group chat). */
export function isGroupConversation(c: Pick<IntegrationConversation, "kind">): boolean {
  return c.kind === "group" || c.kind === "topic";
}

export function matchesIntegrationFilter(
  c: Pick<IntegrationConversation, "kind" | "status">,
  filter: IntegrationFilter,
): boolean {
  switch (filter) {
    case "dms":
      return c.kind === "dm";
    case "groups":
      return isGroupConversation(c);
    case "needs_you":
      return c.status === "needs_you";
    default:
      return true;
  }
}

export function filterIntegrationConversations<T extends Pick<IntegrationConversation, "kind" | "status">>(
  list: readonly T[],
  filter: IntegrationFilter,
): T[] {
  return list.filter((c) => matchesIntegrationFilter(c, filter));
}

export function countIntegrationFilters(
  list: readonly Pick<IntegrationConversation, "kind" | "status">[],
): Record<IntegrationFilter, number> {
  const out: Record<IntegrationFilter, number> = { all: list.length, dms: 0, groups: 0, needs_you: 0 };
  for (const c of list) {
    if (c.kind === "dm") out.dms += 1;
    if (isGroupConversation(c)) out.groups += 1;
    if (c.status === "needs_you") out.needs_you += 1;
  }
  return out;
}

/** The tab badge: conversations that need you or have unread messages. */
/** The Integrations tab badge: conversations waiting on the owner. Unread or busy chats don't count. */
export function integrationAttentionCount(
  list: readonly Pick<IntegrationConversation, "status" | "muted">[],
): number {
  return list.filter((c) => !c.muted && c.status === "needs_you").length;
}

function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

export function integrationSummaryLine(providers: BotIntegrations["providers"]): string {
  const count = providers.reduce((n, p) => n + p.dms + p.groups, 0);
  if (!providers.length) return "Connect Lark / Feishu";
  const label = providers.length === 1 ? providers[0]!.label : plural(providers.length, "integration");
  return `${label} · ${plural(count, "conversation")}`;
}

/** "2 threads working · 1 issue", leaving out zero counts; "" when the conversation is quiet. */
export function conversationMetaLine(c: Pick<IntegrationConversation, "workingThreadCount" | "activeCrewCount" | "issueCount">): string {
  const working = c.workingThreadCount ?? c.activeCrewCount;
  const parts: string[] = [];
  if (working > 0) parts.push(`${plural(working, "thread")} working`);
  if (c.issueCount > 0) parts.push(plural(c.issueCount, "issue"));
  return parts.join(" · ");
}

/** A captain may have several connections to the same provider. Scope all work by conversation. */
export function integrationProgress(data: BotIntegrations, connectorId: string) {
  const conversations = data.conversations.filter((c) => c.connectorId === connectorId);
  const ids = new Set(conversations.map((c) => c.id));
  const active = (data.activeThreads ?? []).filter((t) => ids.has(t.conversationId));
  return {
    running: active.filter((t) => t.status === "running"),
    attention: active.filter((t) => t.status !== "running"),
    issueCodes: [...new Set(conversations.flatMap((c) => c.issueCodes ?? []))],
    threadIds: conversations.flatMap((c) => [...(c.threadId ? [c.threadId] : []), ...(c.crewThreadIds ?? [])]),
  };
}

/** Who said a line: "You" for owner replies, the captain for its own, else the sender. */
export function messageAuthor(m: Pick<ConversationMessage, "direction" | "senderKind" | "senderName">, botName: string, providerLabel = "Lark"): string {
  if (m.senderKind === "owner") return "You";
  if (m.senderKind === "connector") return providerLabel;
  if (m.direction === "out" || m.senderKind === "bot") return botName || "Captain";
  return m.senderName?.trim() || "Someone";
}

/** Last activity time of a conversation (last line, else the row's update time). */
export function conversationActivityAt(c: Pick<IntegrationConversation, "lastMessage" | "meta" | "updatedAt">): string {
  return c.lastMessage?.createdAt || c.meta.lastMessageAt || c.updatedAt;
}

/** PRs that belong to a conversation: linked to its issues or opened by its crew. */
export function conversationPullRequests(
  prs: readonly PullRequestInfo[],
  issueCodes: readonly string[],
  crewIds: readonly string[],
): PullRequestInfo[] {
  if (issueCodes.length === 0 && crewIds.length === 0) return [];
  const codes = new Set(issueCodes);
  const crew = new Set(crewIds);
  return prs.filter(
    (pr) =>
      (pr.matchedIssueCodes ?? []).some((c) => codes.has(c)) ||
      (pr.matchedThreadIds ?? []).some((id) => crew.has(id)),
  );
}

/** The compact one-line strip on the captain's main chat when integration chats need the owner. */
export interface IntegrationNeedsYouNotice {
  text: string;
  /** Set when exactly one conversation needs you: open its thread directly. */
  threadId?: string;
  count: number;
  label: string;
}

/**
 * What the main chat shows when non-muted integration conversations need the owner: "Alice needs
 * you" for one, "Lark · 2 conversations need you" for several; null when none.
 */
export function integrationNeedsYouNotice(
  list: readonly Pick<IntegrationConversation, "status" | "muted" | "name" | "threadId" | "connectorKind">[],
  label = "Lark",
): IntegrationNeedsYouNotice | null {
  const needing = list.filter((c) => !c.muted && c.status === "needs_you");
  if (needing.length === 0) return null;
  if (needing.length === 1) {
    const only = needing[0]!;
    return {
      text: `${only.name?.trim() || `A ${label} chat`} needs you`,
      threadId: only.threadId || undefined,
      count: 1,
      label,
    };
  }
  return { text: `${label} · ${needing.length} conversations need you`, count: needing.length, label };
}

/** Rows per page in every Integrations list; "Show N more" adds the next page. */
export const INTEGRATION_PAGE_SIZE = 20;

/** The first `pages` pages of a list and how many rows are left after them. */
export function pageOf<T>(
  list: readonly T[],
  pages: number,
  size: number = INTEGRATION_PAGE_SIZE,
): { items: T[]; remaining: number } {
  const shown = Math.max(1, Math.floor(pages)) * Math.max(1, Math.floor(size));
  return { items: list.slice(0, shown), remaining: Math.max(0, list.length - shown) };
}

/** One row of the Finished view: a done issue or a finished crew thread. */
export type IntegrationFinishedItem =
  | { kind: "issue"; id: string; at: string; issue: Issue; conversationName?: string }
  | { kind: "thread"; id: string; at: string; thread: IntegrationActiveThread };

function timeOf(iso: string | undefined): number {
  const t = iso ? Date.parse(iso) : Number.NaN;
  return Number.isNaN(t) ? 0 : t;
}

/**
 * What a connection's conversations finished: their done issues (from `issues`, the captain's
 * loaded issues) and the crew threads whose last turn completed, newest first.
 */
export function integrationFinished(
  data: Pick<BotIntegrations, "conversations" | "finishedThreads">,
  connectorId: string,
  issues: readonly Issue[],
): IntegrationFinishedItem[] {
  const conversations = data.conversations.filter((c) => c.connectorId === connectorId);
  const ids = new Set(conversations.map((c) => c.id));
  const conversationByCode = new Map<string, string>();
  for (const c of conversations) {
    for (const code of c.issueCodes ?? []) {
      if (!conversationByCode.has(code)) conversationByCode.set(code, c.name);
    }
  }
  const items: IntegrationFinishedItem[] = [];
  for (const issue of issues) {
    if (issue.status !== "done" || !conversationByCode.has(issue.code)) continue;
    items.push({
      kind: "issue",
      id: issue.id,
      at: issue.updatedAt || issue.createdAt,
      issue,
      conversationName: conversationByCode.get(issue.code),
    });
  }
  for (const thread of data.finishedThreads ?? []) {
    if (!ids.has(thread.conversationId)) continue;
    items.push({ kind: "thread", id: thread.id, at: thread.lastActivityAt ?? "", thread });
  }
  return items.sort((a, b) => timeOf(b.at) - timeOf(a.at) || a.id.localeCompare(b.id));
}

const WEEK_MS = 7 * 24 * 60 * 60 * 1000;

/** The Finished view's counts. Totals come from the server; "this week" from the listed rows. */
export function integrationFinishedStats(
  items: readonly IntegrationFinishedItem[],
  provider: Pick<IntegrationProviderSummary, "doneIssues" | "completedThreads">,
  now: number = Date.now(),
): { issuesDone: number; threadsFinished: number; thisWeek: number } {
  let issues = 0;
  let threads = 0;
  let thisWeek = 0;
  for (const item of items) {
    if (item.kind === "issue") issues += 1;
    else threads += 1;
    if (now - timeOf(item.at) <= WEEK_MS && timeOf(item.at) > 0) thisWeek += 1;
  }
  return {
    issuesDone: Math.max(provider.doneIssues ?? 0, issues),
    threadsFinished: Math.max(provider.completedThreads ?? 0, threads),
    thisWeek,
  };
}

/** Progress lists open work only: done or cancelled issues move to Finished. Unloaded codes stay. */
export function openIssueCodes(codes: readonly string[], byCode: ReadonlyMap<string, Pick<Issue, "status">>): string[] {
  return codes.filter((code) => {
    const status = byCode.get(code)?.status;
    return status !== "done" && status !== "cancelled";
  });
}
