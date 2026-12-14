import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import * as React from "react";
import type { ThreadCheckoutStatus } from "@ton618/core";
import {
  CHECKOUT_STALE_MS,
  isCheckoutPreparing,
  queuedForCheckoutHint,
} from "./checkout-status-model";
import {
  compactCheckoutPath,
  formatSettledSetupDuration,
  formatSetupStepDetail,
  setupEnvironmentView,
} from "./setup-environment-model";
import { SetupEnvironmentBlock } from "./setup-environment-block";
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
      title: "Setup environment",
      activeLabel: "Cloning acme/web…",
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
      title: "Environment ready",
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

  test("errors are one concise line with one fix; no cloud fix on a cloud machine", () => {
    const err: ThreadCheckoutStatus = {
      phase: "error",
      repo: "acme/web",
      error: "Couldn't clone acme/web: permission denied",
      fix: "use_cloud",
    };
    expect(setupEnvironmentView(err)?.fix).toEqual({
      kind: "use_cloud",
      label: "Use a cloud machine",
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

describe("SetupEnvironmentBlock", () => {
  test("running cloning block is expanded by default with polite live status and determinate progress", () => {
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
    const html = renderToStaticMarkup(<SetupEnvironmentBlock view={view} />);
    expect(html).toContain('data-slot="setup-environment-block"');
    expect(html).toContain('role="status"');
    expect(html).toContain('aria-live="polite"');
    expect(html).toContain('aria-expanded="true"');
    expect(html).toContain("Setup environment");
    expect(html).toContain("Cloning acme/web…");
    expect(html).toContain("46%");
    expect(html).toContain("Clone acme/web");
    expect(html).toContain("Receiving objects: 46%");
    expect(html).toContain("Create worktree");
    expect(html).toContain('aria-valuenow="46"');
  });

  test("preparing block renders completed prior step + indeterminate active progress", () => {
    const view = setupEnvironmentView(
      {
        phase: "preparing",
        repo: "acme/web",
        step: "Creating worktree",
        elapsedMs: 6100,
        updatedAt: at(0),
      },
      { now, branch: "feat/setup" },
    )!;
    const html = renderToStaticMarkup(<SetupEnvironmentBlock view={view} />);
    expect(html).toContain("Creating worktree");
    expect(html).toContain('data-step-status="completed"');
    expect(html).toContain('data-step-status="running"');
    expect(html).toContain("ton-progress-indeterminate");
    expect(html).not.toContain("aria-valuenow");
  });

  test("ready block auto-collapses into a single quiet line and can render expanded steps", () => {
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

    const collapsedHtml = renderToStaticMarkup(<SetupEnvironmentBlock view={view} />);
    expect(collapsedHtml).toContain('data-phase="ready"');
    expect(collapsedHtml).toContain('aria-expanded="false"');
    expect(collapsedHtml).toContain("Environment ready");
    expect(collapsedHtml).toContain("acme/web");
    expect(collapsedHtml).toContain("3.4s");
    expect(collapsedHtml).toContain('data-open="false"');

    const expandedHtml = renderToStaticMarkup(<SetupEnvironmentBlock view={view} defaultOpen />);
    expect(expandedHtml).toContain('aria-expanded="true"');
    expect(expandedHtml).toContain('data-open="true"');
    expect(expandedHtml).toContain("2.8s");
    expect(expandedHtml).toContain("0.6s");
    expect(expandedHtml).toContain("~/.ton618/workbench/acme/web");
  });

  test("error block stays expanded with concise error reason and exactly one inline fix button", () => {
    const view = setupEnvironmentView({
      phase: "error",
      repo: "acme/web",
      error: "Couldn't clone acme/web: permission denied",
      fix: "connect_github",
    })!;
    const html = renderToStaticMarkup(<SetupEnvironmentBlock view={view} onFix={() => undefined} />);
    expect(html).toContain('data-phase="error"');
    expect(html).toContain('aria-expanded="true"');
    expect(html).toContain("Couldn&#x27;t clone acme/web: permission denied");
    expect((html.match(/data-slot="setup-fix-action"/g) ?? []).length).toBe(1);
    expect(html).toContain(">Connect GitHub<");
    expect(html).not.toContain('role="progressbar"');
  });
});

describe("TranscriptList with SetupEnvironmentBlock", () => {
  test("replaces the empty-thread placeholder while setup is running", () => {
    const view = setupEnvironmentView(
      { phase: "cloning", repo: "acme/web", step: "Receiving objects", percent: 46, updatedAt: at(0) },
      { now },
    )!;
    const html = renderToStaticMarkup(
      <TranscriptList
        threadId="t1"
        stream={undefined}
        setupEnvironment={<SetupEnvironmentBlock view={view} />}
        setupPhase={view.phase}
      />,
    );
    expect(html).toContain('data-slot="transcript-setup-environment"');
    expect(html).toContain("Setup environment");
    expect(html).not.toContain("No messages in this thread yet");
    expect(html).toContain('data-slot="transcript-setup-hint"');
  });

  test("hides the empty-thread hint when a message is already queued", () => {
    const view = setupEnvironmentView(
      { phase: "cloning", repo: "acme/web", percent: 21, updatedAt: at(0) },
      { now },
    )!;
    const html = renderToStaticMarkup(
      <TranscriptList
        threadId="t1"
        stream={undefined}
        setupEnvironment={<SetupEnvironmentBlock view={view} />}
        setupPhase={view.phase}
        hasQueuedMessages
      />,
    );
    expect(html).toContain("Setup environment");
    expect(html).not.toContain("No messages in this thread yet");
    expect(html).not.toContain('data-slot="transcript-setup-hint"');
  });

  test("plain empty thread without setup keeps the standard empty placeholder", () => {
    const html = renderToStaticMarkup(<TranscriptList threadId="t1" stream={undefined} />);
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
