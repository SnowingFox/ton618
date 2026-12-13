import * as React from "react";
import { ArrowUpRight } from "lucide-react";
import {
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
import { cn } from "@ton618/ui";
import { IssueEntityChip, ThreadEntityChip } from "../entities/entity-chips";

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
const ISSUE_HEADER_RE = /^\[issue comment\]\s*(.*)$/;
const CONNECTOR_HEADER_RE = /^\[via ([^·\]]+?)\s*·\s*conversation [^·\]]*·\s*from ([^·\]]*?)\s*·\s*(.*)\]$/;
const ISSUE_REPLY_HINT_RE = /\n*\s*Reply directly on the issue with[\s\S]*$/;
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

function parseLegacy(text: string): InboundMessage | null {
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
    const author = /^—\s*(.*?)\s+commented:$/.exec(rest);
    if (author) out.author = author[1];
    out.body = body.replace(ISSUE_REPLY_HINT_RE, "").trim();
    return out;
  }

  const connector = CONNECTOR_HEADER_RE.exec(header);
  if (connector) {
    return {
      kind: "connector",
      body: body.trim(),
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
): InboundMessage | null {
  const legacy = parseLegacy(text ?? "");
  if (!source) return legacy;

  const base: InboundMessage = {
    kind: source.kind,
    body: legacy?.kind === source.kind ? legacy.body : stripAnyHeader(text ?? "", source.kind),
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
  };
  if (base.kind === "crew_update") base.body = "";
  return base;
}

function stripAnyHeader(text: string, kind: MessageSourceKind): string {
  const trimmed = text.replace(/^\s+/, "");
  if (!trimmed.startsWith("[")) return text.trim();
  const { body } = splitHeader(trimmed);
  return kind === "issue_comment" ? body.replace(ISSUE_REPLY_HINT_RE, "").trim() : body.trim();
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

/** Thread link with the app's hover card; plain text until the thread is known. */
function ThreadRefChip({
  threadId,
  threadCode,
  className,
}: {
  threadId?: string;
  threadCode?: string;
  className?: string;
}): React.JSX.Element | null {
  const thread = useResolvedThreadRef(threadId, threadCode);
  if (thread) {
    return <ThreadEntityChip thread={thread} codeLabel={threadCode} className={className} />;
  }
  if (!threadCode && !threadId) return null;
  return (
    <span className={cn("font-mono tabular-nums", className)}>{threadCode ?? threadId}</span>
  );
}

/** Issue link with the app's hover card; plain code until the issue loads. */
function IssueRefChip({ code, className }: { code: string; className?: string }): React.JSX.Element {
  const detail = useIssue(code, { staleTime: 30_000 });
  const issue: Issue | undefined = detail.data?.issue;
  if (issue) return <IssueEntityChip issue={issue} className={className} />;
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

/** "Message from TH-78" line above the bubble, with linked sender chips. */
function MessageFromLine({ message }: { message: InboundMessage }): React.JSX.Element {
  const chipClass = "mx-0 text-[11.5px]";
  let from: React.ReactNode;
  switch (message.kind) {
    case "thread":
      from = (
        <ThreadRefChip
          threadId={message.threadId}
          threadCode={message.threadCode}
          className={chipClass}
        />
      );
      break;
    case "crew_update":
      from = message.items.length > 0 ? (
        <span className="inline-flex flex-wrap items-center gap-x-1">
          {message.items.map((it, idx) => (
            <ThreadRefChip
              key={`${it.threadId || it.threadCode}-${idx}`}
              threadId={it.threadId || undefined}
              threadCode={it.threadCode}
              className={chipClass}
            />
          ))}
        </span>
      ) : (
        <span>crew</span>
      );
      break;
    case "issue_comment":
      from = (
        <span className="inline-flex items-center gap-1">
          {message.author && <span className="text-muted-foreground-1">{message.author}</span>}
          <span>on</span>
          {message.issueCode ? <IssueRefChip code={message.issueCode} className={chipClass} /> : <span>an issue</span>}
        </span>
      );
      break;
    case "connector":
      from = (
        <span className="inline-flex items-center gap-1">
          <span className="text-muted-foreground-1">{viaLabel(message.via)}</span>
          {message.author && <span>· {message.author}</span>}
        </span>
      );
      break;
  }
  const lead =
    message.kind === "crew_update"
      ? "Crew update from"
      : message.kind === "issue_comment"
        ? "Comment from"
        : "Message from";
  return (
    <span
      data-slot="inbound-message-from"
      className="flex min-w-0 max-w-full flex-wrap items-center justify-end gap-x-1 pr-1 text-[11.5px] text-muted-foreground-2"
    >
      <ArrowUpRight aria-hidden="true" className="size-3 shrink-0 rotate-180 text-muted-foreground-3" />
      <span className="shrink-0">{lead}</span>
      {from}
    </span>
  );
}

/**
 * Variant A: the owner's own right-aligned bubble, labelled "Message from TH-78" above it,
 * with the text clamped to two lines. The sender label links to the thread (hover card).
 */
export function InboundMessageBubble({
  message,
  attachments,
  className,
}: {
  message: InboundMessage;
  attachments?: React.ReactNode;
  className?: string;
}): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(false);
  const text = inboundPreviewText(message);
  return (
    <div
      data-slot="inbound-message"
      data-variant="bubble"
      data-kind={message.kind}
      className={cn("flex min-w-0 max-w-full flex-col items-end gap-1", className)}
    >
      <MessageFromLine message={message} />
      <div className="max-w-full rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground">
        {attachments}
        {text && (
          <button
            type="button"
            onClick={() => setExpanded((v) => !v)}
            aria-expanded={expanded}
            title={expanded ? undefined : "Show the whole message"}
            className="block w-full cursor-pointer text-left outline-none"
          >
            <p
              className={cn(
                "whitespace-pre-wrap break-words",
                !expanded && "line-clamp-2",
              )}
            >
              {expanded && message.kind !== "crew_update" ? message.body : text}
            </p>
          </button>
        )}
      </div>
    </div>
  );
}
