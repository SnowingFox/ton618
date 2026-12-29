import * as React from "react";
import { GitFork, MessageCircle } from "lucide-react";
import { useThread, useThreadLiveStatus, useThreads, type Thread, type ThreadStatus } from "@ton618/core";
import { DotGridLoader, Skeleton, cn } from "@ton618/ui";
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

/**
 * Icon and title of a tab that shows a thread. What the thread is doing takes the place of its icon,
 * so a thread that starts or stops never moves the strip.
 */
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
    <span className="flex min-w-0 items-center gap-1.5" title={title}>
      {loading ? (
        <Skeleton className="size-3.5 shrink-0 rounded-sm" />
      ) : meta && meta.tone !== "idle" ? (
        <span data-slot="thread-tab-status" data-tone={meta.tone} title={meta.label} aria-hidden="true" className="grid size-3.5 shrink-0 place-items-center text-foreground/75">
          {meta.tone === "working" ? <DotGridLoader size={12} label={meta.label} /> : <span className={cn("size-1.5 rounded-full", meta.tone === "error" ? "bg-destructive" : "bg-foreground")} />}
        </span>
      ) : (
        <Icon strokeWidth={1.6} className="size-3.5 shrink-0" aria-hidden="true" />
      )}
      {loading ? (
        <Skeleton className="h-3 w-20 rounded-sm" />
      ) : (
        <span
          key={title}
          data-slot="wtab-label"
          className="animate-crossfade-in min-w-0 truncate whitespace-nowrap"
        >
          {title}
        </span>
      )}
      {meta && meta.tone !== "idle" && <span className="sr-only">{meta.label}</span>}
    </span>
  );
}

/** What the tab of a thread is called, for its Close button. */
export function useThreadTabTitle(threadId: string): string {
  return tabTitle(useTabThread(threadId).thread);
}
