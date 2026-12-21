import { describe, expect, test } from "bun:test";
import type { Issue, IssueStatus, WorkstreamCard } from "@ton618/core";
import { filterIssuesByScope } from "../issues/issues-scope";
import { isWorkstreamMember, workstreamStatus, workstreamsPageModel } from "./workstreams-page-model";

function card(id: string, status: IssueStatus, owner = "me"): WorkstreamCard {
  const createdAt = "2026-12-01T00:00:00Z";
  return {
    id, title: `Room ${id}`, status: "idle", createdAt, createdByUserId: owner,
    issue: {
      id: `issue-${id}`, code: `APP-${id}`, priority: "normal", status,
      creatorUserId: owner, assigneeUserId: owner, updatedAt: createdAt,
    },
    members: [{ userId: owner, name: "Sam", owner: true }],
  } as WorkstreamCard;
}

describe("Workstream scopes and grouping", () => {
  const team = { ...card("2", "in_progress", "other"), members: [{ userId: "me", name: "Ari" }],
    outcomesCount: 1, chat: { available: true, name: "Design", externalChatId: "group" } };
  const rows = [
    card("1", "done"), team, card("3", "in_review"), card("4", "todo", "other"),
    card("5", "needs_you"), card("6", "cancelled"), { ...card("7", "todo"), archived: true },
  ];

  test("counts personal and shared scopes separately, ignoring archives", () => {
    const result = workstreamsPageModel(rows, "me", "for_you");
    expect(result.rows.map((row) => row.id)).toEqual(["2", "3", "5"]);
    expect(result.tabs.map((tab) => tab.count)).toEqual([3, 2, 4, 1, 6]);
    expect(workstreamsPageModel(rows, "me", "outcomes").rows).toEqual([team]);
    expect(isWorkstreamMember(rows[3]!, "me")).toBe(false);
    expect(workstreamsPageModel(rows, undefined, "assigned").rows).toEqual([]);
  });

  test("Issues and Workstreams agree on owner vs invited member for active and completed trackers", () => {
    const rooms = [team, { ...team, id: "done", issue: { ...team.issue!, status: "done" as const } }];
    const trackers = rooms.map((r) => ({
      ...r.issue, workstreamId: r.id, assignedThreadId: r.id,
    } as Issue));
    for (const viewer of ["other", "me"]) {
      const owned = new Set(rooms.filter((r) => r.createdByUserId === viewer).map((r) => r.id));
      for (const scope of ["assigned", "created"] as const) {
        const expected = viewer === "me" ? [] : scope === "assigned" ? ["2"] : ["2", "done"];
        expect(workstreamsPageModel(rooms, viewer, scope).rows.map((r) => r.id)).toEqual(expected);
        expect(filterIssuesByScope(trackers, scope, owned).map((i) => i.workstreamId)).toEqual(expected);
      }
    }
    const ordinary = { assignedThreadId: "crew", labels: ["workstream"], status: "todo" } as Issue;
    expect(filterIssuesByScope([ordinary], "assigned")).toEqual([ordinary]);
    expect(filterIssuesByScope([ordinary], "created")).toEqual([ordinary]);
  });

  test("matches the Issues order, derives attention and never reopens closed items", () => {
    const { groups } = workstreamsPageModel(rows, "me", "all");
    expect(groups.map((group) => group.status)).toEqual([
      "needs_you", "in_progress", "in_review", "todo", "done", "cancelled",
    ]);
    expect(workstreamStatus({ ...team, issue: { ...team.issue!, needsYou: true } })).toBe("needs_you");
    expect(workstreamStatus({ ...team, issue: { ...team.issue!, status: "done", needsYou: true } })).toBe("done");
  });

  test("combines status and binding filters with case-insensitive group, member, title and code search", () => {
    for (const search of [" DESIGN ", "aRi", "App-2", "Room 2"]) {
      const model = workstreamsPageModel(rows, "me", "all", search, { statuses: ["in_progress"], bound: true });
      expect(model.rows).toEqual([team]);
      expect(model.all).toHaveLength(6);
      expect(model.tabs.map((tab) => tab.count)).toEqual([1, 0, 0, 1, 1]);
    }
    expect(workstreamsPageModel(rows, "me", "all", "", { statuses: ["done"], bound: true }).rows).toHaveLength(0);
  });

  test("legacy rooms use thread state, retaining pinned and creation order", () => {
    const legacy = { ...team, issue: undefined };
    expect(workstreamStatus(legacy)).toBe("todo");
    expect(workstreamStatus({ ...legacy, status: "running" })).toBe("in_progress");
    expect(workstreamStatus({ ...legacy, status: "awaiting_question" })).toBe("needs_you");
    const pinned = { ...card("9", "todo"), pinned: true };
    expect(workstreamsPageModel([legacy, pinned], "me", "for_you").rows).toEqual([pinned, legacy]);
  });
});
