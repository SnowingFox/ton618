import { describe, expect, test } from "bun:test";
import type { DriveEntry } from "@ton618/core";
import {
  classifyDriveEntry,
  driveEntryDisplayName,
  driveMarkdownSnippet,
  driveParentPath,
  driveQuotaRatio,
  formatDriveBytes,
  formatDriveFooterSummary,
  isOwnerUploadsEntry,
  partitionOverviewDrive,
  shouldShowDriveQuotaBar,
  withOwnerUploadsFolder,
} from "./drive-model";

function makeEntry(overrides: Partial<DriveEntry>): DriveEntry {
  return {
    id: "drv-1",
    workspaceId: "ws-1",
    scope: "captain",
    captainId: "cap-1",
    path: "renders/home.png",
    parentPath: "renders",
    name: "home.png",
    kind: "file",
    sizeBytes: 1024,
    mimeType: "image/png",
    version: 1,
    createdAt: "2026-12-19T10:00:00Z",
    updatedAt: "2026-12-19T10:00:00Z",
    ...overrides,
  };
}

describe("drive-model", () => {
  test("classifyDriveEntry distinguishes folders, images, markdown, pdf, text, binary", () => {
    expect(classifyDriveEntry(makeEntry({ kind: "folder", name: "renders", mimeType: "" }))).toBe("folder");
    expect(classifyDriveEntry(makeEntry({ name: "hero.webp", mimeType: "image/webp" }))).toBe("image");
    expect(classifyDriveEntry(makeEntry({ name: "audit.md", mimeType: "text/markdown" }))).toBe("markdown");
    expect(classifyDriveEntry(makeEntry({ name: "deck.pdf", mimeType: "application/pdf" }))).toBe("pdf");
    expect(classifyDriveEntry(makeEntry({ name: "metrics.json", mimeType: "application/json" }))).toBe("text");
    expect(classifyDriveEntry(makeEntry({ name: "archive.zip", mimeType: "application/zip" }))).toBe("binary");
  });

  test("formatDriveBytes formats sizes cleanly", () => {
    expect(formatDriveBytes(0)).toBe("0 B");
    expect(formatDriveBytes(512)).toBe("512 B");
    expect(formatDriveBytes(1536)).toBe("1.5 KB");
    expect(formatDriveBytes(10 * 1024 * 1024)).toBe("10 MB");
    expect(formatDriveBytes(10 * 1024 * 1024 * 1024)).toBe("10 GB");
  });

  test("driveParentPath", () => {
    expect(driveParentPath("renders/round3/home.png")).toBe("renders/round3");
    expect(driveParentPath("readme.md")).toBe("");
  });

  test("driveQuotaRatio clamps cleanly", () => {
    expect(driveQuotaRatio(0, 100)).toBe(0);
    expect(driveQuotaRatio(25, 100)).toBe(0.25);
    expect(driveQuotaRatio(200, 100)).toBe(1);
    expect(driveQuotaRatio(50, 0)).toBe(0);
  });

  test("driveMarkdownSnippet", () => {
    const img = makeEntry({ name: "home.png", mimeType: "image/png" });
    const md = makeEntry({ name: "report.md", mimeType: "text/markdown" });
    expect(driveMarkdownSnippet(img, "/api/drive/c/files/home.png")).toBe("![home.png](/api/drive/c/files/home.png)");
    expect(driveMarkdownSnippet(md, "/api/drive/c/files/report.md")).toBe("[report.md](/api/drive/c/files/report.md)");
  });

  test("partitionOverviewDrive selects up to 4 image thumbnails and 3 recent rows by default", () => {
    const items = [
      makeEntry({ id: "1", name: "a.png", path: "a.png", mimeType: "image/png" }),
      makeEntry({ id: "2", name: "b.md", path: "b.md", mimeType: "text/markdown" }),
      makeEntry({ id: "3", name: "c.webp", path: "c.webp", mimeType: "image/webp" }),
      makeEntry({ id: "4", name: "d.pdf", path: "d.pdf", mimeType: "application/pdf" }),
      makeEntry({ id: "5", name: "e.png", path: "e.png", mimeType: "image/png" }),
    ];
    const { images, rows } = partitionOverviewDrive(items);
    expect(images.map((i) => i.id)).toEqual(["1", "3", "5"]);
    expect(rows.map((i) => i.id)).toEqual(["1", "2", "3"]);
  });

  test("Drive footer uses one quiet line and shows quota bar strictly above 50%", () => {
    expect(formatDriveFooterSummary(143 * 1024, 2 * 1024 * 1024 * 1024)).toBe("143 KB used · 2 GB limit");
    expect(formatDriveFooterSummary(143 * 1024, 0)).toBe("143 KB used");
    expect(shouldShowDriveQuotaBar(0, 100)).toBe(false);
    expect(shouldShowDriveQuotaBar(50, 100)).toBe(false);
    expect(shouldShowDriveQuotaBar(51, 100)).toBe(true);
    expect(shouldShowDriveQuotaBar(10, 100, 60)).toBe(true);
    expect(shouldShowDriveQuotaBar(100, 0)).toBe(false);
  });

  test("Owner uploads folder label and root placement", () => {
    const renders = makeEntry({ id: "f-renders", kind: "folder", path: "renders", parentPath: "", name: "renders" });
    const withVirtual = withOwnerUploadsFolder([renders], "cap-1");
    expect(withVirtual).toHaveLength(2);
    expect(isOwnerUploadsEntry(withVirtual[0]!)).toBe(true);
    expect(withVirtual[0]!.itemCount).toBe(0);
    expect(driveEntryDisplayName(withVirtual[0]!)).toBe("Owner uploads");
    expect(driveEntryDisplayName(renders)).toBe("renders");

    const realOwner = makeEntry({ id: "f-owner", kind: "folder", path: "owner", parentPath: "", name: "owner" });
    const withReal = withOwnerUploadsFolder([renders, realOwner], "cap-1");
    expect(withReal.map((e) => e.id)).toEqual(["f-owner", "f-renders"]);
    expect(driveEntryDisplayName(withReal[0]!)).toBe("Owner uploads");
  });
});
