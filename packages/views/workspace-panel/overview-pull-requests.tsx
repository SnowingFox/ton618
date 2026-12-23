import * as React from "react";
import { ArrowUpDown } from "lucide-react";
import { PanelIconButton } from "./issue-primitives";
import { OverviewSection } from "./overview-section";
import type { PullRequestSort } from "./pr-stacks-model";
import { PRStacksSection, type PRStacksSectionProps } from "./pr-stacks-section";

type OverviewPullRequestsProps = Pick<
  PRStacksSectionProps,
  "pullRequests" | "isLoading" | "error" | "onRetry" | "skeletonCount"
>;

export function OverviewPullRequests(props: OverviewPullRequestsProps) {
  const [sort, setSort] = React.useState<PullRequestSort>("status");
  const count = props.pullRequests?.length ?? 0;
  return (
    <OverviewSection
      data-section="pull-requests"
      label="Pull requests"
      count={props.isLoading ? null : count}
      empty={!props.isLoading && !props.error && count === 0}
      actions={
        <PanelIconButton
          aria-label={sort === "status" ? "Sorted by status" : "Sorted by most recent"}
          title={sort === "status" ? "Sorted by status — switch to recent" : "Sorted by recent — switch to status"}
          active={sort === "recent"}
          onClick={() => setSort((value) => (value === "status" ? "recent" : "status"))}
        >
          <ArrowUpDown />
        </PanelIconButton>
      }
    >
      <PRStacksSection hideHeader sort={sort} {...props} />
    </OverviewSection>
  );
}
