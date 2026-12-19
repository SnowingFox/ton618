import * as React from "react";
import {
  Archive,
  ArrowUpRight,
  Cloud,
  GitFork,
  Laptop,
  MessageSquare,
  Server,
  X,
} from "lucide-react";
import {
  isThreadWaiting,
  useFleetSummary,
  useTargets,
  useThread,
  useThreadLiveStatus,
  type ExecutionTarget,
  type Thread,
} from "@ton618/core";
import {
  DotGridLoader,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { getThreadStatusMeta } from "../common/format";
import { handleTabArrowKey } from "../common/tab-keys";
import { handleMiddleAuxClick, handleModifiedLinkClick } from "../entities";
import { WAITING_DOT_GRID_INTERVAL_MS } from "../entities/thread-glyph";
import { useOptionalNavigation } from "../navigation";

export type PaneTabStatusGlyph = "working" | "waiting" | "archived" | "failed" | "none";

/** Resolve which trailing status glyph a thread tab shows at rest. Pure, for tests. */
export function resolvePaneTabStatusGlyph(input: {
  working: boolean;
  waiting?: boolean;
  archived?: boolean;
  status?: Thread["status"] | string;
}): PaneTabStatusGlyph {
  if (input.working) return "working";
  if (input.waiting) return "waiting";
  if (input.archived) return "archived";
  if (input.status === "error") return "failed";
  return "none";
}

function ThreadTabLeadingIcon({
  thread,
  target,
  title,
  isSideThread,
  loading,
}: {
  thread?: Thread;
  target?: ExecutionTarget;
  title: string;
  isSideThread?: boolean;
  loading: boolean;
}): React.JSX.Element {
  if (isSideThread) {
    return (
      <GitFork
        strokeWidth={1.75}
        className="size-3.5 shrink-0 text-muted-foreground-2"
        aria-hidden="true"
      />
    );
  }
  if (loading && !thread) {
    return <Skeleton className="size-3.5 shrink-0 rounded-[3px]" aria-hidden="true" />;
  }
  if (thread?.isCaptain) {
    return (
      <CaptainAvatar
        avatar={thread.captainAvatar}
        name={title}
        seed={thread.id}
        size={14}
      />
    );
  }
  const isCloud =
    thread?.runOn === "cloud" || Boolean(target?.machineId) || target?.kind === "cloud";
  if (isCloud) {
    return (
      <Cloud
        strokeWidth={1.75}
        className="size-3.5 shrink-0 text-muted-foreground-2"
        aria-hidden="true"
      />
    );
  }
  if (target?.kind === "ssh") {
    return (
      <Server
        strokeWidth={1.75}
        className="size-3.5 shrink-0 text-muted-foreground-2"
        aria-hidden="true"
      />
    );
  }
  if (target?.kind === "local") {
    return (
      <Laptop
        strokeWidth={1.75}
        className="size-3.5 shrink-0 text-muted-foreground-2"
        aria-hidden="true"
      />
    );
  }
  return (
    <MessageSquare
      strokeWidth={1.75}
      className="size-3.5 shrink-0 text-muted-foreground-2"
      aria-hidden="true"
    />
  );
}

export interface PaneThreadTabProps {
  /** Tab key in the workspace panel store (`thread:<id>` or `side:<id>`). */
  tab: string;
  targetThreadId: string;
  isSideThread?: boolean;
  selected: boolean;
  roving: boolean;
  onSelect: () => void;
  onClose: () => void;
}

/**
 * Clean-room Capy-style right-pane thread tab (TON-219):
 * h-7, 4px radius, 12px medium, leading machine/cloud/device/captain mark, truncated title
 * with soft right-edge fade + full-title tooltip, and a fixed 16px trailing slot where the
 * status glyph (DotGridLoader / Archive) smoothly cross-fades to `×` on hover/focus with zero
 * layout shift.
 */
export function PaneThreadTab({
  tab,
  targetThreadId,
  isSideThread = false,
  selected,
  roving,
  onSelect,
  onClose,
}: PaneThreadTabProps): React.JSX.Element {
  const query = useThread(targetThreadId);
  const fleetQuery = useFleetSummary({ staleTime: 10_000, enabled: !query.data?.thread });
  const targetsQuery = useTargets({ staleTime: 60_000, enabled: !isSideThread });
  const fleetThread = React.useMemo(
    () => fleetQuery.data?.threads.find((t) => t.threadId === targetThreadId),
    [fleetQuery.data?.threads, targetThreadId],
  );
  const fleetCaptain = React.useMemo(
    () => fleetQuery.data?.captains.find((c) => c.id === targetThreadId),
    [fleetQuery.data?.captains, targetThreadId],
  );
  const thread = query.data?.thread ?? fleetCaptain;
  const resolvedTargetId = thread?.targetId ?? fleetThread?.targetId;
  const target = React.useMemo(
    () => (targetsQuery.data ?? []).find((t) => t.id === resolvedTargetId),
    [targetsQuery.data, resolvedTargetId],
  );
  const fallbackStatus = thread?.status ?? fleetThread?.status;
  const live = useThreadLiveStatus(targetThreadId, fallbackStatus);
  const working =
    Boolean(query.data ? query.data.liveActive : fleetThread?.liveActive) || live === "running";
  const waiting = isThreadWaiting(thread);
  const statusGlyph = resolvePaneTabStatusGlyph({
    working,
    waiting,
    archived: thread?.archived,
    status: live ?? fallbackStatus,
  });

  const rawTitle = thread?.title?.trim() || fleetThread?.title?.trim();
  const resolvedCode = thread?.code ?? fleetThread?.code;
  const title =
    rawTitle && rawTitle !== "New Thread"
      ? rawTitle
      : isSideThread
        ? "Untitled thread"
        : resolvedCode || "Thread";
  const hasMetadata = Boolean(thread || fleetThread);
  const showTitle = hasMetadata || !query.isLoading;

  const titleRef = React.useRef<HTMLSpanElement>(null);
  const [truncated, setTruncated] = React.useState(() => title.length > 20);
  React.useLayoutEffect(() => {
    const el = titleRef.current;
    if (!showTitle || !el) return;
    const measure = () => {
      const next = el.scrollWidth > el.clientWidth + 1;
      setTruncated((prev) => (prev === next ? prev : next));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [title, showTitle]);

  const statusMeta = getThreadStatusMeta(
    working ? "running" : (live ?? fallbackStatus ?? "idle"),
  );
  const tooltipDetail = [
    resolvedCode,
    thread?.archived ? "Archived" : statusMeta.label,
  ]
    .filter(Boolean)
    .join(" · ");

  const hasStatusGlyph = statusGlyph !== "none";

  return (
    <div
      role="presentation"
      data-tab={tab}
      data-indicator-key={tab}
      data-thread-tab={targetThreadId}
      data-side-tab={isSideThread ? "true" : undefined}
      onAuxClick={(e) => {
        if (e.button === 1) {
          e.preventDefault();
          onClose();
        }
      }}
      className={cn(
        "group/wtab relative flex h-7 shrink-0 items-center gap-1 rounded-[4px] pl-2 pr-1.5 text-[12px] font-medium transition-colors",
        selected
          ? "text-foreground"
          : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
      )}
    >
      <Tooltip>
        <TooltipTrigger
          delay={380}
          render={
            <button
              type="button"
              role="tab"
              aria-selected={selected}
              tabIndex={roving ? 0 : -1}
              onClick={onSelect}
              onKeyDown={handleTabArrowKey}
              className="flex h-full min-w-0 cursor-pointer items-center gap-1.5 outline-none"
            />
          }
        >
          <ThreadTabLeadingIcon
            thread={thread}
            target={target}
            title={title}
            isSideThread={isSideThread}
            loading={!hasMetadata && query.isLoading}
          />
          {showTitle ? (
            <span
              ref={titleRef}
              key={title}
              data-slot="wtab-title"
              data-truncated={truncated ? "true" : undefined}
              className={cn(
                "animate-crossfade-in block max-w-[120px] overflow-hidden whitespace-nowrap @[460px]/wtabs:max-w-[152px]",
                truncated &&
                  "[mask-image:linear-gradient(to_right,black_calc(100%-16px),transparent)] [-webkit-mask-image:linear-gradient(to_right,black_calc(100%-16px),transparent)]",
              )}
            >
              {title}
            </span>
          ) : (
            <Skeleton className="h-3 w-24 rounded-sm" aria-hidden="true" />
          )}
        </TooltipTrigger>
        <TooltipContent side="bottom" className="max-w-[280px]">
          <div className="flex flex-col gap-0.5">
            <span className="font-medium break-words">{title}</span>
            {tooltipDetail && (
              <span className="text-[11px] opacity-75">{tooltipDetail}</span>
            )}
          </div>
        </TooltipContent>
      </Tooltip>

      {/* Fixed 16px trailing slot: status glyph fades out while × fades in on hover/focus (zero layout shift). */}
      <span
        data-slot="wtab-trailing"
        data-status-glyph={statusGlyph}
        className="relative inline-grid size-4 shrink-0 place-items-center"
      >
        {hasStatusGlyph && (
          <span
            data-slot="wtab-status-glyph"
            className="pointer-events-none inline-grid size-4 place-items-center opacity-100 transition-opacity duration-150 group-hover/wtab:opacity-0 group-focus-within/wtab:opacity-0 motion-reduce:transition-none"
          >
            {statusGlyph === "working" ? (
              <DotGridLoader size={10} label="Working" className="text-foreground/75" />
            ) : statusGlyph === "waiting" ? (
              <DotGridLoader
                size={10}
                label="Waiting"
                intervalMs={WAITING_DOT_GRID_INTERVAL_MS}
                className="text-muted-foreground-2"
              />
            ) : statusGlyph === "archived" ? (
              <Archive
                className="size-3 text-muted-foreground-3"
                aria-label="Archived"
              />
            ) : (
              <DotGridLoader
                size={10}
                label="Failed"
                intervalMs={0}
                className="text-destructive/75"
              />
            )}
          </span>
        )}
        <button
          type="button"
          aria-label={`Close ${title} tab`}
          data-slot="wtab-close"
          onClick={(e) => {
            e.stopPropagation();
            onClose();
          }}
          className={cn(
            "absolute inset-0 inline-flex size-4 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-3 transition-opacity duration-150 hover:bg-secondary-hover hover:text-foreground focus-visible:opacity-100 motion-reduce:transition-none",
            hasStatusGlyph
              ? "opacity-0 group-hover/wtab:opacity-100 group-focus-within/wtab:opacity-100"
              : selected
                ? "opacity-65 hover:opacity-100 group-hover/wtab:opacity-100"
                : "opacity-0 group-hover/wtab:opacity-100 group-focus-within/wtab:opacity-100",
          )}
        >
          <X className="size-2.5" />
        </button>
      </span>
    </div>
  );
}

/** Header `Open full ↗` link shown whenever the active right-pane tab is a thread or side thread. */
export function OpenFullThreadButton({
  targetThreadId,
}: {
  targetThreadId: string;
}): React.JSX.Element {
  const nav = useOptionalNavigation();
  const query = useThread(targetThreadId);
  const isCaptain = Boolean(query.data?.thread?.isCaptain);
  const href = isCaptain ? `/bots/${targetThreadId}` : `/threads/${targetThreadId}`;

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <a
            href={href}
            aria-label="Open full thread"
            data-slot="workspace-panel-open-full"
            onClick={(e) => {
              if (handleModifiedLinkClick(e, href, nav) || !nav) return;
              e.preventDefault();
              nav.push(href);
            }}
            onAuxClick={(e) => handleMiddleAuxClick(e, href, nav)}
            className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 no-underline outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
          />
        }
      >
        <ArrowUpRight className="size-4" />
      </TooltipTrigger>
      <TooltipContent side="bottom">Open full thread</TooltipContent>
    </Tooltip>
  );
}
