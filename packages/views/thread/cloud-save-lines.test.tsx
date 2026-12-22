import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { CloudSandbox } from "@ton618/core";
import { cloudStateMeta, runtimeSwitchError } from "../cloud/cloud-model";
import { classifyDesktopError, isFilesRestoringError } from "../workspace-panel/desktop-tab-model";
import { SandboxIdleLine } from "./cloud-transcript-lines";

const paused = {
  display: "paused",
  state: "paused",
  expiresAt: new Date(2026, 11, 29, 14, 2).toISOString(),
} as CloudSandbox;

const text = (sandbox: Partial<CloudSandbox>, action = { onRun: () => undefined }) =>
  renderToStaticMarkup(<SandboxIdleLine sandbox={sandbox as CloudSandbox} action={action} />)
    .replace(/<[^>]+>/g, " ")
    .replace(/&#x27;/g, "'")
    .replace(/\s+/g, " ");

describe("cloud work that was not saved (TON-362)", () => {
  test("a paused sandbox with unsaved files says why, until when, and how to get them", () => {
    const out = text({ ...paused, unsaved: true, saveError: "the sandbox doesn't answer" });
    expect(out).toContain("Files in the sandbox aren't saved");
    expect(out).toContain("the sandbox doesn't answer");
    expect(out).toContain("until Dec 29, 14:02");
    expect(out).toContain("Wake it to get them");
  });

  test("the notice stays after opening the thread woke the sandbox", () => {
    const out = text({ display: "running", state: "running", saveState: "failed", saveError: "1 file over 25 MB can't be saved: a.bin", keptUntil: paused.expiresAt });
    expect(out).toContain("Files in the sandbox aren't saved");
    expect(out).toContain("keeps them until Dec 29, 14:02");
    expect(out).not.toContain("Wake it");
  });

  test("an ended one never claims the files can still be fetched", () => {
    const out = text({ display: "ended", state: "killed", unsaved: true, saveState: "failed", saveError: "no answer" });
    expect(out).toContain("Files in the ended sandbox were not saved");
    // Its provider lost it: nobody tried to save, so nothing claims a failure.
    expect(text({ display: "ended", state: "killed", unsaved: true })).toContain("ended before its last changes were saved");
    expect(out).not.toContain("Wake");
    expect(out).not.toContain("keeps them until");
  });

  test("a saved paused sandbox stays quiet and says when it expires", () => {
    const out = text(paused);
    expect(out).toContain("Sandbox paused");
    expect(out).toContain("kept until Dec 29, 14:02");
    expect(out).not.toContain("aren't saved");
  });

  test("a failed restore is an error with a retry, not an idle sandbox", () => {
    const out = text({ display: "running", state: "running", filesState: "failed", filesError: "Couldn't unpack folder in sandbox" });
    expect(out).toContain("Couldn't restore files in the sandbox");
    expect(out).toContain("Try again");
  });

  test("the footer says Restoring files until they are there", () => {
    const running = { display: "running", busy: false } as CloudSandbox;
    expect(cloudStateMeta({ ...running, filesState: "restoring" }).label).toBe("Restoring files");
    expect(cloudStateMeta({ ...running, filesState: "ready" }).label).toBe("Idle");
  });

  test("a refused move and the desktop's wait keep the server's reason", () => {
    const err = { status: 409, code: "cloud_work_not_saved", message: "Couldn't save the sandbox's files: no answer." };
    expect(runtimeSwitchError(err)).toEqual({ quiet: true, message: err.message });
    expect(isFilesRestoringError({ status: 409, code: "files_restoring" })).toBe(true);
    expect(classifyDesktopError({ status: 409, code: "files_not_restored", message: "Couldn't unpack folder" })).toEqual({
      title: "Couldn't restore files",
      detail: "Couldn't unpack folder",
      canRetry: true,
    });
  });
});
