import { describe, expect, test } from "bun:test";
import type { CaptainCard } from "@ton618/core";
import { sidebarCaptains } from "../captains/captain-order";
import {
  captainRowMeta,
  captainRowScopeLabel,
  isPersonalCaptain,
  isRegularCaptain,
  matchesCaptainQuery,
  partitionCaptains,
} from "./captains-scoped-model";

const AT = "2026-12-28T10:00:00Z";

function makeCaptain(over: Omit<Partial<CaptainCard>, "captainKind"> & { captainKind?: string }): CaptainCard {
  return {
    id: "cap-1",
    workspaceId: "ws-1",
    targetId: "tgt-1",
    cwd: "/tmp",
    title: "Ops",
    harness: "claude-code",
    modelKey: "claude-opus-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    createdAt: AT,
    updatedAt: AT,
    lastActivityAt: AT,
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    ...over,
  } as CaptainCard;
}

describe("captains-scoped-model (TON-606)", () => {
  test("excludes archived, workstreams, and managed connector agents from regular captains and sidebar", () => {
    const regular = makeCaptain({ id: "cap-reg", title: "Release", visibility: "private" });
    const ws = makeCaptain({ id: "cap-ws", title: "Room", captainKind: "workstream" });
    const conn = makeCaptain({ id: "cap-conn", title: "Feishu Support", captainKind: "connector" });
    const archived = makeCaptain({ id: "cap-arch", title: "Old", archived: true });

    expect(isRegularCaptain(regular)).toBe(true);
    expect(isRegularCaptain(ws)).toBe(false);
    expect(isRegularCaptain(conn)).toBe(false);
    expect(isRegularCaptain(archived)).toBe(false);

    const sidebar = sidebarCaptains([regular, ws, conn, archived], []);
    expect(sidebar.map((c) => c.id)).toEqual(["cap-reg"]);
  });

  test("partitions personal vs workspace captains across All / Yours / Workspace scopes", () => {
    const mine = makeCaptain({ id: "c1", title: "Personal Ops", visibility: "private", lastActivityAt: "2026-12-28T11:00:00Z" });
    const shared = makeCaptain({ id: "c2", title: "Team Release", visibility: "workspace", lastActivityAt: "2026-12-28T12:00:00Z" });
    const conn = makeCaptain({ id: "c3", title: "Bot Agent", captainKind: "connector", visibility: "workspace" });

    expect(isPersonalCaptain(mine, "u-1")).toBe(true);
    expect(isPersonalCaptain(shared, "u-1")).toBe(false);
    expect(captainRowScopeLabel(mine, "u-1")).toBe("Personal");
    expect(captainRowScopeLabel({ ...mine, editorUserIds: ["u-2", "u-3"] }, "u-1")).toBe("3 people");
    expect(captainRowScopeLabel(shared, "u-1")).toBe("Workspace");

    const all = partitionCaptains([mine, shared, conn], "All", "u-1");
    expect(all.yours.map((c) => c.id)).toEqual(["c1"]);
    expect(all.workspace.map((c) => c.id)).toEqual(["c2"]);

    const yours = partitionCaptains([mine, shared, conn], "Yours", "u-1");
    expect(yours.yours.map((c) => c.id)).toEqual(["c1"]);
    expect(yours.workspace).toEqual([]);

    const workspace = partitionCaptains([mine, shared, conn], "Workspace", "u-1");
    expect(workspace.yours).toEqual([]);
    expect(workspace.workspace.map((c) => c.id)).toEqual(["c2"]);
  });

  test("matches search query across title, description, runtime, model, and owner", () => {
    const cap = {
      ...makeCaptain({
        title: "CI Keeper",
        captainDescription: "Watches flaky builds",
        runOn: "cloud",
        modelKey: "claude-sonnet-5-6",
      }),
      ownerName: "Alex",
    };
    expect(matchesCaptainQuery(cap, "ci keeper")).toBe(true);
    expect(matchesCaptainQuery(cap, "cloud")).toBe(true);
    expect(matchesCaptainQuery(cap, "sonnet")).toBe(true);
    expect(matchesCaptainQuery(cap, "alex")).toBe(true);
    expect(matchesCaptainQuery(cap, "nonexistent")).toBe(false);
  });

  test("formats row metadata with runtime, model, and crew counts", () => {
    expect(
      captainRowMeta(
        {
          runOn: "cloud",
          modelKey: "claude-sonnet-5-6",
          openCrewCount: 2,
          crewCount: 5,
        },
        "Claude Sonnet 5.6",
      ),
    ).toBe("Cloud · Claude Sonnet 5.6 · 2 active crew");

    expect(
      captainRowMeta({
        runOn: "target",
        targetName: "Mac Studio",
        modelKey: "gpt-5",
        openCrewCount: 0,
        crewCount: 0,
      }),
    ).toBe("Mac Studio · gpt-5");
  });
});
