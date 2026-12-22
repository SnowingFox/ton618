import * as React from "react";
import { Ton618ApiError, type ThreadStreamState } from "@ton618/core";
import { AppLink } from "../navigation";

export type SideThreadLoadFailure = "unavailable" | "failed";

/**
 * What a pane whose thread did not load shows (TON-357 review). A 403 or 404 is final: the thread was
 * deleted or is no longer shared, so nothing cached stands in for it. Any other error
 * gives way to content already on screen. The socket's own status never counts as content: it creates
 * an empty stream even for a thread that failed to load.
 */
export function sideThreadLoadFailure(
  error: Error | null,
  stream: Pick<ThreadStreamState, "turnOrder"> | undefined,
): SideThreadLoadFailure | null {
  if (!error) return null;
  if (error instanceof Ton618ApiError && (error.status === 403 || error.status === 404)) return "unavailable";
  return (stream?.turnOrder.length ?? 0) > 0 ? null : "failed";
}

/** The pane without a thread: what happened, and no composer. */
export function SideThreadLoadError({ failure, error, fullPageHref }: {
  failure: SideThreadLoadFailure;
  error: Error;
  /** Another try at the thread, on its own page. */
  fullPageHref: string;
}): React.JSX.Element {
  const gone = failure === "unavailable";
  return (
    <div data-slot="side-thread-load-error" data-failure={failure} className="flex flex-1 flex-col items-center justify-center gap-1 px-6 text-center">
      <p className="text-label font-medium text-foreground">{gone ? "This thread is unavailable" : "Couldn't load this thread"}</p>
      <p className="max-w-[36ch] text-caption text-muted-foreground-2">
        {gone ? "It was deleted or is no longer shared with you." : error.message}
      </p>
      {!gone && (
        <AppLink to={fullPageHref} className="mt-1 text-caption text-[var(--text-link)] outline-none hover:underline focus-visible:underline">
          Open full page
        </AppLink>
      )}
    </div>
  );
}
