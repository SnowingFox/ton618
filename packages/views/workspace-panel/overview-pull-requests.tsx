import * as React from "react";
import { ArrowUpDown } from "lucide-react";
import { personStorage, type PullRequestInfo, type useBotPRs } from "@ton618/core";
import { MOTION_EASE_CSS, MOTION_SIZE_MS, Notice, NoticeAction, prefersReducedMotion } from "@ton618/ui";
import { CollapsibleGroup, PanelIconButton, SectionHeader } from "./issue-primitives";
import type { PullRequestSort } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";

/** One row of the list, and of its placeholder. */
const ROW_HEIGHT = 48;
const DEFAULT_HEIGHT = 3 * ROW_HEIGHT;
const heightKey = (captainId: string) => `overview-prs-height:${captainId}`;

function lastHeight(captainId: string): number {
  const height = Number(personStorage.getItem(heightKey(captainId)));
  return height > 0 && height < 1000 ? height : DEFAULT_HEIGHT;
}

/**
 * The list waits for GitHub alone, for seconds, while the rest of the Overview is there (TON-485). Its
 * placeholder is as tall as the list was the last time, so what is below stays where it is; when the list is
 * taller or shorter now, the difference opens or closes smoothly.
 */
function usePlaceOfList(captainId: string, loading: boolean, failed: boolean) {
  const box = React.useRef<HTMLDivElement>(null);
  const held = React.useRef<number | null>(null);
  const height = React.useMemo(() => (loading ? lastHeight(captainId) : undefined), [captainId, loading]);
  React.useLayoutEffect(() => {
    const el = box.current;
    if (height !== undefined || !el) {
      held.current = height ?? null;
      return;
    }
    const now = el.offsetHeight;
    const before = held.current;
    held.current = null;
    if (!failed && now > 0) personStorage.setItem(heightKey(captainId), String(now));
    if (before === null || before === now || prefersReducedMotion() || typeof el.animate !== "function") return;
    el.animate([{ height: `${before}px`, overflow: "hidden" }, { height: `${now}px`, overflow: "hidden" }], { duration: MOTION_SIZE_MS, easing: MOTION_EASE_CSS });
  }, [captainId, height, failed]);
  return { box, height };
}

/** The Pull requests section of a captain's Overview. */
export function OverviewPullRequests({ captainId, query, pullRequests, missing = [], open, onToggle }: {
  captainId: string;
  query: Pick<ReturnType<typeof useBotPRs>, "isPending" | "error" | "refetch">;
  pullRequests: readonly PullRequestInfo[];
  /** Repositories whose Git host gave no answer: an empty list would say that there is nothing. */
  missing?: readonly string[];
  open: boolean;
  onToggle: () => void;
}): React.JSX.Element {
  const [sort, setSort] = React.useState<PullRequestSort>("status");
  const nobodyKnows = pullRequests.length === 0 && missing.length > 0;
  const { box, height } = usePlaceOfList(captainId, query.isPending, Boolean(query.error));
  return (
    <section data-section="pull-requests" className="flex flex-col gap-1">
      <SectionHeader
        label="Pull requests"
        count={query.isPending ? null : nobodyKnows ? undefined : pullRequests.length}
        open={open}
        onToggle={onToggle}
        actions={
          <PanelIconButton
            aria-label={sort === "status" ? "Sorted by status" : "Sorted by most recent"}
            title={sort === "status" ? "Sorted by status — switch to recent" : "Sorted by recent — switch to status"}
            active={sort === "recent"}
            onClick={() => setSort((s) => (s === "status" ? "recent" : "status"))}
          >
            <ArrowUpDown />
          </PanelIconButton>
        }
      />
      <CollapsibleGroup open={open}>
        <div ref={box} data-slot="overview-pull-requests" style={height === undefined ? undefined : { height, overflow: "hidden" }}>
          {(!nobodyKnows || query.isPending) && (
            <PRStacksSection
              hideHeader
              sort={sort}
              pullRequests={pullRequests}
              isLoading={query.isPending}
              skeletonCount={height === undefined ? undefined : Math.max(1, Math.floor(height / ROW_HEIGHT))}
              error={query.error}
              onRetry={() => void query.refetch()}
              emptyMessage="No recent pull requests"
            />
          )}
          {missing.length > 0 && (
            <Notice tone="neutral" data-slot="pull-requests-missing" className="px-2 py-1.5" action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
              {missing.length === 1 ? `The Git host of ${missing[0]} didn't answer.` : `The Git hosts of ${missing.length} repositories didn't answer.`}
            </Notice>
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
