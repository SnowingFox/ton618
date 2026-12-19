import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  readThreadLiveStatus,
  type FleetSummary,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
} from "@galaxia/core";
import { TooltipProvider } from "@galaxia/ui";
import { ComposerCard } from "../composer/composer-card";
import { WebNavigationProvider } from "../navigation/web";
import { ThreadEntityChip } from "./entity-chips";
import { ThreadGlyph, threadGlyphState } from "./thread-glyph";

/*
 * TON-138: a running thread shows the pixel loader wherever its chat icon is drawn (chips in
 * prose, rows, activity feed), using its CURRENT status from the query caches; and a running
 * turn always shows a running state in the composer, even with a steer typed.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function render(
  element: React.ReactElement,
  queryClient?: ReturnType<typeof createDefaultQueryClient>,
): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={STUB_PLATFORM}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>{element}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

function thread(overrides: Partial<Thread> = {}): Thread {
  return {
    id: "thr-1",
    code: "TH-2052",
    targetId: "local-target",
    cwd: "/w",
    title: "Running chats show loading",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "",
    effort: "high",
    status: "idle",
    lastActivityAt: "2026-12-15T00:00:00Z",
    createdAt: "2026-12-15T00:00:00Z",
    updatedAt: "2026-12-15T00:00:00Z",
    ...overrides,
  } as Thread;
}

const working = (html: string) => html.includes('data-slot="dot-grid-loader"');

describe("ThreadGlyph", () => {
  test("a running thread renders the loader, an idle one the chat icon, in the same box", () => {
    const running = render(<ThreadGlyph status="running" size={14} />);
    const idle = render(<ThreadGlyph status="idle" size={14} />);
    expect(working(running)).toBe(true);
    expect(running).toContain('data-working="true"');
    expect(working(idle)).toBe(false);
    expect(idle).toContain("lucide-message-square");
    // Same footprint either way: nothing shifts when the thread starts or stops
    const box = /style="width:14px;height:14px"/;
    expect(running).toMatch(box);
    expect(idle).toMatch(box);
  });

  test("a row glyph centers on the title line", () => {
    const html = render(<ThreadGlyph status="idle" size={14} line={18} />);
    expect(html).toContain("width:14px;height:18px");
  });

  test("a rest icon replaces the chat icon at rest and the loader still wins while running", () => {
    const rest = render(
      <ThreadGlyph status="idle" size={14} restIcon={<span data-slot="env-glyph" />} />,
    );
    expect(rest).not.toContain("lucide-message-square");
    expect(rest).toContain('data-slot="env-glyph"');
    const running = render(
      <ThreadGlyph status="running" size={14} restIcon={<span data-slot="env-glyph" />} />,
    );
    expect(working(running)).toBe(true);
    expect(running).not.toContain('data-slot="env-glyph"');
  });
});

describe("ThreadGlyph states (TON-170)", () => {
  test("working > waiting > failed > rest", () => {
    expect(threadGlyphState("running", true, true)).toBe("working");
    expect(threadGlyphState("idle", true, true)).toBe("waiting");
    expect(threadGlyphState("error", false, true)).toBe("failed");
    expect(threadGlyphState("error", false, false)).toBe("rest");
    expect(threadGlyphState("idle", false, true)).toBe("rest");
  });

  test("waiting draws the slower dot grid in the same box; failed is a still grid", () => {
    const waiting = render(<ThreadGlyph status="idle" waiting size={14} />);
    expect(waiting).toContain('data-state="waiting"');
    expect(waiting).toContain('aria-label="Waiting"');
    expect(waiting).toMatch(/style="width:14px;height:14px"/);
    const failed = render(<ThreadGlyph status="error" showFailed size={14} />);
    expect(failed).toContain('data-state="failed"');
    expect(failed).toContain('aria-label="Failed"');
    const quietError = render(<ThreadGlyph status="error" size={14} />);
    expect(quietError).toContain("lucide-message-square");
  });
});

describe("ThreadEntityChip live status", () => {
  test("every variant swaps the chat icon for the loader while the thread runs", () => {
    for (const variant of ["inline", "reference", "icon"] as const) {
      const running = render(<ThreadEntityChip variant={variant} thread={thread({ status: "running" })} />);
      const idle = render(<ThreadEntityChip variant={variant} thread={thread({ status: "idle" })} />);
      expect(working(running)).toBe(true);
      expect(working(idle)).toBe(false);
      expect(running).toContain('data-thread-status="running"');
    }
  });

  test("a chip in an old message shows the thread's current status from the cache", () => {
    const client = createDefaultQueryClient();
    // The message carried the thread as idle; the fleet now reports it running.
    const t0 = Date.now();
    client.setQueryData<FleetSummary>(
      queryKeys.fleet.summary(),
      {
        threads: [{ threadId: "thr-1", code: "TH-2052", status: "running" }],
        captains: [],
      } as unknown as FleetSummary,
      { updatedAt: t0 },
    );
    const stale = { id: "thr-1", code: "TH-2052", status: "idle" as const };
    expect(working(render(<ThreadEntityChip thread={stale} />, client))).toBe(true);

    // The thread stops (a thread.updated patch lands in the list cache later): back to the icon.
    client.setQueryData<Thread[]>(
      queryKeys.threads.list({ archived: false, limit: 200 }),
      [thread({ status: "idle" })],
      { updatedAt: t0 + 1_000 },
    );
    expect(working(render(<ThreadEntityChip thread={stale} />, client))).toBe(false);
  });
});

describe("readThreadLiveStatus", () => {
  test("the most recently updated cache wins", async () => {
    const client = createDefaultQueryClient();
    expect(readThreadLiveStatus(client, "thr-1")).toBeUndefined();
    client.setQueryData<Thread[]>(queryKeys.threads.list({}), [thread({ status: "idle" })]);
    expect(readThreadLiveStatus(client, "thr-1")).toBe("idle");
    await new Promise((r) => setTimeout(r, 2));
    client.setQueryData<ThreadDetail>(queryKeys.threads.detail("thr-1"), {
      thread: thread({ status: "running" }),
      turns: [],
      blocks: [],
      liveActive: true,
      latestSeq: 1,
    } as unknown as ThreadDetail);
    expect(readThreadLiveStatus(client, "thr-1")).toBe("running");
    await new Promise((r) => setTimeout(r, 2));
    client.setQueryData<Thread[]>(queryKeys.threads.list({}), [thread({ status: "idle" })]);
    expect(readThreadLiveStatus(client, "thr-1")).toBe("idle");
    // Other threads are never confused with it
    expect(readThreadLiveStatus(client, "thr-2")).toBeUndefined();
  });
});

describe("ComposerCard while a turn runs (TON-138)", () => {
  const props = {
    onChange: () => undefined,
    onSubmit: () => undefined,
    onCancel: () => undefined,
    harness: "claude-code" as const,
    onHarnessChange: () => undefined,
    modelKey: "claude-sonnet-4-5",
    routeId: "default",
    onSelectModel: () => undefined,
    effort: "high" as const,
    onEffortChange: () => undefined,
    fastMode: false,
    onFastModeChange: () => undefined,
    planMode: false,
    onPlanModeChange: () => undefined,
    attachments: [],
    onAddAttachment: () => undefined,
    onRemoveAttachment: () => undefined,
  };

  test("with a steer typed: Send plus the running loader", () => {
    const html = render(<ComposerCard {...props} isStreaming value="also check the logs" />);
    expect(html).toContain('data-slot="composer-send-button"');
    expect(html).toContain('data-slot="composer-running-indicator"');
    expect(html).not.toContain('data-slot="composer-stop-button"');
  });

  test("with an empty input: Stop only", () => {
    const html = render(<ComposerCard {...props} isStreaming value="" />);
    expect(html).toContain('data-slot="composer-stop-button"');
    expect(html).not.toContain('data-slot="composer-running-indicator"');
  });

  test("idle: no running state", () => {
    const html = render(<ComposerCard {...props} isStreaming={false} value="hello" />);
    expect(html).not.toContain('data-slot="composer-running-indicator"');
    expect(html).not.toContain('data-slot="composer-stop-button"');
  });
});
