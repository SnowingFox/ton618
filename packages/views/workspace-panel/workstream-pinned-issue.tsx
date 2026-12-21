import * as React from "react";
import { isWorkstream, useIssue, useWorkstream, type Issue, type Thread } from "@ton618/core";
import { IssueOverviewRow, IssueOverviewRowSkeleton, type IssueRowContext } from "./issue-row";
import { pinnedTrackingIssue } from "./workstream-pinned-issue-model";

/**
 * The Workstream's tracking issue for the pinned Overview row: taken from the loaded page, or
 * fetched by the id the room reports when the page no longer holds it (TON-342 review L2).
 */
export function useWorkstreamPinnedIssue(
  thread: Thread | undefined,
  botId: string,
  issues: readonly Issue[],
  issuesLoading: boolean,
): { issue: Issue | undefined; loading: boolean } {
  const room = isWorkstream(thread) ? botId : undefined;
  const onPage = pinnedTrackingIssue(issues, room, undefined);
  const needFetch = Boolean(room && !issuesLoading && !onPage);
  const detail = useWorkstream(needFetch ? room : undefined, { staleTime: 30_000 });
  const trackerId = detail.data?.issue?.id;
  const fetched = useIssue(needFetch ? trackerId : undefined, { staleTime: 15_000 });
  const issue = pinnedTrackingIssue(issues, room, fetched.data?.issue);
  // Keep the skeleton until the fallback fetch answers, so the row never pops in late.
  const loading = issuesLoading || (needFetch && (detail.isLoading || (Boolean(trackerId) && fetched.isLoading)));
  return { issue, loading };
}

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
