import { describe, expect, test } from "bun:test";
import type { CaptainMemory } from "@ton618/core";
import {
  filterMemories,
  formatMemoryAuthor,
  groupMemoriesByKind,
  selectOverviewMemories,
} from "./memory-model";

const mk = (overrides: Partial<CaptainMemory>): CaptainMemory => ({
  id: "m-1",
  workspaceId: "ws-1",
  captainId: "cap-1",
  kind: "fact",
  text: "Sample memory",
  source: "person",
  authorName: "Alice",
  pinned: false,
  archived: false,
  createdAt: "2026-12-18T10:00:00Z",
  updatedAt: "2026-12-18T10:00:00Z",
  ...overrides,
});

describe("memory-model", () => {
  test("selectOverviewMemories returns up to 3 active entries, pinned first then newest", () => {
    const entries: CaptainMemory[] = [
      mk({ id: "a", text: "old unpinned", updatedAt: "2026-12-10T00:00:00Z" }),
      mk({ id: "b", text: "archived pinned", pinned: true, archived: true, updatedAt: "2026-12-20T00:00:00Z" }),
      mk({ id: "c", text: "pinned older", pinned: true, updatedAt: "2026-12-11T00:00:00Z" }),
      mk({ id: "d", text: "newest unpinned", updatedAt: "2026-12-20T00:00:00Z" }),
      mk({ id: "e", text: "second newest", updatedAt: "2026-12-19T00:00:00Z" }),
      mk({ id: "f", text: "third newest", updatedAt: "2026-12-18T00:00:00Z" }),
    ];
    const top = selectOverviewMemories(entries, 3);
    expect(top.map((e) => e.id)).toEqual(["c", "d", "e"]);
  });

  test("groupMemoriesByKind orders kinds canonically, omits empty kinds, and puts pinned first", () => {
    const entries: CaptainMemory[] = [
      mk({ id: "1", kind: "fact", text: "fact a", updatedAt: "2026-12-20T00:00:00Z" }),
      mk({ id: "2", kind: "decision", text: "dec unpinned", updatedAt: "2026-12-20T00:00:00Z" }),
      mk({ id: "3", kind: "decision", text: "dec pinned", pinned: true, updatedAt: "2026-12-10T00:00:00Z" }),
      mk({ id: "4", kind: "preference", text: "pref a" }),
    ];
    const groups = groupMemoriesByKind(entries);
    expect(groups.map((g) => g.kind)).toEqual(["decision", "preference", "fact"]);
    expect(groups[0]!.entries.map((e) => e.id)).toEqual(["3", "2"]);
  });

  test("filterMemories searches text, detail, author, and kind label", () => {
    const entries: CaptainMemory[] = [
      mk({ id: "1", kind: "decision", text: "Use Postgres", detail: "Survives cloud reclaim", authorName: "TH-74" }),
      mk({ id: "2", kind: "preference", text: "Restrained UI", authorName: "Alice" }),
    ];
    expect(filterMemories(entries, "reclaim").map((e) => e.id)).toEqual(["1"]);
    expect(filterMemories(entries, "alice").map((e) => e.id)).toEqual(["2"]);
    expect(filterMemories(entries, "decision").map((e) => e.id)).toEqual(["1"]);
    expect(filterMemories(entries, "nonexistent")).toEqual([]);
  });

  test("formatMemoryAuthor distinguishes person, agent, and import", () => {
    expect(formatMemoryAuthor(mk({ source: "person", authorName: "Alice" }))).toBe("Alice");
    expect(formatMemoryAuthor(mk({ source: "agent", authorName: "TH-2711" }))).toBe("TH-2711 · agent");
    expect(formatMemoryAuthor(mk({ source: "import", authorName: "MEMORY.md" }))).toBe("Imported");
  });
});
