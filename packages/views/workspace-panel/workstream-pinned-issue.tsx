import * as React from "react";
import type { Issue } from "@ton618/core";
import { IssueOverviewRow, IssueOverviewRowSkeleton, type IssueRowContext } from "./issue-row";

/**
 * Workstream Overview: the room's tracking issue pinned above the work (TON-342). It is the
 * same Overview issue row (status, title, code, owner, priority, age) with a quiet pin glyph,
 * and it is left out of the Needs you / In progress lists below.
 */
export function WorkstreamPinnedIssue({
  issue,
  loading,
  ctx,
}: {
  issue: Issue | undefined;
  loading: boolean;
  ctx: IssueRowContext;
}): React.JSX.Element | null {
  if (loading) {
    return (
      <div data-slot="workstream-pinned-issue-loading" aria-hidden="true">
        <IssueOverviewRowSkeleton />
      </div>
    );
  }
  if (!issue) return null;
  return (
    <section data-slot="workstream-pinned-issue" data-issue-code={issue.code} aria-label="Pinned Workstream issue">
      <IssueOverviewRow issue={issue} ctx={ctx} pinned />
    </section>
  );
}
