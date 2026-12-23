import type * as React from "react";
import { Navigate, useLocation } from "react-router-dom";
import { queryKeys, useThreadByCode } from "@ton618/core";
import { Skeleton } from "@ton618/ui";
import { chatRouteKindFromPathname, threadRoutePath } from "../navigation";
import { TopBar } from "../shell/topbar";
import { ChatTranscriptSkeleton } from "./chat-transcript-skeleton";
import { TargetFooterSkeleton } from "./target-footer-popover";
import { ThreadLoadFailed } from "./thread-load-failed";
import { TranscriptSkeleton } from "./transcript-skeleton";

/**
 * A chat opened by its short code (`/threads/TH-12`, typed or pasted): finds the thread, then goes to
 * its address by id. The chat itself opens only there, because updates and a loss of access name the
 * id, and a draft written here would belong to no thread (TON-360).
 */
export function ThreadCodePage({ code }: { code: string }): React.JSX.Element {
  const { pathname, search, hash } = useLocation();
  const { data: thread, error } = useThreadByCode(code);
  if (thread) return <Navigate to={`${threadRoutePath(thread)}${search}${hash}`} replace />;
  return (
    <div data-slot="thread-code-page" className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      <TopBar bordered={false}>{!error && <Skeleton className="h-3.5 w-40 rounded-[3px]" />}</TopBar>
      <div data-slot="conversation-column" className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        {error ? (
          <ThreadLoadFailed queryKey={queryKeys.threadAddress(code)} error={error} />
        ) : (
          <>
            {chatRouteKindFromPathname(pathname) ? <ChatTranscriptSkeleton /> : <TranscriptSkeleton />}
            {/* The composer's place, without a field: words typed before the id is known would be lost. */}
            <div aria-hidden="true" className="shrink-0 px-3 pb-[max(0.375rem,var(--safe-bottom))] sm:px-5 sm:pb-2.5">
              <div className="mx-auto flex w-full max-w-[var(--conversation-width,740px)] flex-col gap-1.5 sm:gap-2">
                <Skeleton data-slot="composer-skeleton" className="h-[74px] w-full rounded-[var(--radius-card)] sm:h-20" />
                <TargetFooterSkeleton />
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
