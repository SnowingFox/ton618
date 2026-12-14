import * as React from "react";
import { Check, Copy, MessageSquare } from "lucide-react";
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
import {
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
import { AppLink } from "../navigation";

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

/** Thread link with the app's hover card; an ID is enough for navigation while the title loads. */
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
  const ref = thread ?? (threadId ? { id: threadId, code: threadCode } : undefined);
  if (ref) return <ThreadEntityChip thread={ref} codeLabel={threadCode} className={className} />;
  return threadCode ? <span className={cn("font-mono tabular-nums", className)}>{threadCode}</span> : null;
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
  if (card) return { id: card.id, name: card.title || "Captain", avatar: card.captainAvatar };
  if (message.isBot || (thread && "isCaptain" in thread && thread.isCaptain)) {
    return { id: id ?? "", name: message.title || thread?.title || "Captain", avatar: undefined };
  }
  return undefined;
}

/**
 * "Message from …" header above an inbound bubble: a Captain shows its pixel avatar and name,
 * another thread a chat glyph and its title, both linking to the sender; issue comments and
 * connector messages keep their linked chips.
 */
function MessageFromLine({ message }: { message: InboundMessage }): React.JSX.Element {
  const captain = useCaptainSender(message);
  const thread = useResolvedThreadRef(
    message.kind === "thread" && !captain ? message.threadId : undefined,
    message.kind === "thread" && !captain ? message.threadCode : undefined,
  );
  const chipClass = "mx-0 text-[12px]";
  const senderLink =
    "inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-sm text-muted-foreground-1 underline decoration-border-3 underline-offset-[3px] outline-none transition-colors hover:text-foreground hover:decoration-foreground/50 focus-visible:ring-1 focus-visible:ring-ring/40";

  let icon: React.ReactNode = <MessageSquare aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />;
  let from: React.ReactNode;
  switch (message.kind) {
    case "thread":
      if (captain) {
        icon = <CaptainAvatar avatar={captain.avatar} name={captain.name} seed={captain.id || captain.name} size={16} />;
        from = captain.id ? (
          <AppLink to={`/bots/${captain.id}`} className={senderLink}>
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
          <ThreadEntityChip variant="reference" thread={{ id, title, code: message.threadCode }} className={senderLink} />
        ) : (
          <ThreadRefChip threadId={message.threadId} threadCode={message.threadCode} className={chipClass} />
        );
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
            />
          ))}
        </span>
      ) : (
        <span>crew</span>
      );
      break;
    case "issue_comment":
      // The issue chip carries its status glyph.
      if (message.issueCode) icon = null;
      from = (
        <span className="inline-flex items-center gap-1">
          {message.author && <span className="text-muted-foreground-1">{message.author}</span>}
          <span>on</span>
          {message.issueCode ? <IssueRefChip code={message.issueCode} className={chipClass} /> : <span>an issue</span>}
        </span>
      );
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
  const lead =
    message.kind === "crew_update"
      ? "Crew update from"
      : message.kind === "issue_comment"
        ? "Comment from"
        : "Message from";
  return (
    <span
      data-slot="inbound-message-from"
      data-sender={captain ? "captain" : message.kind}
      className="flex min-w-0 max-w-full items-center justify-end gap-x-1.5 pr-1 text-[12px] leading-5 whitespace-nowrap text-muted-foreground-2"
    >
      {icon && <span className="inline-flex shrink-0 items-center">{icon}</span>}
      <span className="shrink-0">{lead}</span>
      <span className="flex min-w-0 items-center overflow-hidden">{from}</span>
    </span>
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
  const [copied, setCopied] = React.useState(false);
  const fullText =
    message.kind === "crew_update"
      ? message.items
          .map((it) => {
            const head = [it.threadCode, it.title && `"${it.title}"`, it.status && `[${statusLabel(it.status)}]`]
              .filter(Boolean)
              .join(" ");
            const summary = it.summary?.replace(/^[-*•]\s+/, "").trim();
            return summary ? `${head}\n${summary}` : head;
          })
          .join("\n\n")
      : message.body;
  const hasDetail = Boolean(fullText.trim() || attachments);
  const copy = async () => {
    if (await copyText(fullText)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  const line = (
    <span className="flex min-w-0 max-w-full items-center justify-end gap-2">
      <MessageFromLine message={message} />
      {timestamp && (
        <span className="shrink-0 text-[11.5px] leading-5 text-muted-foreground-3 tabular-nums">{timestamp}</span>
      )}
    </span>
  );
  return (
    <div
      data-slot="inbound-message"
      data-variant="line"
      data-kind={message.kind}
      className={cn("flex min-w-0 max-w-full flex-col items-end", className)}
    >
      {hasDetail ? (
        <PreviewCard>
          <PreviewCardTrigger
            delay={160}
            closeDelay={140}
            render={
              <div
                tabIndex={0}
                role="button"
                aria-label="Show the message"
                className="max-w-full cursor-default rounded-md outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
              />
            }
          >
            {line}
          </PreviewCardTrigger>
          <PreviewCardContent side="bottom" align="end" sideOffset={6} className="w-[min(420px,calc(100vw-32px))] p-0">
            <div data-slot="inbound-message-detail" className="flex max-h-[min(420px,60vh)] flex-col">
              <div className="min-h-0 flex-1 overflow-y-auto px-3.5 py-3 text-[13px] leading-[1.58] text-foreground">
                {attachments}
                {fullText.trim() && <p className="whitespace-pre-wrap break-words">{fullText}</p>}
              </div>
              {fullText.trim() && (
                <div className="flex shrink-0 items-center justify-end border-t-[0.5px] border-border-1 px-2 py-1">
                  <button
                    type="button"
                    onClick={() => void copy()}
                    className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                  >
                    {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
                    {copied ? "Copied" : "Copy"}
                  </button>
                </div>
              )}
            </div>
          </PreviewCardContent>
        </PreviewCard>
      ) : (
        line
      )}
    </div>
  );
}
