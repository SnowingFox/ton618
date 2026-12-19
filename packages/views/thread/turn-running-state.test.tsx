import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  type ChatBlock,
  type PlatformAdapter,
  type TurnRecord,
} from "@galaxia/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { TurnView } from "./turn-view";

/*
 * TON-138: "为什么在跑却没有 loading". A running turn must always say so in the transcript:
 * right after it starts (no blocks yet: a captain wake, a crew update, an injected message),
 * while an earlier turn's subagents still run, and after it has written a message but keeps
 * going. When the turn ends the line goes away.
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

const now = Date.now();
const at = (msAgo: number) => new Date(now - msAgo).toISOString();

function makeTurn(patch: Partial<TurnRecord> = {}): TurnRecord {
  return {
    id: "turn_9",
    threadId: "captain",
    userMessage: "[crew update]\n- TH-2048 \"Local refresh\" [completed] done",
    source: { kind: "crew_update" },
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "",
    status: "running",
    startedAt: at(3_000),
    ...patch,
  } as TurnRecord;
}

const WORKING = /data-slot="work-group-header"[^]*?Working/;

describe("TurnView running state (TON-138)", () => {
  test("a running turn with no blocks yet shows the Working line", () => {
    const html = render(<TurnView threadId="captain" turn={makeTurn()} blocks={[]} isActiveTurn />);
    expect(html).toMatch(WORKING);
  });

  test("the same turn once it has ended shows no Working line", () => {
    const html = render(
      <TurnView
        threadId="captain"
        turn={makeTurn({ status: "completed", completedAt: at(1_000), durationMs: 2_000 })}
        blocks={[]}
      />,
    );
    expect(html).not.toContain("Working");
  });

  test("a fresh turn reads Working, not an earlier turn's 'Waiting for subagents'", () => {
    // A subagent from an earlier turn is still running: the hint lands on the newest turn.
    const html = render(
      <TurnView
        threadId="captain"
        turn={makeTurn()}
        blocks={[]}
        isActiveTurn
        waitingHint={{ turnId: "turn_9", subagents: 1, shells: 0 }}
      />,
    );
    expect(html).toMatch(WORKING);
    expect(html).not.toContain("Waiting for 1 subagent");
  });

  test("a live turn that went quiet after a finished message still shows Working below it", () => {
    const blocks: ChatBlock[] = [
      {
        id: "t1",
        turnId: "turn_9",
        seq: 1,
        kind: "text",
        content: "Starting the local refresh now.",
        streaming: false,
        createdAt: at(30_000),
        updatedAt: at(30_000),
      } as ChatBlock,
    ];
    const html = render(
      <TurnView
        threadId="captain"
        turn={makeTurn({ startedAt: at(40_000) })}
        blocks={blocks}
        isActiveTurn
      />,
    );
    const textAt = html.indexOf("Starting the local refresh now.");
    const workingAt = html.indexOf('data-slot="turn-working-after-text"');
    expect(textAt).toBeGreaterThan(-1);
    expect(workingAt).toBeGreaterThan(textAt);
  });

  test("no extra Working line while the message is still streaming or just landed", () => {
    const streaming: ChatBlock[] = [
      {
        id: "t1",
        turnId: "turn_9",
        seq: 1,
        kind: "text",
        content: "Writing…",
        streaming: true,
        createdAt: at(1_000),
        updatedAt: at(100),
      } as ChatBlock,
    ];
    const justLanded: ChatBlock[] = [{ ...streaming[0]!, streaming: false } as ChatBlock];
    for (const blocks of [streaming, justLanded]) {
      const html = render(<TurnView threadId="captain" turn={makeTurn()} blocks={blocks} isActiveTurn />);
      expect(html).not.toContain('data-slot="turn-working-after-text"');
    }
  });
});
