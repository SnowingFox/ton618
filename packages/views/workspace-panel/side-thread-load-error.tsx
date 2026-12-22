import * as React from "react";
import { Ton618ApiError, type Thread, type ThreadStreamState } from "@ton618/core";
import { AppLink } from "../navigation";

export type SideThreadLoadFailure = "unavailable" | "archived" | "failed";

/** The server refused this thread: it was deleted, or is not (or no longer) shared with the viewer. */
export function isThreadGone(error: Error | null): boolean {
  return error instanceof Ton618ApiError && (error.status === 403 || error.status === 404);
}

/**
 * What a pane that can't show its thread says instead (TON-357 review). A 403 or 404 is final, so
 * nothing cached stands in for the thread; an archived one is closed. Any other error gives way to
 * content already on screen. The socket's own status never counts as content: it creates an empty
 * stream even for a thread that failed to load.
 */
export function sideThreadLoadFailure(
  error: Error | null,
  stream: Pick<ThreadStreamState, "turnOrder"> | undefined,
  thread: Pick<Thread, "archived"> | undefined,
): SideThreadLoadFailure | null {
  if (isThreadGone(error)) return "unavailable";
  if (thread?.archived) return "archived";
  if (!error) return null;
  return (stream?.turnOrder.length ?? 0) > 0 ? null : "failed";
}

/** The pane without a thread: what happened, and no composer. */
export function SideThreadLoadError({ failure, error, fullPageHref }: {
  failure: SideThreadLoadFailure;
  error: Error | null;
  /** The thread on its own page: another try, or the place to unarchive it. */
  fullPageHref: string;
}): React.JSX.Element {
  return (
    <div data-slot="side-thread-load-error" data-failure={failure} className="flex flex-1 flex-col items-center justify-center gap-1 px-6 text-center">
      <p className="text-label font-medium text-foreground">{failure === "failed" ? "Couldn't load this thread" : "This thread is unavailable"}</p>
      <p className="max-w-[36ch] text-caption text-muted-foreground-2">
        {failure === "unavailable" ? "It was deleted or is no longer shared with you." : failure === "archived" ? "It is archived." : error?.message}
      </p>
      {failure !== "unavailable" && (
        <AppLink to={fullPageHref} className="mt-1 text-caption text-[var(--text-link)] outline-none hover:underline focus-visible:underline">
          Open full page
        </AppLink>
      )}
    </div>
  );
}
