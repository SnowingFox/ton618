import { describe, expect, test } from "bun:test";
import {
  BTW_FRESH_ANSWER_MS,
  getBtwPillState,
  isBtwEntryExpanded,
  type BtwEntry,
} from "./btw-model";

const now = Date.parse("2026-12-10T12:00:00.000Z");

function entry(id: string, status: BtwEntry["status"], ageMs = 0): BtwEntry {
  return {
    id,
    question: `q-${id}`,
    answer: status === "done" ? `a-${id}` : undefined,
    status,
    createdAt: new Date(now - ageMs).toISOString(),
  };
}

describe("getBtwPillState", () => {
  test("shows while a question is pending", () => {
    const state = getBtwPillState([entry("a", "pending")], new Set(), now);
    expect(state).toEqual({ pending: 1, unseen: 0, visible: true });
  });

  test("a fresh unseen answer keeps the pill until it is opened", () => {
    const entries = [entry("a", "done", 5_000)];
    expect(getBtwPillState(entries, new Set(), now).visible).toBe(true);
    expect(getBtwPillState(entries, new Set(["a"]), now).visible).toBe(false);
  });

  test("old answers (history) never bring the pill back", () => {
    const entries = [entry("a", "done", BTW_FRESH_ANSWER_MS + 1)];
    expect(getBtwPillState(entries, new Set(), now).visible).toBe(false);
  });

  test("failures stay until seen", () => {
    const entries = [entry("a", "error", BTW_FRESH_ANSWER_MS * 10)];
    expect(getBtwPillState(entries, new Set(), now).unseen).toBe(1);
    expect(getBtwPillState(entries, new Set(["a"]), now).visible).toBe(false);
  });
});

describe("isBtwEntryExpanded", () => {
  const none = new Map<string, boolean>();

  test("the newest question stays open and older ones fold", () => {
    expect(isBtwEntryExpanded(entry("new", "done"), none, "new")).toBe(true);
    expect(isBtwEntryExpanded(entry("old", "done"), none, "new")).toBe(false);
    expect(isBtwEntryExpanded(entry("err", "error"), none, "new")).toBe(false);
  });

  test("a question still being answered stays open", () => {
    expect(isBtwEntryExpanded(entry("p", "pending"), none, "new")).toBe(true);
  });

  test("a tap wins over the default", () => {
    expect(isBtwEntryExpanded(entry("new", "done"), new Map([["new", false]]), "new")).toBe(false);
    expect(isBtwEntryExpanded(entry("old", "done"), new Map([["old", true]]), "new")).toBe(true);
  });
});
