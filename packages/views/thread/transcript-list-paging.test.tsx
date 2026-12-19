import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createEmptyThreadStreamState,
  type ChatBlock,
  type PlatformAdapter,
  type ThreadStreamState,
  type TurnRecord,
} from "@galaxia/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { TranscriptList } from "./transcript-list";
import { TRANSCRIPT_PAGE_TURNS } from "./transcript-paging";

/*
 * TON-152: fast scrolling a long thread left most of the viewport blank. The transcript
 * virtualized whole turns (estimated heights, overscan 3), so a fast scroll landed where nothing
 * was measured or mounted yet. It now renders loaded turns as plain DOM, one page at a time.
 */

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

function streamOf(count: number, opts: { firstIndex?: number; hasMoreTurns?: boolean } = {}): ThreadStreamState {
  const first = opts.firstIndex ?? 1;
  const state = createEmptyThreadStreamState("t1");
  const turnsById: Record<string, TurnRecord> = {};
  const blocksById: Record<string, ChatBlock> = {};
  const turnOrder: string[] = [];
  const blockOrder: string[] = [];
  for (let i = 0; i < count; i += 1) {
    const n = first + i;
    const id = `turn-${n}`;
    turnOrder.push(id);
    turnsById[id] = {
      id,
      threadId: "t1",
      turnIndex: n,
      userMessage: `Question number ${n}`,
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "",
      status: "completed",
      startedAt: "2026-12-15T10:00:00Z",
      completedAt: "2026-12-15T10:01:00Z",
      durationMs: 60_000,
    } as TurnRecord;
    const blockId = `text-${n}`;
    blockOrder.push(blockId);
    blocksById[blockId] = {
      id: blockId,
      turnId: id,
      seq: n,
      kind: "text",
      content: `Answer number ${n}.`,
      streaming: false,
      createdAt: "2026-12-15T10:00:30Z",
      updatedAt: "2026-12-15T10:00:30Z",
    } as ChatBlock;
  }
  return {
    ...state,
    turnOrder,
    turnsById,
    blockOrder,
    blocksById,
    lastAppliedSeq: first + count,
    hasMoreTurns: opts.hasMoreTurns ?? false,
    oldestTurnIndex: first,
    totalTurns: first - 1 + count,
  };
}

const renderedTurnIds = (html: string) =>
  [...html.matchAll(/data-transcript-turn="([^"]+)"/g)].map((m) => m[1]);

describe("TranscriptList pages (TON-152)", () => {
  test("opens on the latest page of the loaded turns, as plain DOM rows", () => {
    const html = render(<TranscriptList threadId="t1" stream={streamOf(20)} />);
    const ids = renderedTurnIds(html);
    expect(ids).toEqual(
      Array.from({ length: TRANSCRIPT_PAGE_TURNS }, (_, i) => `turn-${20 - TRANSCRIPT_PAGE_TURNS + 1 + i}`),
    );
    // In document order, not absolutely positioned rows of a virtual list
    expect(html).not.toContain("translateY(");
    expect(html).not.toContain("position:absolute;top:0;left:0");
    expect(html).toContain("Answer number 20.");
  });

  test("earlier turns waiting in memory or on the server are offered at the top", () => {
    const inMemory = render(<TranscriptList threadId="t1" stream={streamOf(20)} totalTurns={20} />);
    expect(inMemory).toContain('data-slot="transcript-load-earlier"');
    expect(inMemory).toContain("Load earlier turns");
    expect(inMemory).toMatch(/\(14\)/);

    const onServer = render(
      <TranscriptList
        threadId="t1"
        stream={streamOf(TRANSCRIPT_PAGE_TURNS, { firstIndex: 95, hasMoreTurns: true })}
        hasMoreTurns
        totalTurns={100}
      />,
    );
    expect(onServer).toMatch(/\(94\)/);
  });

  test("while a page loads, the top row is a quiet loader above the turns, never empty space", () => {
    const html = render(
      <TranscriptList
        threadId="t1"
        stream={streamOf(TRANSCRIPT_PAGE_TURNS, { firstIndex: 95, hasMoreTurns: true })}
        hasMoreTurns
        loadingEarlier
        totalTurns={100}
      />,
    );
    const loaderAt = html.indexOf("Loading earlier turns");
    expect(loaderAt).toBeGreaterThan(-1);
    expect(html.indexOf('data-transcript-turn="turn-95"')).toBeGreaterThan(loaderAt);
  });

  test("a short thread renders every turn and offers nothing above", () => {
    const html = render(<TranscriptList threadId="t1" stream={streamOf(3)} totalTurns={3} />);
    expect(renderedTurnIds(html)).toEqual(["turn-1", "turn-2", "turn-3"]);
    expect(html).not.toContain('data-slot="transcript-load-earlier"');
  });
});
