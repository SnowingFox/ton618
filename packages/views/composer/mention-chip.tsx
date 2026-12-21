import * as React from "react";
import { Cloud, GitPullRequest, ListTree } from "lucide-react";
import {
  useAuthMe,
  useFleetSummary,
  useIssue,
  useWorkspaceMembers,
  useWorkspaceStore,
  type CaptainCard,
  type TurnAttachment,
} from "@ton618/core";
import { cn, useMarkdownEntityResolver } from "@ton618/ui";
import { CHAT_CHIP_SIZE } from "../entities/entity-chip-styles";
import { CaptainAvatar } from "../captains/captain-avatar";
import { PersonAvatar } from "../automations/person-avatar";
import { IssueEntityChip, IssueStatusGlyph, ThreadEntityChip } from "../entities/entity-chips";
import { ThreadGlyph } from "../entities/thread-glyph";
import { useResolvedThreadRef } from "../thread/inbound-message";
import { fileIconForName } from "../thread/file-workspace";
import {
  MENTION_ICON_SLOT,
  mentionEntityId,
  mentionSlug,
  mentionValue,
  prNumberFromUrl,
} from "./mention-tokens";

/* ── Lookups shared by the composer and the transcript ─────────────────────── */

/** A captain by id, or by its name slug or code (a hand-typed `@captain:ton618`). */
function useCaptainLookup(id: string | undefined, handle?: string): CaptainCard | undefined {
  const fleet = useFleetSummary({ staleTime: 10_000 });
  return React.useMemo(() => {
    const list = fleet.data?.captains ?? [];
    if (id) return list.find((c) => c.id === id);
    if (!handle) return undefined;
    const h = handle.toLowerCase();
    return list.find((c) => mentionSlug(c.title || "") === h || c.code?.toLowerCase() === h);
  }, [fleet.data?.captains, id, handle]);
}

/** A workspace member's picture by email (people mentions keep the email as `ref`). */
function usePersonAvatarUrl(email: string | undefined): string | undefined {
  const activeWs = useWorkspaceStore((s) => s.activeWorkspaceId);
  const me = useAuthMe({ enabled: Boolean(email) && !activeWs });
  const wsId = activeWs || me.data?.activeWorkspaceId || me.data?.workspaceId || undefined;
  const members = useWorkspaceMembers(wsId, { enabled: Boolean(email && wsId), staleTime: 60_000 });
  return React.useMemo(
    () => (email ? members.data?.find((m) => m.email === email)?.avatarUrl : undefined),
    [members.data, email],
  );
}

function CaptainIcon({ id, name, size = 16 }: { id?: string; name: string; size?: number }) {
  const captain = useCaptainLookup(id);
  return <CaptainAvatar avatar={captain?.captainAvatar} name={name} seed={id || name} size={size} />;
}

function PersonIcon({ email, size = 16 }: { email?: string; size?: number }) {
  return <PersonAvatar url={usePersonAvatarUrl(email)} size={size} />;
}

function IssueIcon({ code, size = 13 }: { code?: string; size?: number }) {
  const detail = useIssue(code, { staleTime: 30_000 });
  return <IssueStatusGlyph status={detail.data?.issue.status ?? "todo"} size={size} />;
}

/** The small icon in front of a mention: avatar, thread square, issue state, file type... */
function MentionIcon({ kind, attachment }: { kind: string; attachment: TurnAttachment }) {
  const muted = "shrink-0 text-muted-foreground-1";
  switch (kind) {
    case "captain":
      return <CaptainIcon id={mentionEntityId(attachment)} name={attachment.name} />;
    case "person":
      return <PersonIcon email={attachment.ref} />;
    case "thread":
      return <ThreadGlyph threadId={mentionEntityId(attachment)} size={14} className={muted} />;
    case "issue":
      return <IssueIcon code={attachment.ref} />;
    case "pr":
      return <GitPullRequest strokeWidth={1.75} className={cn("size-3.5", muted)} />;
    case "mention":
      return (
        <span className={cn("inline-flex size-4 items-center justify-center [&_svg]:size-3.5", muted)}>
          {fileIconForName(attachment.name || attachment.path || "")}
        </span>
      );
    case "device":
      return <Cloud strokeWidth={1.75} className={cn("size-3.5", muted)} />;
    default:
      return <ListTree strokeWidth={1.75} className={cn("size-3.5", muted)} />;
  }
}

/* ── Composer ──────────────────────────────────────────────────────────────── */

/**
 * A mention chip in the composer's highlight layer. The textarea above it holds the same text
 * (`@`, the icon slot, the name), so every glyph keeps its width: the `@` and the slot are drawn
 * transparent with the icon centered over them, and the name keeps the textarea's font.
 */
export function ComposerMentionChip({
  text,
  kind,
  attachment,
  tokenIndex,
  hovered,
}: {
  text: string;
  kind: string;
  attachment: TurnAttachment;
  tokenIndex: number;
  hovered: boolean;
}): React.JSX.Element {
  const head = `@${MENTION_ICON_SLOT}`;
  const label = text.startsWith(head) ? text.slice(head.length) : text;
  const code = kind === "thread" ? (attachment.ref ?? "") : "";
  const hasCode = Boolean(code) && label.startsWith(code);
  return (
    <span
      data-token-index={tokenIndex}
      data-token-kind="mention"
      data-mention-kind={kind}
      className={cn(
        "rounded-[4px] [box-decoration-break:clone]",
        hovered ? "bg-foreground/10" : "bg-secondary",
      )}
    >
      <span className="relative text-transparent">
        {head}
        <span aria-hidden="true" className="absolute inset-0 flex items-center justify-center">
          <MentionIcon kind={kind} attachment={attachment} />
        </span>
      </span>
      {hasCode ? (
        <>
          <span className="text-muted-foreground-2">{code}</span>
          {label.slice(code.length)}
        </>
      ) : (
        label
      )}
    </span>
  );
}

/* ── Transcript ────────────────────────────────────────────────────────────── */

/** Neutral inline chip: icon + name on the text baseline, a soft hover, no link blue. */
const CHIP_CLASS =
  "mx-0.5 inline-flex min-w-0 max-w-[min(100%,24rem)] cursor-pointer items-center gap-1 rounded-[4px] px-0.5 align-baseline text-foreground no-underline whitespace-nowrap outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary [[data-mine=true]_&]:text-chat-bubble-mine-foreground [[data-mine=true]_&]:hover:bg-white/15 [[data-mine=true]_&]:focus-visible:bg-white/15";
const STATIC_CHIP_CLASS =
  "mx-0.5 inline-flex min-w-0 max-w-[min(100%,24rem)] items-center gap-1 align-baseline text-foreground whitespace-nowrap [[data-mine=true]_&]:text-chat-bubble-mine-foreground";
const LABEL_CLASS = "min-w-0 self-baseline truncate";

function CaptainMention({ attachment, handle, fallback }: { attachment?: TurnAttachment; handle: string; fallback: string }) {
  const id = attachment ? mentionEntityId(attachment) : undefined;
  const captain = useCaptainLookup(id, attachment ? undefined : handle);
  const captainId = id ?? captain?.id;
  if (!captainId) return <>{fallback}</>;
  const name = captain?.title || attachment?.name || handle;
  return (
    <ThreadEntityChip
      thread={{ id: captainId, code: captain?.code ?? attachment?.ref, title: name, isCaptain: true, status: captain?.status }}
      className={cn(CHIP_CLASS, CHAT_CHIP_SIZE)}
    >
      <span data-slot="mention-chip" data-mention-kind="captain" className="contents">
        <CaptainAvatar avatar={captain?.captainAvatar} name={name} seed={captainId} size={16} />
        <span className={LABEL_CLASS}>{name}</span>
      </span>
    </ThreadEntityChip>
  );
}

function ThreadMention({ attachment, handle, fallback }: { attachment?: TurnAttachment; handle: string; fallback: string }) {
  const id = attachment ? mentionEntityId(attachment) : undefined;
  const code = attachment?.ref || handle;
  const resolved = useResolvedThreadRef(id, /^[A-Z][A-Z0-9]*-\d+$/i.test(code) ? code : undefined);
  const threadId = resolved ? ("threadId" in resolved ? resolved.threadId : resolved.id) : id;
  if (!threadId) return <>{fallback}</>;
  const title = resolved?.title || attachment?.name || "";
  const displayCode = resolved?.code || (code !== threadId ? code : "");
  const ref = resolved ?? { id: threadId, code: displayCode, title };
  return (
    <ThreadEntityChip thread={ref} codeLabel={displayCode || undefined} className={cn(CHIP_CLASS, CHAT_CHIP_SIZE)}>
      <span data-slot="mention-chip" data-mention-kind="thread" className="contents">
        <ThreadGlyph threadId={threadId} status={resolved?.status} size={14} className="shrink-0 text-muted-foreground-1" />
        {displayCode && (
          <span className="shrink-0 self-baseline font-mono text-[0.92em] text-muted-foreground-2 tabular-nums">
            {displayCode}
          </span>
        )}
        {title && title !== displayCode && <span className={LABEL_CLASS}>{title}</span>}
      </span>
    </ThreadEntityChip>
  );
}

function IssueMention({ code, fallback }: { code: string; fallback: string }) {
  const detail = useIssue(code, { staleTime: 30_000 });
  const issue = detail.data?.issue;
  if (issue) return <IssueEntityChip issue={issue} />;
  return <>{fallback}</>;
}

function PRMention({ attachment, handle, fallback }: { attachment?: TurnAttachment; handle: string; fallback: string }) {
  const resolveEntity = useMarkdownEntityResolver();
  const url = attachment?.ref ?? "";
  const m = /github\.com\/([^/]+)\/([^/]+)\/pull\/(\d+)/.exec(url);
  const number = m ? Number(m[3]) : (prNumberFromUrl(url) ?? (/^\d+$/.test(handle) ? Number(handle) : undefined));
  const node =
    resolveEntity && number !== undefined
      ? m
        ? resolveEntity({ kind: "pr", raw: url, id: `${m[1]}/${m[2]}#${m[3]}`, owner: m[1], repo: m[2], number, url })
        : resolveEntity({ kind: "pr", raw: `#${number}`, id: `#${number}`, number })
      : null;
  if (node) return <>{node}</>;
  return (
    <span data-slot="mention-chip" data-mention-kind="pr" title={url || undefined} className={cn(STATIC_CHIP_CLASS, CHAT_CHIP_SIZE)}>
      <GitPullRequest strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-1" />
      <span className={LABEL_CLASS}>{attachment?.name || (number !== undefined ? `#${number}` : fallback)}</span>
    </span>
  );
}

function StaticMention({ kind, attachment }: { kind: string; attachment: TurnAttachment }) {
  const label = kind === "mention" ? (attachment.path || attachment.name) : attachment.name;
  return (
    <span
      data-slot="mention-chip"
      data-mention-kind={kind}
      title={attachment.path || attachment.ref || attachment.name}
      className={cn(STATIC_CHIP_CLASS, CHAT_CHIP_SIZE)}
    >
      <MentionIcon kind={kind} attachment={attachment} />
      <span className={LABEL_CLASS}>{label}</span>
    </span>
  );
}

/**
 * A mention in a sent message, without its prefix: a captain is its avatar and name, a thread
 * its square, muted code and title, a person their avatar and name; issues and PRs keep their
 * chips. Hover cards come from the entity chips. A token nothing resolves stays as written.
 */
export function MentionChip({
  text,
  kind,
  attachment,
}: {
  /** As written in the message: `@captain:ton618`, or `@TH-74` from before tokens. */
  text: string;
  kind: string;
  attachment?: TurnAttachment;
}): React.JSX.Element {
  const handle = mentionValue(text);
  switch (kind) {
    case "captain":
      return <CaptainMention attachment={attachment} handle={handle} fallback={text} />;
    case "thread":
      return <ThreadMention attachment={attachment} handle={handle} fallback={text} />;
    case "issue":
      return <IssueMention code={attachment?.ref || handle} fallback={text} />;
    case "pr":
      return <PRMention attachment={attachment} handle={handle} fallback={text} />;
  }
  if (attachment) return <StaticMention kind={kind} attachment={attachment} />;
  if (kind === "mention") {
    return <StaticMention kind={kind} attachment={{ id: `mention:${handle}`, kind: "mention", name: handle, path: handle }} />;
  }
  return <>{text}</>;
}
