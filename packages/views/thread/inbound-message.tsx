import * as React from "react";
import { AlarmClock, CalendarClock, Check, Copy, MessageSquare, Target, Workflow } from "lucide-react";
import {
  useCaptains,
  useFleetSummary,
  useIssue,
  useThreads,
  type FleetThreadStatus,
  type Issue,
  type MessageSource,
  type MessageSourceItem,
  type MessageSourceKind,
  type Thread,
} from "@ton618/core";
import { Pressable,
  GitHubLogo,
  LarkLogo,
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  cn,
  copyText,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { IssueEntityChip, ThreadEntityChip } from "../entities/entity-chips";
import { AppLink, captainRoutePath } from "../navigation";

/* -------------------------------------------------------------------------- */
/* Model                                                                      */
/* -------------------------------------------------------------------------- */

/**
 * A message a thread received from an agent or an integration rather than its owner:
 * another thread (`ton threads tell`), a crew update, an issue comment, or a connector.
 */
export interface InboundMessage {
  kind: MessageSourceKind;
  /** Message body with the agent-facing header stripped (empty for crew updates). */
  body: string;
  /** crew_update: one row per crew thread. */
  items: MessageSourceItem[];
  /** thread: the sending thread. */
  threadId?: string;
  threadCode?: string;
  /** thread: sender title; issue_comment: issue title; connector: where. */
  title?: string;
  isBot?: boolean;
  /** issue_comment */
  issueCode?: string;
  issueStatus?: string;
  /** issue_comment author / connector sender. */
  author?: string;
  /** connector: lark | github */
  via?: string;
  /** automation / outcome */
  automationId?: string;
  automationName?: string;
  triggerKind?: string;
  outcomeId?: string;
  metric?: string;
  /** timer / automation / outcome wake-ups (RFC3339) */
  wakeupId?: string;
  setAt?: string;
  scheduledFor?: string;
}

/** Reads a Go `%q`-quoted string at the start of `s`; returns the value and the rest. */
function readQuoted(s: string): { value: string; rest: string } | null {
  if (!s.startsWith('"')) return null;
  let value = "";
  for (let i = 1; i < s.length; i++) {
    const ch = s[i]!;
    if (ch === "\\" && i + 1 < s.length) {
      const next = s[i + 1]!;
      value += next === "n" ? "\n" : next === "t" ? "\t" : next;
      i++;
      continue;
    }
    if (ch === '"') return { value, rest: s.slice(i + 1) };
    value += ch;
  }
  return null;
}

function splitHeader(text: string): { header: string; body: string } {
  const nl = text.indexOf("\n");
  if (nl < 0) return { header: text.trim(), body: "" };
  return { header: text.slice(0, nl).trim(), body: text.slice(nl + 1) };
}

const THREAD_HEADER_RE = /^\[message from ([^\s\]]+)\s*(.*)\]$/;
const ISSUE_HEADER_RE = /^\[issue (?:comment|answer)\]\s*(.*)$/;
const WAKE_HEADER_RE = /^\[(automation|outcome check|wake-up|flow stale)\]\s*(.*)$/;
const CONNECTOR_HEADER_RE = /^\[via ([^·\]]+?)\s*·\s*conversation [^·\]]*·\s*from ([^·\]]*?)\s*·\s*(.*)\]$/;
const ISSUE_REPLY_HINT_RE = /\n*\s*(?:Reply directly on the issue with|Continue the work and update)[\s\S]*$/;
const ISSUE_ANSWER_FENCE_RE = /\n?\[ton618: quoted answer data below[^\]]*\]\n(<{3,})\n([\s\S]*?)\n>{3,}(?=\s*$)/;
const CREW_LINE_STATUS_RE = /^\[([^\]]+)\]\s*/;
const CREW_LINE_BRANCH_RE = /^\(branch: ([^)]*)\)\s*/;
const ISSUE_CODE_RE = /^([A-Z][A-Z0-9]*-\d+)(?:\s+([a-z_]+))?\s*/;
/** Parses one `- TH-78 "title" [status] TON-57 in_progress (branch: x) — summary` line. */
export function parseCrewUpdateLine(line: string): MessageSourceItem | null {
  let rest = line.replace(/^\s*-\s*/, "").trim();
  if (!rest) return null;
  const codeMatch = /^(\S+)\s*/.exec(rest);
  if (!codeMatch) return null;
  const ref = codeMatch[1]!;
  rest = rest.slice(codeMatch[0].length);
  const item: MessageSourceItem = { threadId: "" };
  if (/^[A-Z][A-Z0-9]*-\d+$/.test(ref)) item.threadCode = ref;
  else item.threadId = ref;

  const quoted = readQuoted(rest);
  if (quoted) {
    item.title = quoted.value;
    rest = quoted.rest.trimStart();
  }
  const status = CREW_LINE_STATUS_RE.exec(rest);
  if (status) {
    item.status = status[1];
    rest = rest.slice(status[0].length);
  }
  const issue = ISSUE_CODE_RE.exec(rest);
  if (issue && !rest.startsWith("(branch:")) {
    item.issueCode = issue[1];
    if (issue[2]) item.issueStatus = issue[2];
    rest = rest.slice(issue[0].length);
  }
  const branch = CREW_LINE_BRANCH_RE.exec(rest);
  if (branch) {
    item.branch = branch[1];
    rest = rest.slice(branch[0].length);
  }
  const summary = rest.replace(/^—\s*/, "").trim();
  if (summary) item.summary = summary;
  return item;
}

function parseLegacy(text: string, hasFileAttachments = false): InboundMessage | null {
  const trimmed = text.replace(/^\s+/, "");
  if (!trimmed.startsWith("[")) return null;
  const { header, body } = splitHeader(trimmed);

  if (header === "[crew update]") {
    const items = body
      .split("\n")
      .filter((l) => l.trim().startsWith("-"))
      .map(parseCrewUpdateLine)
      .filter((it): it is MessageSourceItem => it !== null);
    return { kind: "crew_update", body: "", items };
  }

  const thread = THREAD_HEADER_RE.exec(header);
  if (thread) {
    const ref = thread[1]!;
    const title = readQuoted(thread[2]!.trim())?.value ?? (thread[2]!.trim() || undefined);
    const isCode = /^[A-Z][A-Z0-9]*-\d+$/.test(ref);
    return {
      kind: "thread",
      body: body.trim(),
      items: [],
      threadCode: isCode ? ref : undefined,
      threadId: isCode ? undefined : ref,
      title,
    };
  }

  const issue = ISSUE_HEADER_RE.exec(header);
  if (issue) {
    let rest = issue[1]!.trim();
    const out: InboundMessage = { kind: "issue_comment", body: "", items: [] };
    const code = /^(\S+)\s*/.exec(rest);
    if (code && !code[1]!.startsWith('"')) {
      out.issueCode = code[1];
      rest = rest.slice(code[0].length);
    }
    const quoted = readQuoted(rest);
    if (quoted) {
      out.title = quoted.value;
      rest = quoted.rest.trimStart();
    }
    const status = /^\(status: ([^)]*)\)\s*/.exec(rest);
    if (status) {
      out.issueStatus = status[1];
      rest = rest.slice(status[0].length);
    }
    const author = /^—\s*(.*?)\s+(?:commented|answered(?: your question)?):$/.exec(rest);
    if (author) out.author = author[1];
    out.body = body.replace(ISSUE_REPLY_HINT_RE, "").replace(ISSUE_ANSWER_FENCE_RE, "\n$2").trim();
    return out;
  }

  const wake = WAKE_HEADER_RE.exec(header);
  if (wake) {
    const tag = wake[1]!;
    const rest = (wake[2] ?? "").trim();
    if (tag === "automation") {
      const name = rest.split(" · ")[0]?.trim();
      return { kind: "automation", body: body.trim(), items: [], automationName: name || undefined, title: name || undefined };
    }
    if (tag === "flow stale") {
      return { kind: "flow", body: body.trim(), items: [], title: rest || undefined };
    }
    if (tag === "outcome check") {
      const metric = rest.split(" · ")[0]?.trim();
      return { kind: "outcome", body: body.trim(), items: [], metric: metric || undefined };
    }
    return { kind: "timer", body: body.trim(), items: [] };
  }

  const connector = CONNECTOR_HEADER_RE.exec(header);
  if (connector) {
    return {
      kind: "connector",
      body: stripConnectorPromptMetadata(body, hasFileAttachments),
      items: [],
      via: connector[1]!.trim(),
      author: connector[2]!.trim() || undefined,
      title: connector[3]!.trim() || undefined,
    };
  }
  return null;
}

/**
 * Returns the inbound-message view of a turn or steer message, or `null` when the owner typed
 * it. Prefers the server's structured `source`; falls back to parsing the agent-facing header
 * so history written before `source` existed renders the same way.
 */
export function resolveInboundMessage(
  text: string,
  source?: MessageSource | null,
  hasFileAttachments = false,
): InboundMessage | null {
  const legacy = parseLegacy(text ?? "", hasFileAttachments);
  if (!source) return legacy;

  const base: InboundMessage = {
    kind: source.kind,
    body:
      legacy?.kind === source.kind
        ? legacy.body
        : stripAnyHeader(text ?? "", source.kind, hasFileAttachments),
    items:
      source.items && source.items.length > 0
        ? source.items
        : legacy?.kind === "crew_update"
          ? legacy.items
          : [],
    threadId: source.threadId ?? legacy?.threadId,
    threadCode: source.threadCode ?? legacy?.threadCode,
    title: source.title ?? legacy?.title,
    isBot: source.isBot,
    issueCode: source.issueCode ?? legacy?.issueCode,
    issueStatus: source.issueStatus ?? legacy?.issueStatus,
    author: source.author ?? legacy?.author,
    via: source.via ?? legacy?.via,
    automationId: source.automationId,
    automationName: source.automationName ?? legacy?.automationName,
    triggerKind: source.triggerKind,
    outcomeId: source.outcomeId,
    metric: source.metric ?? legacy?.metric,
    wakeupId: source.wakeupId,
    setAt: source.setAt,
    scheduledFor: source.scheduledFor,
  };
  if (base.kind === "crew_update") base.body = "";
  return base;
}

const CONNECTOR_VIA_LINE_RE = /^\[via [^\]]*\]$/;
const CONNECTOR_CONTEXT_START_RE = /^\[recent group messages[^\]]*\]$/;
const CONNECTOR_CONTEXT_END_RE = /^\[end of context\]$/;
const CONNECTOR_IDS_LINE_RE = /^\[[a-z0-9_-]+ ids:[^\]]*\]$/i;
const CONNECTOR_LEGACY_LINE_RE = /^\[ton618: this conversation used to run[^\]]*\]$/;
const CONNECTOR_FILE_LINE_RE = /^\[file "[^"]*" key=[^\]]*\]$/;

/**
 * Strips agent-only connector metadata blocks (`[via ...]`, `[recent group messages ...]...[end of context]`,
 * `[<provider> ids: ...]`, `[ton618: ...]`, and duplicate `[file "..." key=...]` hints when attachments carry
 * them) across all lines (including merged queued messages) so human-facing chat bubbles display only what the
 * person wrote in Lark/Slack.
 */
export function stripConnectorPromptMetadata(body: string, hasFileAttachments = false): string {
  const lines = (body ?? "").split("\n");
  const out: string[] = [];
  let inContext = false;
  for (const line of lines) {
    const t = line.trim();
    if (inContext) {
      if (CONNECTOR_CONTEXT_END_RE.test(t)) inContext = false;
      continue;
    }
    if (CONNECTOR_CONTEXT_START_RE.test(t)) {
      inContext = true;
      continue;
    }
    if (
      CONNECTOR_VIA_LINE_RE.test(t) ||
      CONNECTOR_IDS_LINE_RE.test(t) ||
      CONNECTOR_LEGACY_LINE_RE.test(t) ||
      (hasFileAttachments && CONNECTOR_FILE_LINE_RE.test(t))
    ) {
      continue;
    }
    out.push(line);
  }
  return out.join("\n").replace(/\n{3,}/g, "\n\n").trim();
}

function stripAnyHeader(text: string, kind: MessageSourceKind, hasFileAttachments = false): string {
  const trimmed = text.replace(/^\s+/, "");
  if (!trimmed.startsWith("[")) return text.trim();
  const { body } = splitHeader(trimmed);
  if (kind === "issue_comment") return body.replace(ISSUE_REPLY_HINT_RE, "").replace(ISSUE_ANSWER_FENCE_RE, "\n$2").trim();
  if (kind === "connector") return stripConnectorPromptMetadata(body, hasFileAttachments);
  return body.trim();
}

/** Short label for a crew/turn status word. */
function statusLabel(status: string | undefined): string {
  if (!status) return "";
  return status.replace(/_/g, " ");
}

/* -------------------------------------------------------------------------- */
/* View                                                                       */
/* -------------------------------------------------------------------------- */

/* -------------------------------------------------------------------------- */
/* Sender resolution                                                          */
/* -------------------------------------------------------------------------- */

type ThreadRef = Thread | FleetThreadStatus;

function refId(t: ThreadRef): string {
  return "threadId" in t ? t.threadId : t.id;
}

/**
 * Resolves a thread by id or `TH-n` code from data the app already caches (thread list and
 * fleet summary), so a message parsed from an old text header ("TH-78") still links to the
 * thread. Only when neither has it does it search the server, archived threads included.
 */
export function useResolvedThreadRef(
  threadId: string | undefined,
  threadCode: string | undefined,
): ThreadRef | undefined {
  const fleet = useFleetSummary({ staleTime: 10_000 });
  const threads = useThreads({ archived: false, limit: 200 }, { staleTime: 30_000 });
  const code = threadCode?.trim().toUpperCase();
  const cached = React.useMemo(() => {
    const pools: ThreadRef[][] = [threads.data ?? [], fleet.data?.threads ?? []];
    for (const pool of pools) {
      const hit = pool.find(
        (t) => (threadId && refId(t) === threadId) || (code && t.code?.toUpperCase() === code),
      );
      if (hit) return hit;
    }
    return undefined;
  }, [threads.data, fleet.data?.threads, threadId, code]);
  const search = useThreads(
    { q: code || threadId, archived: true, limit: 5 },
    {
      enabled: Boolean(!cached && (code || threadId) && !threads.isLoading && !fleet.isLoading),
      staleTime: 60_000,
    },
  );
  if (cached) return cached;
  return search.data?.find(
    (t) => (threadId && t.id === threadId) || (code && t.code?.toUpperCase() === code),
  );
}

/** Thread link with the app's hover card; an ID is enough for navigation while the title loads. */
function ThreadRefChip({
  threadId,
  threadCode,
  className,
  footer,
}: {
  threadId?: string;
  threadCode?: string;
  className?: string;
  footer?: React.ReactNode;
}): React.JSX.Element | null {
  const thread = useResolvedThreadRef(threadId, threadCode);
  const ref = thread ?? (threadId ? { id: threadId, code: threadCode } : undefined);
  if (ref) return <ThreadEntityChip thread={ref} codeLabel={threadCode} className={className} footer={footer} />;
  return threadCode ? <span className={cn("font-mono tabular-nums", className)}>{threadCode}</span> : null;
}

/** Issue link with the app's hover card; plain code until the issue loads. */
function IssueRefChip({ code, className, footer }: { code: string; className?: string; footer?: React.ReactNode }): React.JSX.Element {
  const detail = useIssue(code, { staleTime: 30_000 });
  const issue: Issue | undefined = detail.data?.issue;
  if (issue) return <IssueEntityChip issue={issue} className={className} footer={footer} />;
  return <span className={cn("font-mono tabular-nums", className)}>{code}</span>;
}

function viaLabel(via: string | undefined): string {
  if (via === "lark") return "Lark";
  if (via === "github") return "GitHub";
  return via || "Connector";
}

/** Parent-moved signal of a crew update item: which stacked layers fell behind. */
export function crewStackNote(item: MessageSourceItem): string {
  const parts: string[] = [];
  if (item.stackParent && (item.stackBehind ?? 0) > 0) {
    parts.push(`${item.stackBehind} behind ${item.stackParent}`);
  }
  if (item.restackChildren && item.restackChildren.length > 0) {
    parts.push(`behind it: ${item.restackChildren.join(", ")}`);
  }
  return parts.length > 0 ? `Restack: ${parts.join("; ")}` : "";
}

/** One-line plain text of an inbound message, for the 2-line bubble. */
export function inboundPreviewText(message: InboundMessage): string {
  if (message.kind === "crew_update") {
    return message.items
      .map((it) => {
        const summary = it.summary?.replace(/^[-*•]\s+/, "").trim();
        const head = [it.title || it.threadCode, it.status && `(${statusLabel(it.status)})`]
          .filter(Boolean)
          .join(" ");
        const line = summary ? `${head}: ${summary}` : head;
        const stack = crewStackNote(it);
        return stack ? `${line} (${stack})` : line;
      })
      .join(" · ");
  }
  return message.body.replace(/\s+/g, " ").trim();
}

/** The sending thread when it is a Captain (avatar, name, id), else undefined. */
function useCaptainSender(message: InboundMessage) {
  const captains = useCaptains({ staleTime: 30_000 });
  const thread = useResolvedThreadRef(
    message.kind === "thread" ? message.threadId : undefined,
    message.kind === "thread" ? message.threadCode : undefined,
  );
  if (message.kind !== "thread") return undefined;
  const id = message.threadId || (thread ? refId(thread) : undefined);
  const code = message.threadCode?.toUpperCase();
  const card = (captains.data ?? []).find(
    (c) => (id && c.id === id) || (code && c.code?.toUpperCase() === code),
  );
  if (card) return { id: card.id, name: card.title || "Captain", avatar: card.captainAvatar, captainKind: card.captainKind };
  if (message.isBot || (thread && "isCaptain" in thread && thread.isCaptain)) {
    return { id: id ?? "", name: message.title || thread?.title || "Captain", avatar: undefined, captainKind: thread && "captainKind" in thread ? thread.captainKind : undefined };
  }
  return undefined;
}

/**
 * The lead words of a wake row, one family for every source (TON-168):
 * "Crew update from", "Comment from", "Message from", "Scheduled ·", "Reminder you set ·",
 * "Outcome check ·" (an outcome decision wake reads "Outcome ·"), "Idle steps ·" (TON-205).
 */
export function wakeLead(message: Pick<InboundMessage, "kind" | "wakeupId" | "automationId" | "triggerKind" | "setAt">): string {
  switch (message.kind) {
    case "crew_update":
      return "Crew update from";
    case "issue_comment":
      return "Comment from";
    case "automation":
      if (message.triggerKind === "manual") return "Run now ·";
      if (message.triggerKind === "test") return "Test run ·";
      if (message.triggerKind === "failure") return "Run failed ·";
      if (message.triggerKind === "approval") return "Automation ·";
      return "Scheduled ·";
    case "timer":
      return message.setAt ? "Reminder you set ·" : "Reminder you set";
    case "outcome":
      return message.wakeupId || message.automationId ? "Outcome check ·" : "Outcome ·";
    case "flow":
      return "Idle steps ·";
    default:
      return "Message from";
  }
}

/** "2h ago" for a reminder, from when it was set. */
function formatSetAgo(iso: string): string {
  const ms = Date.now() - Date.parse(iso);
  if (!Number.isFinite(ms) || ms < 0) return "";
  const m = Math.round(ms / 60_000);
  if (m < 1) return "just now";
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 48) return m % 60 && h < 6 ? `${h}h ${m % 60}m ago` : `${h}h ago`;
  return `${Math.floor(h / 24)}d ago`;
}

/**
 * "Message from …" header above an inbound bubble: a Captain shows its pixel avatar and name,
 * another thread a chat glyph and its title, both linking to the sender; issue comments and
 * connector messages keep their linked chips.
 */
function MessageFromLine({
  message,
  section,
  itemSection,
  timestamp,
}: {
  message: InboundMessage;
  /** The message section (one line, Show more) for the sender's hover card. */
  section?: React.ReactNode;
  /** crew_update: one section per crew item, shown in that chip's card. */
  itemSection?: (item: MessageSourceItem) => React.ReactNode;
  timestamp?: string;
}): React.JSX.Element {
  const captain = useCaptainSender(message);
  const thread = useResolvedThreadRef(
    message.kind === "thread" && !captain ? message.threadId : undefined,
    message.kind === "thread" && !captain ? message.threadCode : undefined,
  );
  const chipClass = "relative mx-0 text-[12px] before:absolute before:-inset-y-0.5 before:inset-x-0";
  const senderLink =
    "inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-sm text-muted-foreground-1 underline decoration-border-3 underline-offset-[3px] outline-none transition-colors hover:text-foreground hover:decoration-foreground/50 focus-visible:ring-1 focus-visible:ring-ring/40";

  let icon: React.ReactNode = <MessageSquare aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />;
  let from: React.ReactNode;
  // Whether a sender chip's own hover card carries the message (else the lead opens a card).
  let carried = false;
  switch (message.kind) {
    case "thread":
      if (captain) {
        icon = <CaptainAvatar avatar={captain.avatar} name={captain.name} seed={captain.id || captain.name} size={16} />;
        from = captain.id ? (
          <AppLink to={captainRoutePath(captain)} className={senderLink}>
            <span className="truncate">{captain.name}</span>
          </AppLink>
        ) : (
          <span className="truncate text-muted-foreground-1">{captain.name}</span>
        );
      } else {
        const title = message.title || thread?.title;
        const id = message.threadId || (thread ? refId(thread) : undefined);
        icon = null;
        from = id && title ? (
          <ThreadEntityChip variant="reference" thread={{ id, title, code: message.threadCode }} className={senderLink} footer={section} />
        ) : (
          <ThreadRefChip threadId={message.threadId} threadCode={message.threadCode} className={chipClass} footer={section} />
        );
        carried = Boolean(id || message.threadCode);
      }
      break;
    case "crew_update":
      // The crew chips carry their own thread glyph.
      if (message.items.length > 0) icon = null;
      from = message.items.length > 0 ? (
        <span className="inline-flex min-w-0 items-center gap-x-1">
          {message.items.map((it, idx) => (
            <ThreadRefChip
              key={`${it.threadId || it.threadCode}-${idx}`}
              threadId={it.threadId || undefined}
              threadCode={it.threadCode}
              className={chipClass}
              footer={itemSection?.(it)}
            />
          ))}
        </span>
      ) : (
        <span>crew</span>
      );
      carried = message.items.length > 0;
      break;
    case "issue_comment":
      // The issue chip carries its status glyph.
      if (message.issueCode) icon = null;
      from = (
        <span className="inline-flex items-center gap-1">
          {message.author && <span className="text-muted-foreground-1">{message.author}</span>}
          <span>on</span>
          {message.issueCode ? <IssueRefChip code={message.issueCode} className={chipClass} footer={section} /> : <span>an issue</span>}
        </span>
      );
      carried = Boolean(message.issueCode);
      break;
    case "automation": {
      icon = <CalendarClock aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />;
      const name = message.automationName || message.title || "automation";
      from = message.automationId ? (
        <AppLink to={`/automations/${message.automationId}`} className={senderLink}>
          <span className="truncate">{name}</span>
        </AppLink>
      ) : (
        <span className="truncate text-muted-foreground-1">{name}</span>
      );
      break;
    }
    case "timer":
      icon = <AlarmClock aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />;
      from = message.setAt ? <span className="tabular-nums">{formatSetAgo(message.setAt)}</span> : null;
      break;
    case "flow":
      icon = <Workflow aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />;
      from = <span className="truncate font-mono text-[11.5px] text-muted-foreground-1">{message.title || "flows"}</span>;
      break;
    case "outcome":
      icon = <Target aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />;
      from = <span className="truncate text-muted-foreground-1">{message.metric || message.title || "metric"}</span>;
      break;
    case "connector":
      if (message.via === "lark") icon = <LarkLogo size={14} className="text-muted-foreground-1" />;
      else if (message.via === "github") icon = <GitHubLogo size={14} className="text-muted-foreground-1" />;
      from = (
        <span className="inline-flex items-center gap-1">
          <span className="text-muted-foreground-1">{viaLabel(message.via)}</span>
          {message.author && <span>· {message.author}</span>}
        </span>
      );
      break;
  }
  const lead = wakeLead(message);
  const leadNode = (
    <>
      {icon && <span className="inline-flex shrink-0 items-center">{icon}</span>}
      <span className="shrink-0">{lead}</span>
    </>
  );
  const stamp = timestamp ? (
    <span className="shrink-0 text-[10.5px] leading-5 text-muted-foreground-2 tabular-nums">{timestamp}</span>
  ) : null;
  return (
    <span
      data-slot="inbound-message-from"
      data-sender={captain ? "captain" : message.kind}
      className="flex min-w-0 max-w-full items-center justify-end gap-x-1 pr-1 text-micro leading-5 whitespace-nowrap text-muted-foreground-2"
    >
      {!carried && section ? (
        // No sender card (a timer, a schedule, a connector, a captain): the lead opens one
        // card with just the message.
        <PreviewCard>
          <PreviewCardTrigger
            delay={160}
            closeDelay={140}
            render={
              <span
                tabIndex={0}
                role="button"
                aria-label="Show the message"
                data-slot="wake-row-lead"
                className="inline-flex shrink-0 cursor-default items-center gap-x-1.5 rounded-md outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
              />
            }
          >
            {leadNode}
          </PreviewCardTrigger>
          <PreviewCardContent side="bottom" align="end" sideOffset={6} className="w-[min(360px,calc(100vw-32px))] overflow-hidden p-0">
            {section}
          </PreviewCardContent>
        </PreviewCard>
      ) : (
        leadNode
      )}
      {from && <span className="flex min-w-0 items-center overflow-hidden">{from}</span>}
      {stamp}
    </span>
  );
}

/** The one-line height the message section shows before Show more (px). */
const SECTION_LINE_PX = 20;

/**
 * The message part of a wake row's hover card: one hairline above, the text clamped to one line
 * with a soft fade, a quiet Show more that opens it smoothly (height, 180ms ease-out-quint;
 * reduced motion = instant), attachments in the opened part, and a ghost copy button.
 */
export function WakeMessageSection({
  text,
  attachments,
  divider = true,
}: {
  text: string;
  attachments?: React.ReactNode;
  divider?: boolean;
}): React.JSX.Element | null {
  const [open, setOpen] = React.useState(false);
  const [copied, setCopied] = React.useState(false);
  const innerRef = React.useRef<HTMLDivElement>(null);
  const [fullPx, setFullPx] = React.useState(SECTION_LINE_PX);
  React.useLayoutEffect(() => {
    const el = innerRef.current;
    if (el) setFullPx(el.scrollHeight);
  }, [text, attachments]);
  const trimmed = text.trim();
  if (!trimmed && !attachments) return null;
  const overflows = fullPx > SECTION_LINE_PX + 2;
  const copy = async () => {
    if (await copyText(trimmed)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };
  return (
    <div
      data-slot="wake-message"
      data-open={open ? "true" : "false"}
      className={cn("px-4 py-2.5", divider && "border-t-[0.5px] border-border-1")}
    >
      <div className="flex items-start gap-2">
        <div
          className={cn(
            "relative min-w-0 flex-1 transition-[max-height] duration-[180ms] ease-out-quint motion-reduce:transition-none",
            open ? "overflow-y-auto" : "overflow-hidden",
          )}
          style={{ maxHeight: open ? Math.min(fullPx, 320) : SECTION_LINE_PX }}
        >
          <div ref={innerRef} className="flex flex-col gap-2">
            {trimmed && <p className="text-label leading-5 whitespace-pre-wrap break-words text-foreground/90">{trimmed}</p>}
            {attachments}
          </div>
          {!open && overflows && (
            <span aria-hidden className="pointer-events-none absolute inset-x-0 bottom-0 h-3 bg-gradient-to-b from-transparent to-popover" />
          )}
        </div>
        {trimmed && (
          <Pressable
            type="button"
            onClick={() => void copy()}
            aria-label={copied ? "Copied" : "Copy message"}
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-3 outline-none transition-colors duration-100 hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
          </Pressable>
        )}
      </div>
      {overflows && (
        <Pressable
          type="button"
          onClick={() => setOpen((o) => !o)}
          className="mt-1 cursor-pointer text-caption text-muted-foreground-2 outline-none transition-colors duration-100 hover:text-foreground focus-visible:underline"
        >
          {open ? "Show less" : "Show more"}
        </Pressable>
      )}
    </div>
  );
}

/**
 * Compact inbound message: only the "Message from …" sender line sits in the transcript; the
 * text stays out of the way until the owner hovers (or focuses) the line, which opens a card
 * with the whole message, its attachments and a copy action.
 */
export function InboundMessageBubble({
  message,
  attachments,
  timestamp,
  className,
}: {
  message: InboundMessage;
  attachments?: React.ReactNode;
  /** Relative time ("2m ago") shown at the end of the sender line. */
  timestamp?: string;
  className?: string;
}): React.JSX.Element {
  const body = message.kind === "crew_update" ? "" : message.body;
  const section = body.trim() || attachments ? <WakeMessageSection text={body} attachments={attachments} /> : undefined;
  const itemSection = (it: MessageSourceItem) => {
    const head = [it.title && `"${it.title}"`, it.status && `[${statusLabel(it.status)}]`].filter(Boolean).join(" ");
    const summary = it.summary?.replace(/^[-*•]\s+/, "").trim();
    const stack = crewStackNote(it);
    const text = [head, summary, stack].filter(Boolean).join("\n");
    return text ? <WakeMessageSection text={text} /> : undefined;
  };
  return (
    <div
      data-slot="inbound-message"
      data-variant="line"
      data-kind={message.kind}
      className={cn("flex min-w-0 max-w-full flex-col items-end", className)}
    >
      <MessageFromLine message={message} section={section} itemSection={itemSection} timestamp={timestamp} />
    </div>
  );
}
