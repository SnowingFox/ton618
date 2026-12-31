import * as React from "react";
import { Cloud, Lock, Pin, PinOff, Trash2 } from "lucide-react";
import { usePrefetchThreadOnHover, type Thread } from "@ton618/core";
import {
  DotGridLoader,
  HarnessLogo,
  Pressable,
  Skeleton,
  TextShimmer,
  cn,
} from "@ton618/ui";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { AppLink, useNavigation } from "../navigation";
import { ThreadRowContextMenu } from "../thread/thread-row-context-menu";

export interface ThreadRowProps {
  thread: Thread;
  active: boolean;
  isCloud?: boolean;
  onSelect?: () => void;
  onPinToggle: (thread: Thread) => void;
  onDelete: (thread: Thread) => void;
}

export function SidebarThreadRow({
  thread,
  active,
  isCloud = false,
  onSelect,
  onPinToggle,
  onDelete,
}: ThreadRowProps): React.JSX.Element {
  const prefetchThread = usePrefetchThreadOnHover();
  const nav = useNavigation();
  const statusMeta = getThreadStatusMeta(thread.status);
  const title = thread.title || "Untitled thread";

  // Right slot (fixed width): status + time at rest, actions on hover/focus.
  // Both live in the same box, so nothing ever overlaps the title.
  let statusGlyph: React.ReactNode = null;
  if (statusMeta.tone === "working") {
    statusGlyph = (
      <DotGridLoader
        size={9}
        label={statusMeta.label}
        className="text-foreground/70"
      />
    );
  } else if (statusMeta.tone === "needs-you") {
    statusGlyph = (
      <span
        title={statusMeta.label}
        className="size-1.5 shrink-0 rounded-full bg-foreground"
      />
    );
  } else if (statusMeta.tone === "error") {
    statusGlyph = (
      <span
        title={statusMeta.label}
        className="size-1.5 shrink-0 rounded-full bg-destructive"
      />
    );
  } else if (thread.unread && !active) {
    // Marked unread (TON-170): a quiet hollow dot, distinct from Needs you's filled one.
    statusGlyph = (
      <span
        title="Unread"
        className="size-1.5 shrink-0 rounded-full ring-1 ring-foreground/60 ring-inset"
      />
    );
  }

  return (
    <ThreadRowContextMenu
      thread={thread}
      onDelete={onDelete}
      onArchived={(onPage) => {
        if (active && onPage) nav.push("/new");
      }}
    >
      <div
        data-active={active ? "true" : undefined}
        data-flip-key={`thread:${thread.id}`}
        className={cn(
          "group/thread-row relative flex h-[30px] items-center gap-1 rounded-md pr-1 transition-colors data-[popup-open]:bg-row-hover",
          active
            ? "bg-row-active text-foreground"
            : "text-foreground/85 hover:bg-row-hover",
        )}
      >
        <AppLink
          to={`/threads/${thread.id}`}
          onClick={onSelect}
          onMouseEnter={() => {
            if (!active) prefetchThread.start(thread.id);
          }}
          onMouseLeave={() => prefetchThread.cancel(thread.id)}
          onFocus={() => {
            if (!active) prefetchThread.start(thread.id);
          }}
          onBlur={() => prefetchThread.cancel(thread.id)}
          title={title}
          className="flex h-full min-w-0 flex-1 items-center gap-2 pl-1.5 text-caption outline-none"
        >
          <span className="flex size-4 shrink-0 items-center justify-center">
            <HarnessLogo harness={thread.harness} size={13} />
          </span>
          {thread.visibility === "private" && (
            <Lock
              aria-label="Private thread"
              className="size-2.5 shrink-0 text-muted-foreground-2"
            />
          )}
          <span className="mask-fade-r min-w-0 flex-1 overflow-hidden whitespace-nowrap">
            {statusMeta.tone === "working" ? (
              <TextShimmer tone="primary" className="font-medium text-clip!">
                {title}
              </TextShimmer>
            ) : (
              <span
                className={cn(
                  active || statusMeta.tone === "needs-you" || thread.unread
                    ? "font-medium text-foreground"
                    : "font-normal",
                )}
              >
                {title}
              </span>
            )}
          </span>
        </AppLink>

        <div className="flex h-full shrink-0 items-center justify-end">
          {/* At rest: optional cloud icon + status glyph + relative time (compact, no awkward gap) */}
          <span className="pointer-events-none flex items-center gap-1.5 pr-1 text-micro text-muted-foreground-3 tabular-nums group-hover/thread-row:hidden group-has-[:focus-visible]/thread-row:hidden">
            {isCloud && (
              <span
                data-slot="sidebar-thread-cloud"
                title="Cloud"
                aria-label="Cloud"
                className="flex shrink-0 items-center justify-center text-muted-foreground-2"
              >
                <Cloud className="size-3" />
              </span>
            )}
            {statusGlyph}
            <span>{formatRelativeTime(thread.lastActivityAt)}</span>
          </span>

          {/* Hover / keyboard focus only: occupies its own flex slot so it never overlaps the title */}
          <div className="flex w-0 items-center gap-0.5 overflow-hidden opacity-0 group-hover/thread-row:w-auto group-hover/thread-row:overflow-visible group-hover/thread-row:opacity-100 group-has-[:focus-visible]/thread-row:w-auto group-has-[:focus-visible]/thread-row:overflow-visible group-has-[:focus-visible]/thread-row:opacity-100">
            <Pressable
              type="button"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                onPinToggle(thread);
              }}
              aria-label={thread.pinned ? "Unpin thread" : "Pin thread"}
              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary-hover hover:text-foreground"
            >
              {thread.pinned ? (
                <PinOff className="size-3" />
              ) : (
                <Pin className="size-3" />
              )}
            </Pressable>
            <Pressable
              type="button"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                onDelete(thread);
              }}
              aria-label="Delete thread"
              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-destructive-soft hover:text-destructive"
            >
              <Trash2 className="size-3" />
            </Pressable>
          </div>
        </div>
      </div>
    </ThreadRowContextMenu>
  );
}

/**
 * Placeholder for one `SidebarThreadRow`, same box (`h-[30px]`, harness slot, title, time),
 * so nothing moves when the threads arrive.
 */
export function SidebarThreadRowSkeleton({
  titleWidth = "60%",
}: {
  titleWidth?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="sidebar-thread-row-skeleton"
      aria-hidden="true"
      className="flex h-[30px] items-center gap-1 rounded-md pr-1"
    >
      <span className="flex h-full min-w-0 flex-1 items-center gap-2 pl-1.5">
        <span className="flex size-4 shrink-0 items-center justify-center">
          <Skeleton className="size-3 rounded-[3px]" />
        </span>
        <span className="min-w-0 flex-1">
          <Skeleton className="h-3 rounded-[3px]" style={{ width: titleWidth }} />
        </span>
      </span>
      <span className="flex shrink-0 items-center pr-1">
        <Skeleton className="h-2.5 w-5 rounded-[3px]" />
      </span>
    </div>
  );
}

/** Placeholder groups: project label width, branch label width, one title width per row. */
const SIDEBAR_GROUP_SKELETONS = [
  { label: "42%", branch: "22%", rows: ["72%", "54%", "64%"] },
  { label: "30%", branch: "34%", rows: ["58%", "68%"] },
] as const;

/**
 * Placeholder for the project groups (`SidebarProjectGroupSection`): the `h-7` project
 * header, an `h-6` branch header and its indented thread rows, with the real gaps. Shown
 * only until the first thread list arrives.
 */
export function SidebarGroupsSkeleton(): React.JSX.Element {
  return (
    <div data-slot="sidebar-groups-loading" className="flex flex-col gap-3">
      <span className="sr-only">Loading threads</span>
      {SIDEBAR_GROUP_SKELETONS.map((group, gi) => (
        <div key={gi} aria-hidden="true" className="flex flex-col gap-0.5">
          <div className="flex h-7 items-center gap-1.5 pr-1 pl-2">
            <Skeleton className="size-3.5 shrink-0 rounded-[3px]" />
            <span className="min-w-0 flex-1">
              <Skeleton
                className="h-3 rounded-[3px]"
                style={{ width: group.label }}
              />
            </span>
          </div>
          <div className="flex flex-col gap-1.5 pb-1">
            <div className="flex flex-col gap-0.5">
              <div className="flex h-6 items-center gap-1.5 pr-1 pl-2">
                <Skeleton className="size-3 shrink-0 rounded-[3px]" />
                <span className="min-w-0 flex-1">
                  <Skeleton
                    className="h-2.5 rounded-[3px]"
                    style={{ width: group.branch }}
                  />
                </span>
              </div>
              <div className="ml-[13px] flex flex-col gap-0.5 border-l border-border-1/75 pl-1.5">
                {group.rows.map((width, ri) => (
                  <SidebarThreadRowSkeleton key={ri} titleWidth={width} />
                ))}
              </div>
            </div>
          </div>
        </div>
      ))}
    </div>
  );
}
