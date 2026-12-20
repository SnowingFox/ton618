import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { TurnAttachment } from "@ton618/core";
import {
  SavedToDriveChip,
  collectSavedDrivePaths,
} from "./saved-to-drive-chip";

describe("SavedToDriveChip", () => {
  test("collectSavedDrivePaths deduplicates and preserves order", () => {
    const atts: TurnAttachment[] = [
      { id: "1", kind: "image", name: "a.png", drivePath: "owner/2026-12-20/a.png" },
      { id: "2", kind: "image", name: "a-dup.png", drivePath: "owner/2026-12-20/a.png" },
      { id: "3", kind: "file", name: "spec.pdf", drivePath: "owner/2026-12-20/spec.pdf" },
      { id: "4", kind: "mention", name: "main.go", path: "main.go" },
    ];
    expect(collectSavedDrivePaths(atts)).toEqual([
      "owner/2026-12-20/a.png",
      "owner/2026-12-20/spec.pdf",
    ]);
  });

  test("renders nothing when no attachment has a drivePath", () => {
    const html = renderToStaticMarkup(
      React.createElement(SavedToDriveChip, {
        attachments: [{ id: "1", kind: "image", name: "a.png" }],
      }),
    );
    expect(html).toBe("");
  });

  test("renders quiet Saved to Drive chip for single saved attachment", () => {
    const html = renderToStaticMarkup(
      React.createElement(SavedToDriveChip, {
        attachments: [
          { id: "1", kind: "image", name: "shot.png", drivePath: "owner/2026-12-20/shot.png" },
        ],
        onOpenDrivePath: () => {},
      }),
    );
    expect(html).toContain('data-slot="saved-to-drive-chip"');
    expect(html).toContain("Saved to Drive");
    expect(html).toContain("owner/2026-12-20/shot.png");
    expect(html).toContain("<button");
  });

  test("renders count when multiple distinct attachments were saved", () => {
    const html = renderToStaticMarkup(
      React.createElement(SavedToDriveChip, {
        attachments: [
          { id: "1", kind: "image", name: "a.png", drivePath: "owner/2026-12-20/a.png" },
          { id: "2", kind: "file", name: "b.pdf", drivePath: "owner/2026-12-20/b.pdf" },
        ],
        onOpenDrivePath: () => {},
      }),
    );
    expect(html).toContain("Saved 2 to Drive");
  });
});
