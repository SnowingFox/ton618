import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  type ChatBlock,
  type PlatformAdapter,
  type TurnRecord,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { setupEnvironmentView } from "./setup-environment-model";
import { ThreadReadOnlyContext } from "./thread-read-only";
import { TurnView } from "./turn-view";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const STUB_NAV: NavigationAdapter = {
  pathname: "/",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

function render(element: React.ReactElement): string {
  return renderToStaticMarkup(
    <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={STUB_NAV}>{element}</NavigationProvider>
    </CoreProvider>,
  );
}

const now = Date.now();
const at = (msAgo: number) => new Date(now - msAgo).toISOString();
const THREAD = { id: "th1", projectId: "p1", targetId: "t1", title: "Fix the checkout flow" };
const MESSAGE = "Run the test suite once it is cloned";

function makeTurn(patch: Partial<TurnRecord>): TurnRecord {
  return {
    id: "turn_1",
    threadId: "th1",
    userMessage: MESSAGE,
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "",
    status: "running",
    startedAt: at(20_000),
    ...patch,
  } as TurnRecord;
}

describe("TurnView with the setup line (TON-88)", () => {
  test("while setting up, the setup line is the turn's status line, below the message", () => {
    const view = setupEnvironmentView(
      { phase: "cloning", repo: "acme/web", step: "Receiving objects", percent: 46, updatedAt: at(0) },
      { branch: "feat/checkout" },
    );
    const html = render(
      <TurnView
        threadId="th1"
        turn={makeTurn({})}
        blocks={[]}
        isActiveTurn
        waitingForRepo="acme/web"
        setupView={view}
        setupThread={THREAD}
      />,
    );
    const messageAt = html.indexOf(MESSAGE);
    const setupAt = html.indexOf('data-slot="setup-environment"');
    expect(messageAt).toBeGreaterThan(-1);
    expect(setupAt).toBeGreaterThan(messageAt);
    expect(html).toContain("Starting environment");
    expect(html).toContain("Cloning acme/web");
    // It replaces the queued hint and the empty "Working" group: one status line, not three
    expect(html).not.toContain('data-slot="turn-waiting-for-repo"');
    expect(html).not.toContain('data-slot="work-group"');
  });

  test("a failed checkout is one error-tone line with the fix, where the turn's output would be", () => {
    const view = setupEnvironmentView({
      phase: "error",
      repo: "acme/web",
      error: "Couldn't clone acme/web: permission denied",
      fix: "connect_github",
    });
    const html = render(
      <TurnView
        threadId="th1"
        turn={makeTurn({
          status: "failed",
          errorCode: "checkout_failed",
          errorMessage: "Couldn't clone acme/web: permission denied",
          completedAt: at(18_000),
        })}
        blocks={[]}
        setupView={view}
        setupThread={THREAD}
      />,
    );
    expect(html.indexOf('data-slot="setup-error-line"')).toBeGreaterThan(html.indexOf(MESSAGE));
    expect(html.match(/data-slot="setup-error-line"/g)?.length).toBe(1);
    expect(html).toContain(">Connect GitHub<");
    expect(html).toContain("permission denied");
  });

  test("a computer without the server's ton CLI says why above the work, not inside it (TON-370)", () => {
    const call = { id: "c1", threadId: "th1", turnId: "turn_1", kind: "tool_call", status: "completed", createdAt: at(19_000) };
    const blocks = [
      { ...call, callId: "runtime-cli-turn_1", toolName: "ton618_runtime_cli", input: { reason: "no space left on MacBook", ownCli: true } },
      { ...call, id: "c2", callId: "c2", toolName: "Bash", category: "shell", input: { command: "ls" } },
      { id: "x1", threadId: "th1", turnId: "turn_1", kind: "text", content: "All done", createdAt: at(18_500) },
    ] as unknown as ChatBlock[];
    const html = render(
      <TurnView threadId="th1" turn={makeTurn({ status: "completed", completedAt: at(18_000) })} blocks={blocks} />,
    );
    const noteAt = html.indexOf('data-slot="setup-error-line"');
    expect(noteAt).toBeGreaterThan(html.indexOf(MESSAGE));
    expect(html.indexOf("All done")).toBeGreaterThan(noteAt);
    expect(html.match(/data-slot="setup-error-line"/g)?.length).toBe(1);
    expect(html).toContain("no space left on MacBook. The agent uses the one installed there, if any");
    expect(html).toContain('data-slot="setup-error-reason"'); // whole, never cut off
    expect(html).not.toContain("ton618_runtime_cli");
  });

  test("a thread without its code can get it, and later says where earlier files are (TON-545)", () => {
    const turn = makeTurn({ status: "completed", completedAt: at(18_000) });
    const reply = [{ id: "x1", threadId: "th1", turnId: "turn_1", kind: "text", content: "All done", createdAt: at(18_500) }] as unknown as ChatBlock[];
    const show = (sandbox: object, thread: typeof THREAD | null = THREAD, readOnly = false) => {
      const view = setupEnvironmentView({ phase: "ready", repo: "acme/web", path: "/workspace", sandbox: { sandboxId: "sb", requestId: "r", ...sandbox } }, { isCloud: true });
      return render(<ThreadReadOnlyContext.Provider value={readOnly}><TurnView threadId="th1" isCloud turn={turn} blocks={reply} setupView={view} setupThread={thread ?? undefined} /></ThreadReadOnlyContext.Provider>);
    };
    const without = { noCode: true, noCodeReason: "started without the code of web", getCode: true };
    const missing = show(without);
    expect(missing.match(/Started without the code of acme\/web/g)?.length).toBe(2); // the line and its tooltip, no second line
    expect(missing).toContain(">Get the code<");
    expect(missing.indexOf("All done")).toBeGreaterThan(missing.indexOf(">Get the code<"));
    expect(missing).not.toContain("no code:");
    expect(show(without, THREAD, true)).not.toContain("Get the code");
    expect(show(without, null)).not.toContain("thread-code"); // an earlier turn
    const coming = show({ ...without, codeWanted: true });
    expect(coming).toContain("The code of acme/web comes with the next message");
    expect(coming).not.toContain("Get the code");
    const files = show({ earlierFiles: "/workspace" }, null);
    expect(files).toContain("Files made before the code came are in /workspace");
    expect(show({})).not.toContain("thread-code");
  });

  test("an earlier failed turn keeps the same line without a fix", () => {
    const html = render(
      <TurnView
        threadId="th1"
        turn={makeTurn({
          status: "failed",
          errorCode: "checkout_failed",
          errorMessage: "Couldn't clone acme/web: network error",
          completedAt: at(18_000),
        })}
        blocks={[]}
      />,
    );
    expect(html).toContain('data-slot="setup-error-line"');
    expect(html).toContain("network error");
    expect(html).not.toContain("setup-fix-action");
  });

  test("once ready, setup folds into the turn's \"Worked for\" group instead of its own line", () => {
    const view = setupEnvironmentView({
      phase: "ready",
      repo: "acme/web",
      elapsedMs: 3400,
      steps: [{ id: "clone", label: "Clone acme/web", status: "completed", durationMs: 3400 }],
    });
    const blocks: ChatBlock[] = [
      {
        id: "b1",
        turnId: "turn_1",
        seq: 1,
        kind: "tool_call",
        callId: "c1",
        toolName: "Bash",
        category: "shell",
        input: { command: "rg -n pending src/checkout" },
        status: "completed",
        startedAt: at(15_000),
        createdAt: at(15_000),
        updatedAt: at(14_000),
      } as ChatBlock,
      {
        id: "b2",
        turnId: "turn_1",
        seq: 2,
        kind: "text",
        content: "Found it.",
        createdAt: at(13_000),
        updatedAt: at(12_000),
      } as ChatBlock,
    ];
    const html = render(
      <TurnView
        threadId="th1"
        turn={makeTurn({ status: "completed", completedAt: at(10_000), durationMs: 12_000 })}
        blocks={blocks}
        setupView={view}
        setupThread={THREAD}
      />,
    );
    expect(html).toContain("Worked");
    // No line of its own above or below the group: it lives in the group's (closed) panel
    expect(html).not.toContain('data-slot="setup-error-line"');
    expect(html).not.toContain("Starting environment");
    const groupAt = html.indexOf('data-slot="work-group"');
    expect(groupAt).toBeGreaterThan(html.indexOf(MESSAGE));
  });
});
