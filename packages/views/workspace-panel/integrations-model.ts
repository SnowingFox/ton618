import type {
  ConversationMessage,
  IntegrationConversation,
  IntegrationProviderSummary,
  PullRequestInfo,
} from "@ton618/core";

/** Perspective switch inside the Integrations tab. */
export type IntegrationViewMode = "overview" | "conversations";

/** Filter chips of the Integrations Conversations view. */
export type IntegrationFilter = "all" | "dms" | "groups" | "needs_you";

export const INTEGRATION_FILTERS: readonly { id: IntegrationFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "dms", label: "DMs" },
  { id: "groups", label: "Groups" },
  { id: "needs_you", label: "Needs you" },
];

const RAW_LARK_ID_PREFIXES = ["ou_", "on_", "oc_", "om_", "cli_"] as const;

/** True when a string looks like an opaque Lark identifier (e.g. `ou_54f46a...`). */
export function looksLikeLarkRawId(value: string | undefined | null): boolean {
  const t = (value ?? "").trim();
  if (t.length < 10 || /\s/.test(t)) return false;
  return RAW_LARK_ID_PREFIXES.some((prefix) => t.startsWith(prefix));
}

/** Strips trailing `(ou_...)` suffixes and rejects raw opaque Lark identifiers. */
export function cleanLarkDisplayName(value: string | undefined | null): string {
  let t = (value ?? "").trim();
  if (!t) return "";
  const idx = t.lastIndexOf(" (");
  if (idx > 0 && t.endsWith(")")) {
    const inner = t.slice(idx + 2, -1).trim();
    if (looksLikeLarkRawId(inner)) {
      t = t.slice(0, idx).trim();
    }
  }
  return looksLikeLarkRawId(t) ? "" : t;
}

/** Human-readable conversation title, guaranteed never to show a raw `ou_...` open_id. */
export function safeConversationName(
  c: Pick<IntegrationConversation, "name" | "displayName" | "kind" | "meta">,
  cloudLabel = "Feishu",
): string {
  const fromName = cleanLarkDisplayName(c.name);
  if (fromName) return fromName;
  const fromDisplay = cleanLarkDisplayName(c.displayName);
  if (fromDisplay) return c.kind === "topic" ? `${fromDisplay} · topic` : fromDisplay;
  const fromSender = cleanLarkDisplayName(c.meta?.sender);
  if (fromSender) return fromSender;
  if (c.kind === "topic") return "Group topic";
  if (c.kind === "group") return "Group chat";
  return `${cloudLabel || "Lark"} user`;
}

/** Up to two initials for a monogram fallback avatar. */
export function conversationInitials(name: string): string {
  const cleaned = name.replace(/\s*·\s*topic$/i, "").trim();
  if (!cleaned) return "?";
  const words = cleaned.split(/\s+/).filter(Boolean);
  if (words.length >= 2) {
    return `${words[0]![0]}${words[1]![0]}`.toUpperCase();
  }
  // CJK single word or single Latin word: take up to 2 leading characters (1 for CJK).
  const first = words[0]!;
  if (/[぀-ヿ㐀-鿿]/.test(first)) {
    return first.slice(0, 1);
  }
  return first.slice(0, 2).toUpperCase();
}

export interface ConversationWorkStats {
  workingThreads: number;
  completedThreads: number;
  openIssues: number;
  doneIssues: number;
  totalIssues: number;
}

/** Normalized per-conversation live thread & issue counts (works with both new & older servers). */
export function conversationWorkStats(
  c: Pick<
    IntegrationConversation,
    | "status"
    | "threadStatus"
    | "crewCount"
    | "activeCrewCount"
    | "workingThreadCount"
    | "completedCrewCount"
    | "issueCount"
    | "openIssueCount"
    | "doneIssueCount"
  >,
): ConversationWorkStats {
  const inferredWorking =
    (c.threadStatus === "running" || c.status === "running" ? 1 : 0) +
    (c.activeCrewCount ?? 0);
  const workingThreads =
    typeof c.workingThreadCount === "number" ? c.workingThreadCount : inferredWorking;
  const completedThreads =
    typeof c.completedCrewCount === "number"
      ? c.completedCrewCount
      : Math.max(0, (c.crewCount ?? 0) - (c.activeCrewCount ?? 0));
  const doneIssues = c.doneIssueCount ?? 0;
  const openIssues =
    typeof c.openIssueCount === "number"
      ? c.openIssueCount
      : Math.max(0, (c.issueCount ?? 0) - doneIssues);
  const totalIssues = Math.max(c.issueCount ?? 0, openIssues + doneIssues);
  return { workingThreads, completedThreads, openIssues, doneIssues, totalIssues };
}

export interface IntegrationOverviewTotals {
  workingThreads: number;
  completedTasks: number;
  needsYou: number;
  openIssues: number;
  doneIssues: number;
  conversations: number;
}

/** Aggregated Overview metrics across a provider's conversations. */
export function providerOverviewTotals(
  provider: IntegrationProviderSummary,
  conversations: readonly IntegrationConversation[],
): IntegrationOverviewTotals {
  const mine = conversations.filter((c) => c.connectorId === provider.connectorId);
  let workingThreads = 0;
  let completedThreads = 0;
  let openIssues = 0;
  let doneIssues = 0;
  let needsYou = 0;
  for (const c of mine) {
    const s = conversationWorkStats(c);
    workingThreads += s.workingThreads;
    completedThreads += s.completedThreads;
    openIssues += s.openIssues;
    doneIssues += s.doneIssues;
    if (c.status === "needs_you" && !c.muted) needsYou += 1;
  }
  const finalWorking =
    typeof provider.workingThreads === "number" ? provider.workingThreads : workingThreads;
  const finalCompletedThreads =
    typeof provider.completedThreads === "number" ? provider.completedThreads : completedThreads;
  const finalOpenIssues =
    typeof provider.openIssues === "number" ? provider.openIssues : openIssues;
  const finalDoneIssues =
    typeof provider.doneIssues === "number" ? provider.doneIssues : doneIssues;
  return {
    workingThreads: finalWorking,
    completedTasks: finalCompletedThreads + finalDoneIssues,
    needsYou: Math.max(provider.needsYou ?? 0, needsYou),
    openIssues: finalOpenIssues,
    doneIssues: finalDoneIssues,
    conversations: mine.length,
  };
}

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

/** The + menu badge: conversations that need you or have unread messages. */
export function integrationAttentionCount(
  list: readonly Pick<IntegrationConversation, "status" | "unread" | "muted">[],
): number {
  return list.filter((c) => !c.muted && (c.status === "needs_you" || c.unread)).length;
}

function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/**
 * The Overview summary line of one provider: "Lark · 2 DMs · 1 group · 3 active · 1 issue today".
 * DMs and groups always show; active and issues only when non-zero.
 */
export function integrationSummaryParts(p: IntegrationProviderSummary): string[] {
  const parts = [p.label || "Lark", plural(p.dms, "DM"), plural(p.groups, "group")];
  if (p.active > 0) parts.push(`${p.active} active`);
  if (p.issuesToday > 0) parts.push(`${plural(p.issuesToday, "issue")} today`);
  return parts;
}

export function integrationSummaryLine(p: IntegrationProviderSummary): string {
  return integrationSummaryParts(p).join(" · ");
}

/** "2 crew · 1 issue" under a conversation row ("" when neither). */
export function conversationMetaLine(
  c: Pick<IntegrationConversation, "crewCount" | "issueCount">,
): string {
  const parts: string[] = [];
  if (c.crewCount > 0) parts.push(`${c.crewCount} crew`);
  if (c.issueCount > 0) parts.push(plural(c.issueCount, "issue"));
  return parts.join(" · ");
}

/** Who said a line: "You" for owner replies, the captain for its own, else the sender (never raw open_id). */
export function messageAuthor(m: Pick<ConversationMessage, "direction" | "senderKind" | "senderName">, botName: string): string {
  if (m.senderKind === "owner") return "You";
  if (m.senderKind === "connector") return "Lark";
  if (m.direction === "out" || m.senderKind === "bot") return botName || "Captain";
  return cleanLarkDisplayName(m.senderName) || "Someone";
}

/** Row preview: the last line, prefixed with its author when it went out ("You: …"). */
export function conversationPreview(
  c: Pick<IntegrationConversation, "lastMessage" | "meta">,
  botName: string,
): string {
  const m = c.lastMessage;
  if (!m) return c.meta.lastMessageText?.trim() ?? "";
  const text = m.text.replace(/\s+/g, " ").trim();
  if (m.direction === "out") return `${messageAuthor(m, botName)}: ${text}`;
  return text;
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
    const clean = cleanLarkDisplayName(only.name);
    return {
      text: `${clean || `A ${label} chat`} needs you`,
      threadId: only.threadId || undefined,
      count: 1,
      label,
    };
  }
  return { text: `${label} · ${needing.length} conversations need you`, count: needing.length, label };
}
