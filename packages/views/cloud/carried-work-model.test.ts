import { describe, expect, test } from "bun:test";
import type { ThreadCloudChanges } from "@ton618/core";
import { carriedWorkLine, leavingCloud, moveToDeviceText, returnsAsFolder } from "./carried-work-model";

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
    expect(moveToDeviceText(work, false)).toBe("The next message runs on the device you pick. If you pick Studio Mac, the work can go back into its original folder: when nothing changed there, no other thread uses it and everything was saved. Otherwise it goes into a new worktree on that device.");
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
    expect(leavingCloud(true, empty, false)).toBe("stays");
    expect(leavingCloud(true, work, false)).toBe("allowed");
    // Not known is not a yes: the server would refuse, so nothing can be picked before it said something.
    expect(leavingCloud(true, undefined, false)).toBe("pending");
    expect(leavingCloud(true, undefined, true)).toBe("unknown");
    expect(leavingCloud(false, undefined, false)).toBe("allowed");
    // An earlier yes is out of date when the newest read failed. "Without code" is asked again when the code comes.
    expect(leavingCloud(true, work, true)).toBe("unknown");
    expect(leavingCloud(true, empty, true)).toBe("stays");
    expect(moveToDeviceText(empty, true)).toContain("stays in the cloud");
  });

  test("a thread keeps its own way back when its project changes", () => {
    expect(returnsAsFolder(work, { repoUrl: "" })).toBe(false);
    expect(returnsAsFolder({ ...work, mode: "folder" }, { repoUrl: "https://github.com/acme/web.git" })).toBe(true);
    expect(returnsAsFolder(undefined, { repoUrl: "" })).toBe(true);
    expect(returnsAsFolder({ ...work, mode: "" }, { repoUrl: "https://github.com/acme/web.git" })).toBe(false);
  });
});
