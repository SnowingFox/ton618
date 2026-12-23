import * as React from "react";
import { ArrowUpRight, Cloud, Crown, FileText, GitPullRequest, ListTree, MessageSquare, UserRound } from "lucide-react";
import { usePlatform, type TurnAttachment } from "@ton618/core";
import { cn } from "@ton618/ui";
import { ThreadPreview } from "../entities/entity-chips";
import { useOpenThread } from "../entities/open-thread-beside";
import { captainRoutePath, useNavigation } from "../navigation";
import { useResolvedThreadRef } from "../thread/inbound-message";
import { ThreadGlyph } from "../entities/thread-glyph";
import { mentionEntityId } from "./mention-tokens";

const KIND_LABEL: Record<string, string> = {
  thread: "Thread",
  captain: "Captain",
  issue: "Issue",
  pr: "Pull request",
  person: "Person",
  device: "Device",
  subagent: "Subagent",
  mention: "File",
};

function KindIcon({ kind }: { kind: string }): React.JSX.Element {
  const cls = "size-3.5 shrink-0 text-muted-foreground-2";
  switch (kind) {
    case "thread":
      return <MessageSquare className={cls} strokeWidth={1.75} />;
    case "captain":
      return <Crown className={cls} strokeWidth={1.75} />;
    case "issue":
    case "subagent":
      return <ListTree className={cls} strokeWidth={1.75} />;
    case "pr":
      return <GitPullRequest className={cls} strokeWidth={1.75} />;
    case "person":
      return <UserRound className={cls} strokeWidth={1.75} />;
    case "device":
      return <Cloud className={cls} strokeWidth={1.75} />;
    default:
      return <FileText className={cls} strokeWidth={1.75} />;
  }
}

/** Where a mention opens: in-app route or an external URL. */
function mentionHref(
  att: TurnAttachment,
  threadId?: string,
  captainKind?: string,
): { to?: string; url?: string } {
  switch (att.kind) {
    case "thread":
      return threadId ? { to: `/threads/${threadId}` } : {};
    case "captain":
      return threadId ? { to: captainRoutePath({ id: threadId, captainKind }) } : {};
    case "pr":
      return att.ref ? { url: att.ref } : {};
    case "device":
      return att.ref ? { to: `/devices/${att.ref}` } : { to: "/devices" };
    default:
      return {};
  }
}

/**
 * Small card shown while hovering an @mention in the composer: kind, name, one detail line and
 * an Open link when the entity has a page. Positioned by the caller next to the token.
 */
export function MentionHoverCard({
  attachment,
  anchor,
  onMouseEnter,
  onMouseLeave,
}: {
  attachment: TurnAttachment;
  /** Token rect in viewport coordinates. */
  anchor: DOMRect;
  onMouseEnter?: () => void;
  onMouseLeave?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const openThread = useOpenThread();
  const platform = usePlatform();
  const isThreadLike = attachment.kind === "thread" || attachment.kind === "captain";
  const ref = attachment.ref ?? "";
  const isCode = /^[A-Z][A-Z0-9]*-\d+$/i.test(ref);
  // The attachment id carries the thread id (`captain:<id>`): exact even when the code is stale.
  const entityId = isThreadLike ? mentionEntityId(attachment) : undefined;
  const resolved = useResolvedThreadRef(
    isThreadLike ? (entityId ?? (!isCode ? ref : undefined)) : undefined,
    isThreadLike && isCode ? ref : undefined,
  );
  const threadId = resolved ? ("threadId" in resolved ? resolved.threadId : resolved.id) : undefined;
  const status = resolved ? resolved.status : undefined;
  const captainKind = resolved && "captainKind" in resolved ? resolved.captainKind : undefined;
  const { to, url } = mentionHref(attachment, threadId, captainKind);
  const detail =
    attachment.kind === "mention"
      ? attachment.path
      : attachment.kind === "pr"
        ? attachment.ref?.replace(/^https?:\/\/(www\.)?github\.com\//, "")
        : attachment.kind === "person"
          ? attachment.ref
          : isThreadLike
            ? [ref, status && status.replace(/_/g, " ")].filter(Boolean).join(" · ")
            : ref;

  const open = (e: React.MouseEvent) => {
    // A modified click on the thread's own link opens a browser tab.
    if (e.currentTarget instanceof HTMLAnchorElement && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) return;
    e.preventDefault();
    if (url) void platform.openExternal(url);
    else if (threadId) openThread({ id: threadId, isCaptain: attachment.kind === "captain", captainKind });
    else if (to) nav.push(to);
  };

  const showThread = attachment.kind === "thread" && resolved && to;
  const width = Math.min(showThread ? 340 : 260, window.innerWidth - 16);
  const left = Math.max(8, Math.min(anchor.left, window.innerWidth - width - 8));
  const top = Math.max(8, anchor.top - 8);
  const style = { position: "fixed", left, top, width, transform: "translateY(-100%)" } as const;
  if (showThread) {
    return (
      <div
        data-slot="composer-mention-hover"
        onMouseEnter={onMouseEnter}
        onMouseLeave={onMouseLeave}
        style={style}
        className="flat-overlay z-50 overflow-hidden rounded-lg bg-popover text-popover-foreground"
      >
        <ThreadPreview thread={resolved} href={to} onNavigate={open} />
      </div>
    );
  }

  return (
    <div
      role="tooltip"
      data-slot="composer-mention-hover"
      onMouseEnter={onMouseEnter}
      onMouseLeave={onMouseLeave}
      style={style}
      className="z-50 flex flex-col gap-1 rounded-lg border-[0.5px] border-border-2/80 bg-popover px-3 py-2 text-popover-foreground flat-overlay"
    >
      <div className="flex items-center gap-1.5 text-micro text-muted-foreground-2">
        {attachment.kind === "thread" ? (
          <ThreadGlyph threadId={threadId} status={status} />
        ) : (
          <KindIcon kind={attachment.kind} />
        )}
        <span>{KIND_LABEL[attachment.kind] ?? "Mention"}</span>
      </div>
      <div className="truncate text-label font-medium text-foreground">{resolved?.title || attachment.name}</div>
      {detail && <div className="truncate font-mono text-[11.5px] text-muted-foreground-2">{detail}</div>}
      {(to || url) && (
        <button
          type="button"
          onMouseDown={open}
          className={cn(
            "mt-0.5 inline-flex w-fit cursor-pointer items-center gap-0.5 text-caption text-[var(--text-link)] outline-none hover:underline",
          )}
        >
          Open
          <ArrowUpRight className="size-3" />
        </button>
      )}
    </div>
  );
}
