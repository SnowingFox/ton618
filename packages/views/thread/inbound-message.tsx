import * as React from "react";
import { GitBranch, MessageSquare, Radio } from "lucide-react";
import {
  useCaptains,
  type MessageSource,
  type MessageSourceItem,
  type MessageSourceKind,
} from "@ton618/core";
import { cn } from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { AppLink } from "../navigation";
import { CollapsibleMessageText } from "./collapsible-message-text";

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

function statusDotClass(status: string | undefined): string {
  switch (status) {
    case "completed":
    case "idle":
    case "done":
      return "bg-success";
    case "failed":
    case "error":
      return "bg-destructive";
    case "running":
      return "bg-muted-foreground-1 animate-pulse";
    case "plan_proposed":
    case "question_requested":
    case "awaiting_approval":
    case "awaiting_question":
    case "awaiting_plan":
    case "needs_you":
      return "bg-foreground";
    default:
      return "bg-muted-foreground-3";
  }
}

/* -------------------------------------------------------------------------- */
/* View                                                                       */
/* -------------------------------------------------------------------------- */

const CARD_CLASS =
  "w-full rounded-lg border-[0.5px] border-border-1 bg-card/40 px-3 py-2 text-caption text-foreground";

function CodeChip({ code }: { code: string }): React.JSX.Element {
  return (
    <span className="shrink-0 rounded-[4px] bg-secondary px-1 font-mono text-[10.5px] leading-4 text-muted-foreground-1 shadow-[inset_0_0_0_0.5px_var(--border-2)] tabular-nums">
      {code}
    </span>
  );
}

function CrewUpdateRow({ item }: { item: MessageSourceItem }): React.JSX.Element {
  const label = statusLabel(item.status);
  // Crew summaries are the last line of the crew's reply, often a markdown bullet ("- …").
  const summary = item.summary?.replace(/^[-*•]\s+/, "").trim();
  const tooltip = [item.title, item.branch ? `branch: ${item.branch}` : ""]
    .filter(Boolean)
    .join("\n");
  const inner = (
    <>
      <span className="flex min-w-0 items-center gap-1.5">
        <span
          aria-hidden="true"
          className={cn("size-1.5 shrink-0 rounded-full", statusDotClass(item.status))}
        />
        {item.threadCode && <CodeChip code={item.threadCode} />}
        <span className="min-w-0 flex-1 truncate text-foreground/90">
          {item.title || item.threadCode || "Crew thread"}
        </span>
        {item.issueCode && (
          <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
            {item.issueCode}
          </span>
        )}
        {label && (
          <span className="shrink-0 text-micro text-muted-foreground-2">{label}</span>
        )}
      </span>
      {summary && (
        <span className="block truncate pl-3 text-micro text-muted-foreground-2">
          {summary}
        </span>
      )}
    </>
  );
  const rowClass =
    "flex min-w-0 flex-col gap-0.5 rounded-md px-1 py-1 transition-colors";
  if (item.threadId) {
    return (
      <AppLink
        to={`/threads/${item.threadId}`}
        title={tooltip || undefined}
        className={cn(rowClass, "hover:bg-secondary/50")}
      >
        {inner}
      </AppLink>
    );
  }
  return (
    <div title={tooltip || undefined} className={rowClass}>
      {inner}
    </div>
  );
}

function SenderAvatar({ message }: { message: InboundMessage }): React.JSX.Element {
  const captainsQuery = useCaptains({ enabled: Boolean(message.isBot && message.threadId) });
  if (message.isBot) {
    const card = captainsQuery.data?.find((c) => c.id === message.threadId);
    return (
      <CaptainAvatar
        avatar={card?.captainAvatar}
        name={message.title || message.threadCode || "Captain"}
        seed={message.threadId}
        size={16}
      />
    );
  }
  return (
    <span
      aria-hidden="true"
      className="inline-grid size-4 shrink-0 place-items-center rounded-[4px] bg-secondary text-muted-foreground-1 shadow-[inset_0_0_0_0.5px_var(--border-2)]"
    >
      <MessageSquare className="size-2.5" />
    </span>
  );
}

function CardHeader({ message }: { message: InboundMessage }): React.JSX.Element {
  switch (message.kind) {
    case "crew_update":
      return (
        <span className="flex items-center gap-1.5 text-micro font-medium text-muted-foreground-2">
          <GitBranch className="size-3 shrink-0" aria-hidden="true" />
          <span>Crew update</span>
        </span>
      );
    case "thread": {
      const label = (
        <span className="flex min-w-0 items-center gap-1">
          {message.threadCode && (
            <span className="shrink-0 font-mono text-muted-foreground-1 tabular-nums">
              {message.threadCode}
            </span>
          )}
          <span className="min-w-0 truncate font-medium text-foreground/90">
            {message.title || (message.threadCode ? "" : "Another thread")}
          </span>
        </span>
      );
      return (
        <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          <SenderAvatar message={message} />
          {message.threadId ? (
            <AppLink
              to={`/threads/${message.threadId}`}
              className="flex min-w-0 items-center rounded-sm hover:underline"
            >
              {label}
            </AppLink>
          ) : (
            label
          )}
          <span className="shrink-0">sent a message</span>
        </span>
      );
    }
    case "issue_comment":
      return (
        <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          <MessageSquare className="size-3 shrink-0" aria-hidden="true" />
          <span className="shrink-0">Comment on</span>
          {message.issueCode && (
            <span className="shrink-0 font-mono text-muted-foreground-1 tabular-nums">
              {message.issueCode}
            </span>
          )}
          {message.title && (
            <span className="min-w-0 truncate text-foreground/90">{message.title}</span>
          )}
          {message.author && <span className="shrink-0">· {message.author}</span>}
        </span>
      );
    case "connector": {
      const via =
        message.via === "lark" ? "Lark" : message.via === "github" ? "GitHub" : message.via || "Connector";
      return (
        <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          <Radio className="size-3 shrink-0" aria-hidden="true" />
          <span className="shrink-0 font-medium">{via}</span>
          {message.author && <span className="shrink-0 truncate">· {message.author}</span>}
          {message.title && <span className="min-w-0 truncate">· {message.title}</span>}
        </span>
      );
    }
  }
}

/**
 * Flat, left-aligned card for a message an agent or integration sent to this thread. Shown in
 * place of the owner's right-aligned bubble so it never looks like the owner wrote it.
 */
export function InboundMessageCard({
  message,
  attachments,
  className,
}: {
  message: InboundMessage;
  /** Extra content above the body (e.g. attachment thumbnails). */
  attachments?: React.ReactNode;
  className?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="inbound-message"
      data-kind={message.kind}
      className={cn(CARD_CLASS, "flex flex-col gap-1.5", className)}
    >
      <CardHeader message={message} />
      {message.kind === "crew_update" ? (
        message.items.length > 0 ? (
          <div className="-mx-1 flex flex-col">
            {message.items.map((item, idx) => (
              <CrewUpdateRow
                key={`${item.threadId || item.threadCode || "crew"}-${idx}`}
                item={item}
              />
            ))}
          </div>
        ) : null
      ) : (
        <>
          {attachments}
          {message.body && (
            <CollapsibleMessageText>
              <p className="whitespace-pre-wrap break-words text-[13px] leading-[1.55] text-foreground/90">
                {message.body}
              </p>
            </CollapsibleMessageText>
          )}
        </>
      )}
    </div>
  );
}
