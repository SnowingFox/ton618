import * as React from "react";
import { GitFork, MessageCircle, X } from "lucide-react";
import { useThread, useThreadLiveStatus, useThreads, type Thread, type ThreadStatus } from "@ton618/core";
import { Button, DotGridLoader, Skeleton, cn } from "@ton618/ui";
import { getThreadStatusMeta } from "../common/format";
import { isThreadGone } from "./side-thread-load-error";
import { getWorkspacePanelStore } from "./workspace-panel-store";

/**
 * The thread of a tab. A listed thread needs no request of its own: the page already holds the list
 * and the workspace socket keeps it fresh. Side threads and older threads are in no list, so those
 * are read one by one.
 */
function useTabThread(threadId: string): { thread: Thread | undefined; loading: boolean; closed: boolean; status: ThreadStatus | undefined } {
  // The page's own list query: never stale here, so opening a tab reads no list again.
  const list = useThreads({ archived: false, limit: 200 }, { staleTime: Infinity });
  const listed = list.data?.find((t) => t.id === threadId);
  const detail = useThread(threadId, { enabled: !listed && !list.isLoading });
  const thread = listed ?? detail.data?.thread;
  const status = useThreadLiveStatus(threadId, thread?.status);
  return {
    thread,
    loading: !thread && (list.isLoading || detail.isLoading),
    closed: Boolean(thread?.archived) || (!listed && isThreadGone(detail.error)),
    status,
  };
}

function tabTitle(thread: Thread | undefined): string {
  return thread?.title && thread.title !== "New Thread" ? thread.title : "Untitled thread";
}

/** Icon and title of a tab that shows a thread. */
export function ThreadTabLabel({ pageThreadId, threadId }: { pageThreadId: string; threadId: string }): React.JSX.Element {
  const { thread, loading, closed, status } = useTabThread(threadId);
  const title = tabTitle(thread);
  // A tab from before a reload whose thread was closed meanwhile goes quietly (TON-219). One that
  // was there to read stays and says what happened.
  const seenOpen = React.useRef(false);
  React.useEffect(() => {
    if (closed && !seenOpen.current) getWorkspacePanelStore().dropRestoredTab(pageThreadId, threadId);
    else if (thread && !closed) seenOpen.current = true;
  }, [closed, thread, pageThreadId, threadId]);
  const meta = status ? getThreadStatusMeta(status) : undefined;
  const Icon = thread?.parentThreadId ? GitFork : MessageCircle;
  return (
    <span className="flex max-w-[160px] items-center gap-1.5" title={title}>
      {loading ? (
        <Skeleton className="size-3.5 shrink-0 rounded-sm" />
      ) : (
        <Icon strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      {loading ? (
        <Skeleton className="h-3 w-20 rounded-sm" />
      ) : (
        <span
          key={title}
          data-slot="wtab-label"
          className="animate-crossfade-in max-w-[140px] truncate whitespace-nowrap"
        >
          {title}
        </span>
      )}
      {meta && meta.tone !== "idle" && <span className="sr-only">{meta.label}</span>}
    </span>
  );
}

/**
 * The end of a thread's tab: what the thread is doing, and the close button in its place on hover
 * and focus. Both share one box, so a thread that starts or stops never moves the strip.
 */
export function ThreadTabClose({ threadId, selected, onClose }: { threadId: string; selected: boolean; onClose: () => void }): React.JSX.Element {
  const { thread, status } = useTabThread(threadId);
  const meta = status ? getThreadStatusMeta(status) : undefined;
  const busy = meta !== undefined && meta.tone !== "idle";
  return (
    <span data-slot="thread-tab-end" className="group/wtab-end relative inline-grid size-4 shrink-0 place-items-center">
      {busy && (
        <span
          data-slot="thread-tab-status"
          data-tone={meta.tone}
          title={meta.label}
          aria-hidden="true"
          className="col-start-1 row-start-1 inline-grid place-items-center text-foreground/75 transition-opacity duration-fast group-hover/wtab:opacity-0 group-focus-within/wtab-end:opacity-0"
        >
          {meta.tone === "working" ? (
            <DotGridLoader size={9} label={meta.label} />
          ) : (
            <span className={cn("size-1.5 rounded-full", meta.tone === "error" ? "bg-destructive" : "bg-foreground")} />
          )}
        </span>
      )}
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        aria-label={`Close ${tabTitle(thread)} tab`}
        onClick={(e) => {
          e.stopPropagation();
          onClose();
        }}
        className={cn(
          "col-start-1 row-start-1 size-4 rounded-sm border-0 p-0 text-muted-foreground-3 transition-opacity duration-fast hover:bg-secondary-hover hover:text-foreground [&_svg:not([class*='size-'])]:size-2.5",
          selected && !busy
            ? "opacity-75 hover:opacity-100"
            : "opacity-0 group-hover/wtab:opacity-100 focus-visible:opacity-100",
        )}
      >
        <X />
      </Button>
    </span>
  );
}
