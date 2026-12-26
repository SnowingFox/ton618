import { describe, expect, test } from "bun:test";
import type { ProjectLocalWork } from "@ton618/core";
import { hasDeviceFolder, localWorkView } from "./local-work-model";

const mac: ProjectLocalWork = { deviceId: "d1", deviceName: "Studio Mac", online: true, mode: "git", branch: "feature" };

describe("localWorkView (TON-372)", () => {
  test("names what comes along and what stays on the device", () => {
    expect(localWorkView({ ...mac, changes: { files: 3, commits: 1, bytes: 9, secrets: 1, skipped: ["a.bin", "b.bin"] } })).toEqual({
      title: "Bring local work from Studio Mac",
      detail: "feature · 1 unpushed commit · 3 changed files",
      stays: "Stays there: ignored files, 1 secret file, 2 large files",
      canBring: true,
    });
    expect(localWorkView({ ...mac, changes: { files: 1, bytes: 9 } })).toMatchObject({ detail: "feature · 1 changed file", stays: "Stays there: ignored files" });
  });

  test("a folder without a Git address is copied as a whole", () => {
    expect(localWorkView({ ...mac, mode: "folder" })).toEqual({ title: "Copy the folder from Studio Mac", detail: "Everything but ignored files, files with secret names and very large files", canBring: true });
  });

  test("says why there is nothing to bring", () => {
    for (const mode of ["git", "folder"] as const) {
      expect(localWorkView({ ...mac, mode, needsUpdate: true, refused: "Update the ton618 app on it" })).toEqual({
        title: "ton618 on Studio Mac needs an update",
        detail: "Update the ton618 app on it",
        canBring: false,
        locked: true,
      });
    }
    expect(localWorkView({ ...mac, online: false })).toMatchObject({ title: "Studio Mac is offline", canBring: false });
    expect(localWorkView({ ...mac, refused: "a merge, rebase or similar isn't finished there" })).toEqual({
      title: "Local work on Studio Mac can't come along",
      detail: "a merge, rebase or similar isn't finished there",
      canBring: false,
    });
    expect(localWorkView({ ...mac, empty: true, changes: { files: 0, bytes: 0 } })).toEqual({ title: "No unpushed work on Studio Mac", canBring: false });
    // Only a secret file is there: it never comes along, so that is said.
    expect(localWorkView({ ...mac, empty: true, changes: { files: 0, bytes: 0, secrets: 1 } })?.detail).toBe("1 secret file would stay there");
  });

  test("a device that couldn't count its changes can still bring them", () => {
    expect(localWorkView(mac)).toMatchObject({ canBring: true, detail: "The changes couldn't be counted" });
  });

  test("offers nothing without a folder this person may read, and says when the check failed", () => {
    expect(localWorkView({ online: false })).toBeNull();
    expect(localWorkView(undefined)).toBeNull();
    expect(localWorkView(undefined, true)).toEqual({ title: "Couldn't check for local work", canBring: false });
    expect(hasDeviceFolder({ cwd: "/Users/a/web", targetId: "d1" })).toBe(true);
    expect(hasDeviceFolder({ cwd: "", targetId: "d1" })).toBe(false);
    expect(hasDeviceFolder(null)).toBe(false);
  });
});
