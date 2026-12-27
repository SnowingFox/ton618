import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import * as React from "react";
import { CoreProvider, type ThreadCheckoutStatus } from "@ton618/core";
import {
  CHECKOUT_STALE_MS,
  isCheckoutPreparing,
  queuedForCheckoutHint,
} from "./checkout-status-model";
import {
  compactCheckoutPath,
  formatSettledSetupDuration,
  formatSetupStepDetail,
  resolveSetupAnchor,
  checkoutFixFor,
  setupEnvironmentView,
  setupStepPhrase,
  splitSetupError,
} from "./setup-environment-model";
import { retriesAfterAdding } from "./add-machine-fix";
import { SetupEnvironmentLine, SetupErrorLine } from "./setup-environment-block";
import { SteerQueue, type QueuedSteer } from "./steer-queue";
import { TranscriptList } from "./transcript-list";
import { defaultCloneDir } from "../projects/add-project-dialog";

const now = Date.parse("2026-12-14T10:00:00Z");
const at = (msAgo: number) => new Date(now - msAgo).toISOString();

describe("setupEnvironmentView", () => {
  test("cloning → preparing → ready structured step timeline", () => {
    const cloning: ThreadCheckoutStatus = {
      phase: "cloning",
      repo: "acme/web",
      step: "Receiving objects",
      percent: 45.6,
      elapsedMs: 4200,
      updatedAt: at(1000),
    };
    const cloningView = setupEnvironmentView(cloning, {
      now,
      branch: "feat/checkout",
      setupScript: "bun install",
    });
    expect(cloningView).toMatchObject({
      phase: "running",
      rawPhase: "cloning",
      repo: "acme/web",
      title: "Starting environment",
      activeLabel: "Cloning acme/web",
      percent: 46,
      elapsedMs: 4200,
    });
    expect(cloningView?.steps).toEqual([
      {
        id: "clone",
        label: "Clone acme/web",
        status: "running",
        detail: "Receiving objects",
        percent: 46,
      },
      {
        id: "worktree",
        label: "Create worktree",
        status: "pending",
        detail: "feat/checkout",
      },
      {
        id: "setup",
        label: "Run setup",
        status: "pending",
        command: "bun install",
      },
    ]);

    const indeterminate = setupEnvironmentView(
      { phase: "cloning", repo: "acme/web", updatedAt: at(0) },
      { now },
    );
    expect(indeterminate?.percent).toBeUndefined();
    expect(indeterminate?.steps[0]?.percent).toBeUndefined();

    const preparing = setupEnvironmentView(
      { phase: "preparing", repo: "acme/web", step: "Creating worktree", updatedAt: at(0) },
      { now, branch: "feat/checkout" },
    );
    expect(preparing).toMatchObject({
      phase: "running",
      rawPhase: "preparing",
      activeLabel: "Creating worktree",
    });
    expect(preparing?.steps).toEqual([
      { id: "clone", label: "Clone acme/web", status: "completed" },
      { id: "worktree", label: "Create worktree", status: "running", detail: "feat/checkout" },
    ]);

    const ready = setupEnvironmentView(
      {
        phase: "ready",
        repo: "acme/web",
        path: "/Users/alice/.ton618/workbench/acme/web",
        elapsedMs: 3400,
      },
      { now },
    );
    expect(ready).toMatchObject({
      phase: "ready",
      rawPhase: "ready",
      title: "Set up environment",
      repo: "acme/web",
      path: "~/.ton618/workbench/acme/web",
      elapsedMs: 3400,
    });
    expect(ready?.steps).toEqual([
      { id: "clone", label: "Clone acme/web", status: "completed" },
    ]);

    expect(setupEnvironmentView(undefined)).toBeNull();
    expect(setupEnvironmentView({ phase: "ready" })).toBeNull();
  });

  test("without server steps, no worktree row is guessed on fetch or ready (TON-346)", () => {
    const mainCheckout = setupEnvironmentView(
      { phase: "ready", repo: "acme/web", path: "/Users/alice/dev/web", elapsedMs: 200 },
      { now, branch: "main" },
    );
    expect(mainCheckout?.steps.map((s) => s.id)).toEqual(["clone"]);

    const underWorktrees = setupEnvironmentView(
      { phase: "ready", repo: "acme/web", path: "/Users/alice/.ton618/worktrees/web/feat-x", elapsedMs: 900 },
      { now, branch: "feat/x" },
    );
    expect(underWorktrees?.steps.map((s) => s.id)).toEqual(["clone"]);

    const fetching = setupEnvironmentView(
      { phase: "preparing", repo: "acme/web", step: "Fetching", updatedAt: at(0) },
      { now, branch: "feat/x" },
    );
    expect(fetching?.steps.map((s) => s.id)).toEqual(["fetch"]);
  });

  test("preserves server-supplied steps verbatim for future sandbox initialization steps", () => {
    const sandboxStatus: ThreadCheckoutStatus = {
      phase: "preparing",
      repo: "acme/web",
      step: "Installing dependencies",
      elapsedMs: 5300,
      updatedAt: at(500),
      steps: [
        { id: "sandbox", label: "Boot sandbox", status: "completed", durationMs: 1200 },
        { id: "snapshot", label: "Restore snapshot", status: "completed", durationMs: 800 },
        { id: "clone", label: "Clone acme/web", status: "completed", durationMs: 2100 },
        {
          id: "setup",
          label: "Run setup",
          status: "running",
          detail: "Installing dependencies",
          command: "bun install",
          output: "Resolving dependencies...",
        },
      ],
    };
    const view = setupEnvironmentView(sandboxStatus, { now });
    expect(view?.phase).toBe("running");
    expect(view?.activeLabel).toBe("Installing dependencies");
    expect(view?.steps.map((s) => `${s.id}:${s.status}`)).toEqual([
      "sandbox:completed",
      "snapshot:completed",
      "clone:completed",
      "setup:running",
    ]);
    expect(view?.steps[3]?.command).toBe("bun install");
    expect(view?.steps[3]?.output).toBe("Resolving dependencies...");
  });

  test("a live phase that stopped updating long ago is not shown", () => {
    expect(
      setupEnvironmentView(
        { phase: "cloning", repo: "a/b", updatedAt: at(CHECKOUT_STALE_MS + 1) },
        { now },
      ),
    ).toBeNull();
  });

  test("errors are one concise line with one fix; no cloud fix on a cloud thread", () => {
    const err: ThreadCheckoutStatus = {
      phase: "error",
      repo: "acme/web",
      error: "Couldn't clone acme/web: permission denied",
      fix: "use_cloud",
    };
    expect(setupEnvironmentView(err)?.fix).toEqual({
      kind: "use_cloud",
      label: "Continue in cloud",
    });
    expect(setupEnvironmentView(err, { isCloud: true })?.fix).toEqual({
      kind: "retry",
      label: "Retry",
    });
    expect(setupEnvironmentView({ ...err, fix: "connect_github" })?.fix?.label).toBe(
      "Connect GitHub",
    );
    expect(setupEnvironmentView({ ...err, fix: "add_repo_access" })?.fix?.label).toBe(
      "Add repository access",
    );
    expect(setupEnvironmentView({ ...err, fix: "connect_gitlab" })?.fix?.label).toBe("Connect GitLab");
    expect(setupEnvironmentView({ ...err, fix: "install_github_app" })?.fix?.label).toBe("Install the GitHub App");
    // The words and the page of the host itself, and never an address outside of the app (TON-505).
    const own = { ...err, fix: "connect_host" as const, fixButton: { label: "Connect Code", page: "/settings/account/integrations/code" } };
    expect(setupEnvironmentView(own)?.fix).toEqual({ kind: "connect_host", label: "Connect Code", page: "/settings/account/integrations/code" });
    expect(setupEnvironmentView({ ...own, fixButton: { page: "//example.com" } })?.fix).toEqual({ kind: "connect_host", label: "Connect account", page: "/settings/account/integrations" });
    expect(setupEnvironmentView({ ...own, fix: "connect_gitlab", fixButton: { label: "Connect git.example.com" } })?.fix?.label).toBe("Connect git.example.com");
    // A Git account is its owner's to connect: another member gets Retry (TON-371).
    const adas = setupEnvironmentView({ ...err, fix: "connect_github", fixUserId: "ada" })!.fix!;
    expect(checkoutFixFor(adas, "ada")).toEqual({ kind: "connect_github", label: "Connect GitHub" });
    expect(checkoutFixFor(adas, "bob")).toEqual({ kind: "retry", label: "Retry" });
    expect(checkoutFixFor(adas, undefined).kind).toBe("connect_github"); // a server without sign-in
    expect(setupEnvironmentView({ phase: "error", repo: "acme/web" })?.error).toBe(
      "Couldn't clone acme/web",
    );
  });

  test("duration, path, step detail, queued copy and preparing flag helpers", () => {
    expect(formatSettledSetupDuration(undefined)).toBeUndefined();
    expect(formatSettledSetupDuration(0)).toBeUndefined();
    expect(formatSettledSetupDuration(3400)).toBe("3.4s");
    expect(formatSettledSetupDuration(600)).toBe("0.6s");
    expect(formatSettledSetupDuration(9990)).toBe("10s");
    expect(formatSettledSetupDuration(65_000)).toBe("1m 5s");

    expect(compactCheckoutPath("/Users/alice/.ton618/workbench/acme/web")).toBe(
      "~/.ton618/workbench/acme/web",
    );
    expect(compactCheckoutPath("/home/bob/.ton618/workbench/acme/web")).toBe(
      "~/.ton618/workbench/acme/web",
    );
    expect(compactCheckoutPath("/workspace/web")).toBe("/workspace/web");

    expect(
      formatSetupStepDetail({ status: "running", detail: "Receiving objects", percent: 46 }),
    ).toBe("Receiving objects: 46%");
    expect(formatSetupStepDetail({ status: "completed", detail: "feat/x", percent: 100 })).toBe(
      "feat/x",
    );

    expect(queuedForCheckoutHint("acme/web")).toBe("Queued, starts when acme/web is ready");
    expect(isCheckoutPreparing({ checkoutStatus: { phase: "cloning" } })).toBe(true);
    expect(isCheckoutPreparing({ checkoutStatus: { phase: "preparing" } })).toBe(true);
    expect(isCheckoutPreparing({ checkoutStatus: { phase: "ready" } })).toBe(false);
    expect(isCheckoutPreparing(undefined)).toBe(false);
  });
});

describe("setup line helpers", () => {
  test("steps read in the tense of their state, like Running / Ran", () => {
    expect(setupStepPhrase({ label: "Clone acme/web", status: "running" })).toEqual({
      action: "Cloning",
      object: "acme/web",
    });
    expect(setupStepPhrase({ label: "Clone acme/web", status: "completed" })).toEqual({
      action: "Cloned",
      object: "acme/web",
    });
    expect(setupStepPhrase({ label: "Create worktree", status: "pending" })).toEqual({
      action: "Create",
      object: "worktree",
    });
    expect(setupStepPhrase({ label: "Boot sandbox", status: "completed" }).action).toBe("Booted");
    expect(setupStepPhrase({ label: "Run setup", status: "completed" }).action).toBe("Ran");
    // Already-conjugated or unknown labels stay readable
    expect(setupStepPhrase({ label: "Installing dependencies", status: "completed" }).action).toBe(
      "Installed",
    );
    expect(setupStepPhrase({ label: "Warm caches", status: "running" })).toEqual({
      action: "Warm caches",
    });
  });

  test("an error splits into its headline and a muted reason", () => {
    expect(splitSetupError("Couldn't clone acme/web: permission denied")).toEqual({
      title: "Couldn't clone acme/web",
      reason: "permission denied",
    });
    expect(splitSetupError("Couldn't clone acme/web")).toEqual({ title: "Couldn't clone acme/web" });
    expect(
      setupEnvironmentView({ phase: "error", repo: "acme/web", error: "Couldn't reach acme/web: the device is offline" }),
    ).toMatchObject({ title: "Couldn't reach acme/web", errorReason: "the device is offline" });
  });
});

describe("resolveSetupAnchor: setup sits under the message it belongs to, never on top", () => {
  const turn = (
    id: string,
    status: "queued" | "running" | "completed" | "failed",
    startedMsAgo: number,
    completedMsAgo?: number,
    errorCode?: string,
  ) => ({
    id,
    status,
    errorCode,
    startedAt: at(startedMsAgo),
    completedAt: completedMsAgo !== undefined ? at(completedMsAgo) : undefined,
  });
  const running = setupEnvironmentView(
    { phase: "cloning", repo: "acme/web", percent: 46, startedAt: at(13_000), updatedAt: at(0) },
    { now },
  );
  const failed = setupEnvironmentView({
    phase: "error",
    repo: "acme/web",
    error: "Couldn't clone acme/web: permission denied",
    startedAt: at(5_000),
    updatedAt: at(3_000),
  });
  const ready = setupEnvironmentView(
    {
      phase: "ready",
      repo: "acme/web",
      elapsedMs: 3_400,
      startedAt: at(120_000),
      updatedAt: at(116_600),
    },
    { now },
  );

  test("running: the live turn waiting on it, else its own line in an empty thread", () => {
    expect(resolveSetupAnchor(running, [], null)).toEqual({ kind: "standalone" });
    expect(resolveSetupAnchor(running, [turn("t1", "running", 10_000)], "t1")).toEqual({
      kind: "turn",
      turnId: "t1",
    });
    // A settled earlier turn doesn't own a setup that's running now
    expect(
      resolveSetupAnchor(running, [turn("t1", "completed", 600_000, 590_000)], null),
    ).toEqual({ kind: "standalone" });
  });

  test("error: the turn that failed on its checkout, else on its own", () => {
    expect(
      resolveSetupAnchor(
        failed,
        [turn("t1", "failed", 5_000, 3_000, "checkout_failed")],
        null,
      ),
    ).toEqual({ kind: "turn", turnId: "t1" });
    expect(resolveSetupAnchor(failed, [], null)).toEqual({ kind: "standalone" });
  });

  test("continued error (a captain ran without its checkout, TON-140): a note on the turn that ran", () => {
    const continued = setupEnvironmentView({
      phase: "error",
      repo: "SnowingFox/ton618",
      error: "Couldn't clone SnowingFox/ton618: permission denied",
      fix: "connect_github",
      continued: true,
      startedAt: at(5_000),
      updatedAt: at(3_000),
    });
    expect(continued?.phase).toBe("error");
    expect(continued?.continued).toBe(true);
    expect(continued?.fix).toEqual({ kind: "connect_github", label: "Connect GitHub" });
    // The live captain turn owns it as a note (never standalone above its work)...
    expect(resolveSetupAnchor(continued, [turn("t1", "running", 6_000)], "t1")).toEqual({
      kind: "turn",
      turnId: "t1",
    });
    // ...and keeps it once that turn completed normally.
    expect(
      resolveSetupAnchor(continued, [turn("t1", "completed", 6_000, 1_000)], null),
    ).toEqual({ kind: "turn", turnId: "t1" });
    // A plain error without the flag keeps the old rule.
    expect(failed?.continued).toBeUndefined();
  });

  test("ready: folds into the turn that ran while it set up; nothing when it ran before any turn", () => {
    expect(
      resolveSetupAnchor(ready, [turn("t1", "completed", 121_000, 100_000)], null),
    ).toEqual({ kind: "turn", turnId: "t1" });
    // Later turns don't claim it
    expect(
      resolveSetupAnchor(
        ready,
        [turn("t1", "completed", 121_000, 100_000), turn("t2", "completed", 30_000, 10_000)],
        null,
      ),
    ).toEqual({ kind: "turn", turnId: "t1" });
    // The thread got ready before its first message: a setup that went fine says nothing
    expect(resolveSetupAnchor(ready, [turn("t1", "completed", 60_000, 50_000)], null)).toBeNull();
    expect(resolveSetupAnchor(ready, [], null)).toBeNull();
  });
});

describe("SetupEnvironmentLine", () => {
  test("running: one line in the turn-status style, current step and percent said once", () => {
    const view = setupEnvironmentView(
      {
        phase: "cloning",
        repo: "acme/web",
        step: "Receiving objects",
        percent: 46,
        elapsedMs: 4200,
        updatedAt: at(0),
      },
      { now, branch: "feat/setup" },
    )!;
    const html = renderToStaticMarkup(<SetupEnvironmentLine view={view} />);
    expect(html).toContain('data-slot="setup-environment"');
    expect(html).toContain('data-phase="running"');
    // The same step line and shimmer as "Working" / "Ran 1 command"
    expect(html).toContain('data-slot="collapsible-step"');
    expect(html).toContain("Starting environment");
    expect(html).toContain('role="status"');
    expect(html).toContain('aria-live="polite"');
    expect(html).toContain("Starting environment: Cloning acme/web");
    expect(html).toContain('aria-expanded="false"');
    // Current step once, percent once (rolling digits), no card / bar / loader / icons
    expect(html.match(/Cloning acme\/web/g)?.length).toBe(2); // visible + screen-reader copy
    expect(html.match(/>%</g)?.length).toBe(1);
    expect(html).not.toContain("progressbar");
    expect(html).not.toContain("rounded-[10px]");
    expect(html).not.toContain("border border-border-1");
    expect(html).not.toContain("dot-grid");
    expect(html).not.toContain("Setup environment");
  });

  test("running, expanded: steps are transcript rows under a hairline; command steps are command rows", () => {
    const view = setupEnvironmentView(
      {
        phase: "preparing",
        repo: "acme/web",
        step: "Installing dependencies",
        updatedAt: at(0),
        steps: [
          { id: "sandbox", label: "Boot sandbox", status: "completed", durationMs: 1200 },
          { id: "clone", label: "Clone acme/web", status: "completed", durationMs: 2800 },
          {
            id: "setup",
            label: "Run setup",
            status: "running",
            command: "bun install",
            output: "Resolving dependencies...",
          },
          { id: "worktree", label: "Create worktree", status: "pending", detail: "feat/setup" },
        ],
      },
      { now },
    )!;
    const html = renderToStaticMarkup(<SetupEnvironmentLine view={view} defaultOpen />);
    expect(html).toContain('aria-expanded="true"');
    expect(html).toContain('data-slot="setup-step-list"');
    expect(html).toContain("border-l border-border-1/75 pl-3");
    expect(html).toContain("Booted");
    expect(html).toContain("1.2s");
    expect(html).toContain("Cloned");
    expect(html).toContain("2.8s");
    // The setup command is our command row
    expect(html).toContain('data-slot="shell-tool-compact"');
    expect(html).toContain("bun install");
    expect(html).toContain('data-step-status="pending"');
    // The header no longer repeats the current step once the list is open
    expect(html).not.toContain('data-slot="setup-environment-current"');
  });

  test("ready: a settled row that opens to what ran", () => {
    const view = setupEnvironmentView(
      {
        phase: "ready",
        repo: "acme/web",
        path: "/Users/alice/.ton618/workbench/acme/web",
        elapsedMs: 3400,
        steps: [
          { id: "clone", label: "Clone acme/web", status: "completed", durationMs: 2800 },
          {
            id: "worktree",
            label: "Create worktree",
            status: "completed",
            detail: "feat/setup",
            durationMs: 600,
          },
        ],
      },
      { now },
    )!;
    const collapsed = renderToStaticMarkup(<SetupEnvironmentLine view={view} />);
    expect(collapsed).toContain('data-phase="ready"');
    expect(collapsed).toContain("Set up environment");
    expect(collapsed).toContain("3.4s");
    expect(collapsed).toContain('aria-expanded="false"');
    expect(collapsed).not.toContain("Environment ready");

    const expanded = renderToStaticMarkup(<SetupEnvironmentLine view={view} defaultOpen />);
    expect(expanded).toContain('aria-expanded="true"');
    expect(expanded).toContain("Cloned");
    expect(expanded).toContain("2.8s");
    expect(expanded).toContain("Created");
    expect(expanded).toContain("feat/setup");
    expect(expanded).toContain("0.6s");
  });

  test("shared cloud sandbox attach renders quiet 'Shared sandbox with TH-7 · attached' (not setting up from scratch)", () => {
    const view = setupEnvironmentView(
      {
        phase: "ready",
        repo: "ton618",
        path: "/workspace",
        elapsedMs: 120,
        sandbox: {
          sandboxId: "sbx_shared",
          requestId: "req_shared",
          startedFrom: "template",
          sharedWithCode: "TH-7",
          sharedAttached: true,
        },
        steps: [
          { id: "sandbox_reuse", label: "Shared sandbox with TH-7", status: "completed", detail: "attached · sbx_shared" },
          { id: "harness_config", label: "Configure harness", status: "completed", detail: "claude · read-only" },
        ],
      },
      { now, isCloud: true },
    )!;
    const collapsed = renderToStaticMarkup(<SetupEnvironmentLine view={view} />);
    expect(collapsed).toContain("Shared sandbox with TH-7");
    expect(collapsed).toContain("attached");
    expect(collapsed).not.toContain("setting up from scratch");
  });

  test("error: a status line with a hint of the error tone and exactly one quiet inline fix", () => {
    const view = setupEnvironmentView({
      phase: "error",
      repo: "acme/web",
      error: "Couldn't clone acme/web: permission denied",
      fix: "connect_github",
    })!;
    const html = renderToStaticMarkup(<SetupEnvironmentLine view={view} onFix={() => undefined} />);
    expect(html).toContain('data-phase="error"');
    expect(html).toContain('data-slot="setup-error-line"');
    // Restrained: only a small muted error-tone dot; the text itself is never red
    expect(html).toContain('data-slot="setup-error-dot"');
    expect(html).toContain("bg-destructive/60");
    expect(html).not.toContain("text-destructive");
    expect(html).not.toContain("font-medium text-foreground underline");
    expect(html).toContain("Couldn&#x27;t clone acme/web");
    expect(html).toContain("permission denied");
    expect((html.match(/data-slot="setup-fix-action"/g) ?? []).length).toBe(1);
    expect(html).toContain(">Connect GitHub<");
    expect(html).not.toContain("<svg");
    expect(html).not.toContain("rounded-xl");
  });

  test("only adding the machine the thread runs on runs its message again", () => {
    expect(retriesAfterAdding("tgt-b", "tgt-b")).toBe(true);
    expect(retriesAfterAdding("tgt-b", "tgt-c")).toBe(false);
    expect(retriesAfterAdding("", "")).toBe(false);
  });

  test("a project that isn't on the device: the whole reason and the Add a machine fix", () => {
    const error =
      "web isn't on MacBook: it's on Studio Mac. Connect its folder in Projects → Add a machine";
    const view = setupEnvironmentView(
      { phase: "error", repo: "web", error, fix: "add_machine", updatedAt: at(0) },
      { now },
    )!;
    const html = renderToStaticMarkup(<SetupEnvironmentLine view={view} onFix={() => undefined} />);
    expect(html).toContain('data-slot="setup-error-reason"');
    expect(html).toContain("s on Studio Mac. Connect its folder in Projects → Add a machine<");
    expect(html).not.toContain("truncate");
    expect(html).toContain(">Add a machine<");
  });

  // TON-372: a cloud thread that waits for its code has a fix, and the way to start without it.
  test("a cloud start that stopped offers its fix and, when the server says so, to start without", () => {
    const status: ThreadCheckoutStatus = { phase: "error", repo: "notes", error: "notes has no Git address, and its code is only on Studio Mac", fix: "set_git_address", without: "code" };
    const view = setupEnvironmentView(status, { isCloud: true })!;
    expect(view.fix?.label).toBe("Set Git address");
    expect(view.without).toBe("code");
    expect(setupEnvironmentView({ ...status, without: undefined }, { isCloud: true })?.without).toBeUndefined();
    // A side chat works in its parent's sandbox: the choice is the parent's.
    expect(setupEnvironmentView(status, { isCloud: true, isSideThread: true })?.without).toBeUndefined();
  });

  test("an earlier turn's checkout failure is the same line, without a fix", () => {
    const html = renderToStaticMarkup(
      <SetupErrorLine message="Couldn't clone acme/web: network error" />,
    );
    expect(html).toContain("Couldn&#x27;t clone acme/web");
    expect(html).toContain("network error");
    expect(html).not.toContain("setup-fix-action");
    expect(html).not.toContain('role="status"');
  });
});

describe("TranscriptList with the setup line", () => {
  const platform = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined } as const;
  const renderList = (props: Partial<React.ComponentProps<typeof TranscriptList>> = {}) =>
    renderToStaticMarkup(
      <CoreProvider platform={platform} autoConnectWorkspaceEvents={false}>
        <TranscriptList threadId="t1" stream={undefined} {...props} />
      </CoreProvider>,
    );
  test("a new thread getting ready shows only the setup line, no hint or placeholder", () => {
    const view = setupEnvironmentView(
      { phase: "cloning", repo: "acme/web", step: "Receiving objects", percent: 46, updatedAt: at(0) },
      { now },
    )!;
    const html = renderList({ setupView: view });
    expect(html).toContain('data-slot="transcript-setup-environment"');
    expect(html).toContain("Starting environment");
    expect(html).not.toContain("No messages in this thread yet");
    expect(html).not.toContain("Send a prompt below");
  });

  test("a setup that went fine before the first message leaves the plain empty thread", () => {
    const view = setupEnvironmentView(
      { phase: "ready", repo: "acme/web", elapsedMs: 3400, updatedAt: at(0) },
      { now },
    )!;
    const html = renderList({ setupView: view });
    expect(html).toContain("No messages in this thread yet");
    expect(html).not.toContain('data-slot="transcript-setup-environment"');
  });

  test("plain empty thread without setup keeps the standard empty placeholder", () => {
    const html = renderList();
    expect(html).toContain("No messages in this thread yet");
    expect(html).not.toContain('data-slot="transcript-setup-environment"');
  });
});

describe("SteerQueue while the repository is preparing", () => {
  const item: QueuedSteer = {
    id: "q1",
    text: "run the tests",
    turnId: "t1",
    baseline: 0,
    steerId: "s1",
    status: "queued",
    createdAt: 0,
  };
  test("says it starts when the repo is ready and offers no interrupt", () => {
    const html = renderToStaticMarkup(
      <SteerQueue
        items={[item]}
        onEdit={() => undefined}
        onSendNow={() => undefined}
        onRemove={() => undefined}
        waitingFor="acme/web"
      />,
    );
    expect(html).toContain("Queued, starts when acme/web is ready");
    expect(html).not.toContain('data-slot="steer-send-now"');
  });
  test("a normal queue keeps the Next step row", () => {
    const html = renderToStaticMarkup(
      <SteerQueue
        items={[item]}
        onEdit={() => undefined}
        onSendNow={() => undefined}
        onRemove={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="steer-send-now"');
    expect(html).not.toContain("starts when");
  });
});

describe("defaultCloneDir", () => {
  test("device clones go under ~/.ton618/workbench/<owner>/<repo>", () => {
    expect(defaultCloneDir({ kind: "local" }, { owner: "acme", name: "web" })).toBe(
      "~/.ton618/workbench/acme/web",
    );
    expect(
      defaultCloneDir({ kind: "ssh", defaultCwd: "~/code" }, { owner: "acme", name: "web" }),
    ).toBe("~/.ton618/workbench/acme/web");
    expect(defaultCloneDir({ kind: "local" }, "web")).toBe("~/.ton618/workbench/web");
    expect(defaultCloneDir({ kind: "docker" }, { owner: "acme", name: "web" })).toBe(
      "/workspace/web",
    );
  });
});

describe("TON-213 folder sync & local overlay setup steps", () => {
  test("renders Upload folder, Apply local changes, over-cap skip, and return apply lines", () => {
    const uploadView = setupEnvironmentView({
      phase: "ready",
      repo: "ton618-notes",
      path: "/workspace/ton618-notes",
      elapsedMs: 12_000,
      steps: [
        {
          id: "folder_sync",
          label: "Upload folder",
          status: "completed",
          detail: "1,234 files · 48 MB · from Studio Mac · 2 secret files skipped",
          durationMs: 9_800,
        },
      ],
    });
    expect(uploadView).not.toBeNull();
    const uploadHtml = renderToStaticMarkup(<SetupEnvironmentLine view={uploadView!} defaultOpen />);
    expect(uploadHtml).toContain("Uploaded");
    expect(uploadHtml).toContain("1,234 files · 48 MB · from Studio Mac · 2 secret files skipped");

    const overlayView = setupEnvironmentView({
      phase: "ready",
      repo: "acme/web",
      path: "/workspace/web",
      elapsedMs: 5_000,
      steps: [
        {
          id: "local_changes",
          label: "Apply local changes",
          status: "completed",
          detail: "3 commits · 12 files from Studio Mac",
          durationMs: 1_200,
        },
      ],
    });
    const overlayHtml = renderToStaticMarkup(<SetupEnvironmentLine view={overlayView!} defaultOpen />);
    expect(overlayHtml).toContain("Applied");
    expect(overlayHtml).toContain("3 commits · 12 files from Studio Mac");

    const overCapView = setupEnvironmentView({
      phase: "ready",
      repo: "ml-dataset",
      sandbox: {
        sandboxId: "sbx1",
        requestId: "req_1",
        startedFrom: "template",
        noCode: true,
        noCodeReason: "Folder is 1.2 GB after ignores (cap 250 MB) · add a .gitignore or move big files",
      },
      steps: [
        {
          id: "folder_sync",
          label: "Upload folder",
          status: "skipped",
          detail: "Folder is 1.2 GB after ignores (cap 250 MB) · add a .gitignore or move big files",
        },
      ],
    });
    const overCapHtml = renderToStaticMarkup(<SetupEnvironmentLine view={overCapView!} defaultOpen />);
    expect(overCapHtml).toContain("Folder is 1.2 GB after ignores (cap 250 MB)");

    const applyBackView = setupEnvironmentView({
      phase: "ready",
      targetName: "Studio Mac",
      startedAt: "2026-12-19T12:00:00Z",
      updatedAt: "2026-12-19T12:00:01Z",
      steps: [
        {
          id: "cloud_changes_applied",
          label: "Cloud changes applied",
          status: "completed",
          detail: "5 files · 1 conflict (README.md.cloud)",
        },
      ],
    });
    expect(applyBackView?.title).toBe("Cloud changes applied");
    expect(applyBackView?.sandboxNote).toBe("5 files · 1 conflict (README.md.cloud)");
    expect(resolveSetupAnchor(applyBackView, [], null)).toEqual({ kind: "standalone" });
    const applyBackHtml = renderToStaticMarkup(<SetupEnvironmentLine view={applyBackView!} />);
    expect(applyBackHtml).toContain("Cloud changes applied");
    expect(applyBackHtml).toContain("5 files · 1 conflict (README.md.cloud)");
  });
});
