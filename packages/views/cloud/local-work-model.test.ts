import { describe, expect, test } from "bun:test";
import type { ProjectLocalWork } from "@ton618/core";
import { hasDeviceFolder, localWorkView } from "./local-work-model";

const mac: ProjectLocalWork = { deviceId: "d1", deviceName: "Studio Mac", online: true, mode: "git", branch: "feature" };

describe("localWorkView (TON-372, TON-533)", () => {
  test("names what comes along and what stays on the device", () => {
    expect(localWorkView({ ...mac, changes: { files: 3, commits: 1, bytes: 9, secrets: 1, skipped: ["a.bin", "b.bin"] } })).toEqual({
      count: 4,
      device: "Studio Mac",
      comes: "feature · 1 unpushed commit · 3 changed files",
      stays: "Ignored files, 1 secret file, 2 large files",
    });
    expect(localWorkView({ ...mac, changes: { files: 1, bytes: 9 } })).toMatchObject({ comes: "feature · 1 changed file", stays: "Ignored files" });
  });

  test("a folder without a Git address is copied as a whole", () => {
    expect(localWorkView({ ...mac, mode: "folder" })).toEqual({ device: "Studio Mac", comes: "The whole folder", stays: "Ignored files, files with secret names, very large files" });
  });

  test("a device that couldn't count its changes can still bring them", () => {
    expect(localWorkView(mac)?.comes).toBe("Changes that couldn't be counted");
    expect(localWorkView(mac)?.count).toBeUndefined();
  });

  test("offers nothing at all when nothing can come along, whatever the reason", () => {
    expect(localWorkView(undefined)).toBeNull();
    expect(localWorkView({ online: false })).toBeNull(); // no folder this person may read
    for (const mode of ["git", "folder"] as const) {
      expect(localWorkView({ ...mac, mode, online: false })).toBeNull();
      expect(localWorkView({ ...mac, mode, needsUpdate: true, refused: "Update the ton618 app on it" })).toBeNull();
      expect(localWorkView({ ...mac, mode, refused: "a merge, rebase or similar isn't finished there" })).toBeNull();
    }
    expect(localWorkView({ ...mac, empty: true, changes: { files: 0, bytes: 0, secrets: 1 } })).toBeNull();
  });

  test("only a project with a folder on a device is asked about", () => {
    expect(hasDeviceFolder({ cwd: "/Users/a/web", targetId: "d1" })).toBe(true);
    expect(hasDeviceFolder({ cwd: "", targetId: "d1" })).toBe(false);
    expect(hasDeviceFolder(null)).toBe(false);
  });
});
