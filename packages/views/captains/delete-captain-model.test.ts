import { describe, expect, test } from "bun:test";
import {
  createDefaultQueryClient,
  resetClientStateForAuthChange,
  resetClientStateForWorkspaceSwitch,
  type CaptainCard,
  type FleetThreadStatus,
  type Thread,
} from "@ton618/core";
import { supersedeDeletions } from "../common/deletion-attempt";
import { captainAfter, sidebarCaptains } from "./captain-order";
import { crewNow, deletionFacts } from "./delete-captain-model";
import { askToDeleteCaptain, captainInQuestion } from "./delete-captain-question";

const card = (id: string, more: Partial<CaptainCard> = {}) =>
  ({ id, title: id, pinned: false, archived: false, status: "idle", lastActivityAt: "2026-12-20T10:00:00Z", ...more }) as CaptainCard;
const crew = (id: string, status: string, more: Partial<FleetThreadStatus> = {}) =>
  ({ threadId: id, captainId: "cap", status, ...more }) as FleetThreadStatus;

describe("the captain that follows a deleted one", () => {
  const rows = [card("a"), card("b"), card("c")];
  test("is the row below, the last one's neighbour above, or none", () => {
    expect(captainAfter(rows, "a")?.id).toBe("b");
    expect(captainAfter(rows, "b")?.id).toBe("c");
    expect(captainAfter(rows, "c")?.id).toBe("b");
    expect(captainAfter([card("a")], "a")).toBeUndefined();
    expect(captainAfter([], "a")).toBeUndefined();
  });
  test("a captain without a row, archived or a workstream: the first row", () => {
    expect(captainAfter(rows, "gone")?.id).toBe("a");
  });
  test("follows the order of the sidebar: pinned first, then the latest, with what the socket knows", () => {
    const list = [card("old"), card("new", { lastActivityAt: "2026-12-21T10:00:00Z" }), card("pin", { pinned: true }), card("gone", { archived: true }), card("room", { captainKind: "workstream" })];
    expect(sidebarCaptains(list, []).map((c) => c.id)).toEqual(["pin", "new", "old"]);
    const live = { ...card("old"), status: "running", lastActivityAt: "2026-12-22T10:00:00Z" } as Thread;
    expect(sidebarCaptains(list, [live]).map((c) => [c.id, c.status])).toEqual([["pin", "idle"], ["old", "running"], ["new", "idle"]]);
  });
});

describe("the question before a captain is deleted", () => {
  const cap = { id: "cap", title: "Cap", isCaptain: true } as const;
  test("counts its own crew, and what runs or waits as working", () => {
    const threads = [crew("1", "running"), crew("2", "awaiting_approval"), crew("3", "idle", { liveActive: true }), crew("4", "idle"), crew("5", "error"), crew("6", "running", { captainId: "other" })];
    expect(crewNow({ threads }, "cap")).toEqual({ total: 5, working: 3 });
  });
  test("says what happens to the crew", () => {
    const line = (total: number, working: number) => deletionFacts(cap, { total, working }).archived;
    expect(line(0, 0)).toBeNull();
    expect(line(1, 0)).toBe("1 crew thread.");
    expect(line(1, 1)).toBe("1 crew thread. It is working right now, and its turn is stopped.");
    expect(line(4, 1)).toBe("4 crew threads. 1 is working right now, and its turn is stopped.");
    expect(line(4, 2)).toBe("4 crew threads. 2 are working right now, and their turns are stopped.");
    expect(deletionFacts(cap, undefined).archived).toBeUndefined();
  });
  test("a private captain's issues go, others stay; the folder on a computer stays", () => {
    expect(deletionFacts({ ...cap, visibility: "workspace" }, undefined).stays).toBe("Issues, without a captain. Files in its home folder on the computer.");
    expect(deletionFacts({ ...cap, visibility: "workspace", runOn: "cloud" }, undefined).stays).toBe("Issues, without a captain.");
    const own = deletionFacts({ ...cap, visibility: "private" }, undefined);
    expect(own.stays).toBe("Files in its home folder on the computer.");
    expect(own.deleted).toEndWith("its issues, because it is private.");
  });
});

describe("the open question", () => {
  const ask = () => {
    askToDeleteCaptain({ id: "cap", title: "Cap", isCaptain: true });
    expect(captainInQuestion()).toBe("cap");
  };
  test("closes with the person, with the workspace, and when another deletion starts", () => {
    const queryClient = createDefaultQueryClient();
    ask();
    resetClientStateForWorkspaceSwitch({ queryClient, nextWorkspaceId: "other" });
    expect(captainInQuestion()).toBeNull();
    ask();
    resetClientStateForAuthChange({ queryClient, nextSession: null } as never);
    expect(captainInQuestion()).toBeNull();
    ask();
    supersedeDeletions();
    expect(captainInQuestion()).toBeNull();
  });
});
