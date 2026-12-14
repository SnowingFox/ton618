import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import * as React from "react";
import type { ThreadCheckoutStatus } from "@ton618/core";
import {
  CHECKOUT_STALE_MS,
  checkoutStatusView,
  isCheckoutPreparing,
  queuedForCheckoutHint,
} from "./checkout-status-model";
import { CheckoutStatusRow } from "./checkout-status-line";
import { SteerQueue, type QueuedSteer } from "./steer-queue";

const now = Date.parse("2026-12-14T10:00:00Z");
const at = (msAgo: number) => new Date(now - msAgo).toISOString();

describe("checkoutStatusView", () => {
  test("cloning → preparing → ready (hidden)", () => {
    const cloning: ThreadCheckoutStatus = { phase: "cloning", repo: "acme/web", step: "Receiving objects", percent: 41.6, updatedAt: at(1000) };
    expect(checkoutStatusView(cloning, { now })).toEqual({
      phase: "cloning",
      label: "Cloning acme/web…",
      detail: "Receiving objects",
      percent: 42,
    });
    const counting = checkoutStatusView({ phase: "cloning", repo: "acme/web", updatedAt: at(0) }, { now });
    expect(counting?.percent).toBeUndefined(); // indeterminate bar
    expect(checkoutStatusView({ phase: "preparing", repo: "acme/web", step: "Creating worktree", updatedAt: at(0) }, { now })).toEqual({
      phase: "preparing",
      label: "Preparing environment…",
      detail: "Creating worktree",
    });
    expect(checkoutStatusView({ phase: "ready", repo: "acme/web" }, { now })).toBeNull();
    expect(checkoutStatusView(undefined)).toBeNull();
  });

  test("a live phase that stopped updating long ago is not shown", () => {
    expect(checkoutStatusView({ phase: "cloning", repo: "a/b", updatedAt: at(CHECKOUT_STALE_MS + 1) }, { now })).toBeNull();
  });

  test("errors are one line with one fix; no cloud fix on a cloud machine", () => {
    const err: ThreadCheckoutStatus = { phase: "error", repo: "acme/web", error: "Couldn't clone acme/web: permission denied", fix: "use_cloud" };
    expect(checkoutStatusView(err)?.fix).toEqual({ kind: "use_cloud", label: "Use a cloud machine" });
    expect(checkoutStatusView(err, { isCloud: true })?.fix).toEqual({ kind: "retry", label: "Retry" });
    expect(checkoutStatusView({ ...err, fix: "connect_github" })?.fix?.label).toBe("Connect GitHub");
    expect(checkoutStatusView({ ...err, fix: "add_repo_access" })?.fix?.label).toBe("Add repository access");
    expect(checkoutStatusView({ phase: "error", repo: "acme/web" })?.label).toBe("Couldn't clone acme/web");
  });

  test("queued copy and preparing flag", () => {
    expect(queuedForCheckoutHint("acme/web")).toBe("Queued, starts when acme/web is ready");
    expect(isCheckoutPreparing({ checkoutStatus: { phase: "cloning" } })).toBe(true);
    expect(isCheckoutPreparing({ checkoutStatus: { phase: "ready" } })).toBe(false);
    expect(isCheckoutPreparing(undefined)).toBe(false);
  });
});

describe("CheckoutStatusRow", () => {
  test("is a polite status region with a determinate bar while cloning", () => {
    const html = renderToStaticMarkup(
      <CheckoutStatusRow view={{ phase: "cloning", label: "Cloning acme/web…", percent: 42 }} />,
    );
    expect(html).toContain('role="status"');
    expect(html).toContain('aria-live="polite"');
    expect(html).toContain("Cloning acme/web…");
    expect(html).toContain('aria-valuenow="42"');
    expect(html).toContain("42%");
  });

  test("indeterminate while git reports no percent", () => {
    const html = renderToStaticMarkup(
      <CheckoutStatusRow view={{ phase: "preparing", label: "Preparing environment…" }} />,
    );
    expect(html).toContain("ton-progress-indeterminate");
    expect(html).not.toContain("aria-valuenow");
  });

  test("an error shows the line and exactly one fix button", () => {
    const html = renderToStaticMarkup(
      <CheckoutStatusRow
        view={{ phase: "error", label: "Couldn't clone acme/web: permission denied", fix: { kind: "retry", label: "Retry" } }}
        onFix={() => undefined}
      />,
    );
    expect(html).toContain("Couldn&#x27;t clone acme/web: permission denied");
    expect((html.match(/<button/g) ?? []).length).toBe(1);
    expect(html).toContain(">Retry<");
    expect(html).not.toContain('role="progressbar"');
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
      <SteerQueue items={[item]} onEdit={() => undefined} onSendNow={() => undefined} onRemove={() => undefined} waitingFor="acme/web" />,
    );
    expect(html).toContain("Queued, starts when acme/web is ready");
    expect(html).not.toContain('data-slot="steer-send-now"');
  });
  test("a normal queue keeps the Next step row", () => {
    const html = renderToStaticMarkup(
      <SteerQueue items={[item]} onEdit={() => undefined} onSendNow={() => undefined} onRemove={() => undefined} />,
    );
    expect(html).toContain('data-slot="steer-send-now"');
    expect(html).not.toContain("starts when");
  });
});

import { defaultCloneDir } from "../projects/add-project-dialog";

describe("defaultCloneDir", () => {
  test("device clones go under ~/.ton618/workbench/<owner>/<repo>", () => {
    expect(defaultCloneDir({ kind: "local" }, { owner: "acme", name: "web" })).toBe("~/.ton618/workbench/acme/web");
    expect(defaultCloneDir({ kind: "ssh", defaultCwd: "~/code" }, { owner: "acme", name: "web" })).toBe("~/.ton618/workbench/acme/web");
    expect(defaultCloneDir({ kind: "local" }, "web")).toBe("~/.ton618/workbench/web");
    expect(defaultCloneDir({ kind: "docker" }, { owner: "acme", name: "web" })).toBe("/workspace/web");
  });
});
