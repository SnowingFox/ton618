import { describe, expect, test } from "bun:test";
import { changedCaptainFields } from "./captain-edit-patch";

describe("changedCaptainFields (TON-333 M3)", () => {
  const loaded = { name: "CI Watch", description: "Keep CI green", modelKey: "m1", botConfig: { branchPrefix: "ton618", maxConcurrentCrew: 4 } };

  test("sends only what differs from the loaded form", () => {
    expect(changedCaptainFields(loaded, { ...loaded, description: "New notes" })).toEqual({ description: "New notes" });
    expect(changedCaptainFields(loaded, { ...loaded })).toEqual({});
  });

  test("compares nested settings by value", () => {
    expect(changedCaptainFields(loaded, { ...loaded, botConfig: { branchPrefix: "ton618", maxConcurrentCrew: 4 } })).toEqual({});
    expect(changedCaptainFields(loaded, { ...loaded, botConfig: { branchPrefix: "fix", maxConcurrentCrew: 4 } }))
      .toEqual({ botConfig: { branchPrefix: "fix", maxConcurrentCrew: 4 } });
  });

  test("without a loaded baseline the whole patch goes out", () => {
    expect(changedCaptainFields(null, loaded)).toEqual(loaded);
  });
});
