import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type CloudSandbox, type PlatformAdapter } from "@ton618/core";
import { EndSandboxWarning, endSandboxWarning, endSeen } from "../cloud/end-sandbox-warning";
import { SandboxIdleLine } from "./cloud-transcript-lines";
import { idleSandboxOf, unsavedWork } from "./sandbox-not-pushed-line";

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
      "Work in the sandbox isn't pushed. Commits on this branch contain .env, deploy/id_rsa. The sandbox is paused and keeps the work at least until Dec 29, 14:02. The next message in Cloud goes on in it and keeps it longer.",
    );
  });
  test("shows the same date while the sandbox runs", () => {
    const line = text({ ...KEPT, state: "running", display: "running" });
    expect(line).toContain(".env, deploy/id_rsa");
    expect(line).toContain("The sandbox keeps the work at least until Dec 29, 14:02.");
    expect(line).toContain("Take the file out of the commits");
  });
  test("a save that failed for another reason says that, without advice about files", () => {
    const failed = { ...KEPT, error: "Not saved: the sandbox's agent is not connected" };
    expect(text(failed)).toStartWith("Work in the sandbox isn't saved. The sandbox's agent is not connected. ");
    expect(text({ ...failed, state: "running", display: "running" })).not.toContain("Take the file out");
  });
  test("a viewer who may not see the reason still sees the date", () => {
    expect(text({ ...KEPT, error: undefined })).toBe(
      "Work in the sandbox isn't pushed. The sandbox is paused and keeps the work at least until Dec 29, 14:02. The next message in Cloud goes on in it and keeps it longer.",
    );
  });
});

describe("work that only its person can push (TON-505)", () => {
  const WAITS: Partial<CloudSandbox> = { ...KEPT, stateReason: "waits_for_person", error: "Work in it isn't pushed. Only you can push to code.example.test", ownerUserId: "ada", threadId: "th" };
  const as = (me: string, sandbox: Partial<CloudSandbox> = WAITS) => {
    const queryClient = createDefaultQueryClient();
    queryClient.setQueryData(queryKeys.auth.whoami(), { userId: me });
    return renderToStaticMarkup(
      <CoreProvider platform={PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
        <SandboxIdleLine sandbox={sandbox as CloudSandbox} />
      </CoreProvider>,
    );
  };
  const words = (html: string) => html.replace(/<[^>]+>/g, " ").replace(/&#x27;/g, "'").replace(/\s+/g, " ").trim();
  test("says what isn't pushed, what is lost from when, and how to keep it, with Save beside it", () => {
    const html = as("ada");
    expect(words(html)).toBe(
      "Work in this sandbox isn't pushed. Only you can push to code.example.test. From Dec 29, 14:02 the sandbox can be deleted, with everything in it that isn't pushed. Send a message or save it to keep the work. Save",
    );
    expect(html).toContain('data-tone="neutral"');
  });
  test("somebody else reads who can keep it, and gets no button", () => {
    const line = words(as("bob", { ...WAITS, error: undefined }));
    expect(line).toStartWith("Work in this sandbox waits for its owner. From Dec 29, 14:02 ");
    expect(line).toEndWith("A message from its owner keeps the work.");
  });
  test("when little room is left it asks not to wait", () => {
    expect(words(as("ada", { ...WAITS, roomRunsOut: true }))).toContain("There is little room left for sandboxes here, so please don't wait long.");
    expect(words(as("ada", { ...WAITS, keepUntil: "2020-01-01T00:00:00Z" }))).toContain("The sandbox can be deleted soon, with everything in it that isn't pushed.");
  });
});

describe("files that ton618 never saves (TH-74's rule)", () => {
  const inDays = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString();
  const LEFT: Partial<CloudSandbox> = { ...KEPT, stateReason: "left_out", error: "Not saved: .env" };
  test("long before the date one quiet line names them", () => {
    expect(text(LEFT)).toBe("Not saved: .env. It stays in this sandbox at least until Dec 29, 14:02.");
    expect(unsavedWork({ ...LEFT, keepUntil: inDays(3.1) } as CloudSandbox)).toBe("quiet");
    expect(text({ ...LEFT, state: "running", display: "running" })).toBe(""); // not again during every turn
  });
  test("near the date, and after it, that is a warning", () => {
    for (const days of [2.9, -4]) expect(unsavedWork({ ...LEFT, keepUntil: inDays(days) } as CloudSandbox)).toBe("warn");
    const line = text({ ...LEFT, keepUntil: inDays(2) });
    expect(line).toStartWith("Files are only in this sandbox. .env can't be saved. The sandbox is paused and keeps them at least until ");
    expect(line).toEndWith("The next message in Cloud goes on in it and keeps it longer.");
  });
  test("a sandbox that has ended warns about nothing", () => {
    expect(unsavedWork({ ...LEFT, state: "killed", keepUntil: inDays(1) } as CloudSandbox)).toBeNull();
  });
});

/** The line, and what its tooltip says. */
const both = (sandbox: Partial<CloudSandbox>) => {
  const line = SandboxIdleLine({ sandbox: sandbox as CloudSandbox, retentionSeconds: 7 * 86_400 })?.props as { children?: string; hint?: string } | undefined;
  return [line?.children, line?.hint];
};

test("an ended sandbox says in its tooltip which pull request has its commits when no branch does (TON-469)", () => {
  const ended: Partial<CloudSandbox> = { state: "killed", display: "ended", used: true, endReason: "request" };
  expect(both(ended)).toEqual(["The sandbox ended", "Your next message starts a fresh one."]);
  expect(both({ ...ended, endReason: "retention" })).toEqual(["The sandbox ended", "It was paused for 7 days. Your next message starts a fresh one."]);
  expect(both({ ...ended, savedPulls: [7] })).toEqual([
    "The sandbox ended",
    "Its commits are kept on GitHub in pull request #7. Your next message starts a fresh one.",
  ]);
  expect(both({ ...ended, savedPulls: [7, 9, 7] })[1]).toContain("kept on GitHub in pull requests #7 and #9.");
});

test("an ended sandbox says until when a copy of its files is kept (TON-362)", () => {
  const ended: Partial<CloudSandbox> = { state: "killed", display: "ended", used: true, endReason: "request" };
  expect(both({ ...ended, copyUntil: DATE })[1]).toBe("A copy of its files is kept until Dec 29, 14:02. Your next message starts a fresh one.");
  expect(both({ ...ended, copyUntil: "2020-01-01T00:00:00Z" })[1]).not.toContain("copy");
});

describe("after its date", () => {
  const passed = new Date(2026, 0, 1).toISOString();
  test("a message still goes on in it, and nothing asks to delete it", () => {
    const warning = text({ ...KEPT, keepUntil: passed });
    expect(warning).toContain("It is still there, but can be deleted soon. The next message in Cloud goes on in it and keeps it longer.");
    expect(text({ state: "paused", display: "paused", used: true, keepUntil: passed })).toBe("This sandbox can be deleted soon. A message keeps it longer.");
    expect(warning).not.toContain("End it");
  });
  test("one whose save has no proof stays until its person ends it", () => {
    expect(text({ state: "paused", display: "paused", used: true, stateReason: "unproven", keepUntil: passed })).toBe(
      "Maybe not everything in this sandbox is saved. It stays until you end it.",
    );
  });
  test("an ended one reads as before", () => {
    expect(text({ state: "killed", display: "ended", used: true, keepUntil: passed })).toStartWith("The sandbox ended");
  });
});

describe("the idle line", () => {
  test("a paused sandbox has a line only in the last three days before its date (TON-535)", () => {
    const paused: Partial<CloudSandbox> = { state: "paused", display: "paused", used: true };
    const inDays = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString();
    for (const keepUntil of [DATE, inDays(3.1), undefined]) expect(text({ ...paused, keepUntil })).toBe("");
    expect(text({ ...paused, keepUntil: inDays(2.9) })).toMatch(/^This sandbox can be deleted from \w{3} \d+, \d\d:\d\d\. A message keeps it longer\.$/);
    // Opening the thread wakes it and moves no date, so the line stays. A turn moves the date.
    expect(text({ ...paused, state: "running", display: "running", keepUntil: inDays(2) })).toStartWith("This sandbox can be deleted from ");
    expect(text({ ...paused, state: "running", display: "running", busy: true, keepUntil: inDays(2) })).toBe("");
    expect(text({ ...paused, used: false, keepUntil: inDays(1) })).toBe(""); // there is nothing in it
  });
  test("a used sandbox whose service is down is waited for, an unused one is replaced", () => {
    const down: Partial<CloudSandbox> = { state: "paused", display: "unavailable", unavailable: true };
    expect(both({ ...down, used: true, keepUntil: DATE })).toEqual(["The sandbox's service doesn't answer", "The work in it is kept at least until Dec 29, 14:02."]);
    expect(both(down)).toEqual(["The sandbox isn't available", "Your next message starts a fresh one."]);
  });
  test("one that can't be paused says until when it runs on", () => {
    const running: Partial<CloudSandbox> = { state: "running", display: "running", used: true };
    expect(both({ ...running, keepUntil: DATE, pauseError: "too many paused" })).toEqual(["The sandbox can't be paused now, so it runs on", "It is kept at least until Dec 29, 14:02."]);
    expect(text(running)).toBe("");
    // Near its date both things matter, so both stand there.
    expect(text({ ...running, keepUntil: new Date(Date.now() + 2 * 86_400_000).toISOString(), pauseError: "too many paused" })).toMatch(
      /^The sandbox can't be paused now, so it runs on\. This sandbox can be deleted from \w{3} \d+, \d\d:\d\d\. A message keeps it longer\.$/,
    );
  });
  test("an ended sandbox reads as before", () => {
    expect(text({ ...KEPT, state: "killed", display: "ended" })).toStartWith("The sandbox ended");
  });
  test("a lost sandbox says what is gone", () => {
    const lost: Partial<CloudSandbox> = { state: "killed", display: "ended", used: true, workLost: true, endReason: "lost" };
    expect(text({ ...lost, savedAt: DATE })).toBe(
      "The sandbox was lost. Its work was last saved on Dec 29, 14:02. Everything that wasn't saved then is gone. The next message runs in a fresh one.",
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

describe("the End confirmation", () => {
  const running = { id: "sbx_1", state: "running", used: true, useCount: 4, savesFirst: true } as CloudSandbox;
  test("one whose work can be saved is saved first", () => {
    expect(endSandboxWarning(running)).toContain("Its work is saved first. If something can't be saved, the sandbox is paused instead");
    expect(endSandboxWarning({ ...running, busy: true })).toStartWith("The running turn stops.");
  });
  test("a paused one is saved first too, and may wake up for it", () => {
    expect(endSandboxWarning({ ...running, state: "paused" })).toBe(
      "Its work is saved first, and it may have to wake up for that. If something can't be saved, it stays paused, and you can decide again.",
    );
    expect(endSandboxWarning({ ...running, state: "paused", savesFirst: undefined })).toStartWith("It is deleted with all work in it that isn't pushed.");
  });
  test("any other goes with its work", () => {
    expect(endSandboxWarning({ ...running, savesFirst: undefined })).toStartWith("It is deleted with all work in it that isn't pushed.");
  });
  test("the decision carries the disk, the use, the failure and what the person was told", () => {
    expect(endSeen(running)).toEqual({ id: "sbx_1", use: 4, failure: 0, noSave: false });
    expect(endSeen({ ...running, savesFirst: undefined, failure: 2 })).toEqual({ id: "sbx_1", use: 4, failure: 2, noSave: true });
  });
  test("a shared one names whose work is in it, and that every turn stops (TON-430)", () => {
    const thread = { id: "th-1", code: "TH-1", title: "Checkout" }, prices = { id: "th-2", code: "TH-2", title: "Prices" };
    const text = (sb: CloudSandbox, from?: string) => renderToStaticMarkup(<EndSandboxWarning sandbox={sb} from={from} />).replace(/<[^>]+>/g, "").replaceAll("&#x27;", "'").replaceAll("&quot;", '"');
    const shared = { ...running, busy: true, thread, sharedWith: [prices] };
    expect(text(shared)).toStartWith('It also holds work of "Prices". Every turn that runs in it stops. Its work is saved first.');
    expect(text(shared, "th-2")).toStartWith('It also holds work of "Checkout". Every turn');
    expect(text({ ...running, thread })).toStartWith("Its work is saved first.");
    expect(text({ ...shared, savesFirst: undefined })).toStartWith('It also holds work of "Prices". Every turn that runs in it stops. It is deleted with all work');
  });
  test("one that nobody used has nothing to lose", () => {
    expect(endSandboxWarning({ id: "sbx_1", state: "running" })).toStartWith("Nothing ran in it yet.");
  });
});
