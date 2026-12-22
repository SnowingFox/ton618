import * as React from "react";
import { ArrowUpRight, GitFork } from "lucide-react";
import type { Thread } from "@ton618/core";
import { Pressable, Skeleton } from "@ton618/ui";
import { AppLink } from "../navigation";
import type { SideThreadRelation } from "./side-thread-relation";

const NAME = "min-w-0 cursor-pointer truncate text-[var(--text-link)] outline-none hover:underline focus-visible:underline";

/**
 * Whose thread the pane shows, with hairlines on both sides: "Side thread of <page>", "Crew of
 * <captain>" (TON-349), or for any other thread its own name (TON-219), so an answer given here
 * can't be taken for one to the page's thread.
 */
export function SideThreadDivider({ relation, thread, parent, onOpenParent, fullPageHref }: {
  /** Undefined while the thread loads: the line keeps its place. */
  relation: SideThreadRelation | undefined;
  thread?: Pick<Thread, "title" | "code">;
  parent?: Thread;
  onOpenParent?: () => void;
  /** The thread on its own page (TON-357); a side thread has none. */
  fullPageHref?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="side-thread-divider"
      data-relation={relation}
      className="flex min-h-[34px] shrink-0 items-center gap-2 px-4 pt-3 pb-1 text-micro text-muted-foreground-2"
    >
      <span aria-hidden="true" className="h-px min-w-3 flex-1 bg-border-1" />
      <span className="flex min-w-0 items-center gap-1.5">
        {relation === "other" && fullPageHref ? (
          <>
            {thread?.code && <span className="shrink-0 font-mono text-muted-foreground-3 tabular-nums">{thread.code}</span>}
            <AppLink to={fullPageHref} title={thread?.title} className={NAME}>{thread?.title || "Untitled thread"}</AppLink>
          </>
        ) : relation && parent ? (
          <>
            {relation === "side" && <GitFork aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-3" />}
            <span className="shrink-0">{relation === "crew" ? "Crew of" : "Side thread of"}</span>
            <Pressable type="button" onClick={onOpenParent} title={parent.title} className={NAME}>
              {parent.title || parent.code || "the main thread"}
            </Pressable>
          </>
        ) : (
          <Skeleton className="h-3 w-32 rounded-sm" />
        )}
      </span>
      <span aria-hidden="true" className="h-px min-w-3 flex-1 bg-border-1" />
      {fullPageHref && (
        <AppLink
          to={fullPageHref}
          aria-label="Open full page"
          title="Open full page"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <ArrowUpRight aria-hidden="true" className="size-3.5" />
        </AppLink>
      )}
    </div>
  );
}
