import type { MessageSource, MessageSourceItem, MessageSourceKind } from "@ton618/core";
import { parseMarkdown } from "@ton618/ui";

/**
 * A message a thread received from an agent or an integration rather than its owner:
 * another thread (`ton threads tell`), a crew update, an issue comment, or a connector.
 */
export interface InboundMessage {
  kind: MessageSourceKind;
  /** Message body with the agent-facing header stripped (empty for crew updates). */
  body: string;
  /** crew_update: one row per crew thread. issue_comment: the issues of one submission of answers. */
  items: MessageSourceItem[];
  /** thread: the sending thread. */
  threadId?: string;
  threadCode?: string;
  /** thread: sender title; issue_comment: issue title; connector: where. */
  title?: string;
  isBot?: boolean;
  /** thread: "captain" when the sender is the receiving crew's own captain (server-stamped). */
  relation?: string;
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
const WAKE_HEADER_RE = /^\[(automation|outcome check|wake-up|flow stale|server restart|pull request)\]\s*(.*)$/;
const CONNECTOR_HEADER_RE = /^\[via ([^·\]]+?)\s*·\s*conversation [^·\]]*·\s*from ([^·\]]*?)\s*·\s*(.*)\]$/;
const ISSUE_REPLY_HINT_RE = /\n*\s*(?:Reply directly on the issue with|Continue the work and update)[\s\S]*$/;
const ISSUE_ANSWER_FENCE_RE = /\n?\[ton618: quoted answer data below[^\]]*\]\n(<{3,})\n/;
const PULL_REQUEST_FENCE_RE = /\n?\[ton618: the text between the marks below comes from GitHub[^\]]*\]\n(<{3,})\n/;
/** `[issue answer] 3 issues — …`: one submission answered several (TON-387); the source names them. */
const SEVERAL_ISSUES_RE = /^\d+ issues\s*(?=—)/;
const CREW_LINE_STATUS_RE = /^\[([^\]]+)\]\s*/;
const CREW_LINE_BRANCH_RE = /^\(branch: ([^)]*)\)\s*/;
const ISSUE_CODE_RE = /^([A-Z][A-Z0-9]*-\d+)(?:\s+([a-z_]+))?\s*/;

/** The words of an [issue …] message for people: no reply hint, and every answer without its fence. */
function issueMessageBody(body: string): string {
  return withoutFences(body.replace(ISSUE_REPLY_HINT_RE, ""), ISSUE_ANSWER_FENCE_RE);
}

function withoutFences(text: string, fence: RegExp): string {
  let rest = text;
  let out = "";
  for (let open = fence.exec(rest); open; open = fence.exec(rest)) {
    // The closing marker is as long as the opening one, and longer than any run in the answer.
    const start = open.index + open[0].length;
    const mark = `\n${">".repeat(open[1]!.length)}`;
    const end = rest.indexOf(mark, start - 1);
    if (end < 0) break;
    out += `${rest.slice(0, open.index)}\n${rest.slice(start, end)}`;
    rest = rest.slice(end + mark.length);
  }
  return (out + rest).trim();
}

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

/**
 * Messages of one thread that waited together arrive as one text, each after an empty line and with its own
 * "[message from …]" line (TON-433). Takes those lines out. The Markdown parser says where a paragraph starts,
 * so the same line in a code block, a quote or a list is what the thread wrote, and stays.
 */
function withoutJoinedHeaders(body: string, ref: string): string {
  const lineAt = (at: number) => /^[^\n]*/.exec(body.slice(at))![0];
  const isHeader = (line: string) => THREAD_HEADER_RE.exec(line.trim())?.[1] === ref;
  if (!body.split("\n").some(isHeader)) return body;
  let out = "";
  let from = 0;
  for (const { type, position } of parseMarkdown(body).children ?? []) {
    const at = position?.start.offset ?? 0;
    // A line of dashes below it makes the parser call it a heading.
    if ((type !== "paragraph" && type !== "heading") || (at > 0 && body.slice(at - 2, at) !== "\n\n") || !isHeader(lineAt(at))) continue;
    out += body.slice(from, at);
    from = at + lineAt(at).length + 1;
  }
  return out + body.slice(from);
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
    let rest = issue[1]!.trim().replace(SEVERAL_ISSUES_RE, "");
    const out: InboundMessage = { kind: "issue_comment", body: "", items: [] };
    const code = /^(\S+)\s*/.exec(rest);
    if (code && !/^["—]/.test(code[1]!)) {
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
    const author = /^—\s*(.*?)\s+(?:commented|(?:answered|skipped)(?: your questions?)?):$/.exec(rest);
    if (author) out.author = author[1];
    out.body = issueMessageBody(body);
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
    if (tag === "pull request") return { kind: "pull_request", body: withoutFences(body, PULL_REQUEST_FENCE_RE), items: [], title: rest || undefined };
    if (tag === "server restart") return { kind: "restart", body: body.trim(), items: [] };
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
 * True only when the server stamped the message as from the RECEIVING crew's own captain
 * (`relation: "captain"`, TON-349 review v2 M4). Never inferred from cached thread data: a
 * thread recruited later must not change who sent an older message. Anything unstamped keeps
 * the neutral inbound row.
 */
export function isFromOwnCaptain(message: InboundMessage | null): boolean {
  return Boolean(message && message.kind === "thread" && message.relation === "captain");
}

/**
 * Returns the inbound-message view of a turn or steer message, or `null` when the owner typed
 * it. Prefers the server's structured `source`; falls back to parsing the agent-facing header
 * so history written before `source` existed renders the same way. Steers are classified first
 * (`steerPresentation`, TON-332): only a single steer with a stored source reaches this row.
 */
export function resolveInboundMessage(
  text: string,
  source?: MessageSource | null,
  hasFileAttachments = false,
  /** The text may be several messages of one sender that waited together. */
  mayBeJoined = false,
): InboundMessage | null {
  const legacy = parseLegacy(text ?? "", hasFileAttachments);
  if (mayBeJoined && legacy?.kind === "thread") legacy.body = withoutJoinedHeaders(legacy.body, legacy.threadCode ?? legacy.threadId ?? "").trim();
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
    relation: source.relation,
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
  const { header, body } = splitHeader(trimmed);
  // A thread message loses only ton618's own sender envelope; a brief that merely starts with a
  // bracket ("[Sprint 7] Map …") is kept whole (TON-349 M5).
  if (kind === "thread" && !THREAD_HEADER_RE.test(header)) return text.trim();
  if (kind === "issue_comment") return issueMessageBody(body);
  if (kind === "connector") return stripConnectorPromptMetadata(body, hasFileAttachments);
  return body.trim();
}
