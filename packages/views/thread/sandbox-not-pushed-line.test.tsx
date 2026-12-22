import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, type CloudSandbox, type PlatformAdapter } from "@ton618/core";
import { endSandboxWarning, endSeen } from "../cloud/end-sandbox-warning";
import { CloudStartFailedLine, SandboxIdleLine } from "./cloud-transcript-lines";
import { idleSandboxOf } from "./sandbox-not-pushed-line";

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined } as PlatformAdapter;
const plain = (node: React.ReactElement) =>
  renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      {node}
    </CoreProvider>,
  )
    .replace(/<[^>]+>/g, " ")
    .replace(/&#x27;/g, "'")
    .replace(/\s+/g, " ")
    .trim();
const text = (sandbox: Partial<CloudSandbox>) => plain(<SandboxIdleLine sandbox={sandbox as CloudSandbox} />);

const DATE = new Date(2096, 11, 29, 14, 2).toISOString();
const KEPT: Partial<CloudSandbox> = {
  state: "paused",
  display: "paused",
  used: true,
  stateReason: "not_pushed",
  error: "Not pushed: commits on this branch contain .env, deploy/id_rsa",
  keepUntil: DATE,
};

describe("a sandbox with the only copy of the work (TON-377, TON-362)", () => {
  test("names the files and says until when the work is kept", () => {
    expect(text(KEPT)).toBe(
      "Work in the sandbox isn't pushed Commits on this branch contain .env, deploy/id_rsa. The sandbox is paused and keeps the work until Dec 29, 14:02. The next message in Cloud wakes it.",
    );
  });
  test("shows the same date while the sandbox runs", () => {
    const line = text({ ...KEPT, state: "running", display: "running" });
    expect(line).toContain(".env, deploy/id_rsa");
    expect(line).toContain("are deleted on Dec 29, 14:02, unless all of it is pushed before");
    expect(line).toContain("Take the file out of the commits");
  });
  test("a save that failed for another reason says that, without advice about files", () => {
    const failed = { ...KEPT, error: "Not saved: the sandbox's agent is not connected" };
    expect(text(failed)).toStartWith("Work in the sandbox isn't saved The sandbox's agent is not connected. ");
    expect(text({ ...failed, state: "running", display: "running" })).not.toContain("Take the file out");
  });
  test("a viewer who may not see the reason still sees the date", () => {
    expect(text({ ...KEPT, error: undefined })).toBe(
      "Work in the sandbox isn't pushed The sandbox is paused and keeps the work until Dec 29, 14:02. The next message in Cloud wakes it.",
    );
  });
});

describe("after its date", () => {
  const passed = new Date(2026, 0, 1).toISOString();
  test("work that is not saved is still kept, and the line says what to do", () => {
    const line = text({ ...KEPT, keepUntil: passed });
    expect(line).toContain("contain .env, deploy/id_rsa. It is kept past its date, but no new turn can start in it. End it");
    expect(line).not.toContain("wakes it");
  });
  test("so is work whose last save has no result yet", () => {
    expect(text({ state: "paused", display: "paused", used: true, keepUntil: passed })).toStartWith("Work in the sandbox may not be saved · it is kept past its date");
    expect(text({ state: "killed", display: "ended", used: true, keepUntil: passed })).toStartWith("Sandbox ended");
  });
});

describe("the idle line", () => {
  test("a paused sandbox shows its date", () => {
    expect(text({ state: "paused", display: "paused", used: true, keepUntil: DATE })).toBe(
      "Sandbox paused · resumes on next message · kept until Dec 29, 14:02",
    );
    expect(text({ state: "paused", display: "paused" })).toBe("Sandbox paused · resumes on next message");
  });
  test("a used sandbox whose service is down is waited for, an unused one is replaced", () => {
    const down: Partial<CloudSandbox> = { state: "paused", display: "unavailable", unavailable: true };
    expect(text({ ...down, used: true, keepUntil: DATE })).toBe(
      "Sandbox unavailable · its service doesn't answer, the work in it is kept until Dec 29, 14:02",
    );
    expect(text(down)).toBe("Sandbox unavailable · next message starts a fresh one");
  });
  test("one that can't be paused says until when it runs on", () => {
    const running: Partial<CloudSandbox> = { state: "running", display: "running", used: true };
    expect(text({ ...running, keepUntil: DATE, pauseError: "too many paused" })).toBe(
      "Sandbox can't be paused now · it runs on and is deleted on Dec 29, 14:02",
    );
    expect(text(running)).toBe("");
  });
  test("an ended sandbox reads as before", () => {
    expect(text({ ...KEPT, state: "killed", display: "ended" })).toStartWith("Sandbox ended");
  });
  test("a lost sandbox says what is gone", () => {
    const lost: Partial<CloudSandbox> = { state: "killed", display: "ended", used: true, workLost: true, endReason: "lost" };
    expect(text({ ...lost, savedAt: DATE })).toBe(
      "The sandbox was lost Its work was last saved on Dec 29, 14:02. Everything that wasn't saved then is gone. The next message runs in a fresh one.",
    );
    expect(text(lost)).toContain("Its work was never saved and is gone.");
  });
  test("a lost sandbox stays in view until something runs in the next one", () => {
    const sb = (id: string, over: Partial<CloudSandbox>) => ({ id, state: "running", ...over }) as CloudSandbox;
    const lost = sb("lost", { state: "killed", used: true, workLost: true });
    const refused = sb("refused", { state: "failed" });
    const fresh = sb("fresh", {});
    expect(idleSandboxOf(null, [lost])?.id).toBe("lost");
    expect(idleSandboxOf(null, [refused, lost])?.id).toBe("lost");
    expect(idleSandboxOf(fresh, [fresh, lost])?.id).toBe("lost");
    expect(idleSandboxOf({ ...fresh, used: true }, [fresh, lost])?.id).toBe("fresh");
    const ended = sb("ended", { state: "killed", used: true });
    expect(idleSandboxOf(fresh, [fresh, ended, lost])?.id).toBe("fresh");
    expect(idleSandboxOf(null, [ended, lost])?.id).toBe("ended");
    expect(idleSandboxOf(null, [])).toBeNull();
  });
});

test("a full cloud says so", () => {
  expect(plain(<CloudStartFailedLine code="cloud_full" message="Cloud has no room for this sandbox right now. Try again later" onRetry={() => {}} />)).toContain("no room for this sandbox");
});

test("too many kept sandboxes: the server's sentence is shown whole", () => {
  const message = "100 sandboxes keep unsaved work. End one to start a new one";
  expect(plain(<CloudStartFailedLine code="kept_limit_reached" message={message} onRetry={() => {}} />)).toContain(message);
});

describe("the End confirmation", () => {
  const running: Partial<CloudSandbox> = { state: "running", used: true };
  const warning = (sb: Partial<CloudSandbox>) => endSandboxWarning(sb as CloudSandbox);
  test("a running one is pushed first", () => {
    expect(warning(running)).toContain("pushed first");
    expect(warning({ ...running, busy: true })).toStartWith("The running turn stops.");
  });
  test("a paused one, or one whose save failed, goes with its work", () => {
    for (const sb of [{ ...running, state: "paused" as const }, { ...running, stateReason: "not_pushed" }]) {
      expect(warning(sb)).toStartWith("It is deleted with all work in it that isn't pushed.");
    }
  });
  test("the decision carries the disk, the use and what the person was told", () => {
    const sb = { ...running, providerRef: "i1", useCount: 4 } as CloudSandbox;
    expect(endSeen(sb)).toEqual({ ref: "i1", use: 4, noSave: false });
    expect(endSeen({ ...sb, state: "paused" })).toEqual({ ref: "i1", use: 4, noSave: true });
    expect(endSeen({ ...sb, stateReason: "not_pushed" }).noSave).toBe(true);
  });
  test("one that nobody used has nothing to lose", () => {
    expect(warning({ state: "running" })).toStartWith("Nothing ran in it yet.");
  });
});
