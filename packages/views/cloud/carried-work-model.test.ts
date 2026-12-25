import { describe, expect, test } from "bun:test";
import type { ThreadCloudChanges } from "@ton618/core";
import { carriedWorkLine, moveToDeviceText, staysInCloud } from "./carried-work-model";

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
    expect(moveToDeviceText(work, false)).toBe("The next message runs on the device you pick. The work goes into a new worktree there. Your folder on Studio Mac stays as it is.");
    expect(moveToDeviceText({ ...work, carried: false }, false)).toContain("Uncommitted work is saved");
    expect(moveToDeviceText(undefined, true)).toContain(".cloud files");
  });

  test("after a failed save nothing is promised", () => {
    for (const folder of [false, true]) {
      const text = moveToDeviceText({ ...work, notSaved: "it couldn't be packed" }, folder);
      expect(text).toContain("The last save failed: it couldn't be packed.");
      expect(text).toContain("nothing goes to the device you pick, and the sandbox is kept");
    }
  });

  test("a thread without its project's code stays in the cloud", () => {
    const empty: ThreadCloudChanges = { threadId: "t", mode: "empty", hasChanges: false, downloadable: false };
    expect(staysInCloud(empty)).toBe(true);
    expect(staysInCloud(work)).toBe(false);
    expect(moveToDeviceText(empty, true)).toContain("stays in the cloud");
  });
});
