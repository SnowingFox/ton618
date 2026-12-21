import type { IssueStatus, WorkstreamCard } from "@ton618/core";
import { GLOBAL_ISSUE_STATUS_ORDER } from "../issues/issues-scope";
import { isIssueClosed, issueGroupStatus } from "../workspace-panel/issue-model";

export const WORKSTREAM_STATUSES = GLOBAL_ISSUE_STATUS_ORDER;

export const WORKSTREAM_TABS = [
  { id: "for_you", label: "For you" },
  { id: "assigned", label: "Assigned to me" },
  { id: "created", label: "Created by me" },
  { id: "outcomes", label: "Outcomes" },
  { id: "all", label: "All" },
] as const;

export type WorkstreamScope = (typeof WORKSTREAM_TABS)[number]["id"];

export interface WorkstreamFilters {
  statuses: readonly IssueStatus[];
  bound: boolean;
}

export const NO_FILTERS: WorkstreamFilters = { statuses: [], bound: false };

export function workstreamStatus(row: WorkstreamCard): IssueStatus {
  if (row.issue) return issueGroupStatus(row.issue);
  // A legacy room has no workflow yet. An idle thread is still open.
  if (row.needsYou || row.status.startsWith("awaiting_")) return "needs_you";
  return row.status === "running" ? "in_progress" : "todo";
}

export function isWorkstreamMember(row: WorkstreamCard, userId?: string): boolean {
  if (!row.createdByUserId && !row.members.length) return true; // Local, ownerless room.
  return Boolean(userId && (row.createdByUserId === userId ||
    row.editorUserIds?.includes(userId) || row.members.some((member) => member.userId === userId)));
}

function matchesScope(row: WorkstreamCard, scope: WorkstreamScope, userId?: string): boolean {
  const active = !row.issue || !isIssueClosed(row.issue);
  const creator = row.issue?.creatorUserId ?? row.createdByUserId ?? row.members.find((m) => m.owner)?.userId;
  switch (scope) {
    case "for_you": return active && (isWorkstreamMember(row, userId) || Boolean(userId && userId === creator));
    case "assigned": return active && Boolean(userId && row.issue?.assigneeUserId === userId);
    case "created": return Boolean(userId && creator === userId);
    case "outcomes": return (row.outcomesCount ?? 0) > 0;
    case "all": return true;
  }
}

export function workstreamsPageModel(
  cards: readonly WorkstreamCard[],
  userId: string | undefined,
  scope: WorkstreamScope,
  search = "",
  filters = NO_FILTERS,
) {
  const all = cards.filter((row) => !row.archived).sort((a, b) =>
    Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)) || Date.parse(a.createdAt) - Date.parse(b.createdAt),
  );
  const needle = search.trim().toLowerCase();
  const filtered = all.filter((row) => {
    if (filters.bound && !row.chat?.externalChatId) return false;
    if (filters.statuses.length && !filters.statuses.includes(workstreamStatus(row))) return false;
    if (!needle) return true;
    return [row.title, row.issue?.code, row.code, row.chat?.name, ...row.members.map((member) => member.name)]
      .some((field) => field?.toLowerCase().includes(needle));
  });
  const tabs = WORKSTREAM_TABS.map((tab) => ({
    ...tab, count: filtered.filter((row) => matchesScope(row, tab.id, userId)).length,
  }));
  const rows = filtered.filter((row) => matchesScope(row, scope, userId));
  const groups = WORKSTREAM_STATUSES.map((status) => ({
    status, rows: rows.filter((row) => workstreamStatus(row) === status),
  })).filter((group) => group.rows.length);
  return { all, tabs, rows, groups };
}
