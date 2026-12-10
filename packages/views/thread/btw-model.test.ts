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

  test("answers start collapsed, including history", () => {
    expect(isBtwEntryExpanded(entry("a", "done"), none, new Set())).toBe(false);
  });

  test("the question just asked opens once its answer lands", () => {
    const justAsked = new Set(["a"]);
    expect(isBtwEntryExpanded(entry("a", "pending"), none, justAsked)).toBe(false);
    expect(isBtwEntryExpanded(entry("a", "done"), none, justAsked)).toBe(true);
    expect(isBtwEntryExpanded(entry("b", "done"), none, justAsked)).toBe(false);
  });

  test("the user's toggle wins", () => {
    const justAsked = new Set(["a"]);
    expect(isBtwEntryExpanded(entry("a", "done"), new Map([["a", false]]), justAsked)).toBe(false);
    expect(isBtwEntryExpanded(entry("b", "done"), new Map([["b", true]]), new Set())).toBe(true);
  });
});
