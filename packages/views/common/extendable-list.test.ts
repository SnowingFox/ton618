import { describe, expect, test } from "bun:test";
import { extendableList, type ListEntry } from "./extendable-list";

type Entry = ListEntry & { text?: string };
const ids = (list: { all(): readonly Entry[] }) => list.all().map((entry) => entry.text ?? entry.id).join(" ");
const list = () => extendableList<Entry>([{ id: "a", order: 10 }, { id: "b", order: 20 }, { id: "c", order: 30 }]);

describe("a list that can be extended", () => {
  test("an entry goes to its place, without one to the end; the same place is the order of adding", () => {
    const l = list();
    l.add({ id: "last" });
    l.add({ id: "between", order: 15 });
    l.add({ id: "after b", order: 20 });
    l.add({ id: "very last" });
    expect(ids(l)).toBe("a between b after b c last very last");
    expect(l.find("between")?.order).toBe(15);
    expect(l.find("d")).toBeUndefined();
  });

  test("an entry takes the place of another one, by name or with the same id", () => {
    const l = list();
    l.add({ id: "x", replaces: "b" });
    expect(ids(l)).toBe("a x c");
    l.add({ id: "x", text: "newer x" });
    expect(ids(l)).toBe("a newer x c");
    expect(l.replacedBy("x").map((entry) => entry.id)).toEqual(["x", "b"]);
    l.add({ id: "x", text: "moved x", order: 40 });
    expect(ids(l)).toBe("a c moved x");
    expect(l.replacedBy("a")).toEqual([]);
  });

  test("replacing one that isn't there adds it, and both that it stands for go", () => {
    const l = list();
    l.add({ id: "y", replaces: "nobody" });
    expect(ids(l)).toBe("a b c y");
    l.add({ id: "y", replaces: "a" });
    expect(ids(l)).toBe("y b c");
  });

  test("one that moves to the place of another stands behind it", () => {
    const l = list();
    l.add({ id: "x", replaces: "a", order: 20 });
    expect(ids(l)).toBe("b x c");
  });

  test("the way back takes out only that entry, and brings back what it replaced", () => {
    const l = list();
    const undoX = l.add({ id: "x", replaces: "a" });
    const undoY = l.add({ id: "y" });
    undoX();
    expect(ids(l)).toBe("a b c y");
    expect(l.replacedBy("a")).toEqual([]);
    undoX();
    undoY();
    expect(ids(l)).toBe("a b c");
  });

  test("the way back of one of two that follow each other", () => {
    const l = list();
    const undoX = l.add({ id: "x", replaces: "b" });
    const undoY = l.add({ id: "y", replaces: "x" });
    expect(l.replacedBy("y").map((entry) => entry.id)).toEqual(["x", "b"]);
    undoY();
    expect(ids(l)).toBe("a x c");
    undoX();
    expect(ids(l)).toBe("a b c");
  });

  test("without a hidden entry, what it replaced is back in its place", () => {
    const l = list();
    l.add({ id: "x", replaces: "b" });
    l.add({ id: "y", replaces: "x" });
    const without = (...hidden: string[]) => l.without((entry) => hidden.includes(entry.id));
    expect(ids(without())).toBe("a y c");
    expect(ids(without("y"))).toBe("a x c");
    expect(without("y").replacedBy("x").map((entry) => entry.id)).toEqual(["b"]);
    expect(ids(without("y", "x"))).toBe("a b c");
    expect(without("y", "x").find("x")).toBeUndefined();
    expect(ids(without("a", "b"))).toBe("y c"); // b was replaced, so it has no say
    expect(ids(l)).toBe("a y c");
  });

  test("a hidden entry with the id of the one it replaces", () => {
    const l = list();
    const newer = { id: "b", text: "newer b" };
    l.add(newer);
    expect(ids(l.without((entry) => entry === newer))).toBe("a b c");
  });
});
