import * as React from "react";
import { Maximize2, Minimize2, X } from "lucide-react";
import { useIssue } from "@ton618/core";
import { Skeleton } from "@ton618/ui";
import { issueNeedsYou } from "../workspace-panel/issue-model";
import { IssueStatusIcon, PanelIconButton } from "../workspace-panel/issue-primitives";

export function SplitPaneHeader({
  issueCodeOrId,
  expanded,
  onToggleExpand,
  onClose,
}: {
  issueCodeOrId: string;
  expanded: boolean;
  onToggleExpand: () => void;
  onClose: () => void;
}): React.JSX.Element {
  const detailQuery = useIssue(issueCodeOrId);
  const issue = detailQuery.data?.issue;

  return (
    <div
      data-slot="issues-pane-header"
      className="flex h-11 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 bg-panel px-3"
    >
      {issue ? (
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <IssueStatusIcon
            status={issueNeedsYou(issue) ? "needs_you" : issue.status}
            size={14}
          />
          <span className="shrink-0 font-mono text-caption text-muted-foreground-2 tabular-nums">
            {issue.code}
          </span>
          <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
            {issue.title}
          </span>
        </div>
      ) : (
        <div className="flex min-w-0 flex-1 items-center gap-2" aria-hidden="true">
          <Skeleton className="size-3.5 rounded-full" />
          <Skeleton className="h-3 w-14 rounded-[3px]" />
          <Skeleton className="h-3 w-40 rounded-[3px]" />
        </div>
      )}
      <div className="flex shrink-0 items-center gap-0.5">
        <PanelIconButton
          aria-label={expanded ? "Restore detail width" : "Expand detail pane"}
          title={expanded ? "Restore width" : "Expand"}
          onClick={onToggleExpand}
          className="hidden lg:inline-flex"
        >
          {expanded ? <Minimize2 /> : <Maximize2 />}
        </PanelIconButton>
        <PanelIconButton
          aria-label="Close issue detail"
          title="Close (Esc)"
          onClick={onClose}
        >
          <X />
        </PanelIconButton>
      </div>
    </div>
  );
}
