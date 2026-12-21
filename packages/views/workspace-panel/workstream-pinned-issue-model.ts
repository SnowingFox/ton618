import type { Issue } from "@ton618/core";
import { botOverviewSections, type BotOverviewSections } from "./issue-model";

/**
 * A Workstream's tracking issue (TON-342): the one issue bound to the room itself
 * (`workstreamId === captainId === room id`). Overview pins it on top, so the normal Needs you /
 * In progress lists leave it out.
 */
export function workstreamTrackingIssue(
  issues: readonly Issue[],
  workstreamId: string | undefined,
): Issue | undefined {
  if (!workstreamId) return undefined;
  return issues.find((i) => i.workstreamId === workstreamId && i.captainId === workstreamId);
}

/**
 * The tracker to pin: from the loaded page when it is there, else the issue fetched by the id
 * the room reports (an older tracker falls off a page of newer issues).
 */
export function pinnedTrackingIssue(
  issues: readonly Issue[],
  workstreamId: string | undefined,
  fetched: Issue | undefined,
): Issue | undefined {
  const fromPage = workstreamTrackingIssue(issues, workstreamId);
  if (fromPage) return fromPage;
  if (fetched && workstreamId && fetched.workstreamId === workstreamId) return fetched;
  return undefined;
}

/** Overview sections without the pinned tracking issue (shown once, at the top). */
export function overviewSectionsWithoutPinned(
  issues: readonly Issue[],
  crew: Parameters<typeof botOverviewSections>[1],
  pinned: Issue | undefined,
): BotOverviewSections {
  const sections = botOverviewSections(issues, crew);
  if (!pinned) return sections;
  return {
    ...sections,
    needsYouIssues: sections.needsYouIssues.filter((i) => i.id !== pinned.id),
    inProgress: sections.inProgress.filter((i) => i.id !== pinned.id),
  };
}
