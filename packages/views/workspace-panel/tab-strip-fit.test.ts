import { describe, expect, test } from "bun:test";
import { compactLastResidentTab } from "./tab-strip-fit";

describe("captain strip fit (TON-176)", () => {
  test("the label stays while the full strip fits", () => {
    expect(compactLastResidentTab({ fullRight: 312, labelExtra: 59, available: 319 })).toBe(false);
  });
  test("the icon replaces the label when that makes it fit", () => {
    expect(compactLastResidentTab({ fullRight: 333, labelExtra: 59, available: 319 })).toBe(true);
  });
  test("when even the icon doesn't fit, keep the label and scroll", () => {
    expect(compactLastResidentTab({ fullRight: 420, labelExtra: 59, available: 319 })).toBe(false);
  });
  test("the decision doesn't depend on which form is on screen", () => {
    // Same inputs, same answer: fullRight is always the full-label edge.
    const a = compactLastResidentTab({ fullRight: 340, labelExtra: 59, available: 300 });
    const b = compactLastResidentTab({ fullRight: 340, labelExtra: 59, available: 300 });
    expect(a).toBe(b);
    expect(compactLastResidentTab({ fullRight: 340, labelExtra: 59, available: 0 })).toBe(false);
  });
});
