import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { WorkstreamsPage } from "../workstreams/workstreams-page";
import { ComposerFooterStrip } from "./composer-footer-strip";
import { TargetFooterPopover, TargetFooterSkeleton } from "./target-footer-popover";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const NAV: NavigationAdapter = {
  pathname: "/workstreams",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

function renderWithCore(element: React.ReactElement): string {
  const qc = createDefaultQueryClient();
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={NAV}>{element}</NavigationProvider>
    </CoreProvider>,
  );
}

describe("TargetFooterPopover & ComposerFooterStrip (TON-307 no 24px shift)", () => {
  test("holds h-6 space even when thread has no target, branch, or cwd", () => {
    const bareThread = {
      id: "thr-bare",
      title: "Bare thread",
      status: "idle",
      harness: "claude-code",
      createdAt: "2026-12-20T00:00:00Z",
      updatedAt: "2026-12-20T00:00:00Z",
    } as Thread;

    const skeletonHtml = renderToStaticMarkup(<TargetFooterSkeleton />);
    expect(skeletonHtml).toContain("h-6");

    const emptyFooterHtml = renderWithCore(<TargetFooterPopover thread={bareThread} />);
    expect(emptyFooterHtml).toContain('data-slot="composer-target-footer-empty"');
    expect(emptyFooterHtml).toContain("h-6");

    const emptyUsage = {
      totalTokens: 0,
      inputTokens: 0,
      outputTokens: 0,
      cacheReadTokens: 0,
      cacheWriteTokens: 0,
      reasoningTokens: 0,
      totalCostUsd: 0,
      turnCount: 0,
      byModel: [],
    };
    const stripHtml = renderWithCore(
      <ComposerFooterStrip
        thread={bareThread}
        loading={false}
        isStreaming={false}
        reconnecting={false}
        usage={emptyUsage}
        ownUsage={emptyUsage}
        usageLoading={false}
        subagents={[]}
      />,
    );
    expect(stripHtml).toContain('data-slot="composer-footer-strip"');
    expect(stripHtml).toContain("min-h-6");
    expect(stripHtml).toContain('data-slot="composer-target-footer-empty"');
  });
});

describe("WorkstreamsPage loading state (TON-307)", () => {
  test("does not flash '0 workstreams' while pending and renders skeletons inside unified panel card", () => {
    const html = renderWithCore(<WorkstreamsPage />);
    expect(html).not.toContain("0 workstreams");
    expect(html).toContain('data-slot="workstreams-count-skeleton"');
    expect(html).toContain('data-slot="workstreams-loading-panel"');
    expect(html).toContain('data-slot="workstreams-row-skeleton"');
    expect(html).toContain("border-card-hairline bg-card shadow-card");
  });
});
