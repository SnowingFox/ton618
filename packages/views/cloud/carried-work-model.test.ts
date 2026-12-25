import { describe, expect, test } from "bun:test";
import type { ThreadCloudChanges } from "@ton618/core";
import { carriedWorkLine, moveToDeviceText } from "./carried-work-model";

const work: ThreadCloudChanges = { threadId: "t", mode: "git_overlay", hasChanges: true, downloadable: true, carried: true, savedAt: "2026-12-26T00:00:00Z", sourceDeviceName: "Studio Mac" };
const ago = () => "2m ago";

describe("carried work (TON-372)", () => {
  test("says when it was saved, and first of all when it wasn't", () => {
    expect(carriedWorkLine(work, ago)).toBe("Work saved 2m ago");
    expect(carriedWorkLine({ ...work, notSaved: "an unpushed commit contains a secret file" }, ago)).toBe("Newest work not saved: an unpushed commit contains a secret file");
    expect(carriedWorkLine({ ...work, carried: undefined }, ago)).toBeNull();
    expect(carriedWorkLine(undefined, ago)).toBeNull();
  });

  test("the way back is said before a device is picked", () => {
    expect(moveToDeviceText(work, false)).toContain("the folder it left on Studio Mac, or into a new worktree");
    expect(moveToDeviceText({ ...work, carried: false }, false)).toContain("Uncommitted work is saved");
    expect(moveToDeviceText(undefined, true)).toContain(".cloud files");
  });
});
